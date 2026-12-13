"""Fail when the repository tracks a program that a build made.

A compiled program does not belong in the repository: it is large, a
reader cannot review it, and it holds the paths of the computer that
built it. This reads the first bytes of each tracked file and names each
one that is an ELF, Mach-O or PE program.

Run it from the root of the repository: python3 -I scripts/tree_check.py
"""
import subprocess
import sys

MAGIC = {
    b"\x7fELF": "ELF",
    b"\xcf\xfa\xed\xfe": "Mach-O",
    b"\xce\xfa\xed\xfe": "Mach-O",
    b"\xfe\xed\xfa\xcf": "Mach-O",
    b"\xfe\xed\xfa\xce": "Mach-O",
    b"\xca\xfe\xba\xbe": "Mach-O (universal)",
    b"MZ": "PE",
}


def kind(path):
    try:
        with open(path, "rb") as f:
            head = f.read(4)
    except OSError:
        return None  # a tracked file that is not in the working tree
    for magic, name in MAGIC.items():
        if head.startswith(magic):
            return name
    return None


def main():
    files = subprocess.run(["git", "ls-files", "-z"], check=True, capture_output=True).stdout.split(b"\0")
    found = [(p.decode(), k) for p in files if p for k in [kind(p)] if k]
    for path, name in found:
        print(f"{path}: a compiled program ({name}) is tracked. Remove it with 'git rm --cached' and add it to .gitignore.")
    if found:
        sys.exit(1)
    print(f"tree-check: {len([p for p in files if p])} tracked files, no compiled program")


if __name__ == "__main__":
    main()
