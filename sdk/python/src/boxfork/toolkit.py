"""Give any model the sandbox tools.

The tools are plain JSON Schema, so they fit whichever API a model is served
through. A :class:`Toolkit` hands them over in the shape that API expects and
carries out the calls the model makes::

    kit = Toolkit()
    reply = client.chat.completions.create(model=..., messages=messages, tools=kit.tools())
    for call in reply.choices[0].message.tool_calls or []:
        messages.append(kit.run_tool_call(call).as_openai_message())

Nothing here talks to a model or knows about one.
"""

from __future__ import annotations

import contextlib
import json
import logging
import re
import secrets
import threading
import urllib.parse
from dataclasses import dataclass
from typing import Any, Dict, Iterator, List, Mapping, Optional, Set, Tuple

from ._http import Connection, sandbox_path
from .errors import BoxforkError, APIError, NotFound

#: The shapes tool definitions can be handed over in.
FORMATS = ("openai", "openai-responses", "anthropic", "gemini", "raw")


@dataclass(frozen=True)
class ToolResult:
    """The outcome of a tool call."""
    #: The outcome, written for the model to read. Hand this back to it.
    text: str
    #: The same outcome as values, for a program.
    data: Any = None
    #: True when the call did not do what was asked. The text says why.
    is_error: bool = False
    #: The kind of failure, such as "sandbox_not_found"; "" if it worked.
    code: str = ""
    #: The id the model gave the call, if it gave one.
    call_id: str = ""

    def as_openai_message(self) -> Dict[str, Any]:
        """The result as a ``tool`` message for a Chat Completions conversation."""
        return {"role": "tool", "tool_call_id": self.call_id, "content": self.text}

    def as_anthropic_block(self) -> Dict[str, Any]:
        """The result as a ``tool_result`` block for a Messages conversation."""
        return {"type": "tool_result", "tool_use_id": self.call_id, "content": self.text, "is_error": self.is_error}


def _strip(schema: Any, keys: Set[str]) -> Any:
    if isinstance(schema, dict):
        return {k: _strip(v, keys) for k, v in schema.items() if k not in keys}
    if isinstance(schema, list):
        return [_strip(v, keys) for v in schema]
    return schema


def _get(obj: Any, key: str) -> Any:
    return obj.get(key) if isinstance(obj, Mapping) else getattr(obj, key, None)


#: The metadata a session puts on what it makes: the session's name, and on
#: its own sandbox a second mark. The daemon keeps them and knows nothing of
#: their meaning. They are the same as those of ``boxfork mcp``.
MARK_KEY = "boxfork.session"
OWN_KEY = "boxfork.session_sandbox"
# The first release of the daemon whose tools keep the marks. The tools of
# an earlier daemon refuse metadata, and their definitions say nothing of it.
_MARK_SINCE = "0.5.0"
_log = logging.getLogger(__name__)
_NAME = re.compile(r"[A-Za-z0-9._-]{1,64}")
# What the daemon says of a sandbox or a snapshot that does not exist. The
# toolkit says the same of one that is not its own.
_NO_SANDBOX = ("No sandbox has that id. It may have timed out or been removed. "
               "Use sandbox_list to see what exists, or sandbox_create to start one.")
_NO_SNAPSHOT = "No snapshot has that id. It may have been deleted."


@dataclass
class _Held:
    """What the toolkit knows of one of its sandboxes."""
    #: Whether the toolkit looks after its lifetime: true unless the model chose a timeout.
    looked_after: bool
    #: How many GPUs it holds, or takes back when it wakes.
    gpus: int = 0


def _plural(n: int, what: str) -> str:
    return f"1 {what}" if n == 1 else f"{n} {what}s"


_FENCE = re.compile(r"^```[ \t]*([A-Za-z0-9_+-]*)[^\n]*\n(.*?)^```[ \t]*$", re.S | re.M)
# How a block of each language is run: file name, command.
_RUNNERS = {
    "python": ("snippet.py", "python3 {}"), "py": ("snippet.py", "python3 {}"), "python3": ("snippet.py", "python3 {}"),
    "bash": ("snippet.sh", "bash {}"), "sh": ("snippet.sh", "sh {}"), "shell": ("snippet.sh", "sh {}"),
    "javascript": ("snippet.js", "node {}"), "js": ("snippet.js", "node {}"),
}


