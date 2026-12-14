"""Runs the examples of the documentation against a real daemon, as printed.

A fenced block of a page runs when the line before it is a marker:

    <!-- example: python; prints: hello -->
    <!-- example: ts -->
    <!-- example: ts node-newest bun; prints: 42 -->
    <!-- example: sh; first: sb=$(boxfork create --timeout 1h); keeps -->
    <!-- example: mcp sandbox_exec; prints: exit code: 0 | 42 -->
    <!-- example: none; why: it needs a GPU -->

A page of the site (.mdx) writes the same marker as {/* example: ... */}.
The first word is the kind of the block:

- python: the block is a program. The interpreter in PYTHON runs it.
- ts: the block is a program. Each runtime runs it: the lowest Node and the
  newest Node of NODES, and BUN. Node 20 cannot strip types, so the lowest
  Node gets the block as a .mjs file; the others get it as a .ts file.
  After "ts", names from node-lowest, node-newest and bun limit the runtimes.
- sh: the block runs in bash. A block with lines that start with "$ " is a
  session: each such line is a command, and the lines after it are what the
  page says it prints. An ID in the page (sbx_..., snap_..., pool_...) stands
  for an ID of the same kind, and later commands get the ID of the run.
  "..." in a line of output stands for any text.
- mcp <tool>: the block is the JSON arguments of a call of that tool. The
  script starts "boxfork mcp" with no flags, as the plugin does, calls the
  tool one time, and ends the session.
- none: the block does not run here. "why" says why; the report counts it.

The other fields:

- prints: texts, with " | " between them, that the output must contain.
- in: python only. The block is part of a program: it runs after
  "sbx = Sandbox.create(<in>)", and the sandbox is killed after it.
- sandbox: sh only. The script creates a sandbox of this image before the
  block, and each ID of a sandbox in the block stands for it. The script kills it after the block.
- first: code that runs before the block: shell text for sh, in the same
  shell, and a line of Python for python. It stands for what the page did
  before the block, for example a file that the reader has.
- keeps: the example can leave sandboxes, snapshots, pools or volumes for
  the next examples of its page. The script removes them at the end of the
  page. Without it, an example that leaves one fails, and the script removes
  what it left.
- time: the time limit of one run, in seconds (default 300).

Each example runs in a new empty directory, with the address and the key of
the daemon in BOXFORK_URL and BOXFORK_API_KEY. Before and after each run the
script lists the sandboxes, snapshots, pools and volumes of the daemon, so
it touches only what the run made.

    BOXFORK_URL=http://127.0.0.1:7070 BOXFORK_API_KEY=abx_... \\
      PYTHON=/path/venv/bin/python NODES="/path/node20/bin/node /path/node26/bin/node" \\
      BUN=/path/bun TS_SDK=/path/boxfork/sdk/typescript \\
      python3 -I scripts/proof/docs_examples.py [--list] [FILE...]

TS_SDK is the directory of the TypeScript SDK after "npm run build". Without
files, the script reads each Markdown file that git tracks. It prints one
line for each run and exits 1 if a run failed. A runtime that is not given
is reported as not run, and is not a failure.
"""

import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request
from dataclasses import dataclass, field

URL = os.environ.get("BOXFORK_URL", "http://127.0.0.1:7070").rstrip("/")
KEY = os.environ.get("BOXFORK_API_KEY", "")
PYTHON = os.environ.get("PYTHON", "")
NODES = os.environ.get("NODES", "").split()
BUN = os.environ.get("BUN", "")
TS_SDK = os.environ.get("TS_SDK", "")
BOXFORK = os.environ.get("BOXFORK", "boxfork")

MARKER = re.compile(r"^\s*(?:<!--|\{/\*)\s*example:\s*(.*?)\s*(?:-->|\*/\})\s*$")
FENCE = re.compile(r"^(\s*)(```+|~~~+)\s*([\w+-]*)")
FIELD = re.compile(r";\s*(?=(?:prints|in|sandbox|first|keeps|time|why)\b)")
ID = re.compile(r"\b(sbx|snap|pool)_[a-z0-9]{16}\b")
TS_RUNTIMES = ("node-lowest", "node-newest", "bun")
KIND = {"pools": "pool", "sandboxes": "sandbox", "snapshots": "snapshot", "volumes": "volume"}


class NotRun(Exception):
    """The runtime or the setup of a run is not there."""


