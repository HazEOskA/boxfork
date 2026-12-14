"""The task of env_eval.py as a Gymnasium environment.

The adapter is the class below. Gymnasium is not a dependency of boxfork, and
the SDK does not import this file: install Gymnasium yourself.

    pip install gymnasium
    python3 gymnasium_env.py

The program runs the environment checker of Gymnasium on the adapter, then
one episode of each task, and says how many sandboxes are left.
"""

import string

import gymnasium as gym
from gymnasium import spaces
from gymnasium.utils.env_checker import check_env

import boxfork
from env_eval import IMAGE, OPS, TASKS, act, operator, policy, write_task


class BoxforkEnv(gym.Env):
    """A Gymnasium environment whose episodes run in boxfork sandboxes."""

    metadata = {"render_modes": []}

    def __init__(self, **options):
        self.observation_space = spaces.Text(max_length=4096, charset=string.printable)
        self.action_space = spaces.Discrete(len(OPS))
        self.task = TASKS[0]
        self.env = boxfork.Env(lambda sbx: write_task(sbx, *self.task), act, **options)

    def reset(self, *, seed=None, options=None):
        super().reset(seed=seed)
        self.task = TASKS[self.np_random.integers(len(TASKS))]  # the seed picks the task
        return self.env.reset(), {}

    def step(self, action):
        return tuple(self.env.step(OPS[int(action)]))  # a Step is the 5-tuple of Gymnasium

    def close(self):
        self.env.close()


def main():
    env = BoxforkEnv(image=IMAGE, timeout=900)
    try:
        check_env(env, skip_render_check=True)
        print("the environment checker of Gymnasium passed")
        passed = 0
        for seed in range(len(TASKS)):
            observation, _info = env.reset(seed=seed)
            tried = [operator(observation)]
            terminated = truncated = False
            while not (terminated or truncated):
                op = policy(tried)
                tried.append(op)
                observation, reward, terminated, truncated, _info = env.step(OPS.index(op))
            passed += terminated
        print("%d of %d episodes passed" % (passed, len(TASKS)))
    finally:
        env.close()
    print("sandboxes of the daemon left: %d" % len(boxfork.Sandbox.list()))


if __name__ == "__main__":
    main()
