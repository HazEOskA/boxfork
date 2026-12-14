#!/usr/bin/env python3
"""Check that each release of boxfork that a page or the code names exists or is planned.

    python3 scripts/version_check.py              # check
    python3 scripts/version_check.py --next 0.6.0  # change the planned release

CHANGELOG.md is the one source. A heading "## X.Y.Z - <date>" is a past
release. The line "These changes are planned for release X.Y.Z." under
"## Unreleased" names the next release. The check reads each Markdown file
that git tracks and the code that names a release, and finds a version in
the words that name a release of boxfork: "release 0.5.0", "a daemon of
0.5.0", "0.5.0 or later", "0.4.1 or earlier", and the constants of the
version from which a daemon keeps the name of a session. Each version
there must be a past release or the next one; else the check names the
file and the line, and exits 1.

With --next, the script writes the new version in place of the planned
one: in the line of CHANGELOG.md and in each place that the check reads.
A change of the plan is then one command.
"""
import re
import subprocess
import sys

CHANGELOG = "CHANGELOG.md"
PAST = re.compile(r"^## (\d+\.\d+\.\d+) - ", re.M)
PLAN = re.compile(r"^These changes are planned for release (\d+\.\d+\.\d+)\.$", re.M)
V = r"(0\.\d+\.\d+)"
WORDS = [
    re.compile(r"\breleases? (?:from )?v?" + V + r"\b"),
    re.compile(r"\b(?:daemons?|clients?|sessions?|SDK|kit|CLI|`boxfork mcp`|boxfork) of " + V + r"\b"),
    re.compile(r"\b" + V + r" or (?:later|earlier)\b"),
    re.compile(r"\bversion " + V + r" on this page\b"),
    re.compile(r"""\b(?:markSince|_MARK_SINCE|MARK_SINCE) = ["']""" + V + r"""["']"""),
]
# The code that names a release in its text: the three constants and their tests.
CODE = ["internal/mcp/*.go", "cmd/boxfork/*.go", "sdk/python/src/boxfork/*.py", "sdk/python/tests/*.py",
        "sdk/typescript/src/*.ts", "sdk/typescript/test/*.ts"]


def files():
    out = subprocess.run(["git", "ls-files", "*.md", "*.mdx", "site/public/llms.txt", *CODE],
                         stdout=subprocess.PIPE, text=True, check=True).stdout.split()
    return [f for f in out if f != CHANGELOG and not f.startswith("sdk/typescript/node_modules/")]


def releases():
    with open(CHANGELOG, encoding="utf-8") as f:
        text = f.read()
    plan = PLAN.findall(text)
    if len(plan) > 1:
        sys.exit(f"{CHANGELOG}: more than one line names the planned release")
    return set(PAST.findall(text)), (plan[0] if plan else None), text


def mentions(text):
    """(line number, version, start, end) for each release that the text names."""
    for rx in WORDS:
        for m in rx.finditer(text):
            yield text.count("\n", 0, m.start()) + 1, m.group(1), m.start(1), m.end(1)


def check():
    past, plan, _ = releases()
    bad = 0
    for path in files():
        try:
            with open(path, encoding="utf-8") as f:
                text = f.read()
        except FileNotFoundError:
            continue
        for line, version, _, _ in mentions(text):
            if version not in past and version != plan:
                print(f"{path}:{line}: release {version} is not a release in {CHANGELOG}, "
                      f"and the planned release is {plan or 'not named'}")
                bad += 1
    if bad:
        print(f"version_check: {bad} mention(s) of a release that does not exist. "
              f"To change the planned release, run: python3 scripts/version_check.py --next <version>")
    return 1 if bad else 0


def set_next(new):
    if not re.fullmatch(r"\d+\.\d+\.\d+", new):
        sys.exit("usage: scripts/version_check.py --next MAJOR.MINOR.PATCH")
    past, plan, text = releases()
    if not plan:
        sys.exit(f"{CHANGELOG} names no planned release under ## Unreleased")
    if new in past:
        sys.exit(f"{new} is a past release")
    with open(CHANGELOG, "w", encoding="utf-8") as f:
        f.write(PLAN.sub(f"These changes are planned for release {new}.", text))
    changed = 1
    for path in files():
        with open(path, encoding="utf-8") as f:
            text = f.read()
        spans = sorted((s, e) for _, v, s, e in mentions(text) if v == plan)
        for s, e in reversed(spans):
            text = text[:s] + new + text[e:]
        if spans:
            with open(path, "w", encoding="utf-8") as f:
                f.write(text)
            changed += 1
    print(f"version_check: the planned release is now {new}, in {changed} files")
    return 0


if __name__ == "__main__":
    if sys.argv[1:2] == ["--next"] and len(sys.argv) == 3:
        sys.exit(set_next(sys.argv[2]))
    if len(sys.argv) > 1:
        sys.exit(__doc__.split("\n\n")[1])
    sys.exit(check())
