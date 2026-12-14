"""Environments for reinforcement learning and for evaluation: ``reset()`` and
``step(action)`` on a sandbox, one environment or N at the same time.

You give two functions. ``start(sandbox)`` brings a fresh sandbox to the start
state and returns the first observation. ``act(sandbox, action)`` runs one
action and returns a :class:`Step`::

    from boxfork import Env, Step

    def start(sbx):
        sbx.files.write("/work/answer.txt", "")
        return "write 2 + 3 to /work/answer.txt"

    def act(sbx, action):
        sbx.files.write("/work/answer.txt", action)
        right = sbx.files.read("/work/answer.txt").strip() == "5"
        return Step("checked", 1.0 if right else 0.0, terminated=right)

    with Env(start, act, image="python:3.12-slim", timeout=600) as env:
        observation = env.reset()
        print(env.step("5"))

:class:`VecEnv` runs N of them at the same time. :class:`AsyncEnv` and
:class:`AsyncVecEnv` are the same for asyncio, with async functions.
"""

from __future__ import annotations

import asyncio
import concurrent.futures
import secrets
import threading
from typing import Any, Awaitable, Callable, Dict, Iterable, List, Mapping, NamedTuple, Optional, Sequence, Tuple

from . import _api
from ._ahttp import AsyncConnection
from ._api import SandboxInfo
from ._http import Connection
from .aio import AsyncSandbox
from .errors import BoxforkError, LeftBehind, NotFound
from .sandbox import Sandbox

__all__ = ["Step", "Env", "VecEnv", "AsyncEnv", "AsyncVecEnv", "ResetFailed"]

#: The metadata key that each sandbox of one environment, or of one vector of
#: them, carries. Its value is the id of that environment. ``close()`` kills
#: each sandbox with it, also one whose create answer never arrived.
MARK = "boxfork.env"


class Step(NamedTuple):
    """The result of one step, in the order of Gymnasium's ``step``:
    ``observation, reward, terminated, truncated, info = env.step(action)``.

    ``terminated`` says that the episode reached an end of the task.
    ``truncated`` says that something outside the task cut it short. A
    function ``act`` can return a plain tuple of 3 to 5 items in this order.
    """

    observation: Any
    reward: float
    terminated: bool
    truncated: bool = False
    info: Optional[Dict[str, Any]] = None


class ResetFailed(BoxforkError):
    """A reset of one or more environments of a vector failed.

    The other environments reset, and their episodes run. Reset the failed
    ones again with ``reset(list(error.errors))``.
    """

    def __init__(self, errors: Mapping[int, BaseException], observations: Sequence[Any]):
        super().__init__("the reset of %d of %d environments failed: %s" % (
            len(errors), len(observations), "; ".join("%d: %r" % (i, e) for i, e in sorted(errors.items()))))
        #: The error of each environment that did not reset, by its index.
        self.errors = dict(errors)
        #: The first observation of each environment that reset, by its
        #: index; None for one that failed or that was not asked to reset.
        self.observations = list(observations)


# The phases of one environment. A step needs an episode that runs; reset()
# starts one from each phase but CLOSED.
IDLE, RUNNING, CLOSED = "idle", "running", "closed"


def _as_step(out: Any) -> Step:
    """The result of a function ``act`` as a Step, with an info dict."""
    if not isinstance(out, tuple) or not 3 <= len(out) <= 5:
        raise TypeError("act must return a Step, or a tuple (observation, reward, terminated[, truncated[, info]]); "
                        "it returned %r" % (out,))
    step = Step(*out)
    return Step(step.observation, float(step.reward), bool(step.terminated), bool(step.truncated),
                dict(step.info or {}))


def _cut_short(observation: Any, error: BaseException) -> Step:
    """What a vector gives for an environment whose step failed: the episode
    is truncated at the last observation, and ``info["error"]`` holds why."""
    return Step(observation, 0.0, False, True, {"error": error})


def _options(options: Mapping[str, Any], reuse: bool, mark: Mapping[str, str]) -> Dict[str, Any]:
    """The options of each sandbox: those of ``Sandbox.create``, read one
    time, with the mark of the environment added to the metadata."""
    out = _api.task_options(options)
    if reuse and not out.get("snapshot"):
        raise ValueError("reuse=True resets the sandbox to a snapshot with the daemon: give snapshot=...")
    out["metadata"] = {**(out.get("metadata") or {}), **mark}
    return out


def _new_mark() -> Dict[str, str]:
    return {MARK: secrets.token_hex(8)}


