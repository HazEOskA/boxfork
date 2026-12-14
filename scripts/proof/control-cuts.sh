#!/bin/sh
# Proves, through a control service, that each cut of a port bridge and of
# a terminal session is a cut that the client sees, and that nothing of
# the session is left after it. For each of five cuts it opens a bridge of
# the Python SDK and a session of the CLI in one sandbox, with bytes on
# their way in each direction, and then cuts:
#
#   sandbox  the sandbox is killed;
#   daemon   the daemon or the API service of the cluster is killed with
#            SIGKILL (KILL_DAEMON), and starts again;
#   join     the join connections alone break (CUT_JOIN): both processes
#            run on;
#   control  the control service is killed with SIGKILL (KILL_CONTROL),
#            and starts again;
#   stop     the control service stops with SIGTERM (STOP_CONTROL), and
#            starts again.
#
# Each time the client of the bridge must read a cut and never a clean end
# with bytes missing, and the CLI must exit with an error that says that
# the session ended before the program. Then nothing may be left: no
# session that the control service carries (GET /v1/clusters), no
# connection of a client of the control service (CONTROL_CONNS), no tunnel
# of a session of the daemon or the API service (DAEMON_CONNS), and no
# helper and no program of the session in the sandbox.
#
#   URL=http://127.0.0.1:7080 KEY=... CLUSTER=dind KILL_DAEMON=... \
#     KILL_CONTROL=... STOP_CONTROL=... CUT_JOIN=... \
#     CONTROL_CONNS='ss -tn state established "sport = :7080"' \
#     DAEMON_CONNS='ss -tn state established "dport = :7080"' sh control-cuts.sh
#
# URL and KEY are those of the control service. CLUSTER is the name of the
# cluster of the sandboxes in it. PLATFORM and NS are as in ports.sh. Each
# command of a cut waits until the cluster is joined again. A cut whose
# command is not given is skipped and said. Needs the boxfork command,
# python3 and curl. Exits 1 if a check failed.
#
# Each cut is a kill or a reset, which a client sees at once. So a round
# whose clients see no cut in CUT_BOUND seconds (60) fails there, and its
# clients are ended. A cut of the daemon, of the join or of the control
# service must also close each connection between the daemon and the
# control service that was open before it (DAEMON_CONNS): a command that
# cut nothing fails at once. A rule of a firewall that rejects the packets
# of both directions is such a command: each direction drops the resets of
# the other, and the connections carry on after the rule goes.
set -u
URL="${URL:-http://127.0.0.1:7080}"
KEY="${KEY:?give the API key of the control service as KEY}"
CLUSTER="${CLUSTER:?give the name of the cluster in the control service as CLUSTER}"
PLATFORM="${PLATFORM:-docker}"
NS="${NS:-boxfork}"
IMAGE="${IMAGE:-python:3.12-slim}"
BOXFORK="${BOXFORK:-boxfork}"
CUT_BOUND="${CUT_BOUND:-60}"
HERE="$(cd "$(dirname "$0")" && pwd)"
PY="${PY:-python3 -I}"
T="$(mktemp -d)"
FAILS=0
pass() { echo "PASS  $*"; }
bad() { echo "FAIL  $*"; FAILS=$((FAILS + 1)); }
check() { what="$1"; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else bad "$what"; fi; }
same() { if [ "$2" = "$3" ]; then pass "$1"; else bad "$1: got [$2], want [$3]"; fi; }
has() { case "$2" in *"$3"*) pass "$1" ;; *) bad "$1: [$2] does not hold [$3]" ;; esac; }

