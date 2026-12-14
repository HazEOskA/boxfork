"""Fail when the plugin for Claude Code does not load the skill of the
repository, or holds more than the docs say.

The plugin has no copy of the skill. Its marketplace entry points at the
folder of skills/boxfork/SKILL.md, and Claude Code loads a SKILL.md at the
root of a plugin as its one skill. That holds only while the folder has no
skills/ folder and the manifest has no "skills" key: with either, Claude
Code loads those skills and not the root SKILL.md. The MCP server of the
plugin is "boxfork mcp" from the PATH, with no flag and no environment of
its own, as docs/reference/mcp-and-tools.md says: the address and the key
come from the environment of the person, and each window of the agent is a
session of its own. sdk/python/tests/test_version.py checks the version of
the plugin with the other files that scripts/set_version.sh sets.

Run it from the root of the repository: python3 -I scripts/plugin_check.py
"""
import json
import os
import re
import sys

MARKETPLACE = ".claude-plugin/marketplace.json"
SKILL = "skills/boxfork/SKILL.md"
SERVER = {"command": "boxfork", "args": ["mcp"]}


def load(path, problems):
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except (OSError, ValueError) as e:
        problems.append(f"{path}: cannot be read as JSON: {e}")
        return None


def check():
    problems = []
    market = load(MARKETPLACE, problems)
    if market is None:
        return problems
    entries = [p for p in market.get("plugins", []) if isinstance(p, dict)]
    if not isinstance(market.get("owner"), dict) or not market["owner"].get("name"):
        problems.append(f"{MARKETPLACE}: the marketplace needs owner.name.")
    if len(entries) != 1:
        return problems + [f"{MARKETPLACE}: the marketplace must have one plugin, not {len(entries)}."]
    entry = entries[0]
    source = entry.get("source")
    folder = os.path.dirname(SKILL)
    if not isinstance(source, str) or not source.startswith("./") or os.path.normpath(source) != folder:
        return problems + [
            f"{MARKETPLACE}: the plugin {entry.get('name')!r} has the source {source!r}. "
            f"Give it \"./{folder}\": the plugin is the folder of {SKILL}, so that it has no copy of the skill."
        ]

    manifest_path = os.path.join(folder, ".claude-plugin", "plugin.json")
    manifest = load(manifest_path, problems)
    if manifest is not None:
        if manifest.get("name") != entry.get("name"):
            problems.append(
                f"{manifest_path}: the name {manifest.get('name')!r} is not the name of the marketplace entry, "
                f"{entry.get('name')!r}. The install command uses the entry name, and Claude Code puts the tools under the manifest name: keep them the same."
            )
        if "skills" in manifest:
            problems.append(f"{manifest_path}: remove \"skills\". With it, Claude Code does not load {SKILL} as the skill of the plugin.")
        for key in ("mcpServers", "userConfig"):
            if key in manifest:
                problems.append(f"{manifest_path}: remove {key!r}. The MCP server of the plugin is in {folder}/.mcp.json, and it takes its settings from the environment.")

    for root, dirs, files in os.walk(folder):
        dirs.sort()
        for name in sorted(files):
            path = os.path.join(root, name)
            if name == "SKILL.md" and path != SKILL:
                problems.append(f"{path}: a second skill in the plugin. The plugin loads {SKILL} only; remove the copy.")
        if root == folder and "skills" in dirs:
            problems.append(f"{folder}/skills: remove this folder. With it, Claude Code does not load {SKILL} as the skill of the plugin.")

    try:
        with open(SKILL, encoding="utf-8") as f:
            head = f.read().split("\n---\n", 1)[0]
    except OSError as e:
        problems.append(f"{SKILL}: {e}")
    else:
        if not head.startswith("---\n") or not re.search(r"(?m)^name: \S+$", head):
            problems.append(f"{SKILL}: the front matter needs a name. Without it, a plugin that is installed names the skill after the folder of its copy.")

    mcp_path = os.path.join(folder, ".mcp.json")
    mcp = load(mcp_path, problems)
    if mcp is not None:
        servers = mcp.get("mcpServers")
        if not isinstance(servers, dict) or list(servers) != ["boxfork"]:
            problems.append(f"{mcp_path}: it must declare one MCP server, \"boxfork\".")
        elif servers["boxfork"] != SERVER:
            problems.append(
                f"{mcp_path}: the server \"boxfork\" is {json.dumps(servers['boxfork'])}, not {json.dumps(SERVER)}. "
                "The plugin starts boxfork mcp from the PATH with no flag and no env: an API key in a file of the plugin, "
                "a --session that two windows share, or --all-sandboxes would go to each person who installs it."
            )
    return problems


def main():
    problems = check()
    for p in problems:
        print(p)
    if problems:
        print(f"{len(problems)} problem(s) in the plugin for Claude Code.")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
