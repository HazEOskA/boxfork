"""Proves the environments of boxfork.env on a real daemon: each episode gets
fresh files, a sandbox that reaches its timeout and a restart of the daemon
end an episode and a reset brings it back, one failed environment of a vector
does not stop the others, and Ctrl-C and SIGTERM leave no sandbox.

    BOXFORK_URL=http://127.0.0.1:7070 BOXFORK_API_KEY=abx_... \\
        RESTART=/path/to/restart-the-daemon python3 -I scripts/proof/env_e2e.py

IMAGE is the image of the sandboxes (default: python:3.12-slim). RESTART is
a command that restarts the daemon and returns when it answers again; without
it, the check of a restart does not run. Prints PASS or FAIL for each check;
exits 1 if a check failed.
"""

import os
import signal
import subprocess
import sys
import threading
import time

SRC = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "sdk", "python", "src")
sys.path.insert(0, SRC)
from boxfork import BoxforkError, Env, NotFound, Sandbox, Step, VecEnv
from boxfork.env import MARK

IMAGE = os.environ.get("IMAGE", "python:3.12-slim")
RESTART = os.environ.get("RESTART", "")
FAILS = []


def check(name, ok, detail=""):
    print(("PASS  " if ok else "FAIL  ") + name + ("" if ok or not detail else ": " + str(detail)[:500]), flush=True)
    if not ok:
        FAILS.append(name)
    return ok


def marked():
    """The sandboxes of the daemon that an environment made."""
    return [info.id for info in Sandbox.list() if MARK in info.metadata]


def start(sbx):
    """The observation says whether the file of the last episode is there."""
    return sbx.run("cat /work/episode 2>/dev/null || echo fresh").stdout.strip()


def act(sbx, action):
    r = sbx.run(action, timeout=120)
    return Step(r.stdout.strip(), float(r.exit_code == 0), "done" in r.stdout)


def fresh_files():
    with Env(start, act, image=IMAGE, timeout=600) as env:
        first = env.reset()
        env.step("mkdir -p /work && echo one > /work/episode")
        second = env.reset()
        check("a new sandbox for each episode has fresh files", (first, second) == ("fresh", "fresh"), (first, second))
    base = Sandbox.create(IMAGE, timeout=600)
    base.run("mkdir -p /work && echo base > /work/episode")
    snap = base.snapshot()
    base.kill()
    try:
        with Env(start, act, snapshot=snap, reuse=True, timeout=600) as env:
            first = env.reset()
            sid = env.sandbox.id
            env.step("echo changed > /work/episode")
            second = env.reset()
            check("reuse=True: the daemon puts the files of the snapshot back, in the same sandbox",
                  (first, second, env.sandbox.id) == ("base", "base", sid), (first, second))
    finally:
        snap.delete()


def timeout():
    with Env(start, act, image=IMAGE, timeout=3) as env:
        env.reset()
        sid = env.sandbox.id
        deadline = time.monotonic() + 60
        while sid in [info.id for info in Sandbox.list()] and time.monotonic() < deadline:
            time.sleep(0.5)
        try:
            env.step("echo late")
            check("a step after the timeout of the sandbox raises NotFound", False, "it did not raise")
        except NotFound:
            check("a step after the timeout of the sandbox raises NotFound", True)
        check("a reset after the timeout brings the environment back",
              env.reset() == "fresh" and env.step("echo back").observation == "back")


def kill_one_of_eight():
    with VecEnv(8, start, act, image=IMAGE, timeout=600) as vec:
        vec.reset()
        doomed = vec.envs[3].sandbox.id
        out = {}
        actions = ["echo ok"] * 8
        actions[3] = "sleep 60"
        thread = threading.Thread(target=lambda: out.update(steps=vec.step(actions)))
        thread.start()
        time.sleep(2)  # the step of environment 3 sleeps; the others completed
        Sandbox.connect(doomed).kill()
        thread.join(60)
        steps = out.get("steps") or []
        check("a kill of one sandbox of 8 during a step: the other 7 completed",
              [s.observation for i, s in enumerate(steps) if i != 3] == ["ok"] * 7, steps)
        check("the killed one truncates its episode, with the error in info",
              len(steps) == 8 and steps[3].truncated and isinstance(steps[3].info.get("error"), BoxforkError), steps)
        check("a reset brings it back", vec.reset([3])[3] == "fresh" and vec.step(["echo again"] * 8)[3].observation == "again")


def restart():
    if not RESTART:
        print("SKIP  a restart of the daemon: RESTART is not set", flush=True)
        return
    with VecEnv(4, start, act, image=IMAGE, timeout=600) as vec:
        vec.reset()
        old = set(marked())
        out = {}
        thread = threading.Thread(target=lambda: out.update(steps=vec.step(["sleep 60"] * 4)))
        thread.start()
        time.sleep(2)
        subprocess.run(RESTART, shell=True, check=True)
        thread.join(120)
        steps = out.get("steps") or []
        check("a restart of the daemon during a step truncates each episode, with the error in info",
              len(steps) == 4 and all(s.truncated and isinstance(s.info.get("error"), BoxforkError) for s in steps),
              steps)
        check("after the restart, a reset brings all 4 back",
              vec.reset() == ["fresh"] * 4 and [s.observation for s in vec.step(["echo up"] * 4)] == ["up"] * 4)
        check("the reset killed the 4 sandboxes from before the restart", not (old & set(marked())),
              old & set(marked()))


CHILD = """
import signal, sys
sys.path.insert(0, %r)
from boxfork import Step, VecEnv
signal.signal(signal.SIGTERM, signal.default_int_handler)
def start(sbx):
    return sbx.run("echo fresh").stdout
def act(sbx, action):
    r = sbx.run(action)
    return Step(r.stdout, 0.0, False)
with VecEnv(8, start, act, image=%r, timeout=600) as vec:
    vec.reset()
    print("stepping", flush=True)
    vec.step(["sleep 120"] * 8)
"""


def a_signal(sig, name):
    child = subprocess.Popen([sys.executable, "-I", "-c", CHILD % (SRC, IMAGE)], stdout=subprocess.PIPE,
                             stderr=subprocess.PIPE, text=True)
    line = child.stdout.readline()
    during = len(marked())
    time.sleep(1)
    sent = time.monotonic()
    child.send_signal(sig)
    _out, err = child.communicate(timeout=120)
    took = time.monotonic() - sent
    check("%s during a step of 8: the program ends in %.1f s with KeyboardInterrupt" % (name, took),
          line.strip() == "stepping" and during == 8 and "KeyboardInterrupt" in err and took < 60, (line, during, err[-300:]))
    check("%s: no sandbox of the environments is left" % name, marked() == [], marked())


def main():
    check("no sandbox of an environment before the proof", marked() == [], marked())
    fresh_files()
    timeout()
    kill_one_of_eight()
    restart()
    a_signal(signal.SIGINT, "Ctrl-C")
    a_signal(signal.SIGTERM, "SIGTERM, with the handler of the example")
    check("no sandbox of an environment after the proof", marked() == [], marked())
    print("FAIL: %d checks" % len(FAILS) if FAILS else "all checks passed", flush=True)
    sys.exit(1 if FAILS else 0)


if __name__ == "__main__":
    main()
