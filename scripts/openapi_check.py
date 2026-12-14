#!/usr/bin/env python3
"""Check that the OpenAPI file and the reference page of the HTTP API agree.

    python3 scripts/openapi_check.py OPENAPI.json PAGE.md

The table under "## Routes" of the page must name the routes of the file, and
no other. The table under "## Errors" must give the codes of x-boxfork-codes
of the file, each with the same statuses, and no other code: a row whose
meaning starts with "Only from a control service" is not a code of the daemon,
and the file does not give it. Each link of the file to a section of the
reference page must go to a heading of the page.

The file comes from the code (internal/api/openapi_test.go), so a difference
is a change of the API that the page does not tell yet, or a page that tells
a thing that the daemon does not do.
"""
import json
import re
import sys

PAGE_URL = "https://boxfork.dev/reference/http-api/"
CONTROL_ONLY = "Only from a control service"


def slug(heading):
    """The anchor that GitHub and the site give a heading."""
    text = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", heading)
    text = re.sub(r"[`*_]", "", text).strip().lower()
    text = re.sub(r"[^\w\- ]", "", text)
    return text.replace(" ", "-")


def section(lines, title):
    """The lines under a heading of level 2, up to the next one."""
    out, inside = [], False
    for line in lines:
        if line.startswith("## "):
            inside = line[3:].strip() == title
            continue
        if inside:
            out.append(line)
    if not out:
        raise SystemExit("the page has no section \"## %s\"" % title)
    return out


def rows(lines):
    """The cells of each row of the tables in the lines, without the head."""
    for line in lines:
        if not line.startswith("|") or re.match(r"^\|[-| ]+\|$", line):
            continue
        cells = [c.strip() for c in line.strip().strip("|").split("|")]
        if cells and cells[0] not in ("Method and path", "Code"):
            yield cells


def page_facts(text):
    lines = text.splitlines()
    routes = set()
    for cells in rows(section(lines, "Routes")):
        m = re.fullmatch(r"`([A-Z]+) (/\S+)`", cells[0])
        if not m:
            raise SystemExit("the table Routes has a row that is not a route: %s" % cells[0])
        routes.add((m.group(1), m.group(2)))
    codes = set()
    for cells in rows(section(lines, "Errors")):
        m = re.fullmatch(r"`([a-z_]+)`", cells[0])
        if not m or not cells[1].isdigit():
            continue
        if cells[2].startswith(CONTROL_ONLY):
            continue
        codes.add((m.group(1), int(cells[1])))
    anchors, seen = set(), {}
    fence = False
    for line in lines:
        if re.match(r"^\s*(```|~~~)", line):
            fence = not fence
        m = None if fence else re.match(r"^#{1,6}\s+(.*?)\s*#*\s*$", line)
        if m:
            s = slug(m.group(1))
            k = seen.get(s, 0)
            seen[s] = k + 1
            anchors.add(s if k == 0 else "%s-%d" % (s, k))
    return routes, codes, anchors


def file_facts(doc):
    routes = {(m.upper(), path) for path, item in doc["paths"].items() for m in item}
    xcodes = doc["components"]["schemas"]["ErrorCode"]["x-boxfork-codes"]
    codes = {(code, status) for code, statuses in xcodes.items() for status in statuses}
    links = set(re.findall(re.escape(PAGE_URL) + r"#([\w-]+)", json.dumps(doc)))
    return routes, codes, links


def compare(what, file_set, page_set, show):
    problems = []
    for item in sorted(file_set - page_set):
        problems.append("%s %s is in the OpenAPI file and not on the page" % (what, show(item)))
    for item in sorted(page_set - file_set):
        problems.append("%s %s is on the page and not in the OpenAPI file" % (what, show(item)))
    return problems


def main(argv):
    if len(argv) != 2:
        print(__doc__.strip())
        return 2
    with open(argv[0], encoding="utf-8") as f:
        doc = json.load(f)
    with open(argv[1], encoding="utf-8") as f:
        page = f.read()
    f_routes, f_codes, links = file_facts(doc)
    p_routes, p_codes, anchors = page_facts(page)
    problems = compare("the route", f_routes, p_routes, lambda r: "%s %s" % r)
    problems += compare("the error code", f_codes, p_codes, lambda c: "%s with status %d" % c)
    for link in sorted(links - anchors):
        problems.append("the OpenAPI file links to #%s, which is not a heading of the page" % link)
    for p in problems:
        print("%s: %s" % (argv[1], p))
    if problems:
        print("%d difference(s) between %s and %s" % (len(problems), argv[0], argv[1]))
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