export BOXFORK_URL="$URL" BOXFORK_API_KEY="$KEY"
# authed runs curl with the API key in a header that curl reads from its
# standard input, and not from its command line, so that no list of
# processes shows the key.
authed() { printf 'header = "Authorization: Bearer %s"\n' "$KEY" | curl -K - "$@"; }
bx() { "$BOXFORK" "$@"; }
until_true() { n="$1"; shift; k=0; while [ "$k" -lt "$n" ]; do "$@" >/dev/null 2>&1 && return 0; sleep 0.1; k=$((k + 1)); done; return 1; }
cid() {
	if [ "$PLATFORM" = kubernetes ]; then
		kubectl -n "$NS" get sandboxes -o jsonpath='{range .items[*]}{.status.podName}{" "}{.spec.labels.boxfork\.id}{"\n"}{end}' |
			awk -v id="$1" '$2 == id && $1 != "" { print $1 }'
	else
		docker ps -aq --no-trunc --filter "label=boxfork.id=$1"
	fi
}
inside() {
	where="$1"
	shift
	if [ "$PLATFORM" = kubernetes ]; then
		kubectl -n "$NS" exec "$where" -c sandbox -- "$@"
	else
		docker exec "$where" "$@"
	fi
}
# procs_of <container>: the command lines of the processes of the sandbox.
# It reads /proc with the python3 of the image, which has no ps; a sandbox
# that does not answer is a failure, and never a list without the session.
procs_of() {
	out="$(inside "$1" python3 -c 'import os
for p in os.listdir("/proc"):
    if p.isdigit() and int(p) != os.getpid():
        try:
            print(open("/proc/%s/cmdline" % p, "rb").read().replace(b"\0", b" ").decode())
        except OSError:
            pass' 2>/dev/null)" && [ -n "$out" ] && printf '%s\n' "$out"
}
# none_left <container>: true when the sandbox answered, and no helper and
# no program of a session runs in it.
none_left() { list="$(procs_of "$1")" && ! printf '%s\n' "$list" | grep -q -e 'guest bridge' -e 'guest session' -e 'cat /dev/zero'; }
# sessions: what GET /v1/clusters says that the control service carries to
# the cluster.
sessions() {
	authed -fsS "$URL/v1/clusters" | $PY -c 'import json, sys
for c in json.load(sys.stdin)["clusters"]:
    if c["name"] == sys.argv[1]:
        print(c["sessions"])' "$CLUSTER"
}
no_sessions() { [ "$(sessions)" = 0 ]; }
count() { [ -n "$1" ] && sh -c "$1" 2>/dev/null | tail -n +2 | wc -l | tr -d ' '; }
# at_rest <command>: the count of connections while the cluster is at
# rest: joined with its idle tunnels, and the same count in each read for 3
# seconds. A count read while an idle tunnel that a call took is made again
# is one short, and each count at rest after it then reads as a leftover.
at_rest() {
	tries=0
	while [ "$tries" -lt 20 ]; do
		tries=$((tries + 1))
		until_true 600 joined || return 1
		first="$(count "$1")"
		[ -n "$first" ] || return 1
		same=0
		while [ "$same" -lt 6 ] && [ "$(count "$1")" = "$first" ]; do
			same=$((same + 1))
			sleep 0.5
		done
		if [ "$same" -ge 6 ]; then
			echo "$first"
			return 0
		fi
	done
	return 1
}
# links: the connections between the daemon and the control service, each
# by its two addresses, in order.
links() { sh -c "$DAEMON_CONNS" 2>/dev/null | tail -n +2 | awk '{ print $(NF-1), $NF }' | sort; }
# links_kept <file>: how many of the connections in the file are open now.
links_kept() { links >"$T/links.now"; comm -12 "$1" "$T/links.now" | grep -c .; }
links_gone() { [ "$(links_kept "$1")" = 0 ]; }
# alive <pid>...: true while one of the processes runs.
alive() { for p in "$@"; do kill -0 "$p" 2>/dev/null && return 0; done; return 1; }
# rested_at_most <command> <n>: the count at rest is at most n. A session
# that left a connection open holds it at rest too, so this fails for it.
rested_at_most() { n="$(at_rest "$1")" && [ "$n" -le "$2" ]; }
joined() {
	authed -fsS "$URL/v1/clusters" | $PY -c 'import json, sys
for c in json.load(sys.stdin)["clusters"]:
    if c["name"] == sys.argv[1] and c["connected"] and c["tunnels"] >= 4:
        sys.exit(0)
sys.exit(1)' "$CLUSTER"
}

echo "== start"
check "the cluster $CLUSTER is joined to the control service at $URL" until_true 600 joined
sb="$(bx create --image "$IMAGE" --timeout 30m)"
check "create prints an id" [ -n "$sb" ]
if $PY "$HERE/ports_sdk.py" serve "$sb" 8000 >"$T/serve" 2>&1; then
	pass "the servers of the checks answer in the sandbox"
else
	bad "the servers of the checks: $(tail -n 3 "$T/serve")"
	exit 1
fi
c="$(cid "$sb")"
check "the sandbox has a container, or a pod on Kubernetes" [ -n "$c" ]
check "and no session runs in it yet" until_true 300 none_left "$c"
# Before any session: what each count is with idle tunnels alone, at rest.
ctl_before="$(at_rest "${CONTROL_CONNS:-}")"
daemon_before="$(at_rest "${DAEMON_CONNS:-}")"
[ -n "${CONTROL_CONNS:-}" ] && echo "      the control service holds $ctl_before connections with no session open"
[ -n "${DAEMON_CONNS:-}" ] && echo "      the daemon holds $daemon_before connections to the control service with no session open"