def _indices(which: Optional[Iterable[int]], n: int) -> List[int]:
    if which is None:
        return list(range(n))
    out = list(which)
    if any(not isinstance(i, int) or not 0 <= i < n for i in out) or len(set(out)) != len(out):
        raise ValueError("give each index of an environment one time, from 0 to %d: %r" % (n - 1, out))
    return out


def _left(stays: List[str], reasons: List[BoxforkError], silent: Tuple[str, ...],
          mark: Mapping[str, str]) -> Optional[LeftBehind]:
    if silent:
        reasons.append(_api.list_not_complete(silent))
    if not reasons:
        return None
    return LeftBehind(stays, (), reasons[0], mark, by="close() of the environments",
                      marked="sandbox of the environments")


def _marked(answer: Any, mark: Mapping[str, str], known: Iterable[str]) -> List[SandboxInfo]:
    """The sandboxes with the mark, from the answer of a list, but those
    whose ids are in ``known``."""
    seen = set(known)
    return [info for info in _api.sandbox_list(answer)
            if info.metadata.get(MARK) == mark[MARK] and info.id not in seen]


def _exit(close: Callable[[], Any], exc: Optional[BaseException]) -> None:
    """Close at the end of a block. The error of the block wins, and what
    ``close`` could not remove rides with it as its context."""
    try:
        close()
    except LeftBehind as left:
        if exc is None:
            raise
        exc.__context__, exc.__suppress_context__ = left, False


class Env:
    """One environment on a sandbox: ``reset()`` and ``step(action)``.

    ``start(sandbox)`` brings a fresh sandbox to the start state and returns
    the first observation. ``act(sandbox, action)`` runs one action and
    returns a :class:`Step`. The other keyword arguments are those of
    :meth:`Sandbox.create`, for each sandbox of the environment.

    ``reuse`` says how a reset gets a fresh sandbox. False, the default, kills
    the sandbox and creates a new one with the options; a pool of the same
    kind makes that create take no time. True keeps the sandbox and resets it
    with the daemon to the ``snapshot`` of the options: the sandbox keeps its
    id and its GPUs. A sandbox that is gone, from a kill or its timeout, gets
    a new one in both modes.

    An error of ``start`` or ``act``, or of the daemon under them, reaches the
    caller. The episode then ends, and ``reset()`` starts a new one.
    ``close()``, or the end of a ``with`` block, kills the sandbox.
    """

    def __init__(self, start: Callable[[Sandbox], Any], act: Callable[[Sandbox, Any], Any], *,
                 reuse: bool = False, _mark: Optional[Dict[str, str]] = None, **options: Any):
        self._start, self._act, self._reuse = start, act, reuse
        self._mark = _mark or _new_mark()
        self._options = _options(options, reuse, self._mark)
        #: The sandbox of the episode now; None before the first reset and
        #: after close().
        self.sandbox: Optional[Sandbox] = None
        self._phase = IDLE
        self._observation: Any = None

    @property
    def running(self) -> bool:
        """Whether an episode runs: a reset started it, and no step ended it."""
        return self._phase == RUNNING

    def reset(self) -> Any:
        """Start an episode in a fresh sandbox and return its first observation."""
        self._open()
        self._phase = IDLE
        sbx = self.sandbox
        if sbx is not None and self._reuse:
            try:
                sbx.reset(self._options["snapshot"])
            except NotFound:
                sbx = self.sandbox = None  # gone: a kill or its timeout
        elif sbx is not None:
            sbx.kill()
            sbx = self.sandbox = None
        if sbx is None:
            sbx = self.sandbox = Sandbox.create(**self._options)
        self._observation = self._start(sbx)
        self._phase = RUNNING
        return self._observation

    def step(self, action: Any) -> Step:
        """Run one action and return its :class:`Step`.

        A step whose ``terminated`` or ``truncated`` is true ends the episode.
        """
        self._open()
        if self._phase != RUNNING:
            raise RuntimeError("no episode runs: call reset() first")
        self._phase = IDLE  # until the step completes
        step = _as_step(self._act(self.sandbox, action))
        self._observation = step.observation
        if not (step.terminated or step.truncated):
            self._phase = RUNNING
        return step

    def close(self) -> None:
        """Kill the sandbox of the environment, also one whose create answer
        never arrived. Raises :class:`LeftBehind` for what it cannot kill."""
        self._phase = CLOSED
        left = _remove_sync([self], self._mark, self._options)
        if left is not None:
            raise left

    def _open(self) -> None:
        if self._phase == CLOSED:
            raise RuntimeError("the environment is closed")

    def __enter__(self) -> "Env":
        return self

    def __exit__(self, exc_type: Any, exc: Optional[BaseException], tb: Any) -> None:
        _exit(self.close, exc)


