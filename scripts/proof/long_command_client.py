"""One command that prints nothing for a long time, through the Python SDK
or `boxfork mcp`, for scripts/proof/long-command.sh.

    python3 long_command_client.py <run|stream|arun|astream|tool|steps|mcp> <seconds> <marker> [boxfork]

The command writes "start" to the marker, and "end" at its end. The line of
JSON that this prints says what the caller got, and after how long. The mode
mcp starts `boxfork mcp` and calls the tool sandbox_exec through it, as an
agent does.
"""
import asyncio
import json
import subprocess
import sys
import time

import boxfork
import boxfork.aio

mode, seconds, marker = sys.argv[1], float(sys.argv[2]), sys.argv[3]
cmd = f"echo start >> {marker}; sleep {sys.argv[2]}; echo end >> {marker}"
t0 = time.monotonic()


def done(**outcome):
    print(json.dumps({"at": round(time.monotonic() - t0), **outcome}), flush=True)


async def run_async(stream):
    sbx = await boxfork.aio.AsyncSandbox.create(timeout=seconds + 300)
    try:
        return (await sbx.run(cmd, on_stdout=(lambda _t: None) if stream else None)).exit_code
    finally:
        await sbx.kill()


def mcp(binary):
    agent = subprocess.Popen([binary, "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)

    def ask(n, method, params):
        agent.stdin.write(json.dumps({"jsonrpc": "2.0", "id": n, "method": method, "params": params}) + "\n")
        agent.stdin.flush()
        for line in agent.stdout:
            answer = json.loads(line)
            if answer.get("id") == n:
                return answer
        raise RuntimeError("boxfork mcp closed its output")
    try:
        ask(1, "initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "proof", "version": "1"}})
        agent.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n")
        got = ask(2, "tools/call", {"name": "sandbox_exec", "arguments": {"command": cmd, "timeout_seconds": seconds + 120}})["result"]
        text = got["content"][0]["text"]
        return 0 if not got.get("isError") and "exit code: 0" in text else RuntimeError(text)
    finally:
        agent.stdin.close()
        agent.wait(timeout=60)


try:
    if mode in ("run", "stream"):
        with boxfork.Sandbox.create(timeout=seconds + 300) as sbx:
            done(result=sbx.run(cmd, on_stdout=(lambda _t: None) if mode == "stream" else None).exit_code)
    elif mode in ("arun", "astream"):
        done(result=asyncio.run(run_async(mode == "astream")))
    elif mode == "tool":
        with boxfork.Toolkit() as kit:
            r = kit.run_tool("sandbox_exec", {"command": cmd, "timeout_seconds": seconds + 120})
            done(**({"error": r.text} if r.is_error else {"result": r.data["exit_code"]}))
    elif mode == "steps":
        done(result=boxfork.run_steps([cmd], timeout=seconds + 300).results[0].exit_code)
    elif mode == "mcp":
        got = mcp(sys.argv[4])
        done(**({"error": str(got)} if isinstance(got, Exception) else {"result": got}))
except Exception as e:  # the outcome to print is the error itself
    done(error=f"{type(e).__name__}: {e}")