@dataclass
class Example:
    path: str
    line: int
    kind: str
    args: list
    code: str
    fields: dict = field(default_factory=dict)

    @property
    def where(self):
        return f"{self.path}:{self.line}"


def parse(path):
    """The marked blocks of one file."""
    with open(path, encoding="utf-8") as f:
        lines = f.read().split("\n")
    out = []
    inside = None
    for i, text in enumerate(lines):
        fence = FENCE.match(text)
        if fence and (inside is None or text.strip().startswith(inside)):
            inside = None if inside else fence.group(2)
            continue
        m = MARKER.match(text)
        if not m or inside:
            continue
        j = i + 1
        while j < len(lines) and not lines[j].strip():
            j += 1
        fence = FENCE.match(lines[j]) if j < len(lines) else None
        if not fence:
            raise SystemExit(f"{path}:{i + 1}: a marker of an example must stand before a fenced block")
        indent, mark = fence.group(1), fence.group(2)
        body = []
        k = j + 1
        while k < len(lines) and not lines[k].strip().startswith(mark):
            body.append(lines[k][len(indent):] if lines[k].startswith(indent) else lines[k].lstrip())
            k += 1
        parts = FIELD.split(m.group(1))
        head = parts[0].split()
        fields = {}
        for p in parts[1:]:
            key, _, value = p.partition(":")
            fields[key.strip()] = value.strip()
        out.append(Example(path, j + 2, head[0], head[1:], "\n".join(body) + "\n", fields))
    return out


def api(method, path):
    req = urllib.request.Request(URL + path, method=method, headers={"Authorization": "Bearer " + KEY})
    try:
        with urllib.request.urlopen(req, timeout=120) as r:
            return json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        return {"error": e.code}