def _kill_one(sbx: Sandbox) -> Optional[Tuple[str, BoxforkError]]:
    """Kill one sandbox: None when it is gone, else its id and the error."""
    try:
        sbx.kill()
    except BoxforkError as e:
        return sbx.id, e
    return None


def _kill_sync(env: Env) -> Optional[Tuple[str, BoxforkError]]:
    """Kill the sandbox of one environment. None when it is gone."""
    sbx = env.sandbox
    failed = None if sbx is None else _kill_one(sbx)
    if failed is None and env.sandbox is sbx:
        env.sandbox = None
    return failed


def _remove_sync(envs: Sequence[Env], mark: Mapping[str, str], options: Mapping[str, Any],
                 workers: int = 1) -> Optional[LeftBehind]:
    """Kill the sandbox of each environment, and then each other sandbox with
    the mark: a create whose answer never arrived leaves one of those.
    ``workers`` kills run at the same time, each in a thread of its own."""
    if workers == 1:
        return _removal(envs, mark, options, map)
    with concurrent.futures.ThreadPoolExecutor(workers, thread_name_prefix="boxfork-env-close") as pool:
        return _removal(envs, mark, options, pool.map)


def _removal(envs: Sequence[Env], mark: Mapping[str, str], options: Mapping[str, Any],
             each: Callable[..., Iterable[Any]]) -> Optional[LeftBehind]:
    stays: List[str] = []
    reasons: List[BoxforkError] = []
    silent: Tuple[str, ...] = ()
    conn = Connection(options.get("url"), options.get("api_key"))
    for failed in each(_kill_sync, envs):
        if failed is not None:
            stays.append(failed[0])
            reasons.append(failed[1])
    try:
        answer = conn.send(_api.LIST_SANDBOXES)
        silent = _api.unreachable(answer)
        rest = [Sandbox(info, conn) for info in _marked(answer, mark, stays)]
    except BoxforkError as e:
        reasons.append(e)
        rest = []
    for failed in each(_kill_one, rest):
        if failed is not None:
            stays.append(failed[0])
            reasons.append(failed[1])
    return _left(stays, reasons, silent, mark)


class VecEnv:
    """N environments that reset and step at the same time.

    The arguments are those of :class:`Env`, and ``n``. ``max_parallel`` is
    how many calls of ``start`` and ``act`` run at the same time, each in a
    thread of its own; left out, all N.

    A vector does not raise for one environment. :meth:`step` gives an
    environment whose step failed a :class:`Step` that truncates its episode
    at its last observation, with the error in ``info["error"]``.
    :meth:`reset` brings it back. :meth:`reset` raises :class:`ResetFailed`
    for the environments that did not reset, after all the others did.
    """

    def __init__(self, n: int, start: Callable[[Sandbox], Any], act: Callable[[Sandbox, Any], Any], *,
                 max_parallel: Optional[int] = None, reuse: bool = False, **options: Any):
        if n < 1 or (max_parallel is not None and max_parallel < 1):
            raise ValueError("n and max_parallel are 1 or more")
        self._mark = _new_mark()
        self._options = _options(options, reuse, self._mark)
        self.envs = [Env(start, act, reuse=reuse, _mark=self._mark, **self._options) for _ in range(n)]
        self._workers = min(n, max_parallel or n)
        self._pool = concurrent.futures.ThreadPoolExecutor(self._workers, thread_name_prefix="boxfork-env")
        self._closed = False

    def reset(self, indices: Optional[Iterable[int]] = None) -> List[Any]:
        """Reset the environments of ``indices``, or all of them, at the same
        time. It returns a list of N: the first observation of each one that
        reset, and None for each other one."""
        self._open()
        which = _indices(indices, len(self.envs))

        def one(i: int) -> Tuple[bool, Any]:
            try:
                return True, self.envs[i].reset()
            except Exception as e:
                return False, e
        out: List[Any] = [None] * len(self.envs)
        errors: Dict[int, BaseException] = {}
        for i, (ok, value) in zip(which, self._pool.map(one, which)):
            if ok:
                out[i] = value
            else:
                errors[i] = value
        if errors:
            raise ResetFailed(errors, out)
        return out

    def step(self, actions: Sequence[Any]) -> List[Optional[Step]]:
        """Step each environment whose episode runs with its action, at the
        same time. It returns a list of N: the Step of each one that stepped,
        and None for each other one, whose action it does not use."""
        self._open()
        actions = list(actions)
        if len(actions) != len(self.envs):
            raise ValueError("give one action for each of the %d environments; got %d" % (len(self.envs), len(actions)))
        which = [i for i, env in enumerate(self.envs) if env.running]

        def one(i: int) -> Step:
            env = self.envs[i]
            try:
                return env.step(actions[i])
            except Exception as e:
                return _cut_short(env._observation, e)
        out: List[Optional[Step]] = [None] * len(self.envs)
        for i, step in zip(which, self._pool.map(one, which)):
            out[i] = step
        return out

    def close(self) -> None:
        """Kill the sandboxes of all the environments, and stop the threads.

        It kills first, so that a call that still runs gets an error from the
        daemon and ends. Then it waits for those calls, and kills what they
        made in that time. Raises :class:`LeftBehind` for what it cannot kill.
        """
        self._closed = True
        with concurrent.futures.ThreadPoolExecutor(self._workers, thread_name_prefix="boxfork-env-close") as pool:
            list(pool.map(_kill_sync, self.envs))  # so that each call that runs ends
        self._pool.shutdown(wait=True)
        left = _remove_sync(self.envs, self._mark, self._options, self._workers)
        if left is not None:
            raise left

    def _open(self) -> None:
        if self._closed:
            raise RuntimeError("the environments are closed")

    def __enter__(self) -> "VecEnv":
        return self

    def __exit__(self, exc_type: Any, exc: Optional[BaseException], tb: Any) -> None:
        _exit(self.close, exc)


