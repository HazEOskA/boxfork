#!/bin/sh
# Proves an upgrade from a daemon of 0.4.1 or earlier, which gives the
# container of a sandbox the name boxfork-<sandbox ID> and puts no mark on a
# volume, to this build, which gives a container a random name and a new
# volume the label of the mark of its daemon, and a downgrade back. The earlier build makes
# sandboxes that run, that wait in a pool, that are suspended and paused,
# and volumes with data: in a sandbox that runs, in a suspended one, in
# --volume, in a sandbox from a snapshot, and one that no sandbox uses. This
# build then finds each sandbox by the state file, gives each container a
# name without the ID of its sandbox, and each call works on it: a command,
# files, a snapshot, a fork, a reset, a wake, a terminal session, a port
# bridge and a kill. It lists each volume of the earlier build, under its
# name, with the same data, with no flag, and each call works on it.
# The pool makes its waiting sandbox again, as it does at each change of the
# build. The earlier build then starts again on what this build made, and
# finds each sandbox and each volume of the earlier build too. Last, the
# start of each build with containers of boxfork that no record has: this
# build removes none without its own mark, and the earlier build removes
# each one. Each check reads what a user sees; docker makes sure of the
# containers and the volumes from the outside.
#
#   URL=http://127.0.0.1:7070 KEY=abx_... OLD='<command>' NEW='<command>' sh upgrade.sh
#
# OLD stops the daemon and starts one of the earlier build on the same data
# folder and the same Docker; NEW does the same for this build. Each one
# must take more flags of boxfork serve at its end: the script adds
# --volume. BOXFORK is the boxfork command of this build. Run it as
# root on the machine of the daemon: it needs docker, curl, bash and
# python3. No container and no volume of boxfork may be there at the start.
# It leaves the daemon as NEW makes it. Exits 1 if a check failed.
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
# vols: every volume with the label of boxfork, by the engine's name.
vols() { dk volume ls -q --filter label=boxfork.managed=true | sort; }
# listed: the volumes that the daemon lists, by name.
listed() { api GET /v1/volumes | j '" ".join(v["name"] for v in d["volumes"])'; }
# blob <id> <dir>: writes a file of random data in a volume, and prints its
# checksum; sumof prints the checksum again.
blob() { bx exec "$1" "head -c 200000 /dev/urandom > $2/blob && sha256sum $2/blob | cut -c1-64"; }
sumof() { bx exec "$1" "sha256sum $2/blob | cut -c1-64"; }
# Each daemon mounts the volume upgrade-models into each sandbox.
DEFAULTS="--volume upgrade-models:/models"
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
same "no volume of boxfork is there" "$(vols)" ""
restart "$OLD $DEFAULTS"
docker pull -q "$IMAGE" >/dev/null 2>&1

