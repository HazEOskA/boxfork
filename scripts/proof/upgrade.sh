#!/bin/sh
# Proves an upgrade from a daemon of 0.4.1 or earlier, which gives the
# container of a sandbox the name boxfork-<sandbox ID>, to this build, which
# gives it a random name, and a downgrade back. The earlier build makes
# sandboxes that run, that wait in a pool, that are suspended and paused, and
# one with a volume. This build then finds each one by the state file, gives
# each container a name without the ID of its sandbox, and each call works
# on it: a command, files, a snapshot, a fork, a reset, a wake, a terminal
# session, a port bridge and a kill. The pool makes its waiting sandbox
# again, as it does at each change of the build. The earlier build then
# starts again on what this build made, and finds each sandbox too. Last,
# the start of each build with containers of boxfork that no record has:
# this build removes none without its own mark, and the earlier build
# removes each one. Each check reads what a user sees; docker makes sure of
# the containers from the outside.
#
#   URL=http://127.0.0.1:7070 KEY=abx_... OLD='<command>' NEW='<command>' sh upgrade.sh
#
# OLD stops the daemon and starts one of the earlier build on the same data
# folder and the same Docker; NEW does the same for this build. BOXFORK is
# the boxfork command of this build. Run it as root on the machine of the
# daemon: it needs docker, curl, bash and python3. No container of boxfork
# may be there at the start. It leaves the daemon as NEW makes it. Exits 1
# if a check failed.
set -u
URL="${URL:-http://127.0.0.1:7070}"
KEY="${KEY:?give the API key as KEY}"
OLD="${OLD:?give the command that starts the daemon of the earlier build as OLD}"
NEW="${NEW:?give the command that starts the daemon of this build as NEW}"
BOXFORK="${BOXFORK:-boxfork}"
IMAGE="${IMAGE:-ubuntu:24.04}"
PY="${PY:-python3 -I}"
T="$(mktemp -d)"
FAILS=0
pfpid=""
cleanup() {
	[ -z "$pfpid" ] || kill "$pfpid" 2>/dev/null
	rm -rf "$T"
}
trap cleanup EXIT
pass() { echo "PASS  $*"; }
bad() { echo "FAIL  $*"; FAILS=$((FAILS + 1)); }
check() { what="$1"; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else bad "$what"; fi; }
same() { if [ "$2" = "$3" ]; then pass "$1"; else bad "$1: got [$2], want [$3]"; fi; }
has() { case "$2" in *"$3"*) pass "$1" ;; *) bad "$1: [$2] does not hold [$3]" ;; esac; }
lacks() { case "$2" in *"$3"*) bad "$1: [$2] holds [$3]" ;; *) pass "$1" ;; esac; }
until_true() { tenths="$1"; shift; k=0; while [ "$k" -lt "$tenths" ]; do "$@" >/dev/null 2>&1 && return 0; sleep 0.1; k=$((k + 1)); done; return 1; }