# one_cut <name> <command>: one bridge and one session with bytes in each
# direction, the command, and then the checks.
one_cut() {
	name="$1"
	cmd="$2"
	echo "== $name"
	if [ -z "$cmd" ]; then
		echo "SKIP  the cut $name: its command is not given"
		return
	fi
	# The sandbox of the cut: the one of all cuts, or one of its own that
	# the cut kills.
	box="$sb"
	bc="$c"
	if [ "$name" = sandbox ]; then
		box="$(bx create --image "$IMAGE" --timeout 30m)"
		$PY "$HERE/ports_sdk.py" serve "$box" 8000 >/dev/null 2>&1 || bad "the servers of the cut $name did not start"
		bc="$(cid "$box")"
		cmd="$BOXFORK kill $box"
	fi
	rm -f "$T/flowing" "$T/shell.err"
	$PY "$HERE/ports_sdk.py" twoway "$box" 8005 "$T/flowing" >"$T/twoway" 2>"$T/twoway.err" &
	bridge=$!
	# The command itself and not the function bx, so that $! is the CLI.
	"$BOXFORK" shell "$box" -- /bin/sh -c 'cat >/dev/null & exec cat /dev/zero' </dev/zero >/dev/null 2>"$T/shell.err" &
	shell=$!
	until_true 600 test -f "$T/flowing" || bad "$name: the bytes of the bridge did not flow in each direction"
	until_true 300 has_cat "$bc" || bad "$name: the program of the session did not start"
	sleep 1
	[ -n "${DAEMON_CONNS:-}" ] && links >"$T/links.before"
	began="$(date +%s)"
	sh -c "$cmd" >"$T/cmd" 2>&1 || bad "$name: the cut failed: $(tail -n 3 "$T/cmd")"
	if [ "$name" != sandbox ] && [ -n "${DAEMON_CONNS:-}" ]; then
		n="$(grep -c . "$T/links.before")"
		if until_true 50 links_gone "$T/links.before"; then
			pass "$name: the cut closed each of the $n connections between the daemon and the control service"
		else
			bad "$name: the cut did nothing to $(links_kept "$T/links.before") of the $n connections between the daemon and the control service; they are open 5s after it"
		fi
	fi
	k=0
	while alive "$bridge" "$shell" && [ "$k" -lt $((CUT_BOUND * 10)) ]; do
		sleep 0.1
		k=$((k + 1))
	done
	if alive "$bridge" "$shell"; then
		bad "$name: no cut reached the clients ${CUT_BOUND}s after the cut; they are ended now"
		kill -9 "$bridge" "$shell" 2>/dev/null
	else
		echo "      the clients saw the cut $(($(date +%s) - began))s after it began"
	fi
	wait "$bridge"
	wait "$shell"
	status=$?
	end="$(sed -n 's/^end=//p' "$T/twoway")"
	same "$name: the client of the bridge reads a cut ($(sed -n 's/^got=//p' "$T/twoway") bytes in, $(sed -n 's/^sent=//p' "$T/twoway") out)" "$end" "a cut"
	check "$name: the session of the CLI ends with an error (status $status)" test "$status" != 0
	has "$name: and the CLI says that the session ended before the program" "$(cat "$T/shell.err")" "ended before the program"
	echo "      the CLI said: $(tail -n 1 "$T/shell.err" | cut -c 1-240)"
	check "$name: the cluster is joined to the control service again" until_true 1800 joined
	check "$name: the control service carries no session of the cluster" until_true 600 no_sessions
	if [ -n "${CONTROL_CONNS:-}" ]; then
		check "$name: the control service holds no connection of the session ($ctl_before at rest before it)" until_true 20 rested_at_most "$CONTROL_CONNS" "$ctl_before"
	fi
	if [ -n "${DAEMON_CONNS:-}" ]; then
		check "$name: the daemon holds no tunnel of the session ($daemon_before at rest before it)" until_true 20 rested_at_most "$DAEMON_CONNS" "$daemon_before"
	fi
	if [ "$name" != sandbox ]; then
		check "$name: no helper and no program of the session is left in the sandbox" until_true 900 none_left "$bc"
	fi
}
has_cat() { procs_of "$1" | grep -q 'cat /dev/zero'; }

one_cut sandbox "kill"
one_cut daemon "${KILL_DAEMON:-}"
one_cut join "${CUT_JOIN:-}"
one_cut control "${KILL_CONTROL:-}"
one_cut stop "${STOP_CONTROL:-}"
if [ -n "${STOP_CONTROL:-}" ]; then
	has "stop: and the CLI gives the reason of the control service" "$(cat "$T/shell.err")" "the control service stopped"
fi

echo "== end"
bx kill "$sb" >/dev/null 2>&1
rm -rf "$T"
echo "== done, $FAILS failed"
[ "$FAILS" = 0 ] || exit 1