echo "== 1. the earlier build makes the sandboxes and the volumes"
for v in upgrade-data upgrade-sleep upgrade-snap upgrade-spare; do api POST /v1/volumes "{\"name\":\"$v\"}" >/dev/null; done
a="$(api POST /v1/sandboxes '{"timeout_seconds":3600,"volumes":[{"name":"upgrade-data","path":"/data"}]}' | j 'd.get("id", "")')"
s="$(api POST /v1/sandboxes '{"timeout_seconds":3600,"suspend_after_seconds":10,"volumes":[{"name":"upgrade-sleep","path":"/sleep"}]}' | j 'd.get("id", "")')"
p="$(api POST /v1/sandboxes '{"timeout_seconds":3600}' | j 'd.get("id", "")')"
pool="$(api POST /v1/pools '{"size":1,"memory_mb":768}' | j 'd.get("id", "")')"
check "it makes a sandbox with a volume, one that sleeps, one to pause and a pool" [ -n "$a" -a -n "$s" -a -n "$p" -a -n "$pool" ]
bx exec "$a" 'echo volume-file > /data/mark && echo root-file > /root/mark' >/dev/null
SUM_DATA="$(blob "$a" /data)"
SUM_MODELS="$(blob "$a" /models)"
SUM_SLEEP="$(blob "$s" /sleep)"
snap0="$(api POST "/v1/sandboxes/$a/snapshot" '{}' | j 'd.get("id", "")')"
f0="$(api POST /v1/sandboxes "{\"timeout_seconds\":3600,\"snapshot\":\"$snap0\",\"volumes\":[{\"name\":\"upgrade-snap\",\"path\":\"/snap\"}]}" | j 'd.get("id", "")')"
SUM_SNAP="$(blob "$f0" /snap)"
w0="$(api POST /v1/sandboxes '{"timeout_seconds":600,"volumes":[{"name":"upgrade-spare","path":"/spare"}]}' | j 'd.get("id", "")')"
SUM_SPARE="$(blob "$w0" /spare)"
bx kill "$w0" >/dev/null
check "volumes with data: in a sandbox that runs, in one that sleeps, in --volume, in a sandbox from a snapshot, and in none" [ -n "$SUM_DATA" -a -n "$SUM_MODELS" -a -n "$SUM_SLEEP" -a -n "$SUM_SNAP" -a -n "$SUM_SPARE" ]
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
same "docker: four containers, the one of the pool with them" "$(all | wc -l | tr -d ' ')" 4
same "docker: the earlier build names a volume boxfork-vol-<name>, and puts no mark on it" "$(vols | tr '\n' ' ')$(dk volume inspect -f '{{index .Labels "boxfork.daemon"}}' boxfork-vol-upgrade-data)" "boxfork-vol-upgrade-data boxfork-vol-upgrade-models boxfork-vol-upgrade-sleep boxfork-vol-upgrade-snap boxfork-vol-upgrade-spare "
ca="$(cid "$a")"
cp="$(cid "$p")"
cf="$(cid "$f0")"
cw="$(all | grep -vx "$ca" | grep -vx "$cp" | grep -vx "$cf")"
ready() { [ "$(api GET "/v1/pools/$pool" | j 'd["ready"]')" = 1 ]; }

echo "== 2. this build starts on them"
restart "$NEW $DEFAULTS"
same "docker: the sandboxes of clients keep their containers" "$(cid "$a") $(cid "$p")" "$ca $cp"
same "each sandbox is there, in its state" "$(state "$a") $(state "$s") $(state "$p")" "running suspended paused"
same "the daemon lists each volume of the earlier build, with no flag" "$(listed)" "upgrade-data upgrade-models upgrade-sleep upgrade-snap upgrade-spare"
same "docker: each volume is there, under the name of the earlier build" "$(vols | tr '\n' ' ')" "boxfork-vol-upgrade-data boxfork-vol-upgrade-models boxfork-vol-upgrade-sleep boxfork-vol-upgrade-snap boxfork-vol-upgrade-spare "
same "the data of the volumes of the sandbox that runs and of --volume" "$(sumof "$a" /data) $(sumof "$a" /models)" "$SUM_DATA $SUM_MODELS"
same "the data of the volume of the sandbox from a snapshot" "$(sumof "$f0" /snap)" "$SUM_SNAP"
v1="$(api POST /v1/sandboxes '{"timeout_seconds":600,"volumes":[{"name":"upgrade-data","path":"/v1"},{"name":"upgrade-snap","path":"/v2"}]}' | j 'd.get("id", "")')"
same "a new sandbox mounts the volumes of the earlier build, with their data" "$(sumof "$v1" /v1) $(sumof "$v1" /v2) $(sumof "$v1" /models)" "$SUM_DATA $SUM_SNAP $SUM_MODELS"
has "docker: and its container mounts them under the names of the earlier build" "$(dk inspect -f '{{range .Mounts}}{{.Name}} {{end}}' "$(cid "$v1")")" "boxfork-vol-upgrade-data"
bx kill "$v1" "$f0" >/dev/null
check "a volume of the earlier build is deleted when no sandbox has it" bx rmvolume upgrade-snap
check "docker: it is gone" sh -c '! docker volume inspect boxfork-vol-upgrade-snap'
check "a new volume is made" bx mkvolume upgrade-new
mk="$(bx info --json | j 'd.get("mark")')"
same "docker: a new volume keeps the name boxfork-vol-<name>, and has the mark of the daemon in a label" "$(dk volume inspect -f '{{.Name}} {{index .Labels "boxfork.daemon"}}' "boxfork-vol-upgrade-new")" "boxfork-vol-upgrade-new $mk"
check "and deleted" bx rmvolume upgrade-new
v1="$(api POST /v1/sandboxes '{"timeout_seconds":600,"volumes":[{"name":"upgrade-spare","path":"/spare"}]}' | j 'd.get("id", "")')"
same "a sandbox mounts the volume that no sandbox used, with its data" "$(sumof "$v1" /spare)" "$SUM_SPARE"
bx kill "$v1" >/dev/null
check "the daemon deletes a volume of the earlier build, which has no mark" bx rmvolume upgrade-spare
check "docker: it is gone" sh -c '! docker volume inspect boxfork-vol-upgrade-spare'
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
same "and with the data of its volume" "$(sumof "$s" /sleep)" "$SUM_SLEEP"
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
restart "$OLD $DEFAULTS"
same "docker: the start removed no container" "$(all | tr '\n' ' ')" "$(tr '\n' ' ' <"$T/new")"
same "each sandbox runs commands in its container" "$(bx exec "$a" 'cat /root/mark') $(bx exec "$s" 'cat /root/mark') $(bx exec "$p" 'cat /root/mark') $(bx exec "$nw" 'echo new')" "root-file suspended-file paused-file new"
same "the earlier build lists the volumes of the earlier build that remain" "$(listed)" "upgrade-data upgrade-models upgrade-sleep"
same "with their data" "$(sumof "$a" /data) $(sumof "$s" /sleep) $(sumof "$a" /models)" "$SUM_DATA $SUM_SLEEP $SUM_MODELS"
bx kill "$a" "$s" "$p" "$nw" >/dev/null
same "a kill removes each one and its container" "$(all)" ""