export BOXFORK_URL="$URL" BOXFORK_API_KEY="$KEY"
bx() { "$BOXFORK" "$@"; }
api() {
	if [ $# -ge 3 ]; then
		curl -sS -X "$1" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' -d "$3" "$URL$2"
	else
		curl -sS -X "$1" -H "Authorization: Bearer $KEY" "$URL$2"
	fi
}
j() { $PY -c "import json, sys
d = json.load(sys.stdin)
print($1)"; }
state() { api GET "/v1/sandboxes/$1" | j 'd.get("state")'; }
dk() { docker "$@" 2>&1; }
# cid <id>: the container with the label of the sandbox.
cid() { dk ps -aq --no-trunc --filter "label=boxfork.id=$1"; }
name() { dk inspect -f '{{.Name}}' "$1" | tr -d /; }
mark() { dk inspect -f '{{index .Config.Labels "boxfork.daemon"}}' "$1"; }
# all: every container with the label of boxfork, one ID a line, sorted.
all() { dk ps -aq --no-trunc --filter label=boxfork.managed=true | sort; }
restart() {
	sh -c "$1" >"$T/restart" 2>&1 || bad "the daemon did not start: $(tail -n 3 "$T/restart")"
	until_true 600 sh -c "curl -sfS -H 'Authorization: Bearer $KEY' '$URL/v1/info' >/dev/null" ||
		bad "the daemon does not answer after the start"
}
# A server for the port bridge. The image has perl-base, and no other
# server.
cat >"$T/srv.pl" <<'EOF'
use IO::Socket::INET;
my $s = IO::Socket::INET->new(LocalAddr => "0.0.0.0", LocalPort => $ARGV[0], Listen => 5, ReuseAddr => 1) or die "listen: $!";
while (my $c = $s->accept) { print $c "hello from $ARGV[1]\n"; close $c; }
EOF

echo "== start"
check "docker answers" docker version
same "no container of boxfork is there" "$(all)" ""
restart "$OLD"
docker pull -q "$IMAGE" >/dev/null 2>&1

echo "== 1. the earlier build makes the sandboxes"
api POST /v1/volumes '{"name":"upgrade-data"}' >/dev/null
a="$(api POST /v1/sandboxes '{"timeout_seconds":3600,"volumes":[{"name":"upgrade-data","path":"/data"}]}' | j 'd.get("id", "")')"
s="$(api POST /v1/sandboxes '{"timeout_seconds":3600,"suspend_after_seconds":10}' | j 'd.get("id", "")')"
p="$(api POST /v1/sandboxes '{"timeout_seconds":3600}' | j 'd.get("id", "")')"
pool="$(api POST /v1/pools '{"size":1,"memory_mb":768}' | j 'd.get("id", "")')"
check "it makes a sandbox with a volume, one that sleeps, one to pause and a pool" [ -n "$a" -a -n "$s" -a -n "$p" -a -n "$pool" ]
bx exec "$a" 'echo volume-file > /data/mark && echo root-file > /root/mark' >/dev/null
bx exec "$s" 'echo suspended-file > /root/mark' >/dev/null
bx exec "$p" 'echo paused-file > /root/mark' >/dev/null
api POST "/v1/sandboxes/$p/pause" >/dev/null
until_true 1200 sh -c "[ \"\$(curl -sS -H 'Authorization: Bearer $KEY' '$URL/v1/pools/$pool' | $PY -c 'import json,sys; print(json.load(sys.stdin)[\"ready\"])')\" = 1 ]" ||
	bad "the pool did not fill"
until_true 900 sh -c "[ \"\$(curl -sS -H 'Authorization: Bearer $KEY' '$URL/v1/sandboxes/$s' | $PY -c 'import json,sys; print(json.load(sys.stdin)[\"state\"])')\" = suspended ] && [ -z \"\$(docker ps -aq --filter label=boxfork.id=$s)\" ]" ||
	bad "the sandbox with an idle time was not suspended"
same "the states" "$(state "$a") $(state "$s") $(state "$p")" "running suspended paused"
same "docker: the earlier build names a container after its sandbox" "$(name "$(cid "$a")")" "boxfork-$a"
same "docker: and puts no mark of its daemon on it" "$(mark "$(cid "$a")")" ""
same "docker: three containers, the one of the pool with them" "$(all | wc -l | tr -d ' ')" 3
ca="$(cid "$a")"
cp="$(cid "$p")"
cw="$(all | grep -vx "$ca" | grep -vx "$cp")"
ready() { [ "$(api GET "/v1/pools/$pool" | j 'd["ready"]')" = 1 ]; }

echo "== 2. this build starts on them"
restart "$NEW"
same "docker: the sandboxes of clients keep their containers" "$(cid "$a") $(cid "$p")" "$ca $cp"
same "each sandbox is there, in its state" "$(state "$a") $(state "$s") $(state "$p")" "running suspended paused"
lacks "docker: the start gave those containers names without an ID" "$(name "$ca") $(name "$cp")" "sbx_"
has "control: a container on the network boxfork finds the sandbox by its new name" "$(dk run --rm --network boxfork "$IMAGE" getent hosts "$(name "$ca")")" "$(name "$ca")"
same "the name server of Docker no longer knows the name boxfork-<ID>" "$(dk run --rm --network boxfork "$IMAGE" sh -c "getent hosts boxfork-$a; echo status=\$?")" "status=2"
# A pool makes its waiting sandboxes again when the build of the daemon
# changes (setupOf in internal/sandbox/pool.go).
until_true 1200 sh -c "[ -z \"\$(docker ps -aq --no-trunc --filter id=$cw)\" ]"
same "docker: the waiting sandbox of the earlier build is gone" "$(dk ps -aq --no-trunc --filter "id=$cw")" ""
until_true 1200 ready
pooled="$(all | grep -vx "$ca" | grep -vx "$cp")"
check "the pool has a new waiting sandbox" ready
lacks "docker: its container has a name without an ID" "$(name "$pooled")" "sbx_"
same "a command in the sandbox with a volume reads its files" "$(bx exec "$a" 'cat /data/mark /root/mark')" "volume-file
root-file"
printf 'local-file\n' >"$T/in"
bx cp "$T/in" "$a:/root/in" >/dev/null && bx cp "$a:/root/in" "$T/out" >/dev/null
same "a file goes in and comes out" "$(cat "$T/out" 2>/dev/null)" "local-file"
same "a terminal session runs in it" "$(printf 'cat /root/mark\nexit 0\n' | bx shell "$a" 2>/dev/null | tr -d '\r' | grep -x root-file)" "root-file"
bx cp "$T/srv.pl" "$a:/tmp/srv.pl" >/dev/null
bx exec "$a" 'nohup perl /tmp/srv.pl 8000 upgraded >/tmp/srv.log 2>&1 &' >/dev/null
serving() { bx exec "$a" 'timeout 2 bash -c "exec 3<>/dev/tcp/127.0.0.1/8000 && head -n 1 <&3"' | grep -q upgraded; }
until_true 100 serving
bx port-forward "$a" 8000 >"$T/pf" 2>"$T/pf.err" &
pfpid=$!
until_true 600 test -s "$T/pf"
addr="$(head -n 1 "$T/pf" | tr -d ' \r')"
has "a port bridge reaches its server" "$(timeout 10 bash -c "exec 3<>/dev/tcp/${addr%:*}/${addr#*:} && head -n 1 <&3" 2>&1)" "hello from upgraded"
kill "$pfpid" 2>/dev/null
pfpid=""
snap="$(api POST "/v1/sandboxes/$a/snapshot" '{}' | j 'd.get("id", "")')"
check "a snapshot of it is made" [ -n "$snap" ]
f="$(api POST "/v1/sandboxes/$a/fork" '{}' | j 'd["sandboxes"][0]["id"]')"
same "a fork of it has its files" "$(bx exec "$f" 'cat /root/mark')" "root-file"
lacks "docker: the container of the fork has a name without an ID" "$(name "$(cid "$f")")" "sbx_"
bx kill "$f" >/dev/null
old_a="$(cid "$a")"
bx exec "$a" 'echo after > /root/mark' >/dev/null
api POST "/v1/sandboxes/$a/reset" "{\"snapshot\":\"$snap\"}" >/dev/null
same "a reset to the snapshot gives it the files of the snapshot" "$(bx exec "$a" 'cat /root/mark')" "root-file"
same "docker: the old container of the earlier build is gone" "$(dk ps -aq --no-trunc --filter "id=$old_a")" ""
lacks "docker: its new container has a name without an ID" "$(name "$(cid "$a")")" "sbx_"
check "docker: and the mark of this daemon" [ -n "$(mark "$(cid "$a")")" ]
same "boxfork info gives that mark" "$(bx info --json | j 'd.get("mark")')" "$(mark "$(cid "$a")")"
same "the suspended sandbox wakes for a command, with its files" "$(bx exec "$s" 'cat /root/mark')" "suspended-file"
lacks "docker: its new container has a name without an ID" "$(name "$(cid "$s")")" "sbx_"
api POST "/v1/sandboxes/$p/resume" >/dev/null
same "the paused sandbox resumes, with its files" "$(bx exec "$p" 'cat /root/mark')" "paused-file"
w="$(api POST /v1/sandboxes '{"memory_mb":768,"timeout_seconds":600}' | j 'd.get("id", "")')"
same "a create of the shape of the pool gets the container that waited in it" "$(cid "$w")" "$pooled"
same "and runs commands in it" "$(bx exec "$w" 'echo pooled')" "pooled"
nw="$(api POST /v1/sandboxes '{"timeout_seconds":3600}' | j 'd.get("id", "")')"
lacks "docker: a new sandbox has a container name without an ID" "$(name "$(cid "$nw")")" "sbx_"
bx kill "$w" >/dev/null
same "a kill removes the sandbox of the pool and its container" "$(cid "$w")" ""

echo "== 3. the earlier build starts again on what this build made"
api DELETE "/v1/pools/$pool" >/dev/null
until_true 300 sh -c "[ \"\$(docker ps -aq --filter label=boxfork.managed=true | wc -l)\" -eq 4 ]"
all >"$T/new"
restart "$OLD"
same "docker: the start removed no container" "$(all | tr '\n' ' ')" "$(tr '\n' ' ' <"$T/new")"
same "each sandbox runs commands in its container" "$(bx exec "$a" 'cat /root/mark') $(bx exec "$s" 'cat /root/mark') $(bx exec "$p" 'cat /root/mark') $(bx exec "$nw" 'echo new')" "root-file suspended-file paused-file new"
bx kill "$a" "$s" "$p" "$nw" >/dev/null
same "a kill removes each one and its container" "$(all)" ""

echo "== 4. a start with containers of boxfork that no record has"
restart "$NEW"
start() { dk run -d --name "$1" $2 "$IMAGE" sleep 600 >/dev/null; dk ps -aq --no-trunc --filter "name=^$1\$"; }
db="$(start boxfork-db '')"
other="$(start boxfork-another '--label boxfork.managed=true --label boxfork.id=sbx_another --label boxfork.daemon=another')"
earlier="$(start boxfork-sbx_earlier '--label boxfork.managed=true --label boxfork.id=sbx_earlier')"
restart "$NEW"
check "this build leaves a container with only a name of boxfork" [ -n "$(dk ps -q --filter "id=$db")" ]
check "it leaves a container with the mark of another daemon" [ -n "$(dk ps -q --filter "id=$other")" ]
check "it leaves a container of an earlier build that no record has" [ -n "$(dk ps -q --filter "id=$earlier")" ]
restart "$OLD"
check "the earlier build leaves the container with only a name of boxfork" [ -n "$(dk ps -q --filter "id=$db")" ]
same "it removes the two others, as a downgrade does" "$(dk ps -aq --filter "id=$other")$(dk ps -aq --filter "id=$earlier")" ""
dk rm -f "$db" >/dev/null
restart "$NEW"

echo "== end"
api DELETE "/v1/volumes/upgrade-data" >/dev/null
for snapid in $(api GET /v1/snapshots | j '" ".join(s["id"] for s in d["snapshots"])'); do api DELETE "/v1/snapshots/$snapid" >/dev/null; done
check "no sandbox is left" [ "$(api GET /v1/sandboxes | j 'len(d["sandboxes"])')" = 0 ]
same "no container of boxfork is left" "$(all)" ""
echo "== done, $FAILS failed"
[ "$FAILS" = 0 ] || exit 1