def post(path, body):
    req = urllib.request.Request(URL + path, method="POST", data=json.dumps(body).encode(),
                                 headers={"Authorization": "Bearer " + KEY, "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=300) as r:
        return json.loads(r.read())


def objects():
    """What the daemon holds now: a set of (kind, id) pairs."""
    held = set()
    for kind, key in (("pools", "id"), ("sandboxes", "id"), ("snapshots", "id"), ("volumes", "name")):
        for obj in api("GET", "/v1/" + kind).get(kind) or []:
            held.add((kind, obj[key]))
    return held


def remove(made):
    """Removes what a run left: pools first, which hold sandboxes, volumes last."""
    order = {"pools": 0, "sandboxes": 1, "snapshots": 2, "volumes": 3}
    for kind, ident in sorted(made, key=lambda o: order[o[0]]):
        api("DELETE", f"/v1/{kind}/{ident}")


def run(argv, cwd, timeout, stdin=None):
    """The exit status and the joined output of a program."""
    env = dict(os.environ, BOXFORK_URL=URL, BOXFORK_API_KEY=KEY)
    try:
        p = subprocess.run(argv, cwd=cwd, env=env, input=stdin, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                           timeout=timeout)
        return p.returncode, p.stdout.decode(errors="replace")
    except subprocess.TimeoutExpired as e:
        return "timed out", (e.stdout or b"").decode(errors="replace")


def expect(ex, status, said):
    """The reason a run failed, or None."""
    if status != 0:
        return f"exit status {status}"
    for want in filter(None, (w.strip() for w in ex.fields.get("prints", "").split(" | "))):
        if want not in said:
            return f"the output does not contain {want!r}"
    return None


def run_python(ex, tmp, timeout):
    if not PYTHON:
        raise NotRun("no PYTHON")
    code = ex.fields.get("first", "") + "\n" + ex.code
    if "in" in ex.fields:
        code = f"from boxfork import Sandbox\nsbx = Sandbox.create({ex.fields['in']!r})\n" + code + "sbx.kill()\n"
    with open(os.path.join(tmp, "example.py"), "w") as f:
        f.write(code)
    status, said = run([PYTHON, "example.py"], tmp, timeout)
    return expect(ex, status, said), said


def ts_project():
    """A project with package.json of type module and the SDK in node_modules, as the page installs it."""
    root = tempfile.mkdtemp(prefix="docs-ts-")
    with open(os.path.join(root, "package.json"), "w") as f:
        json.dump({"name": "docs-examples", "private": True, "type": "module"}, f)
    os.makedirs(os.path.join(root, "node_modules"))
    # npm install <directory> makes this same link.
    os.symlink(os.path.abspath(TS_SDK), os.path.join(root, "node_modules", "boxfork"))
    return root


def runtimes():
    have = {}
    if NODES:
        have["node-lowest"] = NODES[0]
        have["node-newest"] = NODES[-1]
    if BUN:
        have["bun"] = BUN
    return have


def run_ts(ex, runtime, project, timeout):
    binary = runtimes().get(runtime)
    if not binary:
        raise NotRun(f"no {runtime}")
    if not project:
        raise NotRun("no TS_SDK")
    tmp = tempfile.mkdtemp(dir=project)
    name = "example.mjs" if runtime == "node-lowest" else "example.ts"
    with open(os.path.join(tmp, name), "w") as f:
        f.write(ex.code)
    status, said = run([binary, name], tmp, timeout)
    return expect(ex, status, said), said


def session(code):
    """The commands of a block with "$ " lines, each with the lines the page says it prints."""
    steps = []
    lines = code.rstrip("\n").split("\n")
    i = 0
    while i < len(lines):
        if not lines[i].startswith("$ "):
            if steps:
                steps[-1][1].append(lines[i])
            i += 1
            continue
        cmd = lines[i][2:]
        while cmd.endswith("\\") and i + 1 < len(lines):
            i += 1
            cmd = cmd[:-1] + " " + lines[i].strip()
        steps.append((cmd, []))
        i += 1
    return steps


def pattern(line, ids):
    """A regular expression for one line of output that a page prints."""
    out, pos = "", 0
    for m in ID.finditer(line):
        out += re.escape(line[pos:m.start()]).replace(re.escape("..."), ".*")
        page = m.group(0)
        out += re.escape(ids[page]) if page in ids else f"(?P<{m.group(1)}_{len(ids)}_{m.start()}>{m.group(1)}_[a-z0-9]{{16}})"
        pos = m.end()
    out += re.escape(line[pos:]).replace(re.escape("..."), ".*")
    return re.compile(r"\s*" + out + r"\s*")


def run_sh(ex, tmp, timeout, ids):
    """Runs a sh block in one bash process. IDs that the page printed map to the IDs of the run."""
    own = None
    if "sandbox" in ex.fields:
        own = post("/v1/sandboxes", {"image": ex.fields["sandbox"], "timeout_seconds": 1800})["id"]
        for m in ID.finditer(ex.code + ex.fields.get("first", "")):
            if m.group(1) == "sbx":
                ids[m.group(0)] = own
    try:
        return sh_steps(ex, tmp, timeout, ids)
    finally:
        if own:
            api("DELETE", "/v1/sandboxes/" + own)


def swap(text, ids):
    for page, real in ids.items():
        text = text.replace(page, real)
    return text


def sh_steps(ex, tmp, timeout, ids):
    first = swap(ex.fields.get("first", ""), ids)
    steps = session(ex.code)
    if not steps:
        status, said = run(["bash", "-e", "-c", first + "\n" + swap(ex.code, ids)], tmp, timeout)
        return expect(ex, status, said), said
    script = [first]
    for n, (cmd, _) in enumerate(steps):
        cmd = swap(cmd, ids)
        # Each command reads no input of its own: the commands of the block are not its input.
        script.append(f"{{ {cmd}\n}} </dev/null; printf '\\n@@step {n} %s\\n' \"$?\"")
    status, said = run(["bash", "-c", "\n".join(script)], tmp, timeout)
    if status == "timed out":
        return "timed out", said
    chunks = re.split(r"\n@@step (\d+) (\d+)\n", "\n" + said)
    got = {int(chunks[k]): (int(chunks[k + 1]), chunks[k - 1]) for k in range(1, len(chunks) - 1, 3)}
    for n, (cmd, wants) in enumerate(steps):
        if n not in got:
            return f"the command {cmd!r} did not end", said
        code, out = got[n]
        if code != 0:
            return f"the command {cmd!r} ended with status {code}", said
        lines = out.strip("\n").split("\n")
        at = 0
        for want in (w for w in wants if w.strip()):
            rx = pattern(want, ids)
            while at < len(lines) and not rx.fullmatch(lines[at]):
                at += 1
            if at == len(lines):
                return f"the command {cmd!r} does not print {want.strip()!r}", said
            for name, real in rx.fullmatch(lines[at]).groupdict().items():
                start = int(name.rsplit("_", 1)[1])
                ids[ID.search(want, start).group(0)] = real
            at += 1
    return expect(ex, 0, said), said


def run_mcp(ex, tmp, timeout):
    tool = ex.args[0]
    proc = subprocess.Popen([BOXFORK, "mcp"], cwd=tmp, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, env=dict(os.environ, BOXFORK_URL=URL, BOXFORK_API_KEY=KEY))
    calls = [
        {"jsonrpc": "2.0", "id": 1, "method": "initialize",
         "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "docs", "version": "1"}}},
        {"jsonrpc": "2.0", "method": "notifications/initialized"},
        {"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": tool, "arguments": json.loads(ex.code)}},
    ]
    for c in calls:
        proc.stdin.write((json.dumps(c) + "\n").encode())
        proc.stdin.flush()
    said = ""
    for raw in proc.stdout:
        answer = json.loads(raw)
        if answer.get("id") == 2:
            result = answer.get("result") or {}
            said = "".join(c.get("text", "") for c in result.get("content", [])) or json.dumps(answer)
            break
    proc.stdin.close()
    try:
        proc.wait(timeout=timeout)
    except subprocess.TimeoutExpired:
        proc.kill()
        return "the session did not end", said
    return expect(ex, 0, said), said


def pages():
    """The Markdown files of the repository: those that git tracks, or those of the tree without git."""
    try:
        listed = subprocess.run(["git", "ls-files", "*.md", "*.mdx"], stdout=subprocess.PIPE,
                                stderr=subprocess.DEVNULL, text=True, check=True).stdout.split()
    except (OSError, subprocess.CalledProcessError):
        listed = []
        for d, dirs, names in os.walk("."):
            dirs[:] = [x for x in dirs if x not in ("node_modules", ".git", "dist")]
            listed += [os.path.relpath(os.path.join(d, f)) for f in names if f.endswith((".md", ".mdx"))]
    return sorted(f for f in listed if os.path.isfile(f))


def main():
    args = [a for a in sys.argv[1:] if a != "--list"]
    files = args or pages()
    examples = [ex for f in files for ex in parse(f)]
    if "--list" in sys.argv:
        for ex in examples:
            print(ex.where, ex.kind, " ".join(ex.args), ex.fields)
        return 0
    project = ts_project() if TS_SDK else None
    results = {"ok": 0, "FAIL": 0, "not run": 0}
    ids = {}
    kept = set()
    for n, ex in enumerate(examples):
        if n and examples[n - 1].path != ex.path:
            remove(kept)
            kept = set()
        if ex.kind == "none":
            print(f"not run  {ex.where}: {ex.fields.get('why', 'no reason given')}")
            results["not run"] += 1
            continue
        targets = [None]
        if ex.kind == "ts":
            targets = [r for r in TS_RUNTIMES if not ex.args or r in ex.args]
        for target in targets:
            name = f"{ex.where} {ex.kind}" + (f" {target} ({runtimes().get(target, 'missing')})" if target else "")
            tmp = tempfile.mkdtemp(prefix="docs-ex-")
            timeout = int(ex.fields.get("time", "300"))
            before = objects()
            try:
                if ex.kind == "python":
                    why, said = run_python(ex, tmp, timeout)
                elif ex.kind == "ts":
                    why, said = run_ts(ex, target, project, timeout)
                elif ex.kind == "sh":
                    why, said = run_sh(ex, tmp, timeout, ids)
                elif ex.kind == "mcp":
                    why, said = run_mcp(ex, tmp, timeout)
                else:
                    why, said = f"no kind {ex.kind!r}", ""
            except NotRun as e:
                print(f"not run  {name}: {e}")
                results["not run"] += 1
                continue
            made = objects() - before
            if "keeps" in ex.fields:
                kept |= made
            else:
                if why is None and made:
                    why = "it left " + ", ".join(f"{KIND[k]} {i}" for k, i in sorted(made))
                remove(made)
            shutil.rmtree(tmp, ignore_errors=True)
            if why is None:
                print(f"ok       {name}")
                results["ok"] += 1
            else:
                print(f"FAIL     {name}: {why}")
                tail = said.strip().split("\n")[-8:]
                print("\n".join("         | " + t[:300] for t in tail))
                results["FAIL"] += 1
    remove(kept)
    if project:
        shutil.rmtree(project, ignore_errors=True)
    print(f"\n{results['ok']} ok, {results['FAIL']} failed, {results['not run']} not run, "
          f"{len(examples)} marked blocks in {len({e.path for e in examples})} files")
    return 1 if results["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main())