class AsyncEnv:
    """:class:`Env` for asyncio. ``start`` and ``act`` are async functions
    that get an :class:`~boxfork.AsyncSandbox`; each method is awaited, and
    ``async with`` closes the environment at the end."""

    def __init__(self, start: Callable[[AsyncSandbox], Awaitable[Any]],
                 act: Callable[[AsyncSandbox, Any], Awaitable[Any]], *, reuse: bool = False,
                 _mark: Optional[Dict[str, str]] = None, **options: Any):
        self._start, self._act, self._reuse = start, act, reuse
        self._mark = _mark or _new_mark()
        self._options = _options(options, reuse, self._mark)
        #: The sandbox of the episode now; None before the first reset and
        #: after close().
        self.sandbox: Optional[AsyncSandbox] = None
        self._phase = IDLE
        self._observation: Any = None

    @property
    def running(self) -> bool:
        """Whether an episode runs: a reset started it, and no step ended it."""
        return self._phase == RUNNING

    async def reset(self) -> Any:
        """Start an episode in a fresh sandbox and return its first observation."""
        self._open()
        self._phase = IDLE
        sbx = self.sandbox
        if sbx is not None and self._reuse:
            try:
                await sbx.reset(self._options["snapshot"])
            except NotFound:
                sbx = self.sandbox = None  # gone: a kill or its timeout
        elif sbx is not None:
            await sbx.kill()
            sbx = self.sandbox = None
        if sbx is None:
            sbx = self.sandbox = await AsyncSandbox.create(**self._options)
        self._observation = await self._start(sbx)
        self._phase = RUNNING
        return self._observation

    async def step(self, action: Any) -> Step:
        """Run one action and return its :class:`Step`. As :meth:`Env.step`."""
        self._open()
        if self._phase != RUNNING:
            raise RuntimeError("no episode runs: call reset() first")
        self._phase = IDLE  # until the step completes
        step = _as_step(await self._act(self.sandbox, action))
        self._observation = step.observation
        if not (step.terminated or step.truncated):
            self._phase = RUNNING
        return step

    async def close(self) -> None:
        """Kill the sandbox of the environment. As :meth:`Env.close`."""
        self._phase = CLOSED
        left = await _remove_async([self], self._mark, self._options)
        if left is not None:
            raise left

    def _open(self) -> None:
        if self._phase == CLOSED:
            raise RuntimeError("the environment is closed")

    async def __aenter__(self) -> "AsyncEnv":
        return self

    async def __aexit__(self, exc_type: Any, exc: Optional[BaseException], tb: Any) -> None:
        await _aexit(self.close, exc)


async def _aexit(close: Callable[[], Awaitable[Any]], exc: Optional[BaseException]) -> None:
    try:
        await close()
    except LeftBehind as left:
        if exc is None:
            raise
        exc.__context__, exc.__suppress_context__ = left, False


async def _limited(limit: asyncio.Semaphore, call: Awaitable[Any]) -> Any:
    async with limit:
        return await call


async def _akill_one(sbx: AsyncSandbox) -> Optional[Tuple[str, BoxforkError]]:
    try:
        await sbx.kill()
    except BoxforkError as e:
        return sbx.id, e
    return None


