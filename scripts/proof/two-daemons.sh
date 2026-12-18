#!/bin/bash
# Proves what two daemons on one Docker, each with a data directory of its
# own, keep apart, and what they share. A second daemon on the data
# directory of the first does not start. Each daemon names the other once in
# its log. Daemon B lists and mounts a volume that daemon A made, as the
# documentation says: the two share the volumes. B does not delete it: the
# answer is 409 foreign, with the mark of A, and the data of A stays. The
# same refusal protects a default volume that A makes at its start. B
# deletes a volume of 0.4.1 or earlier, which has no mark, as before: that is
# the documented limit. B does not list, start from or delete a snapshot of
# A, and a restart of B removes no container of A. Then three things that
# must not change, each with one daemon: three starts after its state file
# is gone remove no container; a start that fails after a state file came
# back from a backup leaves that file as it was, and the next start loses no
# sandbox. Each check reads what a user sees; docker makes sure of it from
# the outside.
#
#   BOXFORK=/usr/local/bin/boxfork bash two-daemons.sh
#
# BOXFORK is the boxfork command of this build. The script starts its own
# daemons on 127.0.0.1, on the ports PORT and PORT+1 (7171 and 7172), on the
# Docker that DOCKER_HOST or the default socket gives, each with a data
# directory in a new temporary directory. Run it as root on the machine of
# the Docker: it needs docker, curl and python3. Use a separate, disposable
# Docker engine with no data to keep. Older sections use fixed volume names
# and can change a volume that was already there. A failed or interrupted
# run can leave resources behind. Exits 1 if a check failed.
set -u
BOXFORK="${BOXFORK:-boxfork}"
PORT="${PORT:-7171}"
IMAGE="${IMAGE:-ubuntu:24.04}"
PY="${PY:-python3 -I}"
T="$(mktemp -d)"
FAILS=0
pass() { echo "PASS  $*"; }
bad() { echo "FAIL  $*"; FAILS=$((FAILS + 1)); }
check() { what="$1"; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else bad "$what"; fi; }
same() { if [ "$2" = "$3" ]; then pass "$1"; else bad "$1: got [$2], want [$3]"; fi; }
has() { case "$2" in *"$3"*) pass "$1" ;; *) bad "$1: [$2] does not hold [$3]" ;; esac; }
until_true() { tenths="$1"; shift; k=0; while [ "$k" -lt "$tenths" ]; do "$@" >/dev/null 2>&1 && return 0; sleep 0.1; k=$((k + 1)); done; return 1; }
j() { $PY -c "import json, sys
d = json.load(sys.stdin)
print($1)"; }

# The daemons are a and b, each with its port and its data directory.
port() { case "$1" in a) echo "$PORT" ;; b) echo $((PORT + 1)) ;; esac; }
key() { cat "$T/$1/api-key" 2>/dev/null; }
# up <daemon> [flags]: starts the daemon, after a stop of the one before.
up() {
	n="$1"
	shift
	down "$n"
	echo "== $(date -u +%H:%M:%S) start $*" >>"$T/$n.log"
	"$BOXFORK" serve --listen "127.0.0.1:$(port "$n")" --data-dir "$T/$n" "$@" >>"$T/$n.log" 2>&1 &
	echo $! >"$T/$n.pid"
	until_true 600 sh -c "curl -sf -H \"Authorization: Bearer \$(cat '$T/$n/api-key')\" http://127.0.0.1:$(port "$n")/v1/info" ||
		bad "daemon $n does not answer after its start: $(tail -n 2 "$T/$n.log")"
}
down() {
	pid="$(cat "$T/$1.pid" 2>/dev/null)"
	[ -n "$pid" ] || return 0
	kill "$pid" 2>/dev/null
	k=0
	while kill -0 "$pid" 2>/dev/null && [ "$k" -lt 300 ]; do sleep 0.1; k=$((k + 1)); done
	: >"$T/$1.pid"
}
bx() { n="$1"; shift; BOXFORK_URL="http://127.0.0.1:$(port "$n")" BOXFORK_API_KEY="$(key "$n")" "$BOXFORK" "$@"; }
# api <daemon> <method> <path> [body]: prints the body, and the status of
# the answer as the last line.
api() {
	n="$1"
	shift
	if [ $# -ge 3 ]; then
		curl -sS -w '\n%{http_code}' -X "$1" -H "Authorization: Bearer $(key "$n")" -H 'Content-Type: application/json' -d "$3" "http://127.0.0.1:$(port "$n")$2"
	else
		curl -sS -w '\n%{http_code}' -X "$1" -H "Authorization: Bearer $(key "$n")" "http://127.0.0.1:$(port "$n")$2"
	fi
}
status() { tail -n 1; }
body() { sed '$d'; }
mark() { api "$1" GET /v1/info | body | j 'd.get("mark", "")'; }
names() { api "$1" GET /v1/volumes | body | j '" ".join(v["name"] for v in d["volumes"])'; }
sum() { bx "$1" exec "$2" "sha256sum $3 | cut -c1-64"; }
cid() { docker ps -aq --no-trunc --filter "label=boxfork.id=$1"; }
cleanup() {
	for n in a b; do down "$n"; done
	rm -rf "$T"
}
trap cleanup EXIT
docker pull -q "$IMAGE" >/dev/null 2>&1

echo "== two daemons, each with a data directory of its own"
up a
bx a mkvolume models >/dev/null
up b
MA="$(mark a)"
MB="$(mark b)"
check "each daemon has a mark, and the two marks differ: $MA and $MB" [ -n "$MA" -a -n "$MB" -a "$MA" != "$MB" ]
got="$(timeout 30 "$BOXFORK" serve --listen "127.0.0.1:$((PORT + 2))" --data-dir "$T/a" 2>&1)"
has "a second daemon on the data directory of A does not start, and says why" "$got" "another daemon uses the data directory"
same "and A answers as before" "$(mark a)" "$MA"
has "the log of B says once that a second daemon uses this Docker, with the mark of A" "$(grep 'a second boxfork daemon uses this Docker' "$T/b.log")" "their_marks=$MA"
bx b mkvolume of-b >/dev/null
up a
has "the log of A, started again, says so with the mark of B" "$(grep 'a second boxfork daemon uses this Docker' "$T/a.log")" "their_marks=$MB"
same "it says so once" "$(grep -c 'a second boxfork daemon uses this Docker' "$T/a.log")" "1"

echo "== a volume of daemon A"
s="$(bx a create --timeout 10m --volume models:/models)"
bx a exec "$s" 'echo data-of-A > /models/f' >/dev/null
SA="$(sum a "$s" /models/f)"
bx a kill "$s" >/dev/null
check "A wrote its file on its volume" [ -n "$SA" ]
same "docker: the volume keeps the name boxfork-vol-<name>, and has the label boxfork.daemon with the mark of A" "$(docker volume inspect -f '{{.Name}} {{index .Labels "boxfork.daemon"}}' boxfork-vol-models)" "boxfork-vol-models $MA"
same "B lists it: the two daemons share the volumes" "$(names b)" "models of-b"
s="$(bx b create --timeout 10m --volume models:/models)"
same "B mounts it and reads the file of A: the two daemons are one trust domain" "$(sum b "$s" /models/f)" "$SA"
bx b kill "$s" >/dev/null
bx b rmvolume models >"$T/out" 2>&1
check "boxfork rmvolume on B fails for the volume of A" [ $? -ne 0 ]
got="$(api b DELETE /v1/volumes/models)"
same "DELETE /v1/volumes/models on B: 409 foreign" "$(echo "$got" | status) $(echo "$got" | body | j 'd["error"]["code"]')" "409 foreign"
has "the answer names the mark of A" "$(echo "$got" | body)" "$MA"
has "and how to delete it" "$(echo "$got" | body)" "docker volume rm boxfork-vol-models"
s="$(bx a create --timeout 10m --volume models:/models)"
same "the file of A is on its volume after the deletes of B" "$(sum a "$s" /models/f)" "$SA"
bx a kill "$s" >/dev/null
check "A deletes its own volume" bx a rmvolume models
check "B deletes its own volume" bx b rmvolume of-b

echo "== a default volume made at the start of daemon A"
default_name="startup-$($PY -c 'import secrets; print(secrets.token_hex(8))')"
default_engine="boxfork-vol-$default_name"
if docker volume inspect "$default_engine" >/dev/null 2>&1; then
	bad "the default volume fixture $default_engine already exists"
	exit 1
fi
up a --volume "$default_name:/models:ro"
same "A keeps its mark when it starts with a new default volume" "$(mark a)" "$MA"
same "docker: the new default volume has the mark of A" "$(docker volume inspect -f '{{index .Labels "boxfork.daemon"}}' "$default_engine")" "$MA"
default_meta="$(docker volume inspect -f '{{.Name}} {{.CreatedAt}} {{json .Labels}}' "$default_engine")"
s="$(bx a create --timeout 10m --volume "$default_name:/models")"
check "A writes its file to the default volume through a writable mount" bx a exec "$s" 'echo default-data-of-A > /models/f'
default_sum="$(sum a "$s" /models/f)"
check "the file of A has a SHA-256 checksum" [ "${#default_sum}" -eq 64 ]
check "A removes the sandbox that wrote the file" bx a kill "$s"
same "docker: no container holds the default volume before B tries to delete it" "$(docker ps -aq --filter "volume=$default_engine")" ""
bx b rmvolume "$default_name" >"$T/default-delete.out" 2>&1
check "boxfork rmvolume on B refuses the default volume of A" [ $? -ne 0 ]
got="$(api b DELETE "/v1/volumes/$default_name")"
same "DELETE of the default volume on B: 409 foreign" "$(echo "$got" | status) $(echo "$got" | body | j 'd["error"]["code"]')" "409 foreign"
has "the refusal names the mark of A" "$(echo "$got" | body)" "$MA"
same "docker: the default volume is unchanged after the deletes of B" "$(docker volume inspect -f '{{.Name}} {{.CreatedAt}} {{json .Labels}}' "$default_engine")" "$default_meta"
if s="$(bx a create --timeout 10m)"; then
	same "the default read-only mount still has the file of A" "$(sum a "$s" /models/f)" "$default_sum"
	check "A removes the sandbox that read the file" bx a kill "$s"
else
	bad "A cannot mount its default volume after the deletes of B"
fi
up a
same "A keeps its mark when the default setting is removed" "$(mark a)" "$MA"
check "A deletes its volume after its default setting is removed" bx a rmvolume "$default_name"
check "docker: the default volume is gone" sh -c '! docker volume inspect "$1"' sh "$default_engine"

echo "== a volume of 0.4.1 or earlier, which has no mark"
docker volume create --label boxfork.managed=true --label boxfork.volume=old boxfork-vol-old >/dev/null
same "both daemons list it" "$(names a) $(names b)" "old old"
got="$(api b DELETE /v1/volumes/old)"
same "B deletes it, as before: the documented limit" "$(echo "$got" | status)" "204"
check "docker: it is gone" sh -c '! docker volume inspect boxfork-vol-old'

echo "== a snapshot of daemon A"
s="$(bx a create --timeout 10m)"
bx a exec "$s" 'echo snap-of-A > /root/f' >/dev/null
snap="$(api a POST "/v1/sandboxes/$s/snapshot" '{}' | body | j 'd.get("id", "")')"
bx a kill "$s" >/dev/null
check "A takes a snapshot" [ -n "$snap" ]
same "B does not list it" "$(api b GET /v1/snapshots | body | j '" ".join(s["id"] for s in d["snapshots"])')" ""
got="$(api b POST /v1/sandboxes "{\"timeout_seconds\":600,\"snapshot\":\"$snap\"}")"
same "B does not start a sandbox from it: 404 snapshot_not_found" "$(echo "$got" | status) $(echo "$got" | body | j 'd["error"]["code"]')" "404 snapshot_not_found"
got="$(api b DELETE "/v1/snapshots/$snap")"
same "B does not delete it: 404 snapshot_not_found" "$(echo "$got" | status) $(echo "$got" | body | j 'd["error"]["code"]')" "404 snapshot_not_found"
api a DELETE "/v1/snapshots/$snap" >/dev/null

echo "== the containers of daemon A and a restart of B"
s="$(bx a create --timeout 10m)"
before="$(docker ps -aq --filter "label=boxfork.daemon=$MA" | sort | tr '\n' ' ')"
up b
same "docker: a restart of B removes no container of A" "$(docker ps -aq --filter "label=boxfork.daemon=$MA" | sort | tr '\n' ' ')" "$before"
same "and the sandbox of A answers" "$(bx a exec "$s" 'echo here')" "here"
bx a kill "$s" >/dev/null
down a

echo "== must not change: B loses its state file, and starts three times"
b1="$(bx b create --timeout 30m)"
b2="$(bx b create --timeout 30m)"
b3="$(bx b create --timeout 30m)"
held="$(for id in "$b1" "$b2" "$b3"; do cid "$id"; done | sort | tr '\n' ' ')"
down b
mv "$T/b/state.json" "$T/b-state.json.lost"
for i in 1 2 3; do
	up b
	same "docker: start $i without the state file removes none of the 3 containers of the sandboxes" "$(for id in "$b1" "$b2" "$b3"; do cid "$id"; done | sort | tr '\n' ' ')" "$held"
done
down b
for id in "$b1" "$b2" "$b3"; do docker rm -f "$(cid "$id")" >/dev/null; done

echo "== must not change: a state file from a backup, and a start that fails"
up b
s1="$(bx b create --timeout 30m)"
down b
cp "$T/b/state.json" "$T/backup.json"
up b
s2="$(bx b create --timeout 30m)"
down b
cp "$T/backup.json" "$T/b/state.json"
docker volume create boxfork-vol-taken >/dev/null
timeout 60 "$BOXFORK" serve --listen "127.0.0.1:$(port b)" --data-dir "$T/b" --volume taken:/t >"$T/failed.log" 2>&1
check "a start with a --volume whose name Docker has for another volume fails" [ $? -ne 0 -a $? -ne 124 ]
same "the state file is as the backup, byte for byte" "$(sha256sum <"$T/b/state.json")" "$(sha256sum <"$T/backup.json")"
docker volume rm boxfork-vol-taken >/dev/null
up b
same "the next start loses no sandbox: the one of the backup answers" "$(bx b exec "$s1" 'echo here')" "here"
bx b kill "$s1" >/dev/null
# The sandbox made after the backup is in no record of the file that came
# back, so the start removed its container as a leftover of its mark, as
# decision 43 has it; a remove by hand covers an engine that kept it.
c2="$(cid "$s2")"
[ -z "$c2" ] || docker rm -f "$c2" >/dev/null
down b

echo "== end"
left="$(for m in "$MA" "$MB"; do docker ps -aq --filter "label=boxfork.daemon=$m"; docker volume ls -q --filter "label=boxfork.daemon=$m"; done)"
same "docker: no container and no volume of the two daemons is left" "$left" ""
for m in "$MA" "$MB"; do
	docker ps -aq --filter "label=boxfork.daemon=$m" | xargs -r docker rm -f >/dev/null
	docker volume ls -q --filter "label=boxfork.daemon=$m" | xargs -r docker volume rm >/dev/null
done
echo "== done, $FAILS failed"
[ "$FAILS" = 0 ] || exit 1
