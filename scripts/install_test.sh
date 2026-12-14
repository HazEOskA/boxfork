#!/bin/sh
# Tests for install.sh. Nothing is installed: the script writes under a
# scratch folder, and Docker, gVisor, the NVIDIA tools, systemd, apt and the
# network are stand-ins that record how they were called.
#
#   sh scripts/install_test.sh            run with sh
#   TEST_SH=dash sh scripts/install_test.sh
set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/install.sh"
STARTUP="$HERE/cloud-startup.sh"
# The shell is named by its full path: the machines the tests build have none
# of this computer's folders on their PATH.
SH="$(command -v "${TEST_SH:-sh}")" || { echo "no such shell: ${TEST_SH:-sh}" >&2; exit 2; }
TOP="$(mktemp -d)"
trap 'rm -rf "$TOP"' EXIT

FAILED=0
COUNT=0
# The real sleep, for the stand-ins that must wait for each other: on the
# machines the tests build, "sleep" is a stand-in that does not wait.
REAL_SLEEP="$(command -v sleep)"

# Checksums, with whichever tool this computer has.
sum256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
sum512() { if command -v sha512sum >/dev/null 2>&1; then sha512sum "$1"; else shasum -a 512 "$1"; fi | cut -d' ' -f1; }

# ---------------------------------------------------------------- a machine

# new_machine makes an empty machine: $M is its folder, $M/root its disk,
# $M/bin the programs on it, $M/calls what was run, $M/urls what the network
# serves. Programs are added with the functions below.
new_machine() {
	M="$TOP/m$COUNT"
	mkdir -p "$M/root" "$M/bin" "$M/urls" "$M/tools"
	: >"$M/calls"
	# Only these real programs exist on the machine, so that whatever is
	# installed on the computer running the tests cannot leak in.
	for t in sh cat sed grep tar mktemp cp mv chmod cut head tr printf mkdir rm id dirname basename wc env ls ln touch bzip2 gzip shasum sha256sum sha512sum test true false expr sort tee date; do
		real="$(command -v "$t" 2>/dev/null || true)"
		case "$real" in /*) ln -sf "$real" "$M/tools/$t" ;; esac
	done
	stub uname 'case "$1" in -s) echo "${STUB_OS:-Linux}" ;; -m) echo "${STUB_ARCH:-x86_64}" ;; -r) echo "${STUB_KERNEL:-6.8.0-45-generic}" ;; esac'
	# Waits are recorded, not waited out. As the real one does on systems
	# that follow the standard to the letter, it takes whole seconds only.
	stub sleep '
echo "sleep $*" >>"$M/calls"
case "${1:-}" in "" | *[!0-9]*) echo "sleep: invalid time interval: ${1:-}" >&2; exit 1 ;; esac'
	# As the real one: an address that is not there is only a failure when
	# -f was given. Without it the error page is saved and all is well.
	stub curl '
out=""; url=""; strict=no; resolve=""
while [ "$#" -gt 0 ]; do
	case "$1" in
	-o) out="$2"; shift 2 ;;
	--resolve) resolve="$2"; shift 2 ;;
	--retry | --retry-delay) shift 2 ;;
	--*) shift ;;
	-*f*) strict=yes; shift ;;
	-*) shift ;;
	*) url="$1"; shift ;;
	esac
done
echo "curl $url" >>"$M/calls"
case "$url" in
http://*/.well-known/acme-challenge/*)
	# A request on port 80, to the address that --resolve gives. It comes to
	# the server of the check of with_domain, which the stand-in for python3
	# runs, at 127.0.0.1; at another address as $M/port80.<address> or else
	# $M/port80 says: "here", "other" (another server answers) or "silent"
	# (nothing answers).
	at="${resolve#*:*:}"; at="${at#[}"; at="${at%]}"
	i=0
	while [ ! -f "$M/listener-token" ] && [ ! -f "$M/listener-dead" ] && [ "$i" -lt 100 ]; do '"$REAL_SLEEP"' 0.05; i=$((i + 1)); done
	mode=here
	if [ "$at" != 127.0.0.1 ]; then
		mode="$(cat "$M/port80.$at" 2>/dev/null || cat "$M/port80")"
	fi
	case "$mode" in
	here)
		[ -f "$M/listener-token" ] || { echo "curl: (7) Failed to connect to $at port 80" >&2; exit 7; }
		t="$(cat "$M/listener-token")"
		if [ "${url##*/}" = "$t" ]; then echo "$t" >"$out"; else echo "not found" >"$out"; fi ;;
	other) echo "<html>Welcome to nginx!</html>" >"$out" ;;
	*) echo "curl: (28) Connection timed out after 10001 milliseconds" >&2; exit 28 ;;
	esac
	exit 0 ;;
esac
f="$M/urls/$(printf %s "$url" | tr "/:" "__")"
if [ ! -f "$f" ]; then
	if [ "$strict" = yes ]; then echo "curl: (22) not found: $url" >&2; exit 22; fi
	echo "<html>404 Not Found</html>" >"$out"; exit 0
fi
cp "$f" "$out"'
}

# stub <name> <body>: a program on the machine. Its body sees $M, and
# "hold <step>": while $M/hold names that step, the program waits there for
# up to 3 seconds, so that a test can send a signal meanwhile.
stub() {
	{
		printf '%s\n' '#!/bin/sh' "M='$M'"
		printf '%s\n' 'hold() { [ "$(cat "$M/hold" 2>/dev/null)" = "$1" ] || return 0; echo "$$" >"$M/held-pid"; i=0; while [ "$i" -lt 30 ] && [ -f "$M/hold" ]; do '"$REAL_SLEEP"' 0.1; i=$((i + 1)); done; }'
		printf '%s\n' "$2"
	} >"$M/bin/$1"
	chmod +x "$M/bin/$1"
}

# serve <url> <file>: the network answers that address with that file.
serve() { cp "$2" "$M/urls/$(printf %s "$1" | tr '/:' '__')"; }
serve_text() { printf '%s\n' "$2" >"$M/urls/$(printf %s "$1" | tr '/:' '__')"; }

with_docker() {
	stub docker '
echo "docker $*" >>"$M/calls"
case "$1" in
info)
	# After a reload Docker can take a moment to answer again.
	n="$(cat "$M/docker-slow" 2>/dev/null || echo 0)"
	if [ "$n" -gt 0 ]; then echo $((n - 1)) >"$M/docker-slow"; exit 1; fi
	[ ! -f "$M/docker-down" ] || exit 1
	# The runtimes Docker has: gVisor once "runsc install" has told it.
	if [ -f "$M/runsc-registered" ] && [ ! -f "$M/no-runsc-runtime" ]; then
		echo " Runtimes: io.containerd.runc.v2 runc runsc"
	else
		echo " Runtimes: io.containerd.runc.v2 runc"
	fi ;;
version) echo "27.3.1" ;;
--version) echo "Docker version 27.3.1, build ce12230" ;;
ps) [ ! -f "$M/docker-ps-fails" ] || exit 1; cat "$M/docker-ps" 2>/dev/null || true ;;
esac'
	# The engine itself, which Docker's packages put beside the command.
	stub dockerd 'exit 0'
}

with_systemd() {
	mkdir -p "$M/root/run/systemd/system"
	stub systemctl '
echo "systemctl $*" >>"$M/calls"
case "$*" in
"enable --now docker"|"start docker") rm -f "$M/docker-down" ;;
"cat docker.service") [ ! -f "$M/no-docker-unit" ] || exit 1 ;;
"reload docker")
	[ ! -f "$M/reload-fails" ] || exit 1
	[ ! -f "$M/slow-after-reload" ] || cat "$M/slow-after-reload" >"$M/docker-slow" ;;
"restart boxfork.service")
	# The daemon writes its key when it first starts.
	mkdir -p "$M/root/var/lib/boxfork"
	echo abx_test_key >"$M/root/var/lib/boxfork/api-key" ;;
"is-active --quiet boxfork.service") [ ! -f "$M/service-down" ] || exit 3 ;;
esac
exit 0'
}

# with_runsc [supported drivers...]
with_runsc() {
	echo "$*" >"$M/runsc-drivers"
	stub runsc '
echo "runsc $*" >>"$M/calls"
case "$*" in
--version) echo "runsc version release-20261117.0" ;;
"nvproxy list-supported-drivers") tr " " "\n" <"$M/runsc-drivers" ;;
install*) : >"$M/runsc-registered" ;;
esac'
}

# with_gpus <count> <driver>
with_gpus() {
	echo "$1 $2" >"$M/gpus"
	stub nvidia-smi '
read -r n driver <"$M/gpus"
[ "$n" -gt 0 ] || exit 9
i=0; while [ "$i" -lt "$n" ]; do echo "$driver"; i=$((i+1)); done'
}

with_apt() {
	stub dpkg 'echo amd64'
	stub gpg '
echo "gpg $*" >>"$M/calls"
while [ "$#" -gt 0 ]; do case "$1" in -o) out="$2"; shift 2 ;; *) shift ;; esac; done
echo keyring >"$out"'
	# Installing a package puts its programs on the machine.
	# $M/apt-busy is how many more times "apt-get update" finds the package
	# lists held by something else.
	# The sources apt reads are those of /etc/apt/sources.list and of the
	# files in sources.list.d, or in the folder that a file named by
	# APT_CONFIG gives instead; each call is recorded with the files it read.
	# A source whose address is a line of $M/apt-broken fails as Microsoft's
	# did on a runner of GitHub on 13 December 2026.
	stub apt-get '
parts="$M/root/etc/apt/sources.list.d"
if [ -n "${APT_CONFIG:-}" ]; then
	p="$(sed -n "s/^Dir::Etc::sourceparts \"\(.*\)\";\$/\1/p" "$APT_CONFIG")"
	[ -z "$p" ] || parts="$p"
