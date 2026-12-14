"""Evaluate a policy on many environments at the same time, each one a sandbox.

Each episode is one task: a small Python program with a wrong operator, and a
test for it. An action is an operator to put in the program. The step runs
the test in the sandbox: the reward is 1.0 when it passes, and that ends the
episode. The policy here tries the operators in a fixed order, so the example
needs no model. After 3 wrong tries, the step truncates the episode.

    python3 env_eval.py --envs 32 --rounds 2

Each round resets all the environments at the same time and runs one episode
in each. The example prints the time of each reset, the steps a second, how
many tasks passed, and how many sandboxes of the daemon are left at the end.
With --pool it first fills a pool of the image, so each create of a reset
takes a waiting sandbox.
"""

import argparse
import collections
import itertools
import signal
import threading
import time

from boxfork import Pool, Sandbox, Step, VecEnv

IMAGE = "python:3.12-slim"
OPS = ["+", "-", "*", "//"]
PROGRAM = "def calc(a, b):\n    return a {op} b\n"
TEST = "from calc import calc\nassert calc(7, 2) == {want}, 'calc(7, 2) gave %r' % calc(7, 2)\nprint('pass')\n"
GIVE_UP = 3


#: Each task: the operator that the test wants, and a wrong one that the
#: program starts with.
TASKS = list(itertools.permutations(OPS, 2))
_tasks, _lock = itertools.cycle(TASKS), threading.Lock()
#: The tries of each sandbox. Each episode has a new sandbox, so the count
#: starts again for each episode.
_tries = collections.Counter()


def write_task(sbx, right, wrong):
    """Put a task in a sandbox. The observation is the program."""
    program = PROGRAM.format(op=wrong)
    sbx.files.write("/work/calc.py", program)
    sbx.files.write("/work/test_calc.py", TEST.format(want=eval("7 %s 2" % right)))
    return program


def start(sbx):
    """A fresh sandbox gets the next task."""
    with _lock:
        right, wrong = next(_tasks)
    return write_task(sbx, right, wrong)


def act(sbx, op):
    """Put the operator in the program and run the test."""
    _tries[sbx.id] += 1
    program = PROGRAM.format(op=op)
    sbx.files.write("/work/calc.py", program)
    r = sbx.run("python3 -B test_calc.py", cwd="/work", timeout=60)  # -B: no stale bytecode
    passed = r.exit_code == 0
    return Step(program if passed else program + r.stderr[-200:], 1.0 if passed else 0.0,
                terminated=passed, truncated=not passed and _tries[sbx.id] == GIVE_UP)


def operator(program):
    """The operator of a program: the third word of its second line."""
    return program.splitlines()[1].split()[2]


def policy(tried):
    """The next operator to try: the first one that the policy did not try.
    ``tried`` starts with the operator that the program had at the start."""
    return next(op for op in OPS if op not in tried)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--envs", type=int, default=32)
    parser.add_argument("--rounds", type=int, default=2)
    parser.add_argument("--max-parallel", type=int, default=None)
    parser.add_argument("--pool", action="store_true", help="fill a pool of the image first")
    args = parser.parse_args()
    # A stop from a scheduler (SIGTERM) then closes the environments as Ctrl-C does.
    signal.signal(signal.SIGTERM, signal.default_int_handler)

    pool = Pool.create(IMAGE, size=args.envs).wait(timeout=600) if args.pool else None
    passed = steps = 0
    step_time = 0.0
    try:
        with VecEnv(args.envs, start, act, max_parallel=args.max_parallel, image=IMAGE, timeout=900) as vec:
            for rnd in range(args.rounds):
                t = time.perf_counter()
                observations = vec.reset()
                print("round %d: the reset of %d environments took %.2f s" % (rnd + 1, args.envs, time.perf_counter() - t))
                tried = [[operator(observation)] for observation in observations]
                while any(env.running for env in vec.envs):
                    actions = [policy(tried[i]) if env.running else None for i, env in enumerate(vec.envs)]
                    t = time.perf_counter()
                    results = vec.step(actions)
                    step_time += time.perf_counter() - t
                    for i, step in enumerate(results):
                        if step is None:
                            continue
                        steps += 1
                        tried[i].append(actions[i])
                        passed += step.terminated
                        if "error" in step.info:
                            print("environment %d failed: %r" % (i, step.info["error"]))
    finally:
        if pool is not None:
            pool.delete()
    print("%d of %d tasks passed, in %d steps" % (passed, args.envs * args.rounds, steps))
    print("%.1f steps a second, %d environments at the same time" % (steps / step_time, args.envs))
    print("sandboxes of the daemon left: %d" % len(Sandbox.list()))


if __name__ == "__main__":
    main()
