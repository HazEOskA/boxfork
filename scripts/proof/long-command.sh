#!/bin/sh
# Proves that a command that prints nothing for a long time runs to its end
# through each client, and runs one time. It needs no engine: it starts the
# test server, and the same server behind a control service, and runs one
# command of SECONDS seconds through each client and each mode at once.
#
#   make testserver build control && sh scripts/proof/long-command.sh
#   SECONDS_SILENT=1200 sh scripts/proof/long-command.sh
#
# The clients: the TypeScript SDK under Node and under Bun (run, run with a
# stream, the tool kit, runSteps), the Python SDK (sync and async, with and
# without a stream, the tool kit, run_steps), boxfork exec and boxfork mcp.
# Also the Python SDK and the CLI of the oldest and the newest release,
# 0.1.0 and 0.4.1, which the script builds from their tags: they ask for no
# empty line in a stream, and the stream that they get must stay as it was.
# The fetch of Node and of Bun stops a request after 300 seconds without a
# byte, so the default of 330 seconds is past that limit. The test server
# runs each command as a process of this machine, so the script reads the
# marker of each command here: one "start" and one "end".
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
SECS="${SECONDS_SILENT:-330}"
T="$(mktemp -d)"
FAILS=0
pass() { echo "PASS  $*"; }
bad() { echo "FAIL  $*"; FAILS=$((FAILS + 1)); }

for p in "$ROOT/bin/boxfork-testserver" "$ROOT/bin/boxfork" "$ROOT/bin/boxfork-control"; do
	[ -x "$p" ] || { echo "long-command.sh: $p is missing; run make testserver build control" >&2; exit 2; }
done
(cd "$ROOT/sdk/typescript" && { [ -d node_modules ] || bun install --frozen-lockfile >/dev/null; } &&
	./node_modules/.bin/tsc -p tsconfig.json --outDir "$T/sdk") || { echo "long-command.sh: the TypeScript SDK did not build" >&2; exit 2; }
OLD="v0.1.0 v0.4.1"
for t in $OLD; do
	mkdir -p "$T/$t"
	{ git -C "$ROOT" archive "$t" | tar -x -C "$T/$t"; } 2>/dev/null && (cd "$T/$t" && make build >/dev/null 2>&1) ||
		{ echo "long-command.sh: the release $t did not build; run git fetch --tags" >&2; exit 2; }
done

mkfifo "$T/direct.in" "$T/control.in"
"$ROOT/bin/boxfork-testserver" --gpus 0 <"$T/direct.in" >"$T/direct.out" 2>"$T/direct.err" &
exec 3>"$T/direct.in"
python3 "$ROOT/scripts/proof/behind-control" --gpus 0 <"$T/control.in" >"$T/control.out" 2>"$T/control.err" &
exec 4>"$T/control.in"
stop() { exec 3>&- 4>&-; wait; }
trap stop EXIT
for f in direct control; do
	i=0
	until [ -s "$T/$f.out" ] || [ $i -gt 300 ]; do sleep 0.1; i=$((i + 1)); done
done
field() { python3 -c "import json,sys; d=json.load(open(sys.argv[1])); print(d.get(sys.argv[2]) or open(d['key_file']).read().strip())" "$1" "$2"; }

# cli <boxfork> <name>: one command through boxfork exec of that build.
cli() {
	(
		id=$("$1" create --timeout "$((SECS + 300))s")
		t0=$(date +%s)
		if "$1" exec "$id" "echo start >> $T/$label/$2; sleep $SECS; echo end >> $T/$label/$2" >/dev/null 2>"$T/$label/$2.err"; then
			echo "{\"at\": $(($(date +%s) - t0)), \"result\": 0}"
		else
			echo "{\"at\": $(($(date +%s) - t0)), \"error\": \"$(tr -d '"\n' <"$T/$label/$2.err")\"}"
		fi
		"$1" rm "$id" >/dev/null 2>&1
	) >"$T/$label/$2.json" &
}

# each <label>: runs every client against the server of that label, at once.
each() {
	label="$1"
	BOXFORK_URL="$(field "$T/$label.out" url)"
	BOXFORK_API_KEY="$(field "$T/$label.out" key)"
	export BOXFORK_URL BOXFORK_API_KEY
	mkdir -p "$T/$label"
	for mode in run stream tool steps; do
		node "$ROOT/scripts/proof/long_command_client.mjs" "$T/sdk/index.js" $mode "$SECS" "$T/$label/node-$mode" >"$T/$label/node-$mode.json" 2>&1 &
		bun "$ROOT/scripts/proof/long_command_client.mjs" "$ROOT/sdk/typescript/src/index.ts" $mode "$SECS" "$T/$label/bun-$mode" >"$T/$label/bun-$mode.json" 2>&1 &
	done
	for mode in run stream arun astream tool steps mcp; do
		PYTHONPATH="$ROOT/sdk/python/src" python3 "$ROOT/scripts/proof/long_command_client.py" $mode "$SECS" "$T/$label/python-$mode" "$ROOT/bin/boxfork" \
			>"$T/$label/python-$mode.json" 2>&1 &
	done
	cli "$ROOT/bin/boxfork" cli-exec
	for t in $OLD; do
		for mode in run stream arun astream; do
			PYTHONPATH="$T/$t/sdk/python/src" python3 "$ROOT/scripts/proof/long_command_client.py" $mode "$SECS" "$T/$label/python-$t-$mode" \
				>"$T/$label/python-$t-$mode.json" 2>&1 &
		done
		cli "$T/$t/bin/boxfork" "cli-$t-exec"
	done
}
each direct
each control
# The two servers run until the end, so wait for the 52 outcomes, and at
# most 300 seconds past the command.
deadline=$(($(date +%s) + SECS + 300))
while [ "$(find "$T/direct" "$T/control" -name '*.json' -size +0 | wc -l)" -lt 52 ] && [ "$(date +%s)" -lt $deadline ]; do sleep 5; done

for f in "$T"/direct/*.json "$T"/control/*.json; do
	what="$(basename "$(dirname "$f")") $(basename "$f" .json)"
	marker="${f%.json}"
	starts=$(grep -c start "$marker" 2>/dev/null)
	ends=$(grep -c end "$marker" 2>/dev/null)
	if grep -q '"result": *0' "$f" && [ "$starts" = 1 ] && [ "$ends" = 1 ]; then
		pass "$what: the command ran one time to its end, $(sed -n 's/.*"at": *\([0-9]*\).*/\1/p' "$f") s"
	else
		bad "$what: $(cat "$f"), $starts start and $ends end"
	fi
done
echo "$FAILS failures"
[ "$FAILS" = 0 ]