fi
seen=""
for f in "$parts"/*.list "$parts"/*.sources; do [ ! -f "$f" ] || seen="$seen ${f##*/}"; done
echo "apt-get $* [sources:$seen]" >>"$M/calls"
case " $* " in *" install "*) hold apt ;; esac
case " $* " in
*" update "*)
	n="$(cat "$M/apt-busy" 2>/dev/null || echo 0)"
	if [ "$n" -gt 0 ]; then
		echo $((n - 1)) >"$M/apt-busy"
		echo "E: Could not get lock /var/lib/apt/lists/lock. It is held by process 812 (apt-get)" >&2
		echo "E: Unable to lock directory /var/lib/apt/lists/" >&2
		exit 100
	fi
	q="$(printf "\047")"
	bad=no
	while read -r url; do
		if cat "$M/root/etc/apt/sources.list" "$parts"/*.list "$parts"/*.sources 2>/dev/null | grep -qF "$url"; then
			echo "E: Failed to fetch $url/dists/noble/InRelease  403  Forbidden [IP: 13.107.246.40 443]" >&2
			echo "E: The repository ${q}$url noble InRelease${q} is no longer signed." >&2
			bad=yes
		fi
	done <"$M/apt-broken"
	[ "$bad" = no ] || exit 100 ;;
esac
for a in "$@"; do
	case "$a" in
	runsc) cp "$M/packages/runsc" "$M/bin/runsc" ;;
	nvidia-container-toolkit) cp "$M/packages/nvidia-ctk" "$M/bin/nvidia-ctk" ;;
	certbot) cp "$M/packages/certbot" "$M/bin/certbot"; cp "$M/packages/python3" "$M/bin/python3" ;;
	esac
done
exit 0'
	: >"$M/apt-broken"
	mkdir -p "$M/packages"
	(
		with_runsc ${RUNSC_DRIVERS:-}
		mv "$M/bin/runsc" "$M/packages/runsc"
	)
	stub nvidia-ctk 'echo "nvidia-ctk $*" >>"$M/calls"'
	mv "$M/bin/nvidia-ctk" "$M/packages/nvidia-ctk"
	serve_text https://gvisor.dev/archive.key "gvisor key"
	serve_text https://nvidia.github.io/libnvidia-container/gpgkey "nvidia key"
	serve_text https://nvidia.github.io/libnvidia-container/stable/deb/nvidia-container-toolkit.list "deb https://nvidia.github.io/libnvidia-container/stable/deb/\$(ARCH) /"
}

# with_domain: apt has the package of certbot, which brings python3 with it,
# and box.example.com points at this machine. $M/dns holds a line "name
# address" for each name that DNS knows; $M/port80 says what a request to the
# name on port 80 reaches (see curl). With $M/port80-taken, nginx has port 80
# here; with $M/certbot-fails, the authority refuses with that message.
with_domain() {
	with_apt
	echo "box.example.com 203.0.113.7" >"$M/dns"
	echo here >"$M/port80"
	stub getent '
[ "$1" = ahosts ] || exit 2
grep -q "^$2 " "$M/dns" 2>/dev/null || exit 2
grep "^$2 " "$M/dns" | while read -r n a; do printf "%-15s STREAM %s\n%-15s DGRAM\n%-15s RAW\n" "$a" "$n" "$a" "$a"; done'
	stub ss '
case "$*" in
*"sport = :80") [ ! -f "$M/port80-taken" ] || echo "LISTEN 0      511          0.0.0.0:80        0.0.0.0:*    users:((\"$(cat "$M/port80-taken" 2>/dev/null | sed -n 1p)\",pid=$(cat "$M/port80-taken" | sed -n 2p),fd=6))" ;;
*"sport = :443") [ ! -f "$M/port443-taken" ] || echo "LISTEN 0      511          0.0.0.0:443       0.0.0.0:*    users:((\"nginx\",pid=900,fd=7))" ;;
esac'
	# As certbot does: the files in archive/, the links to them in live/,
	# the two folders for root only, and the authority in renewal/.
	stub certbot '
echo "certbot $*" >>"$M/calls"
hold certbot
[ ! -f "$M/certbot-fails" ] || { cat "$M/certbot-fails" >&2; exit 1; }
if [ "$1" = renew ]; then
	[ -f "$M/cert-due" ] || { echo "Certificate not yet due for renewal"; exit 0; }
	set -- certonly --cert-name "$3" --server "$(sed -n "s/^server = //p" "$M/root/etc/letsencrypt/renewal/$3.conf")"
fi
name=""; server="https://acme-v02.api.letsencrypt.org/directory"
while [ "$#" -gt 0 ]; do case "$1" in --cert-name) name="$2"; shift 2 ;; --server) server="$2"; shift 2 ;; *) shift ;; esac; done
le="$M/root/etc/letsencrypt"
n=$(($(cat "$M/certbot-count" 2>/dev/null || echo 0) + 1)); echo "$n" >"$M/certbot-count"
umask 077
mkdir -p "$le/live/$name" "$le/archive/$name" "$le/renewal"
echo "certificate $n" >"$le/archive/$name/fullchain$n.pem"; echo "key $n" >"$le/archive/$name/privkey$n.pem"
ln -sf "../../archive/$name/fullchain$n.pem" "$le/live/$name/fullchain.pem"
ln -sf "../../archive/$name/privkey$n.pem" "$le/live/$name/privkey.pem"
echo "server = $server" >"$le/renewal/$name.conf"
echo "Successfully received certificate."'
	mv "$M/bin/certbot" "$M/packages/certbot"
	# python3 -I -c <program> <token> <seconds>: the server of the check on
	# port 80, until it is stopped. It tells curl its token, and where it
	# was started from. With $M/probe-fails it fails for another reason.
	stub python3 '
echo "python3 $1 $2 ... $4 $5" >>"$M/calls"
pwd >"$M/python3-pwd"
echo "$$" >"$M/probe-pid"
rm -f "$M/listener-token" "$M/listener-dead"
if [ -f "$M/port80-taken" ] && kill -0 "$(sed -n 2p "$M/port80-taken")" 2>/dev/null; then
	: >"$M/listener-dead"
	echo "port 80: Address already in use" >&2
	exit 1
fi
if [ -f "$M/probe-fails" ]; then
	: >"$M/listener-dead"
	echo "SyntaxError: invalid syntax" >&2
	exit 1
fi
trap '"'"'kill "$s" 2>/dev/null; rm -f "$M/listener-token"; exit 0'"'"' TERM
'"$REAL_SLEEP"' 30 &
s=$!
echo "$s" >"$M/probe-sleep-pid"
if [ "$(cat "$M/hold" 2>/dev/null)" = probe ]; then '"$REAL_SLEEP"' 3 & wait "$!"; fi
echo "$4" >"$M/listener-token"
wait "$s"'
	mv "$M/bin/python3" "$M/packages/python3"
}

# An boxfork build: a program that answers as the real one does where the
# installer looks. $M/boxfork-exec-says is what a command in a sandbox
# prints, $M/boxfork-info-says what "info" prints.
#
# As with the real one, everything but "version" is a question to the
# daemon, and the daemon answers only a caller that sends its key, which the
# real CLI finds by itself only for an address that is plainly this machine.
# Over HTTPS the daemon's certificate is for its public name, so at a local
# address it is trusted only when the caller was told which one to expect.
make_boxfork() {
	cat >"$1" <<EOF
#!/bin/sh
echo "boxfork \$* [\${BOXFORK_URL:-}]" >>"$M/calls"
[ -z "\${BOXFORK_PIN_CERT:-}" ] || echo "boxfork-pin \$BOXFORK_PIN_CERT" >>"$M/calls"
if [ "\$1" = version ]; then echo "${2:-0.1.0}"; exit 0; fi
[ ! -f "$M/daemon-down" ] || { echo "cannot reach the daemon" >&2; exit 1; }
key="\${BOXFORK_API_KEY:-}"
case "\${BOXFORK_URL:-}" in
https://*) [ -n "\${BOXFORK_PIN_CERT:-}" ] || { echo "the certificate is not valid for this address" >&2; exit 1; } ;;
http://127.0.0.1:* | http://localhost:*) [ -n "\$key" ] || key="\$(cat "$M/root/var/lib/boxfork/api-key" 2>/dev/null)" ;;
esac
[ -n "\$key" ] && [ "\$key" = "\$(cat "$M/root/var/lib/boxfork/api-key" 2>/dev/null)" ] || { echo "unauthorized: missing or wrong API key" >&2; exit 1; }
case "\$1" in
info) cat "$M/boxfork-info-says" 2>/dev/null || echo "isolation                                       gvisor" ;;
create) [ ! -f "$M/create-fails" ] || { echo "no image" >&2; exit 1; }; echo sbx_test ;;
exec) cat "$M/boxfork-exec-says" 2>/dev/null || echo sandbox-ok ;;
kill) echo sbx_test ;;
esac
EOF
	chmod +x "$1"
}

# install [options...]: runs the installer on the machine. Its output goes
# to $M/out, its exit status to $STATUS.
install() {
	(
		cd "$M" || exit 99
		umask "${UMASK:-022}"
		env -i PATH="$M/bin:$M/tools" HOME="$M" BOXFORK_INSTALL_ROOT="$M/root" \
			STUB_OS="${STUB_OS:-Linux}" STUB_ARCH="${STUB_ARCH:-x86_64}" STUB_KERNEL="${STUB_KERNEL:-6.8.0-45-generic}" \
			${EXTRA_ENV:-} "$SH" "$SCRIPT" "$@"
	) >"$M/out" 2>&1
	STATUS=$?
}

# startup [VAR=value...]: runs the cloud first-boot script on the machine.
startup() {
	(
		cd "$M" || exit 99
		env -i PATH="$M/bin:$M/tools" HOME="$M" BOXFORK_INSTALL_ROOT="$M/root" \
			STUB_OS="${STUB_OS:-Linux}" STUB_ARCH="${STUB_ARCH:-x86_64}" STUB_KERNEL="${STUB_KERNEL:-6.8.0-45-generic}" \
			"$@" "$SH" "$STARTUP"
	) >"$M/out" 2>&1
	STATUS=$?
}

# a_release: the network serves a whole release at https://releases.example.com/v1.
a_release() {
	make_boxfork "$M/boxfork"
	(cd "$M" && tar -czf a.tar.gz boxfork)
	serve https://releases.example.com/v1/boxfork-linux-amd64.tar.gz "$M/a.tar.gz"
	serve_text https://releases.example.com/v1/boxfork-linux-amd64.tar.gz.sha256 "$(sum256 "$M/a.tar.gz")  boxfork-linux-amd64.tar.gz"
	serve https://releases.example.com/v1/install.sh "$SCRIPT"
}

# ------------------------------------------------------------------- checks

t() {
	COUNT=$((COUNT + 1))
	NAME="$1"
	OK=1
	unset STUB_OS STUB_ARCH STUB_KERNEL EXTRA_ENV RUNSC_DRIVERS UMASK
	new_machine
}
fail() {
	OK=0
	FAILED=$((FAILED + 1))
	printf 'FAIL %s: %s\n' "$NAME" "$1"
	sed 's/^/    | /' "$M/out" 2>/dev/null | tail -n 25
}
done_t() { [ "$OK" = 0 ] || printf 'ok   %s\n' "$NAME"; }

status() { [ "$STATUS" = "$1" ] || fail "exit status $STATUS, want $1"; }
refused() { [ "$STATUS" != 0 ] || fail "it went through, want a refusal"; }
says() { grep -qF -- "$1" "$M/out" || fail "output lacks: $1"; }
says_not() { ! grep -qF -- "$1" "$M/out" || fail "output has: $1"; }
# said <n> <text>: on how many lines of the output the text is.
said() { [ "$(grep -cF -- "$2" "$M/out")" = "$1" ] || fail "said $(grep -cF -- "$2" "$M/out") times, want $1: $2"; }
called() { grep -qF -- "$1" "$M/calls" || fail "never ran: $1"; }
not_called() { ! grep -qF -- "$1" "$M/calls" || fail "ran: $1"; }
exists() { [ -e "$M/root$1" ] || fail "missing: $1"; }
absent() { [ ! -e "$M/root$1" ] || fail "should not exist: $1"; }
file_has() { grep -qF -- "$2" "$M/root$1" 2>/dev/null || fail "$1 lacks: $2"; }
file_lacks() { ! grep -qF -- "$2" "$M/root$1" 2>/dev/null || fail "$1 has: $2"; }
# file_line <path> <line>: the file has exactly this line, whole.
file_line() { grep -qxF -- "$2" "$M/root$1" 2>/dev/null || fail "$1 has no line: $2"; }
# lines <n> <path> <pattern>: how many lines of the file match.
lines() { [ "$(grep -c -- "$3" "$M/root$2" 2>/dev/null)" = "$1" ] || fail "$2 has $(grep -c -- "$3" "$M/root$2" 2>/dev/null) lines matching $3, want $1"; }
# ran <n> <text>: how often something was run. (Not named "times": that is a
# command of the shell itself, which a function cannot stand in for.)
ran() { [ "$(grep -cF -- "$2" "$M/calls")" = "$1" ] || fail "ran $(grep -cF -- "$2" "$M/calls") times, want $1: $2"; }
# mode <path> <as ls shows it>
mode() { [ "$(ls -ld "$M/root$1" 2>/dev/null | cut -c1-10)" = "$2" ] || fail "$1 is $(ls -ld "$M/root$1" 2>/dev/null | cut -c1-10), want $2"; }
# A certificate and key for the tests of HTTPS: the installer only looks at
# whether the files are there.
with_cert() {
	echo "-----BEGIN CERTIFICATE-----" >"$M/box.pem"
	echo "-----BEGIN PRIVATE KEY-----" >"$M/box.key"
}

# A machine as most are: Docker and systemd running, gVisor installed, no
# GPU, and an boxfork build at $M/boxfork.
usual() {
	with_docker
	with_systemd
	with_runsc
	make_boxfork "$M/boxfork"
}

# ------------------------------------------------------------------ refusals

t "only Linux"
usual
STUB_OS=Darwin install --from "$M/boxfork"
refused; says "runs sandboxes on Linux"; absent /usr/local/bin/boxfork
says "install-client.sh of a release installs the client"
done_t

t "on a Mac, the installer of a release names the installer of the client"
usual
STUB_OS=Darwin EXTRA_ENV="BOXFORK_RELEASE_URL=https://releases.example.com/v1/" install
refused; says "runs sandboxes on Linux"; absent /usr/local/bin/boxfork
says "run without sudo: curl -fsSL https://releases.example.com/v1/install-client.sh | sh"
not_called "curl"
done_t

t "an unknown chip type"
usual
STUB_ARCH=riscv64 install --from "$M/boxfork"
refused; says "unsupported chip type riscv64"
done_t

t "an unknown option"
usual
install --frm "$M/boxfork"
refused; says "unknown option --frm"
done_t

t "an option without its value"
usual
install --listen
refused; says "--listen needs a value"
done_t

t "an isolation that does not exist"
usual
install --from "$M/boxfork" --isolation strong
refused; says 'must be auto, gvisor or container'; absent /usr/local/bin/boxfork
done_t

t "a listen address without a port"
usual
install --from "$M/boxfork" --listen 0.0.0.0
refused; says "must be host:port"
done_t

t "a line break in a setting"
usual
install --from "$M/boxfork" --extra-args "--max-sandboxes 4
ExecStartPre=/bin/evil"
refused; says "cannot contain a line break"; absent /etc/boxfork/boxfork.env
done_t

# Without the scratch folder the installer would write to this computer, so
# this one is only run by a user who is not root, whom it must refuse.
if [ "$(id -u)" != 0 ]; then
	t "not root"
	usual
	(
		cd "$M" && env -i PATH="$M/bin:$M/tools" "$SH" "$SCRIPT" --from "$M/boxfork"
	) >"$M/out" 2>&1
	STATUS=$?
	refused; says "run this as root"; not_called "docker"
	done_t
fi

# -------------------------------------------------------------------- Docker

t "no Docker, and told not to install it"
with_systemd; with_runsc; make_boxfork "$M/boxfork"
install --from "$M/boxfork" --no-docker
refused; says "Docker is not installed and --no-docker was given"; not_called "curl https://get.docker.com"
done_t

t "no Docker: it is installed with Docker's script"
with_systemd; with_runsc; make_boxfork "$M/boxfork"
cat >"$M/get-docker.sh" <<EOF
echo "get-docker ran" >>"$M/calls"
cat >"$M/bin/docker" <<'EOD'
#!/bin/sh
case "\$1" in info) echo " Runtimes: runc runsc" ;; version) echo 27.3.1 ;; esac
EOD
chmod +x "$M/bin/docker"
EOF
serve https://get.docker.com "$M/get-docker.sh"
install --from "$M/boxfork"
status 0; called "get-docker ran"; called "systemctl enable --now docker"; says "Docker is running: 27.3.1"
ran 1 "get-docker ran"; not_called "sleep 20"
done_t

# Docker's script as it is when something else holds the package manager:
# it fails $1 times and then installs Docker.
flaky_docker_script() {
	echo "$1" >"$M/docker-script-fails"
	cat >"$M/get-docker.sh" <<EOF
echo "get-docker ran" >>"$M/calls"
n="\$(cat "$M/docker-script-fails")"
if [ "\$n" -gt 0 ]; then echo \$((n - 1)) >"$M/docker-script-fails"; echo "E: Could not get lock /var/lib/dpkg/lock-frontend" >&2; exit 100; fi
cat >"$M/bin/docker" <<'EOD'
#!/bin/sh
case "\$1" in info) echo " Runtimes: runc runsc" ;; version) echo 27.3.1 ;; esac
EOD
chmod +x "$M/bin/docker"
rm -f "$M/no-docker-unit"
EOF
	serve https://get.docker.com "$M/get-docker.sh"
}

t "no Docker: Docker's script is given another go when it fails"
with_systemd; with_runsc; make_boxfork "$M/boxfork"
flaky_docker_script 2
install --from "$M/boxfork"
status 0; ran 3 "get-docker ran"; ran 2 "sleep 20"; says "trying again shortly"; says "Docker is running: 27.3.1"; exists /usr/local/bin/boxfork
done_t

t "no Docker: Docker's script that keeps failing is given up on"
with_systemd; with_runsc; make_boxfork "$M/boxfork"
flaky_docker_script 9
install --from "$M/boxfork"
refused; ran 3 "get-docker ran"; ran 2 "sleep 20"; says "Docker's install script failed 3 times"; absent /usr/local/bin/boxfork
done_t

t "Docker's script that leaves no service of that name is not taken for a working Docker"
with_systemd; with_runsc; make_boxfork "$M/boxfork"
flaky_docker_script 0
printf '%s\n' ": >'$M/no-docker-unit'" >>"$M/get-docker.sh"
serve https://get.docker.com "$M/get-docker.sh"
install --from "$M/boxfork"
refused; says "not run by a systemd service named docker.service"; not_called "runsc install"; absent /usr/local/bin/boxfork
done_t

t "Docker's command without its engine, from an install that was cut short: the install is finished"
usual
rm -f "$M/bin/dockerd"; : >"$M/no-docker-unit"; : >"$M/docker-down"
flaky_docker_script 0
install --from "$M/boxfork"
status 0; says "an install that was cut short"; ran 1 "get-docker ran"; says_not "not run by a systemd service"; exists /usr/local/bin/boxfork
# Not when told to leave Docker alone.
: >"$M/no-docker-unit"; : >"$M/docker-down"; with_docker; rm -f "$M/bin/dockerd"; : >"$M/calls"
install --from "$M/boxfork" --no-docker
refused; says "its service is not, and --no-docker was given"; not_called "get-docker ran"
done_t

t "Docker Desktop, or another engine under Docker's name, is not installed over"
usual
rm -f "$M/bin/dockerd"; : >"$M/no-docker-unit"; : >"$M/docker-down"
flaky_docker_script 0
mkdir -p "$M/root/opt/docker-desktop"
install --from "$M/boxfork"
refused; says "not run by a systemd service named docker.service"; not_called "get-docker ran"
rm -rf "$M/root/opt/docker-desktop"
stub docker 'case "$1" in --version) echo "podman version 5.2.2" ;; info) exit 1 ;; esac'
install --from "$M/boxfork"
refused; says "not run by a systemd service named docker.service"; not_called "get-docker ran"
done_t

t "Docker installed but stopped: it is started"
usual
: >"$M/docker-down"
install --from "$M/boxfork"
status 0; called "systemctl enable --now docker"; says "starting it"
done_t

t "Docker installed and will not start"
usual
: >"$M/docker-down"
stub systemctl 'echo "systemctl $*" >>"$M/calls"; exit 0'
install --from "$M/boxfork"
refused; says '"docker info" fails'; absent /usr/local/bin/boxfork
# It stops there: a Docker that is installed is not installed again over.
says_not "Installing it with Docker's own script"; not_called "get.docker.com"
done_t

t "Docker that is not a systemd service of that name: refused before anything is changed"
usual
: >"$M/no-docker-unit"
install --from "$M/boxfork"
refused; says "not run by a systemd service named docker.service"; says "Nothing was changed"
not_called "runsc install"; not_called "systemctl reload docker"; absent /usr/local/bin/boxfork; absent /etc/systemd/system/boxfork.service
done_t

t "Docker without that service, stopped: not started by guesswork either"
usual
: >"$M/no-docker-unit"; : >"$M/docker-down"
install --from "$M/boxfork"
refused; says "not run by a systemd service named docker.service"; not_called "systemctl enable --now docker"
done_t

t "Docker that will not reload its settings is not restarted under running containers"
usual
: >"$M/reload-fails"; echo "3f2a9c1d0b7e" >"$M/docker-ps"
install --from "$M/boxfork"
refused; says "restarting it would stop the containers that are running"; not_called "systemctl restart docker"; absent /usr/local/bin/boxfork
done_t

t "Docker that will not reload its settings and will not say what runs is not restarted"
usual
: >"$M/reload-fails"; : >"$M/docker-ps-fails"
install --from "$M/boxfork"
refused; says "would not say whether any are"; not_called "systemctl restart docker"; absent /usr/local/bin/boxfork
done_t

t "Docker that will not reload its settings is restarted when nothing runs in it"
usual
: >"$M/reload-fails"
install --from "$M/boxfork"
status 0; called "systemctl restart docker"; exists /usr/local/bin/boxfork
done_t

t "Docker is given a moment after a reload, in whole seconds"
usual
echo 2 >"$M/slow-after-reload"
install --from "$M/boxfork"
status 0; ran 2 "sleep 1"; called "boxfork create"
done_t

t "an upgrade does not restart Docker"
usual
install --from "$M/boxfork"
make_boxfork "$M/boxfork2" 0.2.0
install --from "$M/boxfork2"
status 0; says "version 0.2.0"; not_called "systemctl restart docker"; not_called "systemctl stop docker"
done_t

t "without systemd Docker is told to read its settings again by signal"
with_docker; with_runsc; make_boxfork "$M/boxfork"
stub pkill 'echo "pkill $*" >>"$M/calls"'
install --from "$M/boxfork"
status 0; called "pkill -HUP -x dockerd"; not_called "systemctl"; says_not "restart Docker yourself"
done_t

t "without systemd and without pkill the person is told to restart Docker"
with_docker; with_runsc; make_boxfork "$M/boxfork"
install --from "$M/boxfork"
status 0; says "restart Docker yourself for the change to count"; says "Warnings from this run"
done_t

t "only the engine: Docker and gVisor are set up and nothing of boxfork is installed"
usual
install --engine-only
status 0; called "runsc install -- --overlay2=none"; called "systemctl reload docker"
says "Nothing of boxfork was installed"; says "Docker and gVisor are set up"; says_not "Warnings from this run"
absent /usr/local/bin/boxfork; absent /etc/systemd/system/boxfork.service; absent /etc/boxfork/boxfork.env; not_called "systemctl restart boxfork"
EXTRA_ENV="BOXFORK_ENGINE_ONLY=yes" install
status 0; absent /usr/local/bin/boxfork
done_t

t "only the engine: what went wrong is repeated at the end there too"
with_docker; with_systemd
install --engine-only --no-gvisor
status 0; says "Nothing of boxfork was installed"; says "Warnings from this run"
said 2 "sandboxes will share this machine's kernel"
[ "$(sed -n '/^Warnings from this run:/,$p' "$M/out" | grep -c "sandboxes will share this machine's kernel")" = 1 ] || fail "the warning is not repeated under the heading at the end"
done_t

# -------------------------------------------------------------------- gVisor

t "gVisor present: Docker is given the runtime with file changes on disk"
usual
install --from "$M/boxfork"
status 0; called "runsc install -- --overlay2=none"; not_called "nvproxy=true"; called "systemctl reload docker"
not_called "apt-get"; says 'Docker now has the "runsc" runtime'; says_not "Warnings from this run"
done_t

t "Docker that does not list the runtime after gVisor was set up is called out"
usual
: >"$M/no-runsc-runtime"
install --from "$M/boxfork"
status 0; says 'Docker does not list the "runsc" runtime'; says_not 'Docker now has the "runsc" runtime'; says "Warnings from this run"
install --engine-only
status 0; says "gVisor is not in use yet"; says_not "Docker and gVisor are set up"; says "Warnings from this run"
done_t

t "gVisor set up, and the daemon says sandboxes do not run under it: called out"
usual
printf '%s\n' 'isolation                                       container (trusted code only)' 'why not gvisor                                  the runsc runtime did not start a container' >"$M/boxfork-info-says"
install --from "$M/boxfork"
status 0; says "the daemon says sandboxes do not run under it"; says "Warnings from this run"
# Asked for, it is no surprise.
install --from "$M/boxfork" --isolation container
status 0; says_not "the daemon says sandboxes do not run under it"
done_t

t "the daemon saying sandboxes run under gVisor is taken at its word"
usual
printf '%s\n' 'isolation                                       gvisor' 'gVisor version                                  release-20261117.0' >"$M/boxfork-info-says"
install --from "$M/boxfork"
status 0; says_not "do not run under it"; says_not "Warnings from this run"
done_t

t "no gVisor, apt: installed from gVisor's repository"
with_docker; with_systemd; with_apt; make_boxfork "$M/boxfork"
install --from "$M/boxfork"
status 0; called "apt-get -o DPkg::Lock::Timeout=300 install -y -qq runsc"; called "runsc install -- --overlay2=none"
file_has /etc/apt/sources.list.d/gvisor.list "https://storage.googleapis.com/gvisor/releases release main"
file_has /etc/apt/sources.list.d/gvisor.list "signed-by=/usr/share/keyrings/gvisor-archive-keyring.gpg"
exists /usr/share/keyrings/gvisor-archive-keyring.gpg
done_t

# The release archive as gVisor publishes it, with its checksum file.
gvisor_archive() {
	mkdir -p "$M/gv/gvisor-bin"
	(
		with_runsc
		mv "$M/bin/runsc" "$M/gv/runsc"
	)
	echo sidecar >"$M/gv/gvisor-bin/sentry"
	(cd "$M/gv" && tar -cjf "$M/gvisor.tar.bz2" runsc gvisor-bin)
	sum="$(sum512 "$M/gvisor.tar.bz2")"
	[ -z "${1:-}" ] || sum="$1"
	echo "$sum  gvisor.tar.bz2" >"$M/gvisor.tar.bz2.sha512"
	serve "https://storage.googleapis.com/gvisor/releases/release/latest/$2/gvisor.tar.bz2" "$M/gvisor.tar.bz2"
	serve "https://storage.googleapis.com/gvisor/releases/release/latest/$2/gvisor.tar.bz2.sha512" "$M/gvisor.tar.bz2.sha512"
}

t "no gVisor, no apt: installed from the release archive, checksum checked"
with_docker; with_systemd; make_boxfork "$M/boxfork"
gvisor_archive "" x86_64
install --from "$M/boxfork"
status 0; exists /usr/local/bin/runsc; exists /usr/local/bin/gvisor-bin/sentry; called "runsc install -- --overlay2=none"
done_t

t "the gVisor archive's owners and modes do not reach the folder Docker runs programs from"
with_docker; with_systemd; make_boxfork "$M/boxfork"
gvisor_archive "" x86_64
chmod 4777 "$M/gv/gvisor-bin/sentry"; chmod 777 "$M/gv/gvisor-bin"
(cd "$M/gv" && tar -cjf "$M/gvisor.tar.bz2" runsc gvisor-bin)
echo "$(sum512 "$M/gvisor.tar.bz2")  gvisor.tar.bz2" >"$M/gvisor.tar.bz2.sha512"
serve https://storage.googleapis.com/gvisor/releases/release/latest/x86_64/gvisor.tar.bz2 "$M/gvisor.tar.bz2"
serve https://storage.googleapis.com/gvisor/releases/release/latest/x86_64/gvisor.tar.bz2.sha512 "$M/gvisor.tar.bz2.sha512"
install --from "$M/boxfork"
status 0; mode /usr/local/bin/gvisor-bin/sentry "-rwxr-xr-x"; mode /usr/local/bin/runsc "-rwxr-xr-x"
[ "$(ls -ld "$M/root/usr/local/bin/gvisor-bin" | cut -c1-10)" = "drwxr-xr-x" ] || fail "gvisor-bin is $(ls -ld "$M/root/usr/local/bin/gvisor-bin" | cut -c1-10)"
done_t

t "a gVisor archive without runsc in it, or with a link in its place, is not installed"
with_docker; with_systemd; make_boxfork "$M/boxfork"
mkdir -p "$M/gv/gvisor-bin"; echo sidecar >"$M/gv/gvisor-bin/sentry"
(cd "$M/gv" && tar -cjf "$M/gvisor.tar.bz2" gvisor-bin)
echo "$(sum512 "$M/gvisor.tar.bz2")  gvisor.tar.bz2" >"$M/gvisor.tar.bz2.sha512"
serve https://storage.googleapis.com/gvisor/releases/release/latest/x86_64/gvisor.tar.bz2 "$M/gvisor.tar.bz2"
serve https://storage.googleapis.com/gvisor/releases/release/latest/x86_64/gvisor.tar.bz2.sha512 "$M/gvisor.tar.bz2.sha512"
install --from "$M/boxfork"
refused; says 'holds no "runsc" program'; absent /usr/local/bin/gvisor-bin; absent /usr/local/bin/boxfork
ln -s /bin/sh "$M/gv/runsc"
(cd "$M/gv" && tar -cjf "$M/gvisor.tar.bz2" runsc gvisor-bin)
echo "$(sum512 "$M/gvisor.tar.bz2")  gvisor.tar.bz2" >"$M/gvisor.tar.bz2.sha512"
serve https://storage.googleapis.com/gvisor/releases/release/latest/x86_64/gvisor.tar.bz2 "$M/gvisor.tar.bz2"
serve https://storage.googleapis.com/gvisor/releases/release/latest/x86_64/gvisor.tar.bz2.sha512 "$M/gvisor.tar.bz2.sha512"
install --from "$M/boxfork"
refused; says 'holds no "runsc" program'; absent /usr/local/bin/runsc; absent /usr/local/bin/gvisor-bin
done_t

t "the archive for the machine's chip type is the one fetched"
with_docker; with_systemd; make_boxfork "$M/boxfork"
gvisor_archive "" aarch64
STUB_ARCH=aarch64 install --from "$M/boxfork"
status 0; called "releases/release/latest/aarch64/gvisor.tar.bz2"; exists /usr/local/bin/runsc
done_t

t "a gVisor archive that fails its checksum is not installed"
with_docker; with_systemd; make_boxfork "$M/boxfork"
echo other >"$M/other"
gvisor_archive "$(sum512 "$M/other")" x86_64
install --from "$M/boxfork"
refused; says "did not match its checksum"; absent /usr/local/bin/runsc; absent /usr/local/bin/boxfork
done_t

t "a gVisor checksum file that holds no checksum does not pass for one"
with_docker; with_systemd; make_boxfork "$M/boxfork"
gvisor_archive "<html>not found</html>" x86_64
install --from "$M/boxfork"
refused; says "is not a SHA-512"; says_not "did not match its checksum"; absent /usr/local/bin/runsc; absent /usr/local/bin/boxfork
done_t

t "a gVisor checksum in capitals is the same checksum"
with_docker; with_systemd; make_boxfork "$M/boxfork"
gvisor_archive "" x86_64
tr 'a-f' 'A-F' <"$M/gvisor.tar.bz2.sha512" | sed 's/GVISOR.TAR.BZ2/gvisor.tar.bz2/' >"$M/upper"
serve https://storage.googleapis.com/gvisor/releases/release/latest/x86_64/gvisor.tar.bz2.sha512 "$M/upper"
install --from "$M/boxfork"
status 0; exists /usr/local/bin/runsc
done_t

t "gVisor from an earlier run is found though root's PATH leaves its folder out"
with_docker; with_systemd; make_boxfork "$M/boxfork"
(with_runsc; mkdir -p "$M/root/usr/local/bin"; mv "$M/bin/runsc" "$M/root/usr/local/bin/runsc")
install --from "$M/boxfork"
status 0; called "runsc install -- --overlay2=none"; not_called "curl https://storage.googleapis.com/gvisor"; not_called "apt-get"
done_t

t "no gVisor, no apt, and nothing to unpack its archive with"
with_docker; with_systemd; make_boxfork "$M/boxfork"
rm -f "$M/tools/bzip2"
gvisor_archive "" x86_64
install --from "$M/boxfork"
refused; says "no bzip2 to unpack it"; absent /usr/local/bin/runsc; absent /usr/local/bin/boxfork
# Said before anything is unpacked, not after tar has failed at it.
absent /usr/local/bin; says_not "Cannot exec"; says_not "tar:"
done_t

t "package lists that are busy are waited for"
with_docker; with_systemd; with_apt; make_boxfork "$M/boxfork"
echo 2 >"$M/apt-busy"
install --from "$M/boxfork"
status 0; ran 2 "sleep 6"; says "trying again shortly"; called "apt-get -o DPkg::Lock::Timeout=300 install -y -qq runsc"; called "runsc install"
done_t

t "package lists that never come are given up on"
with_docker; with_systemd; with_apt; make_boxfork "$M/boxfork"
echo 1000 >"$M/apt-busy"
install --from "$M/boxfork"
refused; says '"apt-get update" keeps failing'; ran 19 "sleep 6"; absent /usr/local/bin/boxfork
done_t

# The package sources of a runner of GitHub: the distribution's in
# ubuntu.sources, and Microsoft's, which boxfork does not need.
UBUNTU=http://archive.ubuntu.com/ubuntu
MICROSOFT=https://packages.microsoft.com/ubuntu/24.04/prod
with_sources() {
	mkdir -p "$M/root/etc/apt/sources.list.d"
	printf 'Types: deb\nURIs: %s\nSuites: noble noble-updates\nComponents: main universe\n' "$UBUNTU" >"$M/root/etc/apt/sources.list.d/ubuntu.sources"
	echo "deb [arch=amd64,arm64,armhf signed-by=/usr/share/keyrings/microsoft-prod.gpg] $MICROSOFT noble main" >"$M/root/etc/apt/sources.list.d/microsoft-prod.list"
}
# broken <address>: the server of that source refuses.
broken() { echo "$1" >>"$M/apt-broken"; }

t "a broken source that boxfork does not need: the install goes on, and says which source"
with_docker; with_systemd; with_apt; with_sources; make_boxfork "$M/boxfork"
broken "$MICROSOFT"
install --from "$M/boxfork"
status 0; exists /usr/local/bin/boxfork; called "runsc install -- --overlay2=none"
# gVisor's lists were fetched, with the distribution's, before runsc was installed.
called "apt-get update -qq [sources: gvisor.list ubuntu.sources]"; called "install -y -qq runsc"
says "failed for $MICROSOFT (in /etc/apt/sources.list.d/microsoft-prod.list), which boxfork does not need"
# Said once where it happens, and once more at the end: not again at the next update.
said 2 "which boxfork does not need"; not_called "sleep 6"
done_t

t "a broken source of the distribution stops the install, and the message names it"
with_docker; with_systemd; with_apt; with_sources; make_boxfork "$M/boxfork"
broken "$MICROSOFT"; broken "$UBUNTU"
install --from "$M/boxfork"
refused; says '"apt-get update" keeps failing'; says "It fails for $UBUNTU, which boxfork needs. Nothing more was installed."
not_called "install -y -qq"; absent /usr/local/bin/boxfork; not_called "sleep 6"
done_t

t "a broken source of Docker stops the install, and the message names it"
with_docker; with_systemd; with_apt; with_sources; make_boxfork "$M/boxfork"
echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu noble stable" >"$M/root/etc/apt/sources.list.d/docker.list"
broken https://download.docker.com/linux/ubuntu
install --from "$M/boxfork"
refused; says "It fails for https://download.docker.com/linux/ubuntu, which boxfork needs."; not_called "install -y -qq"; absent /usr/local/bin/boxfork
done_t

t "a broken source of gVisor stops the install, and the message names it"
with_docker; with_systemd; with_apt; with_sources; make_boxfork "$M/boxfork"
broken https://storage.googleapis.com/gvisor/releases
install --from "$M/boxfork"
refused; says "It fails for https://storage.googleapis.com/gvisor/releases, which boxfork needs."; not_called "install -y -qq runsc"; absent /usr/local/bin/boxfork
done_t

t "package lists that are busy are waited for, and a broken source after that is not"
with_docker; with_systemd; with_apt; with_sources; make_boxfork "$M/boxfork"
echo 2 >"$M/apt-busy"; broken "$MICROSOFT"
install --from "$M/boxfork"
status 0; ran 2 "sleep 6"; says "trying again shortly"; says "which boxfork does not need"; called "install -y -qq runsc"
done_t

t "no broken source: each update reads every source, and nothing is said about sources"
with_docker; with_systemd; with_apt; with_sources; make_boxfork "$M/boxfork"
install --from "$M/boxfork"
status 0; called "install -y -qq runsc"; says_not "which boxfork does not need"
[ "$(grep -c 'apt-get update' "$M/calls")" = "$(grep -c 'apt-get update.*microsoft-prod.list' "$M/calls")" ] || fail "an update left out a source: $(grep 'apt-get update' "$M/calls")"
done_t

t "no Docker, and a broken source that boxfork does not need: Docker's script reads the sources it needs"
with_systemd; with_apt; with_sources; make_boxfork "$M/boxfork"
broken "$MICROSOFT"
# As Docker's script does: it stops at the first command that fails.
cat >"$M/get-docker.sh" <<EOF
set -e
apt-get -qq update >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu noble stable" >"$M/root/etc/apt/sources.list.d/docker.list"
apt-get -qq update >/dev/null
echo "get-docker ran" >>"$M/calls"
cat >"$M/bin/docker" <<'EOD'
#!/bin/sh
case "\$1" in info) echo " Runtimes: runc runsc" ;; version) echo 27.3.1 ;; esac
EOD
chmod +x "$M/bin/docker"
EOF
serve https://get.docker.com "$M/get-docker.sh"
install --from "$M/boxfork"
status 0; ran 1 "get-docker ran"; says "Docker is running: 27.3.1"; exists /usr/local/bin/boxfork
# Its second update read the source it had just added, and not Microsoft's.
called "apt-get -qq update [sources: docker.list ubuntu.sources]"; said 2 "which boxfork does not need"
done_t

t "files are written for everyone to read, whatever root's umask"
with_docker; with_systemd; with_apt; make_boxfork "$M/boxfork"
# A settings file half-written by a run that was cut short, readable by
# root alone, does not pass that on.
mkdir -p "$M/root/etc/boxfork"; : >"$M/root/etc/boxfork/boxfork.env.new"; chmod 600 "$M/root/etc/boxfork/boxfork.env.new"
UMASK=077 install --from "$M/boxfork"
status 0; absent /etc/boxfork/boxfork.env.new
mode /usr/share/keyrings/gvisor-archive-keyring.gpg "-rw-r--r--"; mode /etc/apt/sources.list.d/gvisor.list "-rw-r--r--"
mode /etc/boxfork/boxfork.env "-rw-r--r--"; mode /usr/local/bin/boxfork "-rwxr-xr-x"
done_t

t "no gVisor, told not to install it: a warning, and the install goes on"
with_docker; with_systemd; make_boxfork "$M/boxfork"
install --from "$M/boxfork" --no-gvisor
status 0; says "Warnings from this run"; exists /usr/local/bin/boxfork
# Said where it happens, and again at the end where it is not scrolled past.
said 2 "sandboxes will share this machine's kernel"
[ "$(sed -n '/^Warnings from this run:/,$p' "$M/out" | grep -c "sandboxes will share this machine's kernel")" = 1 ] || fail "the warning is not repeated under the heading at the end"
done_t

t "no gVisor, told not to install it, and gVisor required"
with_docker; with_systemd; make_boxfork "$M/boxfork"
install --from "$M/boxfork" --no-gvisor --isolation gvisor
refused; says "--isolation gvisor requires it"; absent /usr/local/bin/boxfork
done_t

t "isolation container: gVisor is left alone"
usual
install --from "$M/boxfork" --isolation container
status 0; not_called "runsc install"; says "run only code you trust"; file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=container"
done_t

t "an old kernel is called out"
with_docker; with_systemd; with_apt; make_boxfork "$M/boxfork"
STUB_KERNEL=5.4.0-200-generic install --from "$M/boxfork"
status 0; says "gVisor needs Linux 5.6 or newer and this kernel is 5.4.0-200-generic"
done_t

t "a new enough kernel is not"
with_docker; with_systemd; with_apt; make_boxfork "$M/boxfork"
STUB_KERNEL=5.6.0 install --from "$M/boxfork"
status 0; says_not "gVisor needs Linux 5.6"
done_t

# ---------------------------------------------------------------------- GPUs

t "a GPU machine: toolkit installed, Docker told, gVisor given the GPU switch"
with_docker; with_systemd; RUNSC_DRIVERS="550.54.15 560.35.03" with_apt; make_boxfork "$M/boxfork"
with_gpus 2 560.35.03
install --from "$M/boxfork"
status 0; says "Found 2 NVIDIA GPU(s), driver 560.35.03"
called "apt-get -o DPkg::Lock::Timeout=300 install -y -qq nvidia-container-toolkit"; called "nvidia-ctk runtime configure --runtime=docker"
called "runsc install -- --overlay2=none --nvproxy=true"
says "NVIDIA driver 560.35.03 is one this gVisor supports"; says_not "Warnings from this run"
file_has /etc/apt/sources.list.d/nvidia-container-toolkit.list "signed-by=/usr/share/keyrings/nvidia-container-toolkit-keyring.gpg"
done_t

t "a driver gVisor does not know is called out"
usual
with_runsc 550.54.15 560.35.03
stub nvidia-ctk 'echo "nvidia-ctk $*" >>"$M/calls"'
with_gpus 1 570.86.10
install --from "$M/boxfork"
status 0; says "NVIDIA driver 570.86.10 is not one this gVisor supports"; says "Supported: 550.54.15 560.35.03"; says "Warnings from this run"
done_t

t "a driver that is only the start of a supported one is not taken for it"
usual
with_runsc 550.54.150
stub nvidia-ctk 'echo "nvidia-ctk $*" >>"$M/calls"'
with_gpus 1 550.54.15
install --from "$M/boxfork"
status 0; says "550.54.15 is not one this gVisor supports"
done_t

t "a GPU machine without apt: the toolkit comes from NVIDIA's rpm repository"
with_docker; with_systemd; with_runsc 550.90.07; with_gpus 1 550.90.07; make_boxfork "$M/boxfork"
serve_text https://nvidia.github.io/libnvidia-container/stable/rpm/nvidia-container-toolkit.repo "[nvidia-container-toolkit]"
stub nvidia-ctk 'echo "nvidia-ctk $*" >>"$M/calls"'; mv "$M/bin/nvidia-ctk" "$M/ctk"
stub dnf 'echo "dnf $*" >>"$M/calls"; case "$*" in *nvidia-container-toolkit*) cp "$M/ctk" "$M/bin/nvidia-ctk" ;; esac'
install --from "$M/boxfork"
status 0; called "dnf install -y nvidia-container-toolkit"; file_has /etc/yum.repos.d/nvidia-container-toolkit.repo "[nvidia-container-toolkit]"
called "nvidia-ctk runtime configure --runtime=docker"; called "runsc install -- --overlay2=none --nvproxy=true"; not_called "apt-get"
done_t

t "a GPU machine with yum only"
with_docker; with_systemd; with_runsc 550.90.07; with_gpus 1 550.90.07; make_boxfork "$M/boxfork"
serve_text https://nvidia.github.io/libnvidia-container/stable/rpm/nvidia-container-toolkit.repo "[nvidia-container-toolkit]"
stub yum 'echo "yum $*" >>"$M/calls"'
install --from "$M/boxfork"
status 0; called "yum install -y nvidia-container-toolkit"; not_called "dnf"
# The package left no nvidia-ctk here, so Docker was not told: said, not passed over.
says "Docker was not told about the NVIDIA runtime"; says "Warnings from this run"; not_called "nvidia-ctk runtime configure"
done_t

t "the toolkit already there is not installed again"
usual
stub nvidia-ctk 'echo "nvidia-ctk $*" >>"$M/calls"'
with_gpus 1 560.35.03
install --from "$M/boxfork"
status 0; not_called "apt-get"; called "nvidia-ctk runtime configure --runtime=docker"
done_t

t "a GPU machine, told not to install the toolkit"
usual
with_gpus 1 560.35.03
install --from "$M/boxfork" --no-nvidia-toolkit
status 0; says "GPU sandboxes will fail to start until it is installed"; not_called "nvidia-ctk"
done_t

t "no GPU: nothing of NVIDIA's is touched"
usual
install --from "$M/boxfork"
status 0; not_called "nvidia"; says_not "NVIDIA"
done_t

t "nvidia-smi that does not answer"
usual
with_gpus 0 none
install --from "$M/boxfork"
status 0; says "nvidia-smi is installed but does not answer, and the daemon does not start until it does"; not_called "nvproxy=true"
done_t

t "an NVIDIA device without a driver"
usual
stub lspci 'echo "00:1e.0 3D controller: NVIDIA Corporation Tesla T4 (rev a1)"'
install --from "$M/boxfork"
status 0; says "has an NVIDIA device but no NVIDIA driver"
done_t

# ----------------------------------------------------------------- boxfork

t "nowhere to take boxfork from"
usual
install
refused; says "say where to take boxfork from"; says_not "is not https"; says_not "Downloading"; absent /usr/local/bin/boxfork
done_t

t "a file that is not there"
usual
install --from "$M/nothing-here"
refused; says "is not a file"
done_t

t "the binary itself"
usual
install --from "$M/boxfork"
status 0; exists /usr/local/bin/boxfork; says "version 0.1.0"; absent /usr/local/bin/boxfork.new
done_t

t "a release archive"
usual
(cd "$M" && tar -czf boxfork-linux-amd64.tar.gz boxfork)
install --from "$M/boxfork-linux-amd64.tar.gz"
status 0; exists /usr/local/bin/boxfork; says "version 0.1.0"
done_t

t "an archive with no boxfork in it"
usual
echo hello >"$M/README"
(cd "$M" && tar -czf other.tar.gz README)
install --from "$M/other.tar.gz"
refused; says 'without an "boxfork" file'; absent /usr/local/bin/boxfork
says_not "No such file"; absent /usr/local/bin/boxfork.new; absent /usr/local/bin
done_t

t "a download without a checksum is refused"
usual
serve https://example.com/boxfork.tar.gz "$M/boxfork"
install --from https://example.com/boxfork.tar.gz
refused; says "only installed with a checksum"; not_called "curl https://example.com/boxfork.tar.gz"
done_t

t "a download whose checksum matches"
usual
serve https://example.com/boxfork "$M/boxfork"
install --from https://example.com/boxfork --sha256 "$(sum256 "$M/boxfork")"
status 0; says "Checksum matches"; exists /usr/local/bin/boxfork
done_t

t "a machine with wget and no curl"
usual
rm -f "$M/bin/curl"
stub wget '
out=""; url=""; tries=""
while [ "$#" -gt 0 ]; do
	case "$1" in
	-O) out="$2"; shift 2 ;;
	--tries=*) tries="$1"; shift ;;
	-*) shift ;;
	*) url="$1"; shift ;;
	esac
done
echo "wget $tries $url" >>"$M/calls"
f="$M/urls/$(printf %s "$url" | tr "/:" "__")"
[ -f "$f" ] || exit 8
cp "$f" "$out"'
serve https://dl.example.com/boxfork "$M/boxfork"
install --from https://dl.example.com/boxfork --sha256 "$(sum256 "$M/boxfork")"
status 0; called "wget --tries=3 https://dl.example.com/boxfork"; exists /usr/local/bin/boxfork
done_t

t "a download whose checksum does not match"
usual
serve https://example.com/boxfork "$M/boxfork"
install --from https://example.com/boxfork --sha256 0000000000000000000000000000000000000000000000000000000000000000
refused; says "checksum mismatch"; absent /usr/local/bin/boxfork
done_t

t "a local file is checked too when a checksum is given"
usual
echo other >"$M/other"
install --from "$M/boxfork" --sha256 "$(sum256 "$M/other")"
refused; says "checksum mismatch"; absent /usr/local/bin/boxfork
done_t

t "a checksum that is not one is refused, not skipped"
usual
install --from "$M/boxfork" --sha256 abc
refused; says "is not a SHA-256"; says_not "expected abc"; absent /usr/local/bin/boxfork
# The right length, and not a checksum all the same.
install --from "$M/boxfork" --sha256 zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz
refused; says "is not a SHA-256"; says_not "expected zzzz"; absent /usr/local/bin/boxfork
done_t

t "an empty checksum file at the release address"
usual
(cd "$M" && tar -czf a.tar.gz boxfork)
serve https://releases.example.com/v1/boxfork-linux-amd64.tar.gz "$M/a.tar.gz"
: >"$M/empty"
serve https://releases.example.com/v1/boxfork-linux-amd64.tar.gz.sha256 "$M/empty"
EXTRA_ENV="BOXFORK_RELEASE_URL=https://releases.example.com/v1" install
refused; says "is empty"; says_not "only installed with a checksum"; says_not "Downloading"; absent /usr/local/bin/boxfork
done_t

t "a release address: the archive for this chip type and its checksum"
usual
(cd "$M" && tar -czf a.tar.gz boxfork)
serve https://releases.example.com/v1/boxfork-linux-arm64.tar.gz "$M/a.tar.gz"
serve_text https://releases.example.com/v1/boxfork-linux-arm64.tar.gz.sha256 "$(sum256 "$M/a.tar.gz")  boxfork-linux-arm64.tar.gz"
STUB_ARCH=aarch64 EXTRA_ENV="BOXFORK_RELEASE_URL=https://releases.example.com/v1" install
status 0; called "curl https://releases.example.com/v1/boxfork-linux-arm64.tar.gz.sha256"; says "Checksum matches"; exists /usr/local/bin/boxfork
done_t

t "a build for another machine leaves the old one in place"
usual
install --from "$M/boxfork"
printf '#!/bin/sh\nexit 126\n' >"$M/wrong"; chmod +x "$M/wrong"
install --from "$M/wrong"
refused; says "does not run on this machine"; absent /usr/local/bin/boxfork.new
[ "$("$M/root/usr/local/bin/boxfork" version)" = 0.1.0 ] || fail "the working binary was replaced"
[ "$(ls "$M/root/usr/local/bin" | grep -c .)" = 1 ] || fail "something was left beside the binary: $(ls "$M/root/usr/local/bin" | tr '\n' ' ')"
done_t

t "another run's half-written binary is not written into"
usual
mkdir -p "$M/root/usr/local/bin"; echo "another run's" >"$M/root/usr/local/bin/boxfork.new"
install --from "$M/boxfork"
status 0; exists /usr/local/bin/boxfork; file_line /usr/local/bin/boxfork.new "another run's"
[ "$(ls "$M/root/usr/local/bin" | grep -c .)" = 2 ] || fail "this run left a file of its own: $(ls "$M/root/usr/local/bin" | tr '\n' ' ')"
done_t

# ------------------------------------------------------------------ service

t "the service: settings, unit, enabled and started"
usual
install --from "$M/boxfork" --listen 10.0.0.5:8443 --isolation gvisor --extra-args "--max-sandboxes 8 --gpu-idle-suspend 15m"
status 0
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.5:8443"
file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=gvisor"
file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8 --gpu-idle-suspend 15m"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT="; file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_KEY="
file_has /etc/systemd/system/boxfork.service 'ExecStart=/usr/local/bin/boxfork serve --listen ${BOXFORK_LISTEN} --isolation ${BOXFORK_ISOLATION} --data-dir /var/lib/boxfork --tls-cert ${BOXFORK_TLS_CERT} --tls-key ${BOXFORK_TLS_KEY} $BOXFORK_EXTRA_ARGS'
# Docker is wanted, not required: stopping Docker must not stop the daemon
# for good.
file_has /etc/systemd/system/boxfork.service "Wants=docker.service"
file_has /etc/systemd/system/boxfork.service "After=docker.service"
file_lacks /etc/systemd/system/boxfork.service "Requires="
called "systemctl daemon-reload"; called "systemctl enable boxfork.service"; called "systemctl restart boxfork.service"
says "plain HTTP"; says_not "ssh -N -L"; says_not "HTTPS"
# The daemon is asked at its private address too, which takes its key.
called "boxfork info [http://10.0.0.5:8443]"; called "boxfork create --timeout 2m [http://10.0.0.5:8443]"; says "A sandbox was created"
mode /usr/local/bin/boxfork "-rwxr-xr-x"; mode /etc/boxfork/boxfork.env "-rw-r--r--"; mode /etc/systemd/system/boxfork.service "-rw-r--r--"
done_t

t "by default the API is for this machine only, and the tunnel is shown"
usual
install --from "$M/boxfork"
status 0; file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=127.0.0.1:7070"; file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=auto"
says "ssh -N -L 7070:127.0.0.1:7070"; says_not "plain HTTP"
done_t

t "the test sandbox: created, used, removed"
usual
install --from "$M/boxfork"
status 0; called "boxfork create --timeout 2m"; called "boxfork exec sbx_test echo sandbox-ok"; called "boxfork kill sbx_test"
says "A sandbox was created, ran a command and was removed."
done_t

t "a test sandbox that answers wrongly is called out, and still removed"
usual
echo "exec format error" >"$M/boxfork-exec-says"
install --from "$M/boxfork"
status 0; says "did not answer as expected: exec format error"; called "boxfork kill sbx_test"; says "Warnings from this run"
done_t

t "a test sandbox that cannot be created is called out"
usual
: >"$M/create-fails"
install --from "$M/boxfork"
status 0; says "Warnings from this run"; said 2 "a test sandbox could not be created: no image"
done_t

t "no test sandbox when told so"
usual
install --from "$M/boxfork" --no-self-test
status 0; not_called "boxfork create"
done_t

t "a daemon that never answers is called out"
usual
: >"$M/daemon-down"
install --from "$M/boxfork"
status 0; says "journalctl -u boxfork"; not_called "boxfork create"
says "Warnings from this run"; said 2 "the daemon did not answer within a minute"
done_t

t "a daemon that never answers fails the install for a caller that asks for that"
usual
: >"$M/daemon-down"
install --from "$M/boxfork" --require-daemon
refused; says "the daemon does not answer (--require-daemon)"; says "Warnings from this run"; exists /usr/local/bin/boxfork
EXTRA_ENV="BOXFORK_REQUIRE_DAEMON=yes" install --from "$M/boxfork"
refused; says "the daemon does not answer (--require-daemon)"
rm -f "$M/daemon-down"
install --from "$M/boxfork" --require-daemon
status 0; says_not "--require-daemon"
# Where nothing was to start the daemon there is nothing to hold against it.
: >"$M/daemon-down"
install --from "$M/boxfork" --require-daemon --no-service
status 0
done_t

t "the daemon is asked at the address it listens on"
usual
install --from "$M/boxfork" --listen 0.0.0.0:9000
status 0; called "boxfork info [http://127.0.0.1:9000]"; called "boxfork kill sbx_test [http://127.0.0.1:9000]"
done_t

t "no service when told so: what is said at the end is true of that"
usual; with_cert
install --from "$M/boxfork" --no-service --listen 0.0.0.0:8443 --isolation gvisor --tls-cert "$M/box.pem" --tls-key "$M/box.key" --extra-args "--max-sandboxes 4"
status 0; exists /usr/local/bin/boxfork; absent /etc/systemd/system/boxfork.service; not_called "systemctl restart boxfork"
says "No service runs the daemon on this machine"
says "    boxfork serve --listen 0.0.0.0:8443 --isolation gvisor --data-dir /var/lib/boxfork --tls-cert $M/box.pem --tls-key $M/box.key --max-sandboxes 4"
# Nothing is served yet, and no settings file was written.
says_not "The API is served over HTTPS"; says_not "journalctl"; says_not "boxfork.env"; says_not "API address"
absent /etc/boxfork/boxfork.env
done_t

t "without systemd the files are written and the person is told how to start the daemon as it was set"
with_docker; with_runsc; make_boxfork "$M/boxfork"; with_cert
stub pkill 'exit 0'
install --from "$M/boxfork" --listen 0.0.0.0:8443 --tls-cert "$M/box.pem" --tls-key "$M/box.key" --extra-args "--max-sandboxes 4"
status 0; exists /etc/systemd/system/boxfork.service; says "systemd is not running here"; not_called "boxfork create"
said 3 "boxfork serve --listen 0.0.0.0:8443 --isolation auto --data-dir /var/lib/boxfork --tls-cert $M/box.pem --tls-key $M/box.key --max-sandboxes 4"
says_not "The API is served over HTTPS"; says_not "journalctl"; says "once systemd runs it: /etc/boxfork/boxfork.env"
done_t

t "plain settings, no service: the command to run has no HTTPS in it"
usual
install --from "$M/boxfork" --no-service
status 0; says "    boxfork serve --listen 127.0.0.1:7070 --isolation auto --data-dir /var/lib/boxfork"; says_not "--tls-cert"
done_t

# ------------------------------------------------------- again, and removal

t "a second run upgrades and keeps the settings it was not given"
usual
install --from "$M/boxfork" --listen 10.0.0.5:8443 --isolation gvisor --extra-args "--max-sandboxes 8"
make_boxfork "$M/boxfork2" 0.2.0
install --from "$M/boxfork2"
status 0; says "version 0.2.0"
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.5:8443"
file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=gvisor"
file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8"
[ "$(grep -c 'systemctl restart boxfork.service' "$M/calls")" = 2 ] || fail "the service was not restarted for the new binary"
done_t

t "a second run changes the settings it is given"
usual
install --from "$M/boxfork" --listen 10.0.0.5:8443 --extra-args "--max-sandboxes 8"
install --from "$M/boxfork" --listen 127.0.0.1:7070 --extra-args ""
status 0
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=127.0.0.1:7070"
! grep -q "max-sandboxes" "$M/root/etc/boxfork/boxfork.env" || fail "the extra flags were kept though they were set to nothing"
done_t

t "HTTPS: the daemon is asked over HTTPS, trusting the certificate it was given"
usual; with_cert
install --from "$M/boxfork" --listen 0.0.0.0:443 --tls-cert "$M/box.pem" --tls-key "$M/box.key"
status 0
file_has /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=$M/box.pem"
file_has /etc/boxfork/boxfork.env "BOXFORK_TLS_KEY=$M/box.key"
called "boxfork info [https://127.0.0.1:443]"; called "boxfork-pin $M/box.pem"; called "boxfork create --timeout 2m [https://127.0.0.1:443]"
says "The daemon answers over HTTPS"; says "A sandbox was created"
says "The API is served over HTTPS"; says "https://<the name the certificate is for>:443"; says_not "plain HTTP"; says_not "ssh -N -L"
done_t

t "HTTPS: a daemon that does not answer over it is called out"
usual; with_cert
: >"$M/daemon-down"
install --from "$M/boxfork" --listen 0.0.0.0:443 --tls-cert "$M/box.pem" --tls-key "$M/box.key"
status 0; says "the daemon did not answer within a minute"; says_not "The daemon answers over HTTPS"; not_called "boxfork create"
done_t

t "HTTPS: a certificate without its key"
usual; with_cert
install --from "$M/boxfork" --tls-cert "$M/box.pem"
refused; says "--tls-cert and --tls-key go together"; absent /etc/boxfork/boxfork.env; absent /usr/local/bin/boxfork
# That is the whole complaint: the missing one is not also called a bad path.
says_not "as a full path"; says_not "is not a file"
install --from "$M/boxfork" --tls-key "$M/box.key"
refused; says "--tls-cert and --tls-key go together"; says_not "as a full path"; says_not "is not a file"
done_t

t "HTTPS: a certificate that is not there, or not given by its full path"
usual; with_cert
install --from "$M/boxfork" --tls-cert "$M/nowhere.pem" --tls-key "$M/box.key"
refused; says "nowhere.pem is not a file"; absent /usr/local/bin/boxfork
install --from "$M/boxfork" --tls-cert "$M/box.pem" --tls-key "$M/nowhere.key"
refused; says "nowhere.key is not a file"
install --from "$M/boxfork" --tls-cert box.pem --tls-key box.key
refused; says "give box.pem as a full path"; absent /etc/boxfork/boxfork.env
done_t

t "HTTPS: the certificate is not taken among the extra flags, where it would be lost later"
usual; with_cert
install --from "$M/boxfork" --extra-args "--max-sandboxes 4 --tls-cert $M/box.pem --tls-key $M/box.key"
refused; says "with --tls-cert and --tls-key, not inside --extra-args"; absent /etc/boxfork/boxfork.env; absent /usr/local/bin/boxfork
install --from "$M/boxfork" --extra-args "-tls-cert $M/box.pem -tls-key $M/box.key"
refused; says "not inside --extra-args"
done_t

t "HTTPS: other settings given later leave it on"
usual; with_cert
install --from "$M/boxfork" --listen 0.0.0.0:443 --tls-cert "$M/box.pem" --tls-key "$M/box.key"
install --from "$M/boxfork" --extra-args "--max-sandboxes 50"
status 0
file_has /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=$M/box.pem"
file_has /etc/boxfork/boxfork.env "BOXFORK_TLS_KEY=$M/box.key"
file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 50"
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:443"
says "The API is served over HTTPS"; says_not "plain HTTP"
done_t

t "HTTPS: turned off only when asked"
usual; with_cert
install --from "$M/boxfork" --listen 0.0.0.0:443 --tls-cert "$M/box.pem" --tls-key "$M/box.key"
install --from "$M/boxfork" --no-tls --listen 127.0.0.1:7070
status 0
file_lacks /etc/boxfork/boxfork.env "box.pem"; file_lacks /etc/boxfork/boxfork.env "box.key"
says_not "The API is served over HTTPS"; called "boxfork info [http://127.0.0.1:7070]"
done_t

t "HTTPS: empty certificate settings in the environment say nothing, and do not turn it off"
usual; with_cert
install --from "$M/boxfork" --listen 0.0.0.0:443 --tls-cert "$M/box.pem" --tls-key "$M/box.key"
EXTRA_ENV="BOXFORK_TLS_CERT= BOXFORK_TLS_KEY=" install --from "$M/boxfork"
status 0
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=$M/box.pem"; file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_KEY=$M/box.key"
says "The API is served over HTTPS"
# The environment's way to turn it off is a switch of its own.
EXTRA_ENV="BOXFORK_NO_TLS=yes" install --from "$M/boxfork" --listen 127.0.0.1:7070
status 0
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT="; file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_KEY="
says_not "The API is served over HTTPS"; called "boxfork info [http://127.0.0.1:7070]"
# A certificate given beside the switch wins: it was asked for by name.
EXTRA_ENV="BOXFORK_NO_TLS=yes" install --from "$M/boxfork" --listen 0.0.0.0:443 --tls-cert "$M/box.pem" --tls-key "$M/box.key"
status 0; file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=$M/box.pem"
done_t

t "HTTPS for a domain: certbot gets the certificate, and the service serves it on port 443"
usual; with_domain
install --from "$M/boxfork" --tls-domain Box.Example.com
status 0
called "apt-get -o DPkg::Lock::Timeout=300 install -y -qq certbot curl"
# The check runs before the authority is asked, and is gone after it.
called "python3 -I -c"; called "curl http://box.example.com/.well-known/acme-challenge/boxfork-check-"
[ "$(grep -n 'python3 -I -c' "$M/calls" | cut -d: -f1)" -lt "$(grep -n 'certbot certonly' "$M/calls" | cut -d: -f1)" ] || fail "port 80 was checked after the authority was asked"
[ ! -f "$M/listener-token" ] || fail "the server of the check still runs"
called "certbot certonly --standalone --non-interactive --agree-tos --cert-name box.example.com -d box.example.com --register-unsafely-without-email"
not_called "--server"; not_called "--force-renewal"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=/etc/letsencrypt/live/box.example.com/fullchain.pem"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_KEY=/etc/letsencrypt/live/box.example.com/privkey.pem"
file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:443"
called "boxfork info [https://127.0.0.1:443]"; called "boxfork-pin /etc/letsencrypt/live/box.example.com/fullchain.pem"
called "systemctl enable --now certbot.timer"
says "This machine answers for box.example.com on port 80 at 203.0.113.7, as seen from itself. Only the authority can see whether the internet reaches it."
says "certbot renews the certificate before it expires"; says "with no restart"
says "    export BOXFORK_URL=https://box.example.com"; says_not "<the name the certificate is for>"
# The daemon runs as root and reads certbot's files where they are: their
# folders and the key stay for root only, as certbot made them.
mode /etc/letsencrypt/live drwx------; mode /etc/letsencrypt/archive drwx------
mode /etc/letsencrypt/archive/box.example.com/privkey1.pem -rw-------
done_t

t "HTTPS for a domain: an e-mail, an ACME directory and an address of its own go where they belong"
usual; with_domain
install --from "$M/boxfork" --tls-domain box.example.com --tls-email ops@example.com \
	--tls-acme-server https://acme-staging-v02.api.letsencrypt.org/directory --listen 0.0.0.0:8443
status 0
called "certbot certonly --standalone --non-interactive --agree-tos --cert-name box.example.com -d box.example.com --server https://acme-staging-v02.api.letsencrypt.org/directory --email ops@example.com"
not_called "--register-unsafely-without-email"
file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:8443"; says "    export BOXFORK_URL=https://box.example.com:8443"
# certbot keeps both; the service has no use for them.
file_lacks /etc/boxfork/boxfork.env "ops@example.com"; file_lacks /etc/boxfork/boxfork.env "acme-staging"
done_t

t "HTTPS for a domain: refused beside a certificate of your own, --no-tls or --engine-only, and for what is not a domain name"
usual; with_domain; with_cert
install --from "$M/boxfork" --tls-domain box.example.com --tls-cert "$M/box.pem" --tls-key "$M/box.key"
refused; says "give --tls-domain, for a certificate that certbot gets, or --tls-cert and --tls-key, for a certificate that you have: not both"
install --from "$M/boxfork" --tls-domain box.example.com --no-tls
refused; says "--tls-domain turns HTTPS on and --no-tls turns it off"
install --tls-domain box.example.com --engine-only
refused; says "--engine-only installs no daemon"
for bad in 203.0.113.7 '*.example.com' localhost box..example.com -box.example.com box.example.com.; do
	install --from "$M/boxfork" --tls-domain "$bad"
	refused; says "--tls-domain must be a domain name such as box.example.com"
done
install --from "$M/boxfork" --tls-domain box.example.com --tls-acme-server http://acme.example.com/dir
refused; says "--tls-acme-server must be the https address of an ACME directory"
install --from "$M/boxfork" --tls-domain box.example.com --tls-email ops
refused; says "--tls-email must be an e-mail address"
install --from "$M/boxfork" --tls-acme-server https://acme.example.com/dir
refused; says "give them with it"
not_called "certbot"; not_called "apt-get"; not_called "docker"; absent /usr/local/bin/boxfork; absent /etc/boxfork/boxfork.env
done_t

t "HTTPS for a domain: a name without an address stops the run before the authority is asked"
usual; with_domain
: >"$M/dns"
install --from "$M/boxfork" --tls-domain box.example.com
refused; says "box.example.com has no address: DNS gives no A or AAAA record for it"; says "Nothing was asked of the authority"
not_called "certbot certonly"; not_called "docker"; absent /usr/local/bin/boxfork; absent /etc/boxfork/boxfork.env
done_t

t "HTTPS for a domain: port 80 taken by another server stops the run, and names it"
usual; with_domain
printf 'nginx\n%s\n' "$$" >"$M/port80-taken"
install --from "$M/boxfork" --tls-domain box.example.com
refused; says "port 80 of this machine is taken by nginx (process $$)"; says "Nothing was asked of the authority"
not_called "certbot certonly"; not_called "docker"; absent /etc/boxfork/boxfork.env
done_t

t "HTTPS for a domain: a name that comes to another server stops the run"
usual; with_domain
echo other >"$M/port80"
install --from "$M/boxfork" --tls-domain box.example.com
refused; says "the A record of box.example.com gives 203.0.113.7, and the server that answers there on port 80 is not this machine"
not_called "certbot certonly"; not_called "docker"; absent /etc/boxfork/boxfork.env
done_t

t "HTTPS for a domain: a refusal of the authority leaves the machine as it was, and the next run goes on"
usual; with_domain
echo silent >"$M/port80"
echo "Detail: 203.0.113.7: Fetching http://box.example.com/.well-known/acme-challenge/x: Timeout during connect (likely firewall problem)" >"$M/certbot-fails"
install --from "$M/boxfork" --tls-domain box.example.com
refused; says "Timeout during connect (likely firewall problem)"; says "certbot got no certificate for box.example.com"
says "a firewall closes port 80 to the internet"; says "Nothing of boxfork was changed"
not_called "docker"; not_called "systemctl"; absent /usr/local/bin/boxfork; absent /etc/boxfork/boxfork.env; absent /etc/letsencrypt/live
echo here >"$M/port80"; rm -f "$M/certbot-fails"
install --from "$M/boxfork" --tls-domain box.example.com
status 0; file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=/etc/letsencrypt/live/box.example.com/fullchain.pem"
done_t

t "HTTPS for a domain: a second run asks the authority nothing, and keeps it"
usual; with_domain
install --from "$M/boxfork" --tls-domain box.example.com
install --from "$M/boxfork" --tls-domain box.example.com
status 0; ran 1 "certbot certonly"; says "certbot has a certificate for box.example.com from"
called "certbot renew --cert-name box.example.com --no-random-sleep-on-renew"; [ "$(cat "$M/certbot-count")" = 1 ] || fail "a certificate that was not due was renewed"
install --from "$M/boxfork" --extra-args "--max-sandboxes 4"
status 0; ran 1 "certbot certonly"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=/etc/letsencrypt/live/box.example.com/fullchain.pem"
file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:443"; says "    export BOXFORK_URL=https://box.example.com"
done_t

t "HTTPS for a domain: a later run renews a certificate that is due, also with no option"
usual; with_domain
install --from "$M/boxfork" --tls-domain box.example.com
: >"$M/cert-due"
install --from "$M/boxfork" --tls-domain box.example.com
status 0; [ "$(cat "$M/certbot-count")" = 2 ] || fail "a certificate that was due was not renewed"
install --from "$M/boxfork"
status 0; [ "$(cat "$M/certbot-count")" = 3 ] || fail "a run with no option did not renew a certificate that was due"
echo "Detail: the authority is down" >"$M/certbot-fails"
install --from "$M/boxfork"
refused; says "certbot could not renew the certificate for box.example.com"; says "the authority is down"
done_t

t "HTTPS for a domain: the folder the person is in and a PATH with . in it run nothing as root"
usual; with_domain
for p in certbot python3 curl cat sed getent; do
	printf '#!/bin/sh\n: >"%s/planted-ran"\n' "$M" >"$M/$p"
	chmod +x "$M/$p"
done
EXTRA_ENV="PATH=.::$M/bin:$M/tools" install --help
EXTRA_ENV="PATH=.::$M/bin:$M/tools" install --from "$M/boxfork" --tls-domain box.example.com
status 0; [ ! -f "$M/planted-ran" ] || fail "a program of the current folder ran"
called "python3 -I -c"; [ "$(cat "$M/python3-pwd")" = / ] || fail "the server of the check ran in $(cat "$M/python3-pwd")"
done_t

t "HTTPS for a domain: a signal at each step leaves no process and no folder of the run"
usual; with_domain
mkdir -p "$M/tmp"
for step in apt probe certbot; do
	for how in INT:group TERM:pid HUP:group; do
		rm -rf "$M/bin/certbot" "$M/bin/python3" "$M/root/etc/letsencrypt" "$M/probe-pid" "$M/probe-sleep-pid" "$M/held-pid" "$M/listener-token"
		[ "$step" = apt ] || { cp "$M/packages/certbot" "$M/bin/certbot"; cp "$M/packages/python3" "$M/bin/python3"; }
		echo "$step" >"$M/hold"
		(
			cd "$M" || exit 99
			exec perl -e '$SIG{INT} = "DEFAULT"; setpgrp(0, 0); exec @ARGV' env -i PATH="$M/bin:$M/tools" HOME="$M" TMPDIR="$M/tmp" BOXFORK_INSTALL_ROOT="$M/root" \
				STUB_OS=Linux STUB_ARCH=x86_64 STUB_KERNEL=6.8.0-45-generic "$SH" "$SCRIPT" --from "$M/boxfork" --tls-domain box.example.com
		) >"$M/out" 2>&1 &
		run=$!
		want="$M/held-pid"
		[ "$step" = probe ] && want="$M/probe-sleep-pid"
		i=0
		while [ ! -f "$want" ] && [ "$i" -lt 100 ]; do "$REAL_SLEEP" 0.1; i=$((i + 1)); done
		[ -f "$want" ] || fail "$step: the run never got there"
		case "$how" in
		*:group) kill "-${how%%:*}" "-$run" ;;
		*) kill "-${how%%:*}" "$run" ;;
		esac
		rm -f "$M/hold"
		wait "$run"
		STATUS=$?
		[ "$STATUS" != 0 ] || fail "$step, $how: the run went on to the end"
		for f in probe-pid probe-sleep-pid; do
			i=0
			while [ -f "$M/$f" ] && kill -0 "$(cat "$M/$f")" 2>/dev/null && [ "$i" -lt 20 ]; do "$REAL_SLEEP" 0.1; i=$((i + 1)); done
			if [ -f "$M/$f" ] && kill -0 "$(cat "$M/$f")" 2>/dev/null; then
				fail "$step, $how: the server of the check still runs"
				kill "$(cat "$M/$f")" 2>/dev/null
			fi
		done
		[ -z "$(ls "$M/tmp")" ] || fail "$step, $how: left $(ls "$M/tmp")"
		rm -rf "$M/tmp"/*
	done
done
done_t

t "HTTPS for a domain: what an earlier run left is found and removed"
usual; with_domain
mkdir -p "$M/tmp/boxfork-install.old111" "$M/root/proc"
echo 999999 >"$M/tmp/boxfork-install.old111/pid"
"$REAL_SLEEP" 30 &
left=$!
mkdir -p "$M/root/proc/$left"
printf 'python3\000-I\000-c\000...\000boxfork-check-77-1797243419\00060\000' >"$M/root/proc/$left/cmdline"
printf 'python3\n%s\n' "$left" >"$M/port80-taken"
EXTRA_ENV="TMPDIR=$M/tmp" install --from "$M/boxfork" --tls-domain box.example.com
status 0
says "Removed $M/tmp/boxfork-install.old111, which an earlier run of this installer left."
says "Stopped the server for the check that an earlier run of this installer left on port 80 (process $left)."
! kill -0 "$left" 2>/dev/null || { fail "the earlier server for the check still runs"; kill "$left"; }
[ -z "$(ls "$M/tmp")" ] || fail "left $(ls "$M/tmp")"
done_t

t "HTTPS for a domain: port 443 taken stops the run before the authority is asked"
usual; with_domain
: >"$M/port443-taken"
install --from "$M/boxfork" --tls-domain box.example.com
refused; says "port 443 of this machine is taken by nginx (process 900), so the API cannot listen on 0.0.0.0:443"
not_called "certbot certonly"; not_called "docker"; absent /etc/boxfork/boxfork.env
done_t

t "HTTPS for a domain: a daemon that does not answer with it gets the settings from before back"
usual; with_domain
install --from "$M/boxfork"
status 0; file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=127.0.0.1:7070"
: >"$M/daemon-down"
install --from "$M/boxfork" --tls-domain box.example.com
refused; says "The settings from before are back"
file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=127.0.0.1:7070"; file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT="
ran 3 "systemctl restart boxfork.service"
done_t

t "HTTPS for a domain: the move to port 443 is said, and --no-tls goes back to the address from before"
usual; with_domain
install --from "$M/boxfork" --listen 127.0.0.1:8080
install --from "$M/boxfork" --tls-domain box.example.com
status 0
[ "$(grep -n 'The API moves from 127.0.0.1:8080 to 0.0.0.0:443' "$M/out" | cut -d: -f1)" -lt "$(grep -n 'Asking it for a certificate' "$M/out" | cut -d: -f1)" ] || fail "the move was not said before the authority was asked"
says "It is then open to the internet on port 443, and each holder of the API key can use it."
says "The API moved from 127.0.0.1:8080 to 0.0.0.0:443: it is open to the internet on"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_DOMAIN=box.example.com"; file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN_BEFORE_TLS=127.0.0.1:8080"
install --from "$M/boxfork" --no-tls
status 0; file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=127.0.0.1:8080"; says "the API is back on 127.0.0.1:8080"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_DOMAIN="; file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN_BEFORE_TLS="
# An address that a person gives is the person's: --no-tls keeps it.
install --from "$M/boxfork" --tls-domain box.example.com --listen 0.0.0.0:8443
install --from "$M/boxfork" --no-tls
status 0; file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:8443"; says_not "the API is back on"
done_t

t "HTTPS for a domain: each address of the name is checked, and the record that is wrong is named"
usual; with_domain
echo "box.example.com 2001:db8::7" >>"$M/dns"
echo other >"$M/port80.2001:db8::7"
install --from "$M/boxfork" --tls-domain box.example.com
refused; says "the AAAA record of box.example.com gives 2001:db8::7, and the server that answers there on port 80 is not this machine"
not_called "certbot certonly"
echo here >"$M/port80.2001:db8::7"
install --from "$M/boxfork" --tls-domain box.example.com
status 0; says "This machine answers for box.example.com on port 80 at 2001:db8::7 203.0.113.7, as seen from itself."
done_t

t "HTTPS for a domain: a firewall of the machine that keeps port 80 closed is said before the authority is asked"
usual; with_domain
stub ufw 'printf "Status: active\n\nTo                         Action      From\n--                         ------      ----\n22/tcp                     ALLOW       Anywhere\n"'
install --from "$M/boxfork" --tls-domain box.example.com
status 0; says "ufw is active and has no rule that lets port 80 in"
[ "$(grep -n 'ufw is active' "$M/out" | head -n 1 | cut -d: -f1)" -lt "$(grep -n 'Asking it for a certificate' "$M/out" | cut -d: -f1)" ] || fail "the firewall was said after the authority was asked"
stub ufw 'printf "Status: active\n\n22/tcp                     ALLOW       Anywhere\n80/tcp                     ALLOW       Anywhere\n"'
install --from "$M/boxfork" --tls-domain box.example.com
says_not "ufw is active"
done_t

t "HTTPS for a domain: on a loopback address, the summary gives no address that cannot work"
usual; with_domain
install --from "$M/boxfork" --tls-domain box.example.com --listen 127.0.0.1:7070
status 0; says "The API is served over HTTPS on this machine only (127.0.0.1:7070)"
says_not "export BOXFORK_URL=https://box.example.com"; says_not "API address:                  https://"
done_t

t "HTTPS for a domain: the terms, the e-mail, the true cause of a failed check, and the account"
usual; with_domain
: >"$M/probe-fails"
install --from "$M/boxfork" --tls-domain box.example.com
refused; says "the server for the check on port 80 did not start: SyntaxError"; says_not "is taken"
rm -f "$M/probe-fails"
install --from "$M/boxfork" --tls-domain box.example.com
status 0
says "With this run you accept, in your name, the terms of service of the certificate authority at https://acme-v02.api.letsencrypt.org/directory."
says "No e-mail was given (--tls-email): the authority can write to nobody"
install --uninstall
says "The key of your account at the authority stays in /etc/letsencrypt/accounts"
install --from "$M/boxfork" --tls-domain box.example.com --tls-email -x@y.zz
refused; says "--tls-email must be an e-mail address"
done_t

t "HTTPS for a domain: another ACME directory gets a certificate in place of the one from before"
usual; with_domain
install --from "$M/boxfork" --tls-domain box.example.com --tls-acme-server https://acme-staging-v02.api.letsencrypt.org/directory
install --from "$M/boxfork" --tls-domain box.example.com --tls-acme-server https://acme-v02.api.letsencrypt.org/directory
status 0; ran 2 "certbot certonly"
called "--server https://acme-v02.api.letsencrypt.org/directory --force-renewal --break-my-certs --register-unsafely-without-email"
file_has /etc/letsencrypt/renewal/box.example.com.conf "server = https://acme-v02.api.letsencrypt.org/directory"
done_t

t "HTTPS for a domain: a later run that turns it off says what stays and how to remove it"
usual; with_domain
install --from "$M/boxfork" --tls-domain box.example.com
install --from "$M/boxfork" --no-tls --listen 127.0.0.1:7070
status 0; file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT="
says "The service no longer uses the certificate of certbot for box.example.com"
says "certbot renews it"; says "certbot delete --cert-name box.example.com"
exists /etc/letsencrypt/live/box.example.com/fullchain.pem
# Said once, by the run that leaves it.
install --from "$M/boxfork"
status 0; says_not "certbot delete"
done_t

t "plain HTTP beyond this machine is called out"
usual
install --from "$M/boxfork" --listen 0.0.0.0:7070
status 0; says "over plain HTTP"; says_not "The API is served over HTTPS"; called "boxfork info"
done_t

t "settings given through the environment"
usual
EXTRA_ENV="BOXFORK_FROM=$M/boxfork BOXFORK_LISTEN=0.0.0.0:7070 BOXFORK_SELF_TEST=no BOXFORK_INSTALL_GVISOR=no" install
status 0; file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:7070"; not_called "boxfork create"
done_t

t "a switch in the environment that is neither yes nor no is refused, not guessed at"
usual
for sw in BOXFORK_INSTALL_GVISOR BOXFORK_INSTALL_DOCKER BOXFORK_INSTALL_NVIDIA_TOOLKIT BOXFORK_SERVICE BOXFORK_SELF_TEST BOXFORK_ENGINE_ONLY BOXFORK_NO_TLS BOXFORK_REQUIRE_DAEMON; do
	EXTRA_ENV="$sw=true" install --from "$M/boxfork"
	refused; says "$sw must be yes or no, not \"true\""
done
EXTRA_ENV="BOXFORK_INSTALL_GVISOR=No" install --from "$M/boxfork"
refused; says "BOXFORK_INSTALL_GVISOR must be yes or no"
not_called "docker"; absent /usr/local/bin/boxfork; absent /etc/boxfork/boxfork.env
done_t

t "uninstall removes the service and the binary and keeps the rest"
usual
install --from "$M/boxfork"
install --uninstall
status 0; absent /usr/local/bin/boxfork; absent /etc/systemd/system/boxfork.service; exists /etc/boxfork/boxfork.env
called "systemctl disable --now boxfork.service"; says "Kept:"
# Left for a cloud that runs its startup script at every boot, whether or
# not that script has run here before.
file_line /etc/boxfork/installed-by-startup "removed=yes"
done_t

t "uninstall says that the certificate of certbot stays, and how to remove it"
usual; with_domain
install --from "$M/boxfork" --tls-domain box.example.com
install --uninstall
status 0; absent /usr/local/bin/boxfork
says "Kept: the certificate for box.example.com in /etc/letsencrypt"; says "certbot delete --cert-name box.example.com"
says "The timer of certbot stays with the package certbot (apt-get remove certbot)."
exists /etc/letsencrypt/live/box.example.com/fullchain.pem
done_t

t "uninstall on a machine that has no settings folder left"
usual
install --uninstall
status 0; file_line /etc/boxfork/installed-by-startup "removed=yes"
done_t

t "uninstall works whatever is in the settings file"
usual
install --from "$M/boxfork"
printf '%s\n' 'BOXFORK_LISTEN=nonsense' 'BOXFORK_ISOLATION=strongest' 'BOXFORK_EXTRA_ARGS=--tls-cert /gone.pem \' '  --more' >"$M/root/etc/boxfork/boxfork.env"
install --uninstall
status 0; absent /usr/local/bin/boxfork; absent /etc/systemd/system/boxfork.service
done_t

t "settings a person added to the file are kept, and the installer's own are not doubled"
usual
install --from "$M/boxfork" --listen 10.0.0.5:8443
printf '%s\n' '# ours: the proxy the daemon pulls images through' 'HTTPS_PROXY=http://proxy.internal:3128' >>"$M/root/etc/boxfork/boxfork.env"
install --from "$M/boxfork" --extra-args "--max-sandboxes 8"
install --from "$M/boxfork"
status 0
file_has /etc/boxfork/boxfork.env "HTTPS_PROXY=http://proxy.internal:3128"
file_has /etc/boxfork/boxfork.env "# ours: the proxy the daemon pulls images through"
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.5:8443"
file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8"
for line in '^BOXFORK_LISTEN=' '^BOXFORK_ISOLATION=' '^BOXFORK_TLS_CERT=' '^BOXFORK_TLS_KEY=' '^BOXFORK_EXTRA_ARGS=' '^HTTPS_PROXY=' 'Settings for the boxfork service'; do
	[ "$(grep -c -- "$line" "$M/root/etc/boxfork/boxfork.env")" = 1 ] || fail "the settings file has $(grep -c -- "$line" "$M/root/etc/boxfork/boxfork.env") lines matching $line"
done
done_t

t "a settings file written by an earlier installer is taken over as it is"
usual
mkdir -p "$M/root/etc/boxfork"
printf '%s\n' '# Settings for the boxfork service. After a change: systemctl restart boxfork' '# Sandboxes keep running across a restart.' 'BOXFORK_LISTEN=10.0.0.5:8443' 'BOXFORK_ISOLATION=gvisor' '# More flags for "boxfork serve", as on a command line. See: boxfork serve --help' 'BOXFORK_EXTRA_ARGS=--max-sandboxes 8' >"$M/root/etc/boxfork/boxfork.env"
install --from "$M/boxfork"
status 0
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.5:8443"; file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=gvisor"; file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8"
[ "$(grep -c 'Settings for the boxfork service' "$M/root/etc/boxfork/boxfork.env")" = 1 ] || fail "the old heading was kept beside the new one"
[ "$(grep -c 'More flags for' "$M/root/etc/boxfork/boxfork.env")" = 1 ] || fail "the old note on extra flags was kept beside the new one"
done_t

t "a value a person put in quotes is read without them"
usual
install --from "$M/boxfork"
printf '%s\n' 'BOXFORK_LISTEN="10.0.0.5:8443"' 'BOXFORK_ISOLATION="container"' 'BOXFORK_EXTRA_ARGS="--max-sandboxes 8"' >"$M/root/etc/boxfork/boxfork.env"
install --from "$M/boxfork"
status 0
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.5:8443"; file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=container"; file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8"
called "boxfork info [http://10.0.0.5:8443]"
done_t

t "a value in single quotes, or with blanks after it, is read as systemd reads it"
usual
install --from "$M/boxfork"
printf '%s\n' "BOXFORK_LISTEN='10.0.0.5:8443'  " "BOXFORK_ISOLATION=container	" "BOXFORK_EXTRA_ARGS='--max-sandboxes 8'" >"$M/root/etc/boxfork/boxfork.env"
install --from "$M/boxfork"
status 0
file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.5:8443"; file_line /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=container"; file_line /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8"
called "boxfork info [http://10.0.0.5:8443]"
done_t

t "quotes inside the extra flags are kept, as systemd honours them"
usual
install --from "$M/boxfork" --extra-args '--volume "team models:/models:ro" --max-sandboxes 8'
install --from "$M/boxfork"
status 0; file_line /etc/boxfork/boxfork.env 'BOXFORK_EXTRA_ARGS=--volume "team models:/models:ro" --max-sandboxes 8'
done_t

t "a setting a person set again further down is the one in force, and ends up on one line"
usual
install --from "$M/boxfork" --listen 10.0.0.5:8443 --extra-args "--max-sandboxes 8"
# As systemd reads the file: blanks before a name and around its "=" do not
# count, and the last line for a name wins.
printf '%s\n' '  BOXFORK_LISTEN = 10.0.0.9:9000' 'BOXFORK_EXTRA_ARGS=--max-sandboxes 3' 'BOXFORK_EXTRA_ARGS = --max-sandboxes 5' '	BOXFORK_ISOLATION	= container' 'HTTPS_PROXY=http://proxy.internal:3128' >>"$M/root/etc/boxfork/boxfork.env"
: >"$M/calls"
install --from "$M/boxfork"
status 0
file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.9:9000"; file_line /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 5"
file_line /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=container"
file_line /etc/boxfork/boxfork.env "HTTPS_PROXY=http://proxy.internal:3128"
lines 1 /etc/boxfork/boxfork.env 'BOXFORK_LISTEN'; lines 1 /etc/boxfork/boxfork.env 'BOXFORK_EXTRA_ARGS[[:space:]]*='; lines 1 /etc/boxfork/boxfork.env 'BOXFORK_ISOLATION'
# And the daemon is asked where it now listens.
called "boxfork info [http://10.0.0.9:9000]"; not_called "boxfork info [http://10.0.0.5:8443]"
# A setting given now still wins over all of them.
printf '%s\n' ' BOXFORK_LISTEN=10.0.0.7:7000' >>"$M/root/etc/boxfork/boxfork.env"
install --from "$M/boxfork" --listen 127.0.0.1:7070
status 0; file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=127.0.0.1:7070"; lines 1 /etc/boxfork/boxfork.env 'BOXFORK_LISTEN'
done_t

t "a setting that goes on in the next line is not rewritten: the installer stops"
usual
install --from "$M/boxfork"
printf '%s\n' 'BOXFORK_LISTEN=127.0.0.1:7070' 'BOXFORK_ISOLATION=auto' 'BOXFORK_EXTRA_ARGS=--max-sandboxes 8 \' '  --gpu-idle-suspend 15m' >"$M/root/etc/boxfork/boxfork.env"
cp "$M/root/etc/boxfork/boxfork.env" "$M/env-before"; : >"$M/calls"
install --from "$M/boxfork"
refused; says "goes on in the next line"; says "Nothing was changed"; not_called "docker"; not_called "systemctl"
cmp -s "$M/env-before" "$M/root/etc/boxfork/boxfork.env" || fail "the settings file was changed"
# A line of the person's own that does so is theirs, and is left alone.
printf '%s\n' 'BOXFORK_LISTEN=127.0.0.1:7070' 'NO_PROXY=10.0.0.0/8,\' '  localhost' >"$M/root/etc/boxfork/boxfork.env"
install --from "$M/boxfork"
status 0; file_line /etc/boxfork/boxfork.env 'NO_PROXY=10.0.0.0/8,\'; file_line /etc/boxfork/boxfork.env '  localhost'
done_t

t "a backslash in a setting, which systemd would take out, is refused"
usual
install --from "$M/boxfork" --extra-args '--volume team\ models:/models'
refused; says "cannot contain a backslash"; absent /etc/boxfork/boxfork.env; absent /usr/local/bin/boxfork
done_t

t "options written as --name=value"
usual; with_cert
install "--from=$M/boxfork" "--sha256=$(sum256 "$M/boxfork")" --listen=0.0.0.0:8443 --isolation=gvisor "--tls-cert=$M/box.pem" "--tls-key=$M/box.key" "--extra-args=--max-sandboxes 8"
status 0
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:8443"; file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=gvisor"
file_has /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=$M/box.pem"; file_has /etc/boxfork/boxfork.env "BOXFORK_TLS_KEY=$M/box.key"
file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8"
install "--from=$M/boxfork" "--sha256=$(sum256 "$M/box.pem")"
refused; says "checksum"
done_t

t "the daemon saying sandboxes can reach the cloud's metadata service is passed on"
usual
printf '%s\n' 'isolation                                       gvisor' 'sandboxes kept from the cloud metadata service  no' >"$M/boxfork-info-says"
install --from "$M/boxfork"
status 0; says "can reach the cloud's metadata service"; says "Warnings from this run"
printf '%s\n' 'isolation                                       gvisor' 'sandboxes kept from the cloud metadata service  yes' 'snapshot and fork                               no' >"$M/boxfork-info-says"
install --from "$M/boxfork"
status 0; says_not "can reach the cloud's metadata service"; says_not "Warnings from this run"
done_t

t "help changes nothing"
usual
install --help
status 0; says "--from <file or URL>"; absent /usr/local/bin/boxfork; not_called "docker"
done_t

t "a release address that is not https is refused without a checksum of your own"
usual
(cd "$M" && tar -czf a.tar.gz boxfork)
serve http://releases.example.com/v1/boxfork-linux-amd64.tar.gz "$M/a.tar.gz"
serve_text http://releases.example.com/v1/boxfork-linux-amd64.tar.gz.sha256 "$(sum256 "$M/a.tar.gz")"
EXTRA_ENV="BOXFORK_RELEASE_URL=http://releases.example.com/v1" install
refused; says "is not https"; absent /usr/local/bin/boxfork; not_called "curl http://releases.example.com/v1/boxfork-linux-amd64.tar.gz.sha256"
EXTRA_ENV="BOXFORK_RELEASE_URL=http://releases.example.com/v1" install --sha256 "$(sum256 "$M/a.tar.gz")"
status 0; exists /usr/local/bin/boxfork
done_t

t "a release address with a slash at its end"
usual; a_release
EXTRA_ENV="BOXFORK_RELEASE_URL=https://releases.example.com/v1/" install
status 0; called "curl https://releases.example.com/v1/boxfork-linux-amd64.tar.gz"
done_t

# ------------------------------------------------- the cloud first-boot script

t "first boot: the release address was not filled in"
usual; a_release
startup
refused; says "RELEASE was not set"; not_called "curl"; absent /usr/local/bin/boxfork
file_has /var/log/boxfork-install.log "RELEASE was not set"
done_t

t "first boot: a release address that is not https"
usual; a_release
startup RELEASE=http://releases.example.com/v1
refused; says "must be an https address"; not_called "curl"; absent /usr/local/bin/boxfork
done_t

t "first boot: boxfork is installed from the release, for this machine only"
usual; a_release
startup RELEASE=https://releases.example.com/v1/
status 0; exists /usr/local/bin/boxfork; exists /etc/systemd/system/boxfork.service
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=127.0.0.1:7070"
file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=auto"
file_has /var/log/boxfork-install.log "A sandbox was created, ran a command and was removed."
says "installed; the API key is in /var/lib/boxfork/api-key"; says_not "with warnings"
called "curl https://releases.example.com/v1/install.sh"
# The installer is kept, for a later boot that has to run it again.
cmp -s "$SCRIPT" "$M/root/etc/boxfork/install.sh" || fail "the installer was not kept in /etc/boxfork/install.sh"
absent /run/boxfork-startup.lock
done_t

t "first boot: warnings of the installer are pointed at"
usual; a_release
: >"$M/no-runsc-runtime"
startup RELEASE=https://releases.example.com/v1
status 0; says "installed, with warnings: see"; file_has /var/log/boxfork-install.log 'Docker does not list the "runsc" runtime'
done_t

t "first boot: settings given in the script reach the service"
usual; a_release
startup RELEASE=https://releases.example.com/v1 BOXFORK_LISTEN=10.0.0.5:7070 BOXFORK_ISOLATION=gvisor "BOXFORK_EXTRA_ARGS=--gpu-idle-suspend 15m"
status 0
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.5:7070"
file_has /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=gvisor"
file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--gpu-idle-suspend 15m"
done_t

t "first boot: HTTPS for a domain set in the script"
usual; a_release; with_domain
startup RELEASE=https://releases.example.com/v1 BOXFORK_TLS_DOMAIN=box.example.com
status 0
called "certbot certonly --standalone --non-interactive --agree-tos --cert-name box.example.com -d box.example.com"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=/etc/letsencrypt/live/box.example.com/fullchain.pem"
file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:443"
# The move is the installer's, so --no-tls later goes back to the loopback.
install --from "$M/boxfork" --no-tls
status 0; file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=127.0.0.1:7070"
done_t

t "a later boot: nothing is downloaded or changed"
usual; a_release
startup RELEASE=https://releases.example.com/v1
status 0; file_has /etc/boxfork/installed-by-startup "gpus=0"
: >"$M/calls"
startup RELEASE=https://releases.example.com/v1
status 0; not_called "curl"; not_called "systemctl"; not_called "docker"
done_t

t "first boot: a service that did not come up is not called installed, and the next boot tries again"
usual; a_release
: >"$M/service-down"
startup RELEASE=https://releases.example.com/v1
refused; says "its service is not running"; says "journalctl -u boxfork"; absent /etc/boxfork/installed-by-startup
rm -f "$M/service-down"; : >"$M/calls"
startup RELEASE=https://releases.example.com/v1
status 0; called "curl https://releases.example.com/v1/install.sh"; called "systemctl restart boxfork.service"; exists /etc/boxfork/installed-by-startup
done_t

t "first boot: a daemon that does not answer is not called installed either"
usual; a_release
: >"$M/daemon-down"
startup RELEASE=https://releases.example.com/v1
# systemd holds the service up, and that alone is not enough.
refused; says "the installer failed 3 times"; absent /etc/boxfork/installed-by-startup
file_has /var/log/boxfork-install.log "the daemon does not answer (--require-daemon)"
rm -f "$M/daemon-down"
startup RELEASE=https://releases.example.com/v1
status 0; file_line /etc/boxfork/installed-by-startup "gpus=0"
done_t

t "a boot on a machine set up by hand, which has no mark: its settings and its build are kept"
usual; a_release; with_cert
make_boxfork "$M/boxfork9" 0.9.0
install --from "$M/boxfork9" --listen 0.0.0.0:443 --isolation gvisor --tls-cert "$M/box.pem" --tls-key "$M/box.key" --extra-args "--max-sandboxes 8"
status 0; : >"$M/calls"
# The script's own settings and its release's checksums are for a first
# install: none of them is held against what is here.
startup RELEASE=https://releases.example.com/v1 BOXFORK_LISTEN=127.0.0.1:7070 BOXFORK_ISOLATION=auto "BOXFORK_EXTRA_ARGS=--max-sandboxes 2" BOXFORK_TLS_CERT= BOXFORK_TLS_KEY= ARCHIVE_SHA256_AMD64="$(sum256 "$M/a.tar.gz")"
status 0; says "boxfork is on this machine already"; says_not "installing from"
file_line /etc/boxfork/boxfork.env "BOXFORK_LISTEN=0.0.0.0:443"; file_line /etc/boxfork/boxfork.env "BOXFORK_ISOLATION=gvisor"
file_line /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=$M/box.pem"; file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_KEY=$M/box.key"
[ "$("$M/root/usr/local/bin/boxfork" version)" = 0.9.0 ] || fail "the build was replaced by the release's: $("$M/root/usr/local/bin/boxfork" version)"
not_called "curl https://releases.example.com/v1/boxfork-linux-amd64.tar.gz"
file_line /etc/boxfork/installed-by-startup "gpus=0"
# And with the mark there, the next boot does nothing.
: >"$M/calls"
startup RELEASE=https://releases.example.com/v1
status 0; not_called "curl"; not_called "systemctl"
done_t

t "a boot after boxfork was set up by hand and removed by hand: it stays removed"
usual; a_release
install --from "$M/boxfork"
install --uninstall
: >"$M/calls"
startup RELEASE=https://releases.example.com/v1
status 0; not_called "curl"; absent /usr/local/bin/boxfork; not_called "systemctl"
done_t

t "two runs of the first-boot script at once: the second leaves the install to the first"
usual; a_release
mkdir -p "$M/root/run/boxfork-startup.lock"; echo "$$" >"$M/root/run/boxfork-startup.lock/pid"
startup RELEASE=https://releases.example.com/v1
status 0; says "another run of this script is at work (process $$)"; not_called "curl"; absent /usr/local/bin/boxfork
exists /run/boxfork-startup.lock/pid
# On a machine that has boxfork it does not claim to be running the installer.
install --from "$M/boxfork"; : >"$M/calls"
startup RELEASE=https://releases.example.com/v1
status 0; says "another run of this script is at work"; says_not "running the installer"; not_called "curl"; not_called "systemctl"
absent /etc/boxfork/installed-by-startup
done_t

t "a lock left by a run that was killed is taken over"
usual; a_release
gone="$(sh -c 'echo $$')"
mkdir -p "$M/root/run/boxfork-startup.lock"; echo "$gone" >"$M/root/run/boxfork-startup.lock/pid"
startup RELEASE=https://releases.example.com/v1
status 0; exists /usr/local/bin/boxfork; absent /run/boxfork-startup.lock
# One with nothing in it, too.
install --uninstall; rm -f "$M/root/etc/boxfork/installed-by-startup" "$M/root/etc/boxfork/boxfork.env"
mkdir -p "$M/root/run/boxfork-startup.lock"
startup RELEASE=https://releases.example.com/v1
status 0; exists /usr/local/bin/boxfork; absent /run/boxfork-startup.lock
done_t

t "first boot: a log that cannot be written does not stop the install"
usual; a_release
mkdir -p "$M/root/var/log/boxfork-install.log"
startup RELEASE=https://releases.example.com/v1
status 0; exists /usr/local/bin/boxfork; says "installed; the API key is in"; file_line /etc/boxfork/installed-by-startup "gpus=0"
done_t

t "first boot: an installer that fails once is run again"
usual; a_release
{
	printf '%s\n' "if [ ! -f '$M/failed-once' ]; then : >'$M/failed-once'; echo 'mirror out of reach'; exit 100; fi"
	cat "$SCRIPT"
} >"$M/flaky.sh"
serve https://releases.example.com/v1/install.sh "$M/flaky.sh"
startup RELEASE=https://releases.example.com/v1
status 0; ran 1 "sleep 60"; says "trying again in a minute"; exists /usr/local/bin/boxfork; exists /etc/boxfork/installed-by-startup
file_has /var/log/boxfork-install.log "mirror out of reach"
done_t

t "a later boot after boxfork was removed on purpose: it stays removed"
usual; a_release
startup RELEASE=https://releases.example.com/v1
install --uninstall
status 0; file_has /etc/boxfork/installed-by-startup "removed=yes"
: >"$M/calls"
startup RELEASE=https://releases.example.com/v1
status 0; not_called "curl"; absent /usr/local/bin/boxfork
# Even when a GPU has turned up since.
with_gpus 1 550.90.07
startup RELEASE=https://releases.example.com/v1
status 0; not_called "curl"; absent /usr/local/bin/boxfork
done_t

t "a later boot with a GPU that was not there at the install: it is set up, and settings and a build changed since are kept"
with_docker; with_systemd; with_runsc 550.90.07; a_release; with_cert
stub nvidia-ctk 'echo "nvidia-ctk $*" >>"$M/calls"'
startup RELEASE=https://releases.example.com/v1
status 0; file_has /etc/boxfork/installed-by-startup "gpus=0"; not_called "nvproxy"
# Since then: other settings, HTTPS, a newer build, and the release is gone
# from its address.
make_boxfork "$M/boxfork2" 0.2.0
install --listen 10.0.0.5:7070 --extra-args "--max-sandboxes 8" --tls-cert "$M/box.pem" --tls-key "$M/box.key" --from "$M/boxfork2"
rm -f "$M/urls/"*
with_gpus 2 550.90.07
: >"$M/calls"
startup RELEASE=https://releases.example.com/v1 BOXFORK_TLS_CERT= BOXFORK_TLS_KEY=
status 0; says "has an NVIDIA GPU now"; called "runsc install -- --overlay2=none --nvproxy=true"
not_called "curl"
[ "$("$M/root/usr/local/bin/boxfork" version)" = 0.2.0 ] || fail "the newer build was replaced: $("$M/root/usr/local/bin/boxfork" version)"
file_has /etc/boxfork/installed-by-startup "gpus=2"
file_has /etc/boxfork/boxfork.env "BOXFORK_LISTEN=10.0.0.5:7070"; file_has /etc/boxfork/boxfork.env "BOXFORK_EXTRA_ARGS=--max-sandboxes 8"
file_line /etc/boxfork/boxfork.env "BOXFORK_TLS_CERT=$M/box.pem"
# And then it is done with.
: >"$M/calls"
startup RELEASE=https://releases.example.com/v1
status 0; not_called "curl"; not_called "runsc"
done_t

t "a GPU that starts answering while the installer runs is not written down as set up"
usual; a_release; with_gpus 0 550.90.07
stub nvidia-ctk 'echo "nvidia-ctk $*" >>"$M/calls"'
echo 550.90.07 >"$M/runsc-drivers"
# An installer at the end of which the driver has come up.
{
	cat "$SCRIPT"
	printf '%s\n' "echo '1 550.90.07' >'$M/gpus'"
} >"$M/late-gpu.sh"
serve https://releases.example.com/v1/install.sh "$M/late-gpu.sh"
startup RELEASE=https://releases.example.com/v1
status 0; not_called "nvproxy=true"; file_line /etc/boxfork/installed-by-startup "gpus=0"
# So the next boot sets it up.
startup RELEASE=https://releases.example.com/v1
status 0; says "has an NVIDIA GPU now"; called "runsc install -- --overlay2=none --nvproxy=true"; file_line /etc/boxfork/installed-by-startup "gpus=1"
done_t

t "first boot: a checksum with a blank before it is still the checksum"
usual; a_release
echo other >"$M/other"
startup RELEASE=https://releases.example.com/v1 "INSTALL_SHA256= $(sum256 "$M/other")"
refused; says "is not the one expected"; absent /usr/local/bin/boxfork
startup RELEASE=https://releases.example.com/v1 "ARCHIVE_SHA256_AMD64=  $(sum256 "$M/other")  boxfork-linux-amd64.tar.gz"
refused; file_has /var/log/boxfork-install.log "checksum mismatch"; absent /usr/local/bin/boxfork
startup RELEASE=https://releases.example.com/v1 "INSTALL_SHA256=	$(sum256 "$SCRIPT")" "ARCHIVE_SHA256_AMD64= $(sum256 "$M/a.tar.gz")"
status 0; exists /usr/local/bin/boxfork
done_t

t "first boot: a checksum that is not one is refused, not passed over"
usual; a_release
startup RELEASE=https://releases.example.com/v1 INSTALL_SHA256=see-the-release-page
refused; says "INSTALL_SHA256 in the startup script is not a SHA-256"; not_called "curl"; absent /usr/local/bin/boxfork
startup RELEASE=https://releases.example.com/v1 INSTALL_SHA256="$(sum256 "$SCRIPT" | cut -c1-40)"
refused; says "INSTALL_SHA256 in the startup script is not a SHA-256"; not_called "curl"
startup RELEASE=https://releases.example.com/v1 INSTALL_SHA256="$(sum256 "$SCRIPT" | cut -c1-63)z"
refused; says "INSTALL_SHA256 in the startup script is not a SHA-256"; not_called "curl"
startup RELEASE=https://releases.example.com/v1 ARCHIVE_SHA256_AMD64=abc123
refused; says "ARCHIVE_SHA256_AMD64 in the startup script is not a SHA-256"; absent /usr/local/bin/boxfork
# The other chip type's is not this machine's to judge.
startup RELEASE=https://releases.example.com/v1 ARCHIVE_SHA256_ARM64=abc123
status 0; exists /usr/local/bin/boxfork
done_t

t "first boot: the archive is the one expected for this machine's chip type"
usual; a_release
echo other >"$M/other"
startup RELEASE=https://releases.example.com/v1 ARCHIVE_SHA256_AMD64="$(sum256 "$M/a.tar.gz")" ARCHIVE_SHA256_ARM64="$(sum256 "$M/other")"
status 0; exists /usr/local/bin/boxfork
not_called "curl https://releases.example.com/v1/boxfork-linux-amd64.tar.gz.sha256"
done_t

t "first boot: an archive that is not the one expected is not installed"
usual; a_release
echo other >"$M/other"
startup RELEASE=https://releases.example.com/v1 ARCHIVE_SHA256_AMD64="$(sum256 "$M/other")" ARCHIVE_SHA256_ARM64="$(sum256 "$M/a.tar.gz")"
refused; says "the installer failed 3 times"; absent /usr/local/bin/boxfork; absent /etc/boxfork/installed-by-startup
file_has /var/log/boxfork-install.log "checksum mismatch"
done_t

t "first boot: on arm64 the arm64 archive's checksum is the one used"
usual
make_boxfork "$M/boxfork"
(cd "$M" && tar -czf a.tar.gz boxfork)
serve https://releases.example.com/v1/boxfork-linux-arm64.tar.gz "$M/a.tar.gz"
serve https://releases.example.com/v1/install.sh "$SCRIPT"
echo other >"$M/other"
STUB_ARCH=aarch64 startup RELEASE=https://releases.example.com/v1 ARCHIVE_SHA256_ARM64="$(sum256 "$M/a.tar.gz")" ARCHIVE_SHA256_AMD64="$(sum256 "$M/other")"
status 0; exists /usr/local/bin/boxfork; called "curl https://releases.example.com/v1/boxfork-linux-arm64.tar.gz"
done_t

t "first boot: a checksum pasted as the whole line of its file"
usual; a_release
startup RELEASE=https://releases.example.com/v1 "INSTALL_SHA256=$(sum256 "$SCRIPT")  install.sh" "ARCHIVE_SHA256_AMD64=$(sum256 "$M/a.tar.gz")  boxfork-linux-amd64.tar.gz"
status 0; exists /usr/local/bin/boxfork
done_t

t "first boot: the installer is the one expected"
usual; a_release
startup RELEASE=https://releases.example.com/v1 INSTALL_SHA256="$(sum256 "$SCRIPT" | tr 'a-f' 'A-F')"
status 0; exists /usr/local/bin/boxfork
done_t

t "first boot: an installer that is not the one expected is not run"
usual; a_release
echo other >"$M/other"
startup RELEASE=https://releases.example.com/v1 INSTALL_SHA256="$(sum256 "$M/other")"
refused; says "is not the one expected"; absent /usr/local/bin/boxfork; not_called "docker"
done_t

t "first boot: no installer at the address"
usual
startup RELEASE=https://releases.example.com/v1
refused; says "could not download https://releases.example.com/v1/install.sh"; absent /usr/local/bin/boxfork
# And nothing is run in its place.
says_not "the installer failed"; says_not "installing from"; not_called "sleep"
done_t

t "first boot: an installer that fails is reported, with where to look"
usual; a_release
printf '%s\n' 'echo "broken on purpose"; exit 7' >"$M/bad.sh"
serve https://releases.example.com/v1/install.sh "$M/bad.sh"
startup RELEASE=https://releases.example.com/v1
refused; says "the installer failed 3 times; see"; file_has /var/log/boxfork-install.log "broken on purpose"
ran 2 "sleep 60"; absent /etc/boxfork/installed-by-startup
done_t

echo
if [ "$FAILED" = 0 ]; then
	echo "install.sh: $COUNT tests passed (run with $SH)"
else
	echo "install.sh: $FAILED of $COUNT tests FAILED (run with $SH)"
	exit 1
fi
