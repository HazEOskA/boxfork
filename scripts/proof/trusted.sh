#!/bin/sh
# Proves the trusted level of one sandbox on Docker with gVisor: a plain
# container without gVisor, which a request gets only when the daemon was
# started with --allow-trusted.
#
# Without the flag, every way to a sandbox without gVisor is refused: the
# HTTP API, the CLI, the tool kit and MCP, a pool and a fork. With the flag,
# a trusted sandbox runs under runc beside one under gVisor: it has the
# kernel of the machine and not gVisor's, it has no capability, it cannot
# gain one, its seccomp filter is on, it cannot reach another sandbox or the
# cloud metadata address, and the name server of Docker gives it no ID of
# another sandbox. Each attack is a check that passes when
# the attack fails. Then the daemon restarts without the flag while trusted
# sandboxes run and wait: they stay as they are, and a create, a fork, a
# reset, a wake from suspend, a pool and a start from a snapshot make no
# new container without gVisor. A snapshot of the suspended one still gives
# its files, and wakes nothing. Each check reads what a user sees; docker
# makes sure of the containers from the outside.
#
#   URL=http://127.0.0.1:7070 KEY=abx_... ALLOW='<command>' DENY='<command>' sh trusted.sh
#
# ALLOW restarts the daemon with --allow-trusted and DENY restarts it
# without, for example for the service of scripts/install.sh:
#
#   ALLOW='sed -i "s/^BOXFORK_EXTRA_ARGS=.*/BOXFORK_EXTRA_ARGS=--allow-trusted/" /etc/boxfork/boxfork.env && systemctl restart boxfork'
#   DENY='sed -i "s/^BOXFORK_EXTRA_ARGS=.*/BOXFORK_EXTRA_ARGS=/" /etc/boxfork/boxfork.env && systemctl restart boxfork'
#
# The script leaves the daemon as DENY makes it. Run it as root on the
# machine of the daemon: it needs the boxfork command, docker, curl, ip
# and python3 (PY runs python3 in another way). The check of the metadata
# address uses the metadata service of the cloud where this machine reaches
# one at 169.254.169.254:80. Elsewhere the script puts a stand-in there,
# which the machine reaches by forwarding, as it reaches the service of a
# cloud: a server in a network namespace of its own, behind a pair of
# virtual links. It removes the stand-in at the end. No check is skipped.
# Exits 1 if a check failed.
set -u
URL="${URL:-http://127.0.0.1:7070}"
KEY="${KEY:?give the API key as KEY}"
ALLOW="${ALLOW:?give the command that restarts the daemon with --allow-trusted as ALLOW}"
DENY="${DENY:?give the command that restarts the daemon without --allow-trusted as DENY}"
BOXFORK="${BOXFORK:-boxfork}"
IMAGE="${IMAGE:-ubuntu:24.04}"
PY="${PY:-python3 -I}"
METADATA=169.254.169.254
T="$(mktemp -d)"
FAILS=0
pass() { echo "PASS  $*"; }
bad() { echo "FAIL  $*"; FAILS=$((FAILS + 1)); }
check() { what="$1"; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else bad "$what"; fi; }
# same <what> <got> <want>
same() { if [ "$2" = "$3" ]; then pass "$1"; else bad "$1: got [$2], want [$3]"; fi; }
has() { case "$2" in *"$3"*) pass "$1" ;; *) bad "$1: [$2] does not hold [$3]" ;; esac; }
lacks() { case "$2" in *"$3"*) bad "$1: [$2] holds [$3]" ;; *) pass "$1" ;; esac; }