echo "== 4. a start with containers of boxfork that no record has"
restart "$NEW $DEFAULTS"
start() { dk run -d --name "$1" $2 "$IMAGE" sleep 600 >/dev/null; dk ps -aq --no-trunc --filter "name=^$1\$"; }
db="$(start boxfork-db '')"
other="$(start boxfork-another '--label boxfork.managed=true --label boxfork.id=sbx_another --label boxfork.daemon=another')"
earlier="$(start boxfork-sbx_earlier '--label boxfork.managed=true --label boxfork.id=sbx_earlier')"
restart "$NEW $DEFAULTS"
check "this build leaves a container with only a name of boxfork" [ -n "$(dk ps -q --filter "id=$db")" ]
check "it leaves a container with the mark of another daemon" [ -n "$(dk ps -q --filter "id=$other")" ]
check "it leaves a container of an earlier build that no record has" [ -n "$(dk ps -q --filter "id=$earlier")" ]
restart "$OLD $DEFAULTS"
check "the earlier build leaves the container with only a name of boxfork" [ -n "$(dk ps -q --filter "id=$db")" ]
same "it removes the two others, as a downgrade does" "$(dk ps -aq --filter "id=$other")$(dk ps -aq --filter "id=$earlier")" ""
dk rm -f "$db" >/dev/null
restart "$NEW"

echo "== end"
for snapid in $(api GET /v1/snapshots | j '" ".join(s["id"] for s in d["snapshots"])'); do api DELETE "/v1/snapshots/$snapid" >/dev/null; done
check "no sandbox is left" [ "$(api GET /v1/sandboxes | j 'len(d["sandboxes"])')" = 0 ]
same "no container of boxfork is left" "$(all)" ""
for v in upgrade-models upgrade-data upgrade-sleep; do api DELETE "/v1/volumes/$v" >/dev/null; done
same "no volume of boxfork is left" "$(vols)" ""
echo "== done, $FAILS failed"
[ "$FAILS" = 0 ] || exit 1