async def _kill_async(env: AsyncEnv) -> Optional[Tuple[str, BoxforkError]]:
    sbx = env.sandbox
    failed = None if sbx is None else await _akill_one(sbx)
    if failed is None and env.sandbox is sbx:
        env.sandbox = None
    return failed


async def _remove_async(envs: Sequence[AsyncEnv], mark: Mapping[str, str], options: Mapping[str, Any],
                        workers: int = 1) -> Optional[LeftBehind]:
    """As :func:`_remove_sync`, for asyncio, ``workers`` kills at a time."""
    limit = asyncio.Semaphore(max(1, workers))
    stays: List[str] = []
    reasons: List[BoxforkError] = []
    silent: Tuple[str, ...] = ()
    for failed in await asyncio.gather(*(_limited(limit, _kill_async(env)) for env in envs)):
        if failed is not None:
            stays.append(failed[0])
            reasons.append(failed[1])
    conn = AsyncConnection(options.get("url"), options.get("api_key"))
    try:
        answer = await conn.send(_api.LIST_SANDBOXES)
        silent = _api.unreachable(answer)
        rest = [AsyncSandbox(info, conn) for info in _marked(answer, mark, stays)]
    except BoxforkError as e:
        reasons.append(e)
        rest = []
    for failed in await asyncio.gather(*(_limited(limit, _akill_one(sbx)) for sbx in rest)):
        if failed is not None:
            stays.append(failed[0])
            reasons.append(failed[1])
    return _left(stays, reasons, silent, mark)


class AsyncVecEnv:
    """:class:`VecEnv` for asyncio: N :class:`AsyncEnv` on one event loop.

    ``max_parallel`` is how many calls of ``start`` and ``act`` run at the
    same time; left out, all N. The failure rule is that of
    :class:`VecEnv`. The vector starts no task of its own: each call
    gathers its work and awaits it to the end.
    """

    def __init__(self, n: int, start: Callable[[AsyncSandbox], Awaitable[Any]],
                 act: Callable[[AsyncSandbox, Any], Awaitable[Any]], *,
                 max_parallel: Optional[int] = None, reuse: bool = False, **options: Any):
        if n < 1 or (max_parallel is not None and max_parallel < 1):
            raise ValueError("n and max_parallel are 1 or more")
        self._mark = _new_mark()
        self._options = _options(options, reuse, self._mark)
        self.envs = [AsyncEnv(start, act, reuse=reuse, _mark=self._mark, **self._options) for _ in range(n)]
        self._workers = min(n, max_parallel or n)
        self._closed = False

    async def reset(self, indices: Optional[Iterable[int]] = None) -> List[Any]:
        """As :meth:`VecEnv.reset`, awaited."""
        self._open()
        which = _indices(indices, len(self.envs))
        limit = asyncio.Semaphore(self._workers)

        async def one(i: int) -> Tuple[bool, Any]:
            try:
                return True, await _limited(limit, self.envs[i].reset())
            except Exception as e:
                return False, e
        out: List[Any] = [None] * len(self.envs)
        errors: Dict[int, BaseException] = {}
        for i, (ok, value) in zip(which, await asyncio.gather(*(one(i) for i in which))):
            if ok:
                out[i] = value
            else:
                errors[i] = value
        if errors:
            raise ResetFailed(errors, out)
        return out

    async def step(self, actions: Sequence[Any]) -> List[Optional[Step]]:
        """As :meth:`VecEnv.step`, awaited."""
        self._open()
        actions = list(actions)
        if len(actions) != len(self.envs):
            raise ValueError("give one action for each of the %d environments; got %d" % (len(self.envs), len(actions)))
        which = [i for i, env in enumerate(self.envs) if env.running]
        limit = asyncio.Semaphore(self._workers)

        async def one(i: int) -> Step:
            env = self.envs[i]
            try:
                return await _limited(limit, env.step(actions[i]))
            except Exception as e:
                return _cut_short(env._observation, e)
        out: List[Optional[Step]] = [None] * len(self.envs)
        for i, step in zip(which, await asyncio.gather(*(one(i) for i in which))):
            out[i] = step
        return out

    async def close(self) -> None:
        """Kill the sandboxes of all the environments. As :meth:`VecEnv.close`."""
        self._closed = True
        left = await _remove_async(self.envs, self._mark, self._options, self._workers)
        if left is not None:
            raise left

    def _open(self) -> None:
        if self._closed:
            raise RuntimeError("the environments are closed")

    async def __aenter__(self) -> "AsyncVecEnv":
        return self

    async def __aexit__(self, exc_type: Any, exc: Optional[BaseException], tb: Any) -> None:
        await _aexit(self.close, exc)