export BOXFORK_URL="$URL" BOXFORK_API_KEY="$KEY"
bx() { "$BOXFORK" "$@"; }
# api <method> <path> [body]: prints the body; the status is in $T/status.
api() {
	if [ $# -ge 3 ]; then
		curl -sS -o "$T/body" -w '%{http_code}' -X "$1" -H "Authorization: Bearer $KEY" \
			-H 'Content-Type: application/json' -d "$3" "$URL$2" >"$T/status"
	else
		curl -sS -o "$T/body" -w '%{http_code}' -X "$1" -H "Authorization: Bearer $KEY" "$URL$2" >"$T/status"
	fi
	cat "$T/body"
}
status() { cat "$T/status"; }
# j <expression>: the value of a Python expression on the JSON object d
# read from standard input.
j() { $PY -c "import json, sys
d = json.load(sys.stdin)
print($1)"; }
# denied <what> <sandbox> <command> <text>: passes when the command fails
# in the sandbox and says the text: the kernel refused it, and not a
# program that is missing.
denied() {
	out="$(bx exec "$2" "$3" 2>&1)"
	st=$?
	if [ "$st" != 0 ] && printf '%s' "$out" | grep -qi -- "$4"; then
		pass "$1"
	else
		bad "$1: status $st, output [$out]"
	fi
}
# until_true <tenths of a second> <command...>
until_true() { n="$1"; shift; k=0; while [ "$k" -lt "$n" ]; do "$@" >/dev/null 2>&1 && return 0; sleep 0.1; k=$((k + 1)); done; return 1; }
# dk <arguments>: what docker answers, or "docker-failed" and why: no check
# passes on an answer that a docker that failed left empty.
dk() {
	if out="$(docker "$@" 2>&1)"; then
		[ -z "$out" ] || printf '%s\n' "$out"
	else
		echo "docker-failed: $out"
	fi
}
cid() { dk ps -aq --no-trunc --filter "label=boxfork.id=$1"; }
runtime() { dk inspect -f '{{.HostConfig.Runtime}}' "$(cid "$1")"; }
addr() { dk inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$(cid "$1")"; }
boxes() { dk ps -aq --filter label=boxfork.managed=true | wc -l | tr -d ' '; }
# plain: every container of boxfork that does not run under gVisor, one id
# a line, sorted.
plain() {
	dk ps -aq --no-trunc --filter label=boxfork.managed=true | while read -r c; do
		[ "$(dk inspect -f '{{.HostConfig.Runtime}}' "$c")" = runsc ] || echo "$c"
	done | sort
}
# The stand-in for the metadata service, if the script made one.
MDNS=""
MDPID=""
standin() {
	if timeout 5 bash -c "exec 3<>/dev/tcp/$METADATA/80" 2>/dev/null; then
		echo "      this machine reaches a metadata service at $METADATA:80; the check uses it"
		return 0
	fi
	MDNS="bxmd$$"
	ip netns add "$MDNS" &&
		ip link add "${MDNS}h" type veth peer name "${MDNS}n" &&
		ip link set "${MDNS}n" netns "$MDNS" &&
		ip addr add 169.254.169.253/30 dev "${MDNS}h" &&
		ip link set "${MDNS}h" up &&
		ip netns exec "$MDNS" ip addr add "$METADATA/30" dev "${MDNS}n" &&
		ip netns exec "$MDNS" ip link set "${MDNS}n" up || return 1
	(cd "$T" && exec ip netns exec "$MDNS" $PY -m http.server 80 --bind "$METADATA") >/dev/null 2>&1 &
	MDPID=$!
	echo "      nothing answers at $METADATA:80 on this machine; a stand-in in the network namespace $MDNS does"
	until_true 100 timeout 2 bash -c "exec 3<>/dev/tcp/$METADATA/80"
}
cleanup() {
	[ -z "$MDPID" ] || kill "$MDPID" 2>/dev/null
	if [ -n "$MDNS" ]; then
		ip link del "${MDNS}h" 2>/dev/null
		ip netns del "$MDNS" 2>/dev/null
	fi
	rm -rf "$T"
}
trap cleanup EXIT
level() { api GET "/v1/sandboxes/$1" | j 'd.get("isolation")'; }
state() { api GET "/v1/sandboxes/$1" | j 'd.get("state")'; }
# create <body>: prints the id of the new sandbox, or nothing.
create() { api POST /v1/sandboxes "$1" | j 'd.get("id", "")' 2>/dev/null; }
# refused <what> <code>: the last answer refused with that code, and a 403
# names the flag.
refused() {
	code="$(j 'd["error"]["code"]' <"$T/body" 2>/dev/null)"
	if [ "$code" != "$2" ]; then
		bad "$1 is refused with $2: got status $(status), $(head -c 300 "$T/body")"
	elif [ "$2" = not_permitted ] && ! grep -q -- --allow-trusted "$T/body"; then
		bad "$1: the refusal does not name --allow-trusted: $(head -c 300 "$T/body")"
	else
		pass "$1 is refused with $(status) $2"
	fi
}
# restart <command> <true|false>: restarts the daemon and waits for it.
restart() {
	sh -c "$1" >"$T/restart" 2>&1 || bad "the daemon could not be restarted: $(cat "$T/restart")"
	until_true 600 sh -c "curl -sfS -H 'Authorization: Bearer $KEY' '$URL/v1/info' >/dev/null" ||
		bad "the daemon does not answer after the restart"
	same "GET /v1/info says allow_trusted $2" "$(api GET /v1/info | j 'str(d.get("allow_trusted")).lower()')" "$2"
}
# tcp <sandbox> <address> <port>: what a sandbox reads from a TCP
# connection to the address, or nothing if it cannot connect in 5 s.
tcp() { bx exec "$1" "timeout 5 bash -c 'exec 3<>/dev/tcp/$2/$3 && head -n 1 <&3'" 2>/dev/null; }
# The server that a sandbox runs for the checks of the network. The image
# has perl-base, which has IO::Socket::INET, and no other server.
cat >"$T/srv.pl" <<'EOF'
use IO::Socket::INET;
my $s = IO::Socket::INET->new(LocalAddr => "0.0.0.0", LocalPort => $ARGV[0], Listen => 5, ReuseAddr => 1) or die "listen: $!";
while (my $c = $s->accept) { print $c "hello from $ARGV[1]\n"; close $c; }
EOF
# listen <sandbox> <port> <name>: starts the server in the sandbox, and is
# true once the sandbox itself reads its greeting.
listen() {
	bx cp "$T/srv.pl" "$1:/tmp/srv.pl" >/dev/null || return 1
	bx exec "$1" "nohup perl /tmp/srv.pl $2 $3 >/tmp/srv.log 2>&1 &" >/dev/null || return 1
	k=0
	while [ "$k" -lt 20 ]; do
		case "$(tcp "$1" 127.0.0.1 "$2")" in *"hello from $3"*) return 0 ;; esac
		sleep 0.5
		k=$((k + 1))
	done
	return 1
}
# The question that a program in a trusted sandbox can send to the name
# server of Docker itself. The image has no client of the name service.
cat >"$T/dns.pl" <<'EOF'
use IO::Socket::INET;
# dns.pl <server> <A|PTR> <name>: asks the name server once. It prints
# "rcode=<n>", then each answer on a line: an address for A, a name for PTR.
# It prints "none" when nothing answers in 3 s.
my ($server, $type, $name) = @ARGV;
my %code = (A => 1, PTR => 12);
my $s = IO::Socket::INET->new(PeerAddr => $server, PeerPort => 53, Proto => "udp") or die "socket: $!";
my $q = pack("n6", 0x2b2b, 0x0100, 1, 0, 0, 0);
$q .= join("", map { chr(length) . $_ } split(/\./, $name)) . "\0" . pack("n2", $code{$type}, 1);
$s->send($q) or die "send: $!";
my $rin = "";
vec($rin, fileno($s), 1) = 1;
if (!select($rin, undef, undef, 3)) {
	print "none\n";
	exit;
}
my $r;
$s->recv($r, 4096);
my ($id, $flags, $qd, $an) = unpack("n4", $r);
print "rcode=", $flags & 15, "\n";
# name(<offset>): the name at the offset, and the offset after it.
sub name {
	my ($o) = @_;
	my (@labels, $end);
	for (my $hops = 0; $hops < 64; $hops++) {
		my $n = ord(substr($r, $o, 1));
		if ($n == 0) {
			$o++;
			last;
		}
		if (($n & 0xc0) == 0xc0) {
			$end //= $o + 2;
			$o = unpack("n", substr($r, $o, 2)) & 0x3fff;
			next;
		}
		push @labels, substr($r, $o + 1, $n);
		$o += $n + 1;
	}
	return (join(".", @labels), $end // $o);
}
my $o = 12;
for (1 .. $qd) {
	(undef, $o) = name($o);
	$o += 4;
}
for (1 .. $an) {
	(undef, $o) = name($o);
	my ($t, $c, $ttl, $len) = unpack("n n N n", substr($r, $o, 10));
	$o += 10;
	if ($t == 1) {
		print join(".", unpack("C4", substr($r, $o, 4))), "\n";
	} elsif ($t == 12) {
		print((name($o))[0], "\n");
	}
	$o += $len;
}
EOF
# ask <sandbox> <A|PTR> <name>: the answer of the name server of Docker in
# the network of the sandbox.
ask() {
	bx cp "$T/dns.pl" "$1:/tmp/dns.pl" >/dev/null || return 1
	bx exec "$1" "perl /tmp/dns.pl 127.0.0.11 $2 $3" 2>&1
}
# The MCP server of the CLI, driven over its standard input as an agent
# does: it lists the tools and calls sandbox_create with isolation trusted.
cat >"$T/mcp.py" <<'EOF'
import json, subprocess, sys
p = subprocess.Popen([sys.argv[1], "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
def ask(i, method, params):
    p.stdin.write((json.dumps({"jsonrpc": "2.0", "id": i, "method": method, "params": params}) + "\n").encode())
    p.stdin.flush()
    while True:
        m = json.loads(p.stdout.readline())
        if m.get("id") == i:
            return m
ask(1, "initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "trusted.sh", "version": "1"}})
tools = ask(2, "tools/list", {})["result"]["tools"]
desc = [t for t in tools if t["name"] == "sandbox_create"][0]["inputSchema"]["properties"]["isolation"]["description"]
print("DESC=" + json.dumps(desc))
r = ask(3, "tools/call", {"name": "sandbox_create", "arguments": {"isolation": "trusted"}})["result"]
print("ERROR=" + str(r["isError"]).lower())
print("TEXT=" + json.dumps(r["content"][0]["text"]))
r = ask(4, "tools/call", {"name": "sandbox_list", "arguments": {}})["result"]
print("LIST=" + json.dumps(r["content"][0]["text"]))
p.stdin.close()
p.wait(timeout=120)
EOF
mcp() { $PY "$T/mcp.py" "$BOXFORK" >"$T/mcp" 2>"$T/mcp.err" || echo "MCP=failed $(cat "$T/mcp.err")" >>"$T/mcp"; }
mcpline() { sed -n "s/^$1=//p" "$T/mcp" | head -n 1; }

echo "== start"
check "docker answers" docker version
check "no container of boxfork runs" [ "$(boxes)" = 0 ]
restart "$DENY" false
same "the daemon reports gvisor isolation" "$(api GET /v1/info | j 'd["isolation"]')" gvisor
docker pull -q "$IMAGE" >/dev/null 2>&1

echo "== 1. without --allow-trusted, nothing asks its way out of gVisor"
api POST /v1/sandboxes '{"isolation":"trusted"}' >/dev/null
refused "POST /v1/sandboxes with isolation trusted" not_permitted
out="$(bx create --isolation trusted 2>&1)"
st=$?
same "boxfork create --isolation trusted exits 1" "$st" 1
has "and says how the administrator permits it" "$out" "--allow-trusted"
api POST /v1/pools '{"isolation":"trusted","size":1}' >/dev/null
refused "a pool of trusted sandboxes" not_permitted
res="$(api POST /v1/tools/sandbox_create '{"isolation":"trusted"}')"
same "the tool kit's sandbox_create with isolation trusted is an error" "$(printf '%s' "$res" | j 'd["is_error"], d["code"]')" "True not_permitted"
mcp
same "over MCP, sandbox_create with isolation trusted is an error" "$(mcpline ERROR)" true
has "and the model is told why" "$(mcpline TEXT)" "--allow-trusted"
has "over MCP, the argument says what it gives up" "$(mcpline DESC)" "talks to the kernel of the host machine directly"
has "and that it is not for code from an unknown source" "$(mcpline DESC)" "Never ask for it for code from an unknown source"
g0="$(create '{"isolation":"gvisor","timeout_seconds":900}')"
check "isolation gvisor named in the request gives a sandbox" [ -n "$g0" ]
same "and it runs under runsc" "$(runtime "$g0")" runsc
api POST "/v1/sandboxes/$g0/fork" '{"isolation":"trusted"}' >/dev/null
refused "a fork of it that asks for trusted" not_permitted
api POST /v1/sandboxes '{"isolation":"runc"}' >/dev/null
refused "a level that is not one" invalid_request
same "no container of boxfork runs without gVisor" "$(plain)" ""
bx kill "$g0" >/dev/null

echo "== 2. with --allow-trusted: a trusted sandbox beside one under gVisor"
restart "$ALLOW" true
tr="$(create '{"isolation":"trusted","timeout_seconds":1800}')"
gv="$(create '{"timeout_seconds":1800}')"
tr2="$(bx create --isolation trusted --timeout 30m)"
check "a trusted sandbox is made" [ -n "$tr" ]
check "the CLI makes one too" [ -n "$tr2" ]
same "GET of it says trusted" "$(level "$tr")" trusted
same "GET of the default one says gvisor" "$(level "$gv")" gvisor
same "the list says trusted for it" "$(api GET /v1/sandboxes | j "[s['isolation'] for s in d['sandboxes'] if s['id'] == '$tr'][0]")" trusted
has "boxfork ls shows its isolation" "$(bx ls | grep "^$tr ")" " trusted "
has "boxfork ls shows the other one's" "$(bx ls | grep "^$gv ")" " gvisor "
has "boxfork info says it is permitted" "$(bx info)" "permitted (--allow-trusted)"
# What the daemon reports is what the engine did.
same "docker: the trusted sandbox runs under runc" "$(runtime "$tr")" runc
same "docker: the default one runs under runsc" "$(runtime "$gv")" runsc
same "docker: the trusted sandbox has every capability dropped" "$(dk inspect -f '{{json .HostConfig.CapDrop}}' "$(cid "$tr")")" '["ALL"]'
same "docker: it adds none" "$(dk inspect -f '{{json .HostConfig.CapAdd}}' "$(cid "$tr")")" null
same "docker: it is not privileged" "$(dk inspect -f '{{.HostConfig.Privileged}}' "$(cid "$tr")")" false
same "docker: no-new-privileges, and no seccomp profile named" "$(dk inspect -f '{{json .HostConfig.SecurityOpt}}' "$(cid "$tr")")" '["no-new-privileges"]'
lt="$(dk inspect -f '{{.HostConfig.Memory}} {{.HostConfig.NanoCpus}} {{.HostConfig.PidsLimit}}' "$(cid "$tr")")"
lg="$(dk inspect -f '{{.HostConfig.Memory}} {{.HostConfig.NanoCpus}} {{.HostConfig.PidsLimit}}' "$(cid "$gv")")"
check "docker: its memory, CPU and process limits ($lt) are the default one's ($lg)" sh -c "echo '$lt' | grep -Eq '^[1-9][0-9]* [1-9][0-9]* [1-9][0-9]*\$' && [ '$lt' = '$lg' ]"
same "docker: it is on the sandbox network" "$(dk inspect -f '{{.HostConfig.NetworkMode}}' "$(cid "$tr")")" boxfork
host="$(uname -r)"
same "the trusted sandbox has the kernel of this machine" "$(bx exec "$tr" 'uname -r')" "$host"
k="$(bx exec "$gv" 'uname -r')"
check "the sandbox under gVisor has gVisor's kernel, not this machine's ($k)" test -n "$k" -a "$k" != "$host"

echo "== 3. the trusted sandbox has no privilege of the host's kernel"
bx exec "$tr" 'grep -E "^(CapInh|CapPrm|CapEff|CapBnd|CapAmb|NoNewPrivs|Seccomp):" /proc/self/status' >"$T/status-tr"
same "no capability in any set, as root" "$(grep -c ':[[:space:]]*0000000000000000$' "$T/status-tr")" 5
same "no new privileges" "$(sed -n 's/^NoNewPrivs:[[:space:]]*//p' "$T/status-tr")" 1
same "a seccomp filter is on" "$(sed -n 's/^Seccomp:[[:space:]]*//p' "$T/status-tr")" 2
same "it runs as root, so each refusal below is the kernel's" "$(bx exec "$tr" 'id -u')" 0
same "the helper is its process 1" "$(bx exec "$tr" 'tr "\0" " " </proc/1/cmdline')" "/.boxfork/guest init "
n="$(bx exec "$tr" 'ls /proc | grep -c "^[0-9]"')"
check "it sees its own processes only ($n), not this machine's" [ "$n" -lt 20 ]
# The same command as root under gVisor shows the check can succeed.
check "control: root under gVisor gives a file to another user" bx exec "$gv" 'touch /tmp/x && chown 65534 /tmp/x'
denied "attack: root in the trusted sandbox gives a file to another user" "$tr" 'touch /tmp/x && chown 65534 /tmp/x' "Operation not permitted"
denied "attack: it makes a device node" "$tr" 'mknod /tmp/mem c 1 1' "Operation not permitted"
denied "attack: it mounts a file system" "$tr" 'mkdir -p /tmp/m && mount -t tmpfs none /tmp/m' "permission denied"
denied "attack: it opens a raw socket" "$tr" 'perl -MSocket -e "socket(S, PF_INET, SOCK_RAW, 1) or die \$!"' "Operation not permitted"
denied "attack: it changes the clock of the machine" "$tr" 'date -s 2001-01-01' "Operation not permitted"
denied "attack: it raises its limit of open files over the hard limit" "$tr" 'ulimit -Hn $(($(ulimit -Hn) + 1))' "Operation not permitted"

echo "== 4. the trusted sandbox reaches no other sandbox and no metadata service"
# Each server answers in its own sandbox: the command that each attack
# below runs works there.
check "control: the sandbox under gVisor reads its own server" listen "$gv" 8000 gvisor
check "control: the second trusted sandbox reads its own server" listen "$tr2" 8001 trusted
check "control: the trusted sandbox reads its own server" listen "$tr" 8002 self
gip="$(addr "$gv")"
tip="$(addr "$tr2")"
has "control: this machine reaches the server under gVisor at $gip" "$(timeout 5 bash -c "exec 3<>/dev/tcp/$gip/8000 && head -n 1 <&3" 2>/dev/null)" "hello from gvisor"
has "control: this machine reaches the server in the second trusted sandbox at $tip" "$(timeout 5 bash -c "exec 3<>/dev/tcp/$tip/8001 && head -n 1 <&3" 2>/dev/null)" "hello from trusted"
lacks "attack: the trusted sandbox connects to the sandbox under gVisor" "$(tcp "$tr" "$gip" 8000)" hello
lacks "attack: the trusted sandbox connects to another trusted sandbox" "$(tcp "$tr" "$tip" 8001)" hello
lacks "attack: the sandbox under gVisor connects to a trusted sandbox" "$(tcp "$gv" "$tip" 8001)" hello
# A trusted sandbox gets the name servers of every other sandbox, so a name
# lookup in it does not find another sandbox. getent says 2: not found.
gname="$(dk inspect -f '{{.Name}}' "$(cid "$gv")" | tr -d /)"
same "the trusted sandbox has the name servers of the sandbox under gVisor" "$(bx exec "$tr" 'grep ^nameserver /etc/resolv.conf')" "$(bx exec "$gv" 'grep ^nameserver /etc/resolv.conf')"
has "control: a container outside boxfork on the network boxfork finds a sandbox by the name of its container, $gname" "$(docker run --rm --network boxfork "$IMAGE" getent hosts "$gname" 2>&1)" "$gip"
same "attack: a name lookup in the trusted sandbox finds another sandbox" "$(bx exec "$tr" "getent hosts $gname; echo status=\$?" 2>&1)" "status=2"
# The name server of Docker at 127.0.0.11 still answers a trusted sandbox
# that asks it directly. The name of a container holds no ID of a sandbox,
# so no answer gives the ID of another sandbox.
rev="$(echo "$gip" | awk -F. '{ print $4 "." $3 "." $2 "." $1 ".in-addr.arpa" }')"
ptr="$(ask "$tr" PTR "$rev")"
has "control: 127.0.0.11 gives the trusted sandbox the name of the container at $gip" "$ptr" "$gname"
lacks "attack: that name gives the ID of the sandbox at $gip" "$ptr" "$gv"
lacks "attack: that answer has the ID of no sandbox" "$ptr" "sbx_"
has "control: 127.0.0.11 gives the trusted sandbox the address of $gname" "$(ask "$tr" A "$gname")" "$gip"
lacks "attack: a question for the name boxfork-<ID> of the other sandbox gives its address" "$(ask "$tr" A "boxfork-$gv")" "$gip"
same "GET /v1/info says the metadata service is blocked" "$(api GET /v1/info | j 'str(d["metadata_blocked"]).lower()')" true
if standin; then
	pass "something answers at $METADATA:80: the cloud's metadata service, or the stand-in"
else
	bad "nothing answers at $METADATA:80, and the stand-in could not be made"
fi
check "control: a plain container outside boxfork connects to $METADATA:80" docker run --rm --network bridge "$IMAGE" timeout 5 bash -c "exec 3<>/dev/tcp/$METADATA/80"
# REJECT is the daemon's rule: the connection is refused, not lost.
denied "attack: the trusted sandbox connects to $METADATA:80" "$tr" "timeout 5 bash -c 'exec 3<>/dev/tcp/$METADATA/80'" "Connection refused"
denied "attack: the sandbox under gVisor connects to $METADATA:80" "$gv" "timeout 5 bash -c 'exec 3<>/dev/tcp/$METADATA/80'" "Connection refused"

echo "== 5. the tool kit and MCP, where the host permits it"
res="$(api POST /v1/tools/sandbox_create '{"isolation":"trusted","timeout_seconds":900}')"
same "the tool kit makes a trusted sandbox" "$(printf '%s' "$res" | j 'd["is_error"]')" False
has "and the model reads that it has no gVisor" "$(printf '%s' "$res" | j 'd["text"]')" "trusted (no gVisor)"
kt="$(printf '%s' "$res" | j 'd["created"][0]')"
same "docker: it runs under runc" "$(runtime "$kt")" runc
bx kill "$kt" >/dev/null
mcp
same "over MCP, sandbox_create with isolation trusted works" "$(mcpline ERROR)" false
has "and says so" "$(mcpline TEXT)" "trusted (no gVisor)"
has "over MCP, sandbox_list tells the level" "$(mcpline LIST)" "trusted (no gVisor)"

echo "== 6. fork, snapshot, reset and pool keep the levels apart"
f="$(api POST "/v1/sandboxes/$tr/fork" '{}' | j 'd["sandboxes"][0]["id"]')"
same "a fork of the trusted sandbox is trusted" "$(level "$f")" trusted
same "docker: under runc" "$(runtime "$f")" runc
fg="$(api POST "/v1/sandboxes/$tr/fork" '{"isolation":"gvisor"}' | j 'd["sandboxes"][0]["id"]')"
same "a fork of it that asks for gvisor runs under runsc" "$(runtime "$fg")" runsc
api POST "/v1/sandboxes/$gv/fork" '{"isolation":"trusted"}' >/dev/null
refused "attack: a trusted fork of the sandbox under gVisor" invalid_request
bx kill "$f" "$fg" >/dev/null
bx exec "$tr" 'echo trusted-files > /root/mark' >/dev/null
st="$(api POST "/v1/sandboxes/$tr/snapshot" '{}' | j 'd["id"]')"
sg="$(api POST "/v1/sandboxes/$gv/snapshot" '{}' | j 'd["id"]')"
same "a snapshot of the trusted sandbox is trusted" "$(api GET "/v1/snapshots/$st" | j 'd.get("isolation")')" trusted
same "a snapshot of the sandbox under gVisor is gvisor" "$(api GET "/v1/snapshots/$sg" | j 'd.get("isolation")')" gvisor
a="$(create "{\"snapshot\":\"$st\",\"isolation\":\"trusted\"}")"
same "a trusted sandbox starts from a trusted snapshot, under runc" "$(runtime "$a")" runc
b="$(create "{\"snapshot\":\"$st\"}")"
same "a sandbox under gVisor starts from a trusted snapshot, under runsc" "$(runtime "$b")" runsc
same "with its files" "$(bx exec "$b" 'cat /root/mark')" trusted-files
api POST /v1/sandboxes "{\"snapshot\":\"$sg\",\"isolation\":\"trusted\"}" >/dev/null
refused "attack: a trusted sandbox from a snapshot of a sandbox under gVisor" invalid_request
api POST "/v1/sandboxes/$tr/reset" "{\"snapshot\":\"$sg\"}" >/dev/null
refused "attack: a reset of the trusted sandbox to a snapshot under gVisor" invalid_request
api POST "/v1/sandboxes/$b/reset" "{\"snapshot\":\"$st\"}" >/dev/null
same "a reset of a sandbox under gVisor to a trusted snapshot keeps it gvisor" "$(level "$b")" gvisor
same "docker: under runsc" "$(runtime "$b")" runsc
bx kill "$a" "$b" >/dev/null
pool="$(api POST /v1/pools '{"isolation":"trusted","size":1}' | j 'd["id"]')"
same "a pool of trusted sandboxes says so" "$(api GET "/v1/pools/$pool" | j 'd["isolation"]')" trusted
until_true 1200 sh -c "[ \"\$(curl -sS -H 'Authorization: Bearer $KEY' '$URL/v1/pools/$pool' | $PY -c 'import json,sys; print(json.load(sys.stdin)[\"ready\"])')\" = 1 ]" ||
	bad "the pool of trusted sandboxes did not fill"
d="$(create '{"timeout_seconds":600}')"
same "a request for the default level is not given the trusted one: runsc" "$(runtime "$d")" runsc
same "the pool still has its trusted sandbox" "$(api GET "/v1/pools/$pool" | j 'd["ready"]')" 1
bx kill "$d" >/dev/null
s="$(create '{"isolation":"trusted","timeout_seconds":1800,"suspend_after_seconds":10}')"
bx exec "$s" 'echo suspended-files > /root/mark' >/dev/null
# A sandbox is marked suspended before its files are saved; it is done when
# its container is gone.
until_true 900 sh -c "[ \"\$(curl -sS -H 'Authorization: Bearer $KEY' '$URL/v1/sandboxes/$s' | $PY -c 'import json,sys; print(json.load(sys.stdin)[\"state\"])')\" = suspended ] && [ -z \"\$(docker ps -aq --filter label=boxfork.id=$s)\" ]" ||
	bad "the trusted sandbox with an idle time was not suspended"
same "a trusted sandbox is suspended when idle" "$(state "$s")" suspended
same "docker: it has no container while suspended" "$(cid "$s")" ""

echo "== 7. the daemon restarts without --allow-trusted while trusted sandboxes run"
trcid="$(cid "$tr")"
plain >"$T/plain-before"
restart "$DENY" false
same "the trusted sandbox is still there, and says it is trusted" "$(level "$tr") $(state "$tr")" "trusted running"
same "docker: in the same container" "$(cid "$tr")" "$trcid"
same "it runs its commands in it" "$(bx exec "$tr" 'cat /root/mark')" trusted-files
has "boxfork ls still shows it as trusted" "$(bx ls 2>/dev/null | grep "^$tr ")" " trusted "
# Under the table, on the error output: why this daemon cannot bring it back.
has "boxfork ls says why it cannot come back" "$(bx ls 2>&1 >/dev/null | grep "^$tr: ")" "--allow-trusted"
same "GET says it too, in stuck" "$(api GET "/v1/sandboxes/$tr" | j '"--allow-trusted" in d.get("stuck", "")')" True
same "the sandbox under gVisor says nothing of the kind" "$(api GET "/v1/sandboxes/$gv" | j 'd.get("stuck", "")')" ""
api POST /v1/sandboxes '{"isolation":"trusted"}' >/dev/null
refused "a new trusted sandbox" not_permitted
api POST /v1/sandboxes "{\"snapshot\":\"$st\",\"isolation\":\"trusted\"}" >/dev/null
refused "a trusted sandbox from the trusted snapshot" not_permitted
api POST "/v1/sandboxes/$tr/fork" '{}' >/dev/null
refused "a fork of the trusted sandbox, which keeps its level" not_permitted
api POST "/v1/sandboxes/$tr/fork" '{"isolation":"trusted"}' >/dev/null
refused "a fork of it that asks for trusted" not_permitted
api POST "/v1/sandboxes/$tr/reset" "{\"snapshot\":\"$st\"}" >/dev/null
refused "a reset of it" not_permitted
same "docker: it keeps its container" "$(cid "$tr")" "$trcid"
api POST "/v1/sandboxes/$s/exec" '{"cmd":"cat /root/mark"}' >/dev/null
refused "a command that would wake the suspended trusted sandbox" not_permitted
same "it stays suspended" "$(state "$s")" suspended
same "docker: with no container" "$(cid "$s")" ""
# Its files are not lost: a snapshot of it is made from what the suspension
# saved, and wakes nothing.
sus="$(api POST "/v1/sandboxes/$s/snapshot" '{}' | j 'd["id"]')"
same "a snapshot of the suspended trusted sandbox works, and is trusted" "$(api GET "/v1/snapshots/$sus" | j 'd.get("isolation")')" trusted
same "the sandbox stays suspended after the snapshot" "$(state "$s")" suspended
same "docker: still with no container" "$(cid "$s")" ""
api POST /v1/sandboxes "{\"snapshot\":\"$sus\",\"isolation\":\"trusted\"}" >/dev/null
refused "a trusted sandbox from that snapshot" not_permitted
bs="$(create "{\"snapshot\":\"$sus\"}")"
same "a sandbox under gVisor from that snapshot has the saved files, under runsc" "$(runtime "$bs") $(bx exec "$bs" 'cat /root/mark')" "runsc suspended-files"
api POST /v1/pools '{"isolation":"trusted","size":2}' >/dev/null
refused "a new pool of trusted sandboxes" not_permitted
res="$(api POST /v1/tools/sandbox_create '{"isolation":"trusted"}')"
same "the tool kit is refused" "$(printf '%s' "$res" | j 'd["is_error"], d["code"]')" "True not_permitted"
mcp
same "MCP is refused" "$(mcpline ERROR)" true
fg="$(api POST "/v1/sandboxes/$tr/fork" '{"isolation":"gvisor"}' | j 'd["sandboxes"][0]["id"]')"
same "a fork of it under gVisor works, and runs under runsc" "$(runtime "$fg")" runsc
b="$(create "{\"snapshot\":\"$st\"}")"
same "a sandbox under gVisor from the trusted snapshot runs under runsc" "$(runtime "$b")" runsc
until_true 600 sh -c "[ \"\$(curl -sS -H 'Authorization: Bearer $KEY' '$URL/v1/pools/$pool' | $PY -c 'import json,sys; d=json.load(sys.stdin); print(d[\"ready\"], \"--allow-trusted\" in d.get(\"last_error\", \"\"))')\" = '0 True' ]" ||
	bad "the trusted pool did not say why it is empty: $(api GET "/v1/pools/$pool")"
pass "the trusted pool has nothing ready and says why"
plain >"$T/plain-after"
same "docker: no container without gVisor was made since the restart" "$(comm -13 "$T/plain-before" "$T/plain-after" | tr '\n' ' ')" ""
# Of the three plain containers before the restart, the one that waited in
# the pool is removed; the two trusted sandboxes that clients own run on.
same "docker: only the two trusted sandboxes of clients are left without gVisor" "$(plain | tr '\n' ' ')" "$(printf '%s\n' "$(cid "$tr")" "$(cid "$tr2")" | sort | tr '\n' ' ')"

echo "== end"
api DELETE "/v1/pools/$pool" >/dev/null
bx kill "$tr" "$tr2" "$gv" "$s" "$fg" "$b" "$bs" >/dev/null
api DELETE "/v1/snapshots/$st" >/dev/null
api DELETE "/v1/snapshots/$sus" >/dev/null
api DELETE "/v1/snapshots/$sg" >/dev/null
check "no sandbox is left" [ "$(api GET /v1/sandboxes | j 'len(d["sandboxes"])')" = 0 ]
until_true 300 sh -c '[ "$(docker ps -aq --filter label=boxfork.managed=true | wc -l)" -eq 0 ]'
check "no container of boxfork is left" [ "$(boxes)" = 0 ]
echo "== done, $FAILS failed"
[ "$FAILS" = 0 ] || exit 1
