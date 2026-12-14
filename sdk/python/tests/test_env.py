"""Tests of the environments of boxfork.env against the test server: an
episode, a reset, each kind of failure, the vector of N environments, and
that close() leaves no sandbox, thread or task.

The sandboxes of the test server share the files of this machine, so a
command can meet the commands of other sandboxes in a folder of the test.
The test server runs no sweep, so no sandbox reaches its timeout here: a
timeout gives a client the same 404 as a kill, and the proof script
scripts/proof/env.py runs the timeout on a real daemon.
"""

import asyncio
import json
import os
import signal
import subprocess
import sys
import threading
import time
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "src"))

import boxfork
from boxfork import (AsyncEnv, AsyncSandbox, AsyncVecEnv, BoxforkError, Env, LeftBehind, NotFound,
                     ResetFailed, Sandbox, Snapshot, Step, VecEnv)
from boxfork.env import MARK
from relay import Relay
from test_async import run
from test_sdk import SOME_KEY, FakeDaemon, FromStep, a_sandbox, an_error, key_of

SERVER = None
DIR = ""


def setUpModule():
    global SERVER, DIR
    binary = os.environ.get("BOXFORK_TESTSERVER") or os.path.join(
        os.path.dirname(__file__), "..", "..", "..", "bin", "boxfork-testserver")
    SERVER = subprocess.Popen([binary, "--gpus", "0"], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    hello = json.loads(SERVER.stdout.readline())
    os.environ["BOXFORK_URL"], os.environ["BOXFORK_API_KEY"] = hello["url"], key_of(hello)
    DIR = hello["dir"]


def tearDownModule():
    SERVER.stdin.close()
    SERVER.wait(timeout=10)
    SERVER.stdout.close()


def threads_of_the_envs():
    return sorted(t.name for t in threading.enumerate() if t.name.startswith("boxfork-env"))


class Calls:
    """The functions of a user for the tests. An action is a shell command;
    the action "raise" makes the step function raise. A step ends the
    episode when its output holds "done". The calls count how many of them
    run at the same time."""

    def __init__(self):
        self._lock = threading.Lock()
        self.now = self.peak = 0
        self.starts = 0
        #: How many of the next starts raise.
        self.failing_starts = 0

    def _enter(self):
        with self._lock:
            self.now += 1
            self.peak = max(self.peak, self.now)

    def _leave(self):
        with self._lock:
            self.now -= 1

    def _start_fails(self):
        with self._lock:
            self.starts += 1
            if self.failing_starts:
                self.failing_starts -= 1
                return True
        return False

    @staticmethod
    def _step(r):
        return Step(r.stdout, float(r.exit_code == 0), "done" in r.stdout)

    def start(self, sbx):
        if self._start_fails():
            raise ValueError("the start function failed")
        return sbx.run("echo start").stdout

    def act(self, sbx, action):
        if action == "raise":
            raise ValueError("the step function failed")
        self._enter()
        try:
            return self._step(sbx.run(action, timeout=60))
        finally:
            self._leave()

    async def astart(self, sbx):
        if self._start_fails():
            raise ValueError("the start function failed")
        return (await sbx.run("echo start")).stdout

    async def aact(self, sbx, action):
        if action == "raise":
            raise ValueError("the step function failed")
        self._enter()
        try:
            return self._step(await sbx.run(action, timeout=60))
        finally:
            self._leave()


class Base(unittest.TestCase):
    def setUp(self):
        self.calls = Calls()
        self.addCleanup(self.remove_everything)

    def remove_everything(self):
        for info in Sandbox.list():
            Sandbox.connect(info.id).kill()
        for snap in Snapshot.list():
            snap.delete()

    def live(self):
        """The ids of the sandboxes of the test server now."""
        return sorted(info.id for info in Sandbox.list())

    def path(self, name):
        return os.path.join(DIR, "%s-%s-%s" % (type(self).__name__, self._testMethodName, name))

    def announcing(self, name="started"):
        """A pipe that a command announces itself on: ``echo go > path``."""
        p = self.path(name)
        os.mkfifo(p)
        pipe = FromStep(p)
        self.addCleanup(pipe.close)
        return pipe

    @staticmethod
    def announced(pipe, n):
        """Wait until ``n`` commands announced themselves on the pipe. The
        commands of a vector run at the same time, so one read can hold the
        lines of several of them."""
        seen = 0
        while seen < n:
            seen += pipe.next().split().count("go")

    def meet(self, n):
        """A command that waits in its sandbox until ``n`` commands of the
        test wait there. Commands that run one after the other never meet,
        and the first one then reaches its timeout of 30 s."""
        folder = self.path("met")
        os.makedirs(folder)
        return ("f=$(mktemp %s/XXXXXX); i=0; while [ $(ls %s | wc -l) -lt %d ]; do "
                "i=$((i+1)); [ $i -lt 3000 ] || exit 9; sleep 0.01; done; echo met" % (folder, folder, n))

    def in_thread(self, work):
        """Run ``work`` in a thread, and give a function that waits for it
        and returns its result or raises its error."""
        out = {}

        def body():
            try:
                out["value"] = work()
            except BaseException as e:
                out["error"] = e
        thread = threading.Thread(target=body, daemon=True)
        thread.start()

        def result():
            thread.join(60)
            self.assertFalse(thread.is_alive(), "the call did not finish")
            if "error" in out:
                raise out["error"]
            return out["value"]
        return result


class TestEnv(Base):
    """One environment, with a new sandbox for each episode."""

    def test_an_episode_runs_and_ends(self):
        with Env(self.calls.start, self.calls.act, timeout=600) as env:
            self.assertIsNone(env.sandbox)
            self.assertEqual(env.reset(), "start\n")
            first = env.sandbox.id
            self.assertEqual(self.live(), [first])
            self.assertEqual(env.step("echo one"), Step("one\n", 1.0, False, False, {}))
            observation, reward, terminated, truncated, info = env.step("exit 3")  # the order of Gymnasium
            self.assertEqual((observation, reward, terminated, truncated, info), ("", 0.0, False, False, {}))
            self.assertTrue(env.running)
            self.assertEqual(env.step("echo done"), Step("done\n", 1.0, True, False, {}))
            self.assertFalse(env.running)
            with self.assertRaises(RuntimeError):  # the episode ended
                env.step("echo more")
            self.assertEqual(env.reset(), "start\n")  # a new episode, in a new sandbox
            self.assertNotEqual(env.sandbox.id, first)
            self.assertEqual(self.live(), [env.sandbox.id])
        self.assertEqual(self.live(), [])
        with self.assertRaises(RuntimeError):  # closed
            env.reset()

    def test_a_reset_in_the_middle_of_an_episode(self):
        with Env(self.calls.start, self.calls.act) as env:
            env.reset()
            env.step("echo one")
            first = env.sandbox.id
            self.assertEqual(env.reset(), "start\n")
            self.assertNotEqual(env.sandbox.id, first)
            self.assertEqual(self.live(), [env.sandbox.id])  # the sandbox of the first episode is gone
            self.assertEqual(env.step("echo two").observation, "two\n")

    def test_the_sandboxes_get_the_options_and_the_mark(self):
        with Env(self.calls.start, self.calls.act, metadata={"run": "7"}, timeout=600) as env:
            env.reset()
            info = env.sandbox.info
            self.assertEqual(info.metadata["run"], "7")
            self.assertIn(MARK, info.metadata)
            self.assertIsNotNone(info.expires_at)

    def test_a_step_function_can_return_a_tuple(self):
        def act(sbx, action):
            return sbx.run(action).stdout, 2, 0, 1, {"k": "v"}

        with Env(self.calls.start, act) as env:
            env.reset()
            step = env.step("echo x")
            self.assertEqual(step, Step("x\n", 2.0, False, True, {"k": "v"}))
            self.assertEqual((type(step.reward), type(step.terminated), type(step.truncated)), (float, bool, bool))
            self.assertFalse(env.running)  # truncated ends the episode

    def test_a_step_function_that_returns_another_thing(self):
        with Env(self.calls.start, lambda sbx, action: "nothing") as env:
            env.reset()
            with self.assertRaises(TypeError):
                env.step("x")
            self.assertFalse(env.running)

    def test_a_sandbox_killed_from_outside(self):
        """The step gets the 404 of the daemon, as a timeout gives it. The
        episode ends, and a reset brings the environment back."""
        with Env(self.calls.start, self.calls.act) as env:
            env.reset()
            Sandbox.connect(env.sandbox.id).kill()
            with self.assertRaises(NotFound):
                env.step("echo one")
            self.assertFalse(env.running)
            self.assertEqual(env.reset(), "start\n")
            self.assertEqual(env.step("echo one").observation, "one\n")
        self.assertEqual(self.live(), [])

    def test_a_sandbox_killed_during_a_step(self):
        started = self.announcing()
        with Env(self.calls.start, self.calls.act) as env:
            env.reset()
            result = self.in_thread(lambda: env.step("echo go > %s; sleep 30" % started.path))
            started.next()
            Sandbox.connect(env.sandbox.id).kill()
            with self.assertRaises(NotFound):
                result()
            self.assertFalse(env.running)
            env.reset()
            self.assertEqual(env.step("echo one").observation, "one\n")
        self.assertEqual(self.live(), [])

    def test_a_cut_connection_as_a_restart_of_the_daemon_gives(self):
        """A restart of the daemon cuts the connection of each command that
        runs; the sandbox stays. The step raises, and a reset kills the old
        sandbox and starts a new one."""
        relay = Relay(self)
        started = self.announcing()
        with Env(self.calls.start, self.calls.act, url=relay.url) as env:
            env.reset()
            old = env.sandbox.id
            result = self.in_thread(lambda: env.step("echo go > %s; sleep 30" % started.path))
            started.next()
            relay.reset_clients()
            with self.assertRaises(BoxforkError) as raised:
                result()
            self.assertNotIsInstance(raised.exception, NotFound)
            self.assertEqual(self.live(), [old])  # the daemon still has it
            env.reset()
            self.assertEqual(self.live(), [env.sandbox.id])
            self.assertNotEqual(env.sandbox.id, old)
            self.assertEqual(env.step("echo one").observation, "one\n")
        self.assertEqual(self.live(), [])

    def test_the_step_function_raises(self):
        with Env(self.calls.start, self.calls.act) as env:
            env.reset()
            with self.assertRaises(ValueError):
                env.step("raise")
            self.assertFalse(env.running)
            env.reset()
            self.assertEqual(env.step("echo one").observation, "one\n")

    def test_the_start_function_raises(self):
        self.calls.failing_starts = 1
        with Env(self.calls.start, self.calls.act) as env:
            with self.assertRaises(ValueError):
                env.reset()
            self.assertFalse(env.running)
            with self.assertRaises(RuntimeError):
                env.step("echo one")
            self.assertEqual(env.reset(), "start\n")
            self.assertEqual(self.live(), [env.sandbox.id])  # the sandbox of the failed start is gone
        self.assertEqual(self.live(), [])


class TestEnvReuse(Base):
    """reuse=True: the daemon resets the same sandbox to a snapshot."""

    def test_the_sandbox_keeps_its_id(self):
        base = Sandbox.create()
        snap = base.snapshot()
        base.kill()
        with Env(self.calls.start, self.calls.act, snapshot=snap, reuse=True) as env:
            env.reset()
            sid = env.sandbox.id
            env.step("echo one")
            self.assertEqual(env.reset(), "start\n")
            self.assertEqual((env.sandbox.id, env.sandbox.info.snapshot), (sid, snap.id))
            self.assertEqual(self.live(), [sid])
            # A sandbox that is gone gets a new one, from the snapshot.
            Sandbox.connect(sid).kill()
            self.assertEqual(env.reset(), "start\n")
            self.assertNotEqual(env.sandbox.id, sid)
            self.assertEqual(env.sandbox.info.snapshot, snap.id)
        self.assertEqual(self.live(), [])
        snap.delete()  # nothing holds it now; the environment does not delete it

    def test_it_needs_a_snapshot(self):
        with self.assertRaises(ValueError):
            Env(self.calls.start, self.calls.act, image="python:3.12", reuse=True)


class TestEnvClose(Base):
    """close() and the end of a block: no sandbox stays."""

    def setUp(self):
        super().setUp()
        # The test sends a real SIGINT, so it needs the handler of Python,
        # which raises KeyboardInterrupt.
        old = signal.signal(signal.SIGINT, signal.default_int_handler)
        self.addCleanup(signal.signal, signal.SIGINT, old)

    def test_an_error_in_the_step_function_leaves_nothing(self):
        with self.assertRaises(ValueError):
            with Env(self.calls.start, self.calls.act) as env:
                env.reset()
                env.step("raise")
        self.assertEqual(self.live(), [])

    def test_ctrl_c_during_a_step_leaves_nothing(self):
        started = self.announcing()

        def interrupt():
            started.next()
            os.kill(os.getpid(), signal.SIGINT)
        threading.Thread(target=interrupt, daemon=True).start()
        with self.assertRaises(KeyboardInterrupt):
            with Env(self.calls.start, self.calls.act) as env:
                env.reset()
                env.step("echo go > %s; sleep 30" % started.path)
        self.assertEqual(self.live(), [])

    def test_close_kills_a_sandbox_whose_create_answer_never_arrived(self):
        """The daemon made the sandbox, and the answer was lost. close()
        finds it by the mark in its metadata."""
        made = []

        def answer(method, where, body):
            if (method, where) == ("POST", "/v1/sandboxes"):
                made.append(dict(a_sandbox("sbx_1"), metadata=body["metadata"]))
                return None  # the connection closes with no answer
            if (method, where) == ("GET", "/v1/sandboxes"):
                return 200, {"sandboxes": made + [dict(a_sandbox("sbx_other"), metadata={})]}
            if method == "DELETE":
                return 200, {}
            return 500, an_error("internal", "the test did not expect %s %s" % (method, where))

        daemon = FakeDaemon(self, answer)
        env = Env(self.calls.start, self.calls.act, url=daemon.url, api_key=SOME_KEY)
        with self.assertRaises(BoxforkError):
            env.reset()
        env.close()
        self.assertEqual(daemon.asked("DELETE", "sbx_1"), [None])
        self.assertEqual(daemon.asked("DELETE", "sbx_other"), [])  # not of this environment

    def test_close_says_what_it_could_not_kill(self):
        def answer(method, where, body):
            if (method, where) == ("POST", "/v1/sandboxes"):
                return 201, dict(a_sandbox("sbx_1"), metadata=body["metadata"])
            if where.endswith("/exec"):
                return 200, {"stdout": "start\n", "stderr": "", "exit_code": 0}
            if (method, where) == ("GET", "/v1/sandboxes"):
                return 200, {"sandboxes": []}
            if method == "DELETE":
                return 500, an_error("internal", "the engine said no")
            return 500, an_error("internal", "the test did not expect %s %s" % (method, where))

        daemon = FakeDaemon(self, answer)
        env = Env(self.calls.start, self.calls.act, url=daemon.url, api_key=SOME_KEY)
        env.reset()
        with self.assertRaises(LeftBehind) as raised:
            env.close()
        self.assertEqual((raised.exception.sandboxes, list(raised.exception.mark)), (("sbx_1",), [MARK]))
        # In a block that fails, the error of the block wins, and what stays
        # is its context.
        with self.assertRaises(ValueError) as raised:
            with Env(self.calls.start, self.calls.act, url=daemon.url, api_key=SOME_KEY) as env:
                env.reset()
                raise ValueError("the trainer failed")
        self.assertIsInstance(raised.exception.__context__, LeftBehind)


class TestVecEnv(Base):
    def vec(self, n, **options):
        vec = VecEnv(n, self.calls.start, self.calls.act, **options)
        self.addCleanup(vec.close)
        return vec

    def test_the_steps_run_at_the_same_time(self):
        """Each command waits in its sandbox until all 4 wait there."""
        vec = self.vec(4)
        self.assertEqual(vec.reset(), ["start\n"] * 4)
        self.assertEqual(len(set(self.live())), 4)
        steps = vec.step([self.meet(4)] * 4)
        self.assertEqual(steps, [Step("met\n", 1.0, False, False, {})] * 4)
        self.assertEqual(self.calls.peak, 4)

    def test_max_parallel_limits_the_calls(self):
        vec = self.vec(4, max_parallel=2)
        vec.reset()
        self.assertEqual(vec.step([self.meet(2)] * 4), [Step("met\n", 1.0, False, False, {})] * 4)
        self.assertEqual(self.calls.peak, 2)

    def test_an_ended_episode_is_not_stepped(self):
        vec = self.vec(2)
        vec.reset()
        self.assertEqual(vec.step(["echo done", "echo a"]),
                         [Step("done\n", 1.0, True, False, {}), Step("a\n", 1.0, False, False, {})])
        self.assertEqual(vec.step(["echo not used", "echo b"]), [None, Step("b\n", 1.0, False, False, {})])
        self.assertEqual(vec.reset([0]), ["start\n", None])
        self.assertEqual([s.observation for s in vec.step(["echo c", "echo d"])], ["c\n", "d\n"])

    def test_one_failed_environment_does_not_stop_the_others(self):
        """Environment 1 loses its sandbox during the step and environment 2
        raises in its step function. Each gets a Step that truncates its
        episode at its last observation, with the error in info. A reset
        brings them back."""
        started = self.announcing()
        vec = self.vec(3)
        vec.reset()
        doomed = vec.envs[1].sandbox.id
        result = self.in_thread(lambda: vec.step(
            ["echo a", "echo go > %s; sleep 30" % started.path, "raise"]))
        started.next()
        Sandbox.connect(doomed).kill()
        steps = result()
        self.assertEqual(steps[0], Step("a\n", 1.0, False, False, {}))
        for i, error in ((1, NotFound), (2, ValueError)):
            self.assertEqual(steps[i][:4], ("start\n", 0.0, False, True))
            self.assertIsInstance(steps[i].info["error"], error)
        self.assertEqual(vec.step(["echo b", "echo x", "echo x"]), [Step("b\n", 1.0, False, False, {}), None, None])
        self.assertEqual(vec.reset([1, 2]), [None, "start\n", "start\n"])
        self.assertEqual([s.observation for s in vec.step(["echo c"] * 3)], ["c\n"] * 3)
        self.assertNotIn(doomed, self.live())

    def test_a_cut_of_all_connections_as_a_restart_of_the_daemon_gives(self):
        relay = Relay(self)
        started = self.announcing()
        vec = self.vec(2, url=relay.url)
        vec.reset()
        old = self.live()
        result = self.in_thread(lambda: vec.step(["echo go > %s; sleep 30" % started.path] * 2))
        self.announced(started, 2)
        relay.reset_clients()
        steps = result()
        self.assertEqual([s.truncated for s in steps], [True, True])
        self.assertTrue(all(isinstance(s.info["error"], BoxforkError) for s in steps))
        self.assertEqual(vec.reset(), ["start\n"] * 2)
        self.assertEqual(len(self.live()), 2)
        self.assertFalse(set(old) & set(self.live()))  # the old sandboxes are gone
        self.assertEqual([s.observation for s in vec.step(["echo a"] * 2)], ["a\n"] * 2)

    def test_a_reset_that_fails_for_one(self):
        self.calls.failing_starts = 1
        vec = self.vec(3)
        with self.assertRaises(ResetFailed) as raised:
            vec.reset()
        failed = raised.exception
        self.assertEqual(len(failed.errors), 1)
        (bad, error), = failed.errors.items()
        self.assertIsInstance(error, ValueError)
        self.assertEqual(failed.observations, ["start\n" if i != bad else None for i in range(3)])
        self.assertEqual([env.running for env in vec.envs], [i != bad for i in range(3)])
        self.assertEqual(vec.reset(list(failed.errors))[bad], "start\n")
        self.assertEqual([s.observation for s in vec.step(["echo a"] * 3)], ["a\n"] * 3)

    def test_wrong_arguments(self):
        vec = self.vec(2)
        vec.reset()
        for actions in (["one"], ["one", "two", "three"]):
            with self.assertRaises(ValueError):
                vec.step(actions)
        for indices in ([2], [-1], [0, 0], ["0"]):
            with self.assertRaises(ValueError):
                vec.reset(indices)
        with self.assertRaises(ValueError):
            VecEnv(0, self.calls.start, self.calls.act)


class TestVecEnvClose(Base):
    def setUp(self):
        super().setUp()
        old = signal.signal(signal.SIGINT, signal.default_int_handler)
        self.addCleanup(signal.signal, signal.SIGINT, old)

    def test_close_leaves_no_sandbox_and_no_thread(self):
        vec = VecEnv(4, self.calls.start, self.calls.act)
        vec.reset()
        vec.step(["echo a"] * 4)
        self.assertEqual(len(self.live()), 4)
        vec.close()
        self.assertEqual((self.live(), threads_of_the_envs()), ([], []))
        vec.close()  # a second close finds nothing to do
        with self.assertRaises(RuntimeError):
            vec.step(["echo a"] * 4)

    def test_an_error_in_the_block_leaves_nothing(self):
        with self.assertRaises(ZeroDivisionError):
            with VecEnv(3, self.calls.start, self.calls.act) as vec:
                vec.reset()
                vec.step(["raise", "echo a", "echo b"])
                1 / 0
        self.assertEqual((self.live(), threads_of_the_envs()), ([], []))

    def test_ctrl_c_during_a_step_leaves_nothing(self):
        """The interrupt reaches the main thread while 4 steps wait in their
        sandboxes. The end of the block kills the sandboxes, so the steps end
        at once and do not sleep their 30 s, and then it waits for the
        threads."""
        started = self.announcing()
        sent = []

        def interrupt():
            self.announced(started, 4)
            sent.append(time.monotonic())
            os.kill(os.getpid(), signal.SIGINT)
        threading.Thread(target=interrupt, daemon=True).start()
        with self.assertRaises(KeyboardInterrupt):
            with VecEnv(4, self.calls.start, self.calls.act) as vec:
                vec.reset()
                vec.step(["echo go > %s; sleep 30" % started.path] * 4)
        self.assertLess(time.monotonic() - sent[0], 20, "close() waited for the steps to end on their own")
        self.assertEqual((self.live(), threads_of_the_envs()), ([], []))

    def test_ctrl_c_during_a_reset_leaves_nothing(self):
        """The calls of start run in the threads of the vector. Each one does
        work of its own after its command, as a client does: close() waits
        for that work, and no thread stays."""
        started = self.announcing()

        def start(sbx):
            try:
                sbx.run("echo go > %s; sleep 30" % started.path)
            finally:
                time.sleep(1)  # the work of the client after its command
            return "start"

        def interrupt():
            self.announced(started, 3)
            os.kill(os.getpid(), signal.SIGINT)
        threading.Thread(target=interrupt, daemon=True).start()
        with self.assertRaises(KeyboardInterrupt):
            with VecEnv(3, start, self.calls.act) as vec:
                vec.reset()
        self.assertEqual((self.live(), threads_of_the_envs()), ([], []))


class TestAsync(Base):
    """AsyncEnv and AsyncVecEnv: the same rules on one event loop."""

    def test_an_episode_runs_ends_and_resets(self):
        async def main():
            async with AsyncEnv(self.calls.astart, self.calls.aact) as env:
                first = await env.reset()
                one = await env.step("echo one")
                done = await env.step("echo done")
                sid = env.sandbox.id
                again = await env.reset()
                return first, one, done, again, sid != env.sandbox.id, len(await AsyncSandbox.list())

        self.assertEqual(run(main), ("start\n", Step("one\n", 1.0, False, False, {}),
                                     Step("done\n", 1.0, True, False, {}), "start\n", True, 1))
        self.assertEqual(self.live(), [])

    def test_the_steps_run_at_the_same_time(self):
        async def main():
            async with AsyncVecEnv(4, self.calls.astart, self.calls.aact) as vec:
                await vec.reset()
                return await vec.step([self.meet(4)] * 4)

        self.assertEqual(run(main), [Step("met\n", 1.0, False, False, {})] * 4)
        self.assertEqual(self.calls.peak, 4)

    def test_max_parallel_limits_the_calls(self):
        async def main():
            async with AsyncVecEnv(4, self.calls.astart, self.calls.aact, max_parallel=2) as vec:
                await vec.reset()
                return await vec.step([self.meet(2)] * 4)

        self.assertEqual(run(main), [Step("met\n", 1.0, False, False, {})] * 4)
        self.assertEqual(self.calls.peak, 2)

    def test_one_failed_environment_does_not_stop_the_others(self):
        async def flow():
            async with AsyncVecEnv(3, self.calls.astart, self.calls.aact) as vec:
                await vec.reset()
                await (await AsyncSandbox.connect(vec.envs[1].sandbox.id)).kill()
                steps = await vec.step(["echo a", "echo b", "raise"])
                skipped = await vec.step(["echo c", "echo x", "echo x"])
                back = await vec.reset([1, 2])
                after = await vec.step(["echo d"] * 3)
                return steps, skipped, back, after

        steps, skipped, back, after = run(flow)
        self.assertEqual(steps[0], Step("a\n", 1.0, False, False, {}))
        for i, error in ((1, NotFound), (2, ValueError)):
            self.assertEqual(steps[i][:4], ("start\n", 0.0, False, True))
            self.assertIsInstance(steps[i].info["error"], error)
        self.assertEqual(skipped, [Step("c\n", 1.0, False, False, {}), None, None])
        self.assertEqual(back, [None, "start\n", "start\n"])
        self.assertEqual([s.observation for s in after], ["d\n"] * 3)
        self.assertEqual(self.live(), [])

    def test_a_cancel_during_a_step_leaves_no_sandbox_and_no_task(self):
        started = self.announcing()

        async def main():
            async with AsyncVecEnv(3, self.calls.astart, self.calls.aact) as vec:
                await vec.reset()
                task = asyncio.ensure_future(vec.step(["echo go > %s; sleep 30" % started.path] * 3))
                await asyncio.to_thread(self.announced, started, 3)
                task.cancel()
                with self.assertRaises(asyncio.CancelledError):
                    await task
            return [t for t in asyncio.all_tasks() if t is not asyncio.current_task()], await AsyncSandbox.list()

        self.assertEqual(run(main), ([], []))

    def test_an_error_in_the_block_leaves_nothing(self):
        async def main():
            with self.assertRaises(ZeroDivisionError):
                async with AsyncVecEnv(2, self.calls.astart, self.calls.aact) as vec:
                    await vec.reset()
                    1 / 0
            return await AsyncSandbox.list()

        self.assertEqual(run(main), [])

    def test_a_reset_that_fails_for_one(self):
        self.calls.failing_starts = 1

        async def main():
            async with AsyncVecEnv(2, self.calls.astart, self.calls.aact) as vec:
                with self.assertRaises(ResetFailed) as raised:
                    await vec.reset()
                (bad, _error), = raised.exception.errors.items()
                return bad, raised.exception.observations, await vec.reset([bad])

        bad, observations, again = run(main)
        self.assertEqual(observations[1 - bad], "start\n")
        self.assertEqual(again[bad], "start\n")


if __name__ == "__main__":
    unittest.main()