class Toolkit:
    """One agent's use of the sandbox tools, from start to :meth:`close`.

    The toolkit gives the model a sandbox of its own the first time a tool
    needs one, so ``sandbox_exec`` works with no setup. It keeps the
    sandboxes the model starts alive while they are used, holds the model to
    them, caps how many it may have and how many GPUs they hold, and removes
    them all on :meth:`close` (or at the end of a ``with`` block) unless
    ``keep`` is set.

    ``image`` and ``gpu`` describe the toolkit's own sandbox. ``idle_timeout``
    (seconds) is how long a sandbox it started lives without being used; a
    command still running in one counts as use. ``max_gpus`` caps the GPUs
    its sandboxes hold at once (0: no cap). ``session`` names the toolkit: a
    later toolkit of the same name takes back what this one left, and
    unless ``keep`` is set the toolkit then leaves its sandboxes, where the
    daemon keeps the name on them (0.5.0 or later). ``all_sandboxes`` lets the model see and
    use every sandbox of the daemon, not only the toolkit's. A toolkit may be
    used from several threads at once. Once closed it carries out no more
    calls.
    """

    def __init__(self, *, url: Optional[str] = None, api_key: Optional[str] = None,
                 image: Optional[str] = None, gpu: int = 0, idle_timeout: float = 1800,
                 max_sandboxes: int = 16, max_gpus: int = 0, keep: Optional[bool] = None,
                 session: Optional[str] = None, all_sandboxes: bool = False):
        if idle_timeout <= 0:
            raise BoxforkError("idle_timeout must be more than zero")
        if gpu < 0:
            raise BoxforkError("gpu cannot be negative")
        if max_gpus < 0:
            raise BoxforkError("max_gpus cannot be negative")
        if max_gpus and gpu > max_gpus:
            raise BoxforkError(f"gpu {gpu} is more than max_gpus {max_gpus}: the toolkit's own sandbox could never start")
        if session is not None and not (isinstance(session, str) and _NAME.fullmatch(session)):
            raise BoxforkError(f"the session name {session!r} must be 1 to 64 letters, digits, '.', '_' or '-'")
        self._conn = Connection(url, api_key)
        self.image, self.gpu = image, gpu
        self.idle_timeout, self.max_sandboxes, self.max_gpus = idle_timeout, max_sandboxes, max_gpus
        # None: a toolkit with a name leaves its sandboxes for a later one,
        # where the daemon keeps the name on them. See _keeps.
        self.keep = keep
        self.session, self.all_sandboxes = session, all_sandboxes
        # Whether the daemon keeps the marks; None until the toolkit knows.
        self._marks: Optional[bool] = None
        #: The name put on what the toolkit makes: ``session``, or one made up.
        self.name = session or secrets.token_hex(8)
        self._raw: Optional[List[Dict[str, Any]]] = None
        self._lock = threading.Lock()       # guards the fields below
        self._own_lock = threading.Lock()   # held while the own sandbox is found or started
        self._own = ""
        # The sandboxes of the toolkit that it has not removed.
        self._started: Dict[str, _Held] = {}
        # The snapshots of the toolkit.
        self._snapshots: Set[str] = set()
        # The room the calls under way have set aside, in sandboxes and in
        # GPUs. What they start counts towards the caps from the moment a
        # call is let through.
        self._reserved = 0
        self._reserved_gpus = 0
        # By sandbox, the calls under way that can take long.
        self._long: Dict[str, int] = {}
        self._closed = False

    # ---- definitions ----

    def _definitions(self) -> List[Dict[str, Any]]:
        if self._raw is None:
            self._raw = self._conn.call("GET", "/v1/tools")["tools"]
        return self._raw

    def tools(self, format: str = "openai") -> List[Dict[str, Any]]:
        """The tool definitions, in the shape a model API expects.

        ``"openai"``
            Chat Completions function tools. Most providers and local servers
            that say they are OpenAI-compatible take this shape.
        ``"openai-responses"``
            The flatter shape of the Responses API.
        ``"anthropic"``
            The Messages API.
        ``"gemini"``
            Function declarations, for the ``function_declarations`` list of a tool.
        ``"raw"``
            As the daemon gives them: name, title, description, input_schema.
        """
        defs = self._definitions()
        if format == "raw":
            return [dict(d) for d in defs]
        if format == "openai":
            return [{"type": "function", "function": {"name": d["name"], "description": d["description"],
                                                      "parameters": d["input_schema"]}} for d in defs]
        if format == "openai-responses":
            return [{"type": "function", "name": d["name"], "description": d["description"],
                     "parameters": d["input_schema"]} for d in defs]
        if format == "anthropic":
            return [{"name": d["name"], "description": d["description"], "input_schema": d["input_schema"]}
                    for d in defs]
        if format == "gemini":
            # Its schema dialect is a subset that has no additionalProperties.
            return [{"name": d["name"], "description": d["description"],
                     "parameters": _strip(d["input_schema"], {"additionalProperties"})} for d in defs]
        raise BoxforkError(f"unknown format {format!r}; use one of {', '.join(FORMATS)}")

    # ---- session rules ----

    def _session_tools(self) -> Set[str]:
        return {d["name"] for d in self._definitions() if d.get("session_sandbox")}

    def _closed_result(self) -> "ToolResult":
        return ToolResult(text="This toolkit has been closed and carries out no more calls. Make a new Toolkit.",
                          is_error=True, code="closed")

    def _reserve(self, want: int, gpus: int) -> Tuple[Optional[ToolResult], bool]:
        """Set room aside for ``want`` more sandboxes holding ``gpus`` GPUs,
        or say which cap the call would go over: the result, and whether it
        is the cap of GPUs. :meth:`_track` gives the room back."""
        with self._lock:
            if self._closed:
                return self._closed_result(), False
            have = len(self._started) + self._reserved
            if self.max_sandboxes > 0 and have + want > self.max_sandboxes:
                starting = f", counting {self._reserved} being started now" if self._reserved else ""
                return ToolResult(
                    text=f"This session may have at most {self.max_sandboxes} sandboxes at once and has {have}{starting}. "
                         "Remove one with sandbox_kill first; sandbox_list shows them.",
                    is_error=True, code="limit_reached"), False
            held = sum(h.gpus for h in self._started.values()) + self._reserved_gpus
            if self.max_gpus > 0 and gpus > 0 and held + gpus > self.max_gpus:
                text = f"This session may hold at most {_plural(self.max_gpus, 'GPU')} at once, and its sandboxes hold {held}"
                if self._reserved_gpus:
                    text += f", counting {self._reserved_gpus} for sandboxes being started now"
                text += f"; this call needs {gpus} more. "
                holders = sorted(f"{sid} ({_plural(h.gpus, 'GPU')})" for sid, h in self._started.items() if h.gpus > 0)
                if holders:
                    text += (f"They are held by {', '.join(holders)}. A suspended sandbox keeps its share, "
                             "as it takes its GPUs back on its next use. ")
                text += "Remove a sandbox that holds GPUs with sandbox_kill first, or ask for fewer GPUs."
                return ToolResult(text=text, is_error=True, code="limit_reached"), True
            self._reserved += want
            self._reserved_gpus += gpus
            return None, False

    def _room(self, want: int, gpus: int = 0) -> Optional[ToolResult]:
        """Set room aside for a call, or refuse a call that would take the
        toolkit over a cap.

        A sandbox that expired, or that somebody else removed, is found out
        only on its next use. Before a call is refused for GPUs that such a
        sandbox seems to hold, the daemon is asked.
        """
        full, over_gpus = self._reserve(want, gpus)
        if not over_gpus:
            return full
        with self._lock:
            holders = [sid for sid, h in self._started.items() if h.gpus > 0]
        for sid in holders:
            try:
                self._conn.call("GET", sandbox_path(sid))
            except NotFound:
                self._track([], [sid], False)
        return self._reserve(want, gpus)[0]

    def _track(self, created: List[str], removed: List[str], looked_after: bool, reserved: Tuple[int, int] = (0, 0),
               gpus: Optional[Mapping[str, int]] = None) -> List[str]:
        """Record what a call started, with the GPUs of each, and what it
        removed, and give back the room set aside for it.

        A sandbox started by a call that was still under way when the toolkit
        was closed is removed here, as close() could not know of it. Those
        are returned.
        """
        gpus = gpus or {}
        with self._lock:
            self._reserved -= reserved[0]
            self._reserved_gpus -= reserved[1]
            late = list(created) if self._closed and not self._keeps() else []
            if not late:
                for sid in created:
                    self._started[sid] = _Held(looked_after, gpus.get(sid, 0))
            for sid in removed:
                self._started.pop(sid, None)
                if self._own == sid:
                    self._own = ""
        for sid in late:
            try:
                self._conn.call("DELETE", sandbox_path(sid))
            except NotFound:
                pass
            except BoxforkError:
                with self._lock:
                    self._started[sid] = _Held(looked_after, gpus.get(sid, 0))  # listed, so that close() can be called again
        return late

    # ---- which sandboxes are the toolkit's ----

    def _adopt(self, info: Mapping[str, Any], gpus: int) -> None:
        """Take a sandbox that carries the toolkit's name as the toolkit's.
        One with an expiry is looked after as if the toolkit had started it;
        one without is one somebody chose to keep."""
        with self._lock:
            self._started.setdefault(info["id"], _Held(info.get("expires_at") is not None, gpus))

    def _owns(self, sandbox_id: str) -> bool:
        """Whether a sandbox is the toolkit's. One it has not met is asked
        about: it is the toolkit's if it carries the toolkit's name, which is
        how a toolkit finds what an earlier one of the same name left."""
        with self._lock:
            if sandbox_id in self._started:
                return True
        try:
            info = self._conn.call("GET", sandbox_path(sandbox_id))
        except NotFound:
            return False
        if (info.get("metadata") or {}).get(MARK_KEY) != self.name:
            return False
        self._adopt(info, len(info.get("gpus") or []))
        return True

    def _owns_snapshot(self, snapshot_id: str) -> bool:
        with self._lock:
            if snapshot_id in self._snapshots:
                return True
        try:
            info = self._conn.call("GET", "/v1/snapshots/" + urllib.parse.quote(snapshot_id, safe=""))
        except NotFound:
            return False
        if (info.get("metadata") or {}).get(MARK_KEY) != self.name:
            return False
        with self._lock:
            self._snapshots.add(snapshot_id)
        return True

    def _guard(self, name: str, args: Mapping[str, Any]) -> Optional[ToolResult]:
        """Hold the model to the toolkit's own sandboxes and snapshots. A call
        that names any other gets the answer the daemon gives for one that
        does not exist, so that the model learns nothing of what others have."""
        if self.all_sandboxes:
            return None
        props = next((d["input_schema"].get("properties", {}) for d in self._definitions() if d["name"] == name), {})
        sid = args.get("sandbox_id")
        # An id that is not a string is refused by the daemon for what it is.
        if "sandbox_id" in props and isinstance(sid, str) and sid and not self._owns(sid):
            return ToolResult(text=_NO_SANDBOX, is_error=True, code="sandbox_not_found")
        for key in ("snapshot", "snapshot_id"):
            snap = args.get(key)
            if key in props and isinstance(snap, str) and snap and not self._owns_snapshot(snap):
                return ToolResult(text=_NO_SNAPSHOT, is_error=True, code="snapshot_not_found")
        return None

    def _can_mark(self) -> bool:
        """Whether the daemon keeps the metadata of a tool call, as its tool
        definitions say. A daemon of 0.4.1 and earlier says nothing of it and
        refuses it: the toolkit then knows its own only from what it made."""
        with self._lock:
            if self._marks is not None:
                return self._marks
        create = next((d for d in self._definitions() if d["name"] == "sandbox_create"), {})
        marks = bool(create.get("takes_metadata"))
        with self._lock:
            first, self._marks = self._marks is None, marks
        if first and not marks and self.session is not None:
            _log.warning("the daemon does not keep the name of a session on what the session makes, so a later toolkit "
                         "named %s cannot take back its sandboxes; that needs a daemon of %s or later",
                         self.session, _MARK_SINCE)
        return marks

    def _keeps(self) -> bool:
        """Whether the toolkit leaves its sandboxes when it is closed."""
        if self.keep is not None:
            return self.keep
        return self.session is not None and self._marks is not False

    def _marked(self, args: Dict[str, Any], own: bool = False) -> None:
        """Put the toolkit's name in the metadata of a call that makes a
        sandbox or a snapshot, over the caller's own keys."""
        meta = args.get("metadata")
        if meta is not None and not isinstance(meta, Mapping):
            return  # the daemon says what is wrong with it
        meta = {k: v for k, v in (meta or {}).items() if k != OWN_KEY}
        meta[MARK_KEY] = self.name
        if own:
            meta[OWN_KEY] = "true"
        args["metadata"] = meta

    def _earlier(self) -> Optional[Dict[str, Any]]:
        """The toolkit's own sandbox that an earlier toolkit of the same name
        left: the newest, if there are several."""
        found = [s for s in self._conn.call("GET", "/v1/sandboxes")["sandboxes"]
                 if (s.get("metadata") or {}).get(MARK_KEY) == self.name
                 and (s.get("metadata") or {}).get(OWN_KEY) == "true"]
        return max(found, key=lambda s: s["created_at"]) if found else None

    def _only_own(self, res: Dict[str, Any]) -> Dict[str, Any]:
        """Cut the result of sandbox_list down to the toolkit's sandboxes. One
        that carries the toolkit's name is the toolkit's from now on."""
        listed = (res.get("data") or {}).get("sandboxes")
        if res.get("is_error") or not isinstance(listed, list):
            return res
        mine = []
        for info in listed:
            with self._lock:
                known = info["id"] in self._started
            if known or (info.get("metadata") or {}).get(MARK_KEY) == self.name:
                self._adopt(info, len(info.get("gpus") or []))
                mine.append(info)
        ids = {info["id"] for info in mine}
        # Each line describes one sandbox and starts with its id.
        lines = [line for line in res.get("text", "").split("\n") if line.split("  ", 1)[0] in ids]
        return dict(res, text="\n".join(lines) or "This session has no sandboxes.", data={"sandboxes": mine})

    def _hide_others(self, res: Dict[str, Any]) -> Dict[str, Any]:
        """Take the ids of the sandboxes of others out of the text of gpu_list.
        That a GPU is taken is still said."""
        text = res.get("text", "")
        for g in (res.get("data") or {}).get("gpus") or []:
            sid = g.get("sandbox_id")
            if sid and not self._owns(sid):
                text = text.replace(sid, "a sandbox of another session")
        return dict(res, text=text)

    def _share(self, sandbox_id: Any) -> int:
        """How many GPUs a sandbox holds, as the toolkit counts them."""
        with self._lock:
            held = self._started.get(sandbox_id) if isinstance(sandbox_id, str) else None
        if held is not None:
            return held.gpus
        try:
            return len(self._conn.call("GET", sandbox_path(sandbox_id)).get("gpus") or [])
        except BoxforkError:
            return 0  # the call that follows fails for it

    def _wanted(self, name: str, args: Mapping[str, Any]) -> Tuple[int, int]:
        """The sandboxes and GPUs a call to create or fork asks for, read as
        the daemon reads them. A count the daemon will refuse asks for none."""
        def whole(v: Any) -> Optional[int]:
            return v if isinstance(v, int) and not isinstance(v, bool) else None
        if name == "sandbox_create":
            return 1, max(whole(args.get("gpu")) or 0, 0)
        count = whole(args.get("count"))
        copies = count if count and count > 1 else 1
        if args.get("gpu") is None:
            each = self._share(args.get("sandbox_id"))  # as many as the original has
        else:
            each = max(whole(args.get("gpu")) or 0, 0)
        return copies, copies * each

    def _call(self, name: str, arguments: Mapping[str, Any]) -> Dict[str, Any]:
        return self._conn.call("POST", "/v1/tools/" + urllib.parse.quote(name, safe=""), json_body=dict(arguments))

    def _longest(self, name: Optional[str] = None) -> float:
        """The longest a call of the named tool can take, in seconds; of any tool with no name."""
        return max((float(d.get("longest_seconds") or 0) for d in self._definitions()
                    if name is None or d["name"] == name), default=0)

    @contextlib.contextmanager
    def _held(self, name: str, sandbox_id: Any) -> Iterator[None]:
        """Keep the sandbox a call runs in for as long as the call can take.

        A sandbox's expiry is otherwise only pushed back when a call returns,
        so a command longer than what was left would lose its sandbox half-way.
        """
        if not isinstance(sandbox_id, str) or not sandbox_id or self._longest(name) <= 0:
            yield
            return
        with self._lock:
            self._long[sandbox_id] = self._long.get(sandbox_id, 0) + 1
        self._touch(sandbox_id)
        try:
            yield
        finally:
            with self._lock:
                left = self._long.get(sandbox_id, 0) - 1
                if left > 0:
                    self._long[sandbox_id] = left
                else:
                    self._long.pop(sandbox_id, None)

    def _own_sandbox(self):
        """Returns (id, note, failure): the toolkit's own sandbox, found or
        started if there is none, with a note for the model when it is not
        the one it had."""
        with self._own_lock:
            with self._lock:
                own = self._own
            if own:
                return own, "", None
            if self.session is not None:
                earlier = self._earlier()
                if earlier:
                    # Suspended, it shows no GPUs: it was given the toolkit's.
                    self._adopt(earlier, max(len(earlier.get("gpus") or []), self.gpu))
                    with self._lock:
                        self._own = earlier["id"]
                    return earlier["id"], (f"Sandbox {earlier['id']}, which an earlier session named {self.session} started, "
                                           "is this session's sandbox again and is used whenever sandbox_id is left out. "
                                           "Its files are as that session left them."), None
            full = self._room(1, self.gpu)
            if full:
                return "", "", full
            reserved = (1, self.gpu)
            try:
                args: Dict[str, Any] = {"timeout_seconds": self.idle_timeout}
                if self.image:
                    args["image"] = self.image
                if self.gpu:
                    args["gpu"] = self.gpu
                if self._can_mark():
                    self._marked(args, own=True)
                res = self._call("sandbox_create", args)
                created = res.get("created") or []
                ok = not res.get("is_error") and len(created) == 1
                late, reserved = self._track(created, [], True, reserved, self._gpus_of(res)), (0, 0)
                if late:
                    return "", "", self._closed_result()
                if not ok:
                    return "", "", ToolResult(
                        text="A sandbox for this session could not be started. " + res.get("text", ""),
                        is_error=True, code=res.get("code") or "failed")
                with self._lock:
                    self._own = created[0]
                return created[0], f"Sandbox {created[0]} was started for this session and is used whenever sandbox_id is left out.", None
            finally:
                if reserved != (0, 0):
                    self._track([], [], False, reserved)

    @staticmethod
    def _gpus_of(res: Mapping[str, Any]) -> Dict[str, int]:
        """How many GPUs each sandbox that a result of sandbox_create or
        sandbox_fork describes was given."""
        data = res.get("data") or {}
        boxes = (data.get("sandboxes") or []) + [data] if isinstance(data, Mapping) else []
        return {b["id"]: len(b.get("gpus") or []) for b in boxes if isinstance(b, Mapping) and b.get("id")}

    def run_tool(self, name: str, arguments: Any = None, *, call_id: str = "") -> ToolResult:
        """Carry out one tool call and return what to hand back to the model.

        ``arguments`` is the call's arguments as a dict, or as the JSON text
        models produce. A call that fails does not raise: the result says
        what went wrong in words the model can act on, with ``is_error`` set.
        """
        try:
            names = [d["name"] for d in self._definitions()]
            if not isinstance(name, str) or name not in names:
                # Said here: a name is part of an address, and one that is
                # not a tool's is not sent anywhere.
                return ToolResult(text=f"There is no tool named {name!r}. The tools are: {', '.join(names)}.",
                                  is_error=True, code="unknown_tool", call_id=call_id)
            res = self._run(name, arguments, call_id)
            return res if res.call_id == call_id else ToolResult(res.text, res.data, res.is_error, res.code, call_id)
        except APIError as e:
            return ToolResult(text=f"The boxfork daemon refused the call: {e.message}",
                              is_error=True, code=e.code, call_id=call_id)
        except BoxforkError as e:
            return ToolResult(text=str(e), is_error=True, code="unreachable", call_id=call_id)

    def _run(self, name: str, arguments: Any, call_id: str) -> ToolResult:
        if arguments is None or arguments == "":
            arguments = {}
        if isinstance(arguments, (str, bytes)):
            try:
                arguments = json.loads(arguments)
            except ValueError as e:
                return ToolResult(text=f"Invalid arguments: they are not valid JSON ({e}).",
                                  is_error=True, code="invalid_request", call_id=call_id)
        if not isinstance(arguments, Mapping):
            return ToolResult(text="Invalid arguments: they must be a JSON object.",
                              is_error=True, code="invalid_request", call_id=call_id)
        args = dict(arguments)
        with self._lock:
            if self._closed:
                return self._closed_result()
        refusal = self._guard(name, args)
        if refusal:
            return refusal

        note = ""
        # Left out, null or empty, the toolkit's own sandbox is meant. A
        # sandbox_id of any other kind is the daemon's to refuse.
        own = name in self._session_tools() and args.get("sandbox_id") in (None, "")
        if own:
            sid, note, failure = self._own_sandbox()
            if failure:
                return failure
            args["sandbox_id"] = sid

        # A sandbox the model starts without choosing a timeout is looked
        # after by the toolkit: it lives while it is used.
        looked_after, reserved = False, (0, 0)
        if name in ("sandbox_create", "sandbox_fork"):
            want = self._wanted(name, args)
            full = self._room(*want)
            if full:
                return full
            reserved = want
            if "timeout_seconds" not in args:
                args["timeout_seconds"], looked_after = self.idle_timeout, True
            # A copy of the toolkit's own sandbox is not its own sandbox: the
            # copies get the toolkit's marks and no others.
            if self._can_mark():
                self._marked(args)
        elif name == "sandbox_snapshot" and self._can_mark():
            self._marked(args)

        try:
            with self._held(name, args.get("sandbox_id")):
                res = self._call(name, args)
            if own and res.get("code") == "sandbox_not_found":
                # The toolkit's sandbox expired or was removed behind its back.
                # The call did nothing, so it is safe to make again in a new one.
                gone = args["sandbox_id"]
                self._track([], [gone], False)
                sid, _, failure = self._own_sandbox()
                if failure:
                    return failure
                args["sandbox_id"] = sid
                with self._held(name, sid):
                    res = self._call(name, args)
                note = (f"The session's sandbox {gone} no longer existed (it expired or was removed), so a new, "
                        f"empty one, {sid}, was started. Files from before are gone.")
            late = self._track(res.get("created") or [], res.get("removed") or [], looked_after, reserved,
                               self._gpus_of(res))
            reserved = (0, 0)
        finally:
            if reserved != (0, 0):
                self._track([], [], False, reserved)
        if late:
            return ToolResult(text="The toolkit was closed while this call was under way, so what the call started "
                                   f"was removed again: {', '.join(late)}.", is_error=True, code="closed")
        if name == "sandbox_snapshot" and not res.get("is_error"):
            with self._lock:
                self._snapshots.add((res.get("data") or {}).get("snapshot_id"))
        if not self.all_sandboxes and name == "sandbox_list":
            res = self._only_own(res)
        elif not self.all_sandboxes and name == "gpu_list":
            res = self._hide_others(res)
        self._touch(args.get("sandbox_id"))
        text = res.get("text", "")
        if note:
            text = note + "\n\n" + text
        return ToolResult(text=text, data=res.get("data"), is_error=bool(res.get("is_error")),
                          code=res.get("code", ""), call_id=call_id)

    def _touch(self, sandbox_id: Any) -> None:
        """Push back the expiry of a sandbox the toolkit looks after: to the
        idle time from now, and by as much more as a call can take for as
        long as one that can take long is under way in it."""
        if not isinstance(sandbox_id, str):
            return
        with self._lock:
            held = self._started.get(sandbox_id)
            looked_after = held is not None and held.looked_after
            busy = self._long.get(sandbox_id, 0) > 0
        if looked_after:
            try:
                self._conn.call("POST", sandbox_path(sandbox_id, "/timeout"),
                                json_body={"timeout_seconds": self.idle_timeout + (self._longest() if busy else 0)})
            except BoxforkError:
                pass  # one that is gone is found out on its next use

    def run_tool_call(self, call: Any) -> ToolResult:
        """Carry out a tool call as a model API returned it.

        Takes the tool-call objects (or dicts) of the common APIs: Chat
        Completions (``call.function.name`` and ``.arguments``), Responses
        (``name``, ``arguments``, ``call_id``), Messages (``name``, ``input``,
        ``id``) and Gemini (``name``, ``args``). The result carries the
        call's id, for the message that hands it back.
        """
        call_id = _get(call, "call_id") or _get(call, "id") or ""
        function = _get(call, "function")
        if function is not None:
            name, arguments = _get(function, "name"), _get(function, "arguments")
        else:
            name = _get(call, "name")
            arguments = next((v for v in (_get(call, k) for k in ("input", "arguments", "args")) if v is not None), None)
        if not isinstance(name, str) or not name:
            return ToolResult(text="The tool call names no tool.", is_error=True, code="invalid_request",
                              call_id=str(call_id))
        if arguments is not None and not isinstance(arguments, (str, bytes, Mapping)):
            arguments = dict(arguments)  # a provider's own mapping type
        return self.run_tool(name, arguments, call_id=str(call_id))

    def run_code_blocks(self, text: str, *, timeout: float = 120, workdir: str = "/tmp") -> Optional[str]:
        """For a model without tool calling: run the code in its reply.

        Finds the fenced code blocks marked python, bash, sh or javascript in
        ``text``, runs each in turn in the toolkit's own sandbox, and returns
        their output as text to send back to the model. Returns None if the
        reply holds no such block. Blocks in other languages, or with no
        language, are left alone: they are usually output or examples. Each
        block is saved under ``workdir`` in the sandbox before it is run.
        """
        outputs = []
        for n, (lang, code) in enumerate(_FENCE.findall(text), 1):
            runner = _RUNNERS.get(lang.lower())
            if not runner or not code.strip():
                continue
            path = f"{workdir.rstrip('/')}/boxfork-block-{n}-{runner[0]}"
            written = self.run_tool("sandbox_write_file", {"path": path, "content": code})
            if written.is_error:
                outputs.append(f"[block {n}, {lang}] could not be run: {written.text}")
                continue
            ran = self.run_tool("sandbox_exec", {"command": runner[1].format(path), "timeout_seconds": timeout})
            outputs.append(f"[block {n}, {lang}]\n{ran.text}")
        return "\n\n".join(outputs) if outputs else None

    # ---- lifetime ----

    @property
    def sandboxes(self) -> List[str]:
        """The sandboxes this toolkit started and has not removed."""
        with self._lock:
            return list(self._started)

    def close(self) -> None:
        """Remove the sandboxes the toolkit started, unless it was told to keep them.

        From here on the toolkit carries out no more calls, and what a call
        still under way starts is removed as soon as that call returns.

        Every sandbox is tried. If some could not be removed, raises
        BoxforkError naming them; they stay in ``sandboxes``, so ``close()``
        can be called again, and otherwise they expire on their own.
        """
        with self._lock:
            self._closed = True
        if self._keeps():
            return
        left: List[str] = []
        for sid in self.sandboxes:
            try:
                self._conn.call("DELETE", sandbox_path(sid))
            except NotFound:
                pass  # already gone, which is what was wanted
            except BoxforkError as e:
                left.append(f"{sid} ({e})")
                continue
            self._track([], [sid], False)
        if left:
            raise BoxforkError("these sandboxes could not be removed and are left to expire: " + "; ".join(left))

    def __enter__(self) -> "Toolkit":
        return self

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        try:
            self.close()
        except BoxforkError:
            if exc_type is None:
                raise
            # The error already on its way out of the block is the one to see.
