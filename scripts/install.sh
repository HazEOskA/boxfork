#!/bin/sh
# Installs boxfork on a Linux machine: the binary, gVisor, and a service
# that starts on boot. Safe to run again; a second run upgrades in place.
#
#   sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz
#
# Run with --help for the options.
set -eu
# Files this script writes are for every user to read (package keyrings are
# read by apt's own user), whatever root's umask is here.
umask 022

# Where releases are downloaded from when --from is not given. Each release
# holds boxfork-linux-amd64.tar.gz and boxfork-linux-arm64.tar.gz, each
# with a .sha256 file beside it.
RELEASE_URL="${BOXFORK_RELEASE_URL:-}"

FROM="${BOXFORK_FROM:-}"
SHA256="${BOXFORK_SHA256:-}"
# These three are settings of the service. Left unset on a second run, each
# keeps the value the service already has.
LISTEN="${BOXFORK_LISTEN-}"
ISOLATION="${BOXFORK_ISOLATION-}"
EXTRA_ARGS="${BOXFORK_EXTRA_ARGS-}"
EXTRA_ARGS_SET="${BOXFORK_EXTRA_ARGS+yes}"
# The certificate and key the API is served with over HTTPS; both or neither.
TLS_CERT="${BOXFORK_TLS_CERT-}"
TLS_KEY="${BOXFORK_TLS_KEY-}"
# Empty, the two say nothing: a script that passes them along unfilled must
# not turn HTTPS off by doing so. Only --no-tls does that.
TLS_SET=""
[ -z "$TLS_CERT$TLS_KEY" ] || TLS_SET=yes
# Set when --tls-domain is given in this run, not kept from before.
DOMAIN_GIVEN=no
NO_TLS="${BOXFORK_NO_TLS:-no}"
# A domain name that points at this machine. certbot gets a certificate for
# it and renews it, and the two settings above are set to its files. The
# e-mail and the ACME directory are for certbot only.
TLS_DOMAIN="${BOXFORK_TLS_DOMAIN-}"
TLS_EMAIL="${BOXFORK_TLS_EMAIL-}"
ACME_SERVER="${BOXFORK_TLS_ACME_SERVER-}"
ENGINE_ONLY="${BOXFORK_ENGINE_ONLY:-no}"
REQUIRE_DAEMON="${BOXFORK_REQUIRE_DAEMON:-no}"
INSTALL_DOCKER="${BOXFORK_INSTALL_DOCKER:-yes}"
INSTALL_GVISOR="${BOXFORK_INSTALL_GVISOR:-yes}"
INSTALL_NVIDIA_TOOLKIT="${BOXFORK_INSTALL_NVIDIA_TOOLKIT:-yes}"
SERVICE="${BOXFORK_SERVICE:-yes}"
SELF_TEST="${BOXFORK_SELF_TEST:-yes}"
UNINSTALL=no

# ROOT is put in front of every path this script writes. It is empty for a
# real install; the script's tests point it at a scratch folder.
ROOT="${BOXFORK_INSTALL_ROOT:-}"
BIN_DIR="$ROOT/usr/local/bin"
ETC_DIR="$ROOT/etc/boxfork"
UNIT_DIR="$ROOT/etc/systemd/system"
KEYRING_DIR="$ROOT/usr/share/keyrings"
APT_DIR="$ROOT/etc/apt/sources.list.d"
YUM_DIR="$ROOT/etc/yum.repos.d"
DATA_DIR="/var/lib/boxfork"
# A program is run by its name only from a folder named by its full path:
# an empty entry, "." or another relative one in root's PATH would run a
# file of the folder the person is in, as root. Python reads no variable
# of the caller either. Where earlier runs of this script put programs,
# which "sudo" on some systems leaves off the PATH, comes first.
safe_path=""
old_ifs="$IFS"
IFS=:
set -f
for d in $PATH; do
	case "$d" in
	/*) safe_path="${safe_path:+$safe_path:}$d" ;;
	esac
done
set +f
IFS="$old_ifs"
PATH="$BIN_DIR:$safe_path"
unset PYTHONPATH PYTHONHOME PYTHONSTARTUP PYTHONUSERBASE PYTHONINSPECT

WARNINGS=""

say() { printf '%s\n' "$*"; }
step() { printf '\n==> %s\n' "$*"; }
warn() {
	printf 'WARNING: %s\n' "$*" >&2
	WARNINGS="${WARNINGS}  - $*
"
}
die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}
have() { command -v "$1" >/dev/null 2>&1; }

usage() {
	cat <<'EOF'
Installs boxfork on this Linux machine.

  sudo sh install.sh [options]

Options:
  --from <file or URL>     the boxfork release archive (.tar.gz) or binary to
                           install; needed until a release address is set
  --sha256 <hex>           the expected SHA-256 of that file; a downloaded file
                           is refused without a checksum
  --listen <host:port>     address the API listens on (default 127.0.0.1:7070,
                           this machine only)
  --isolation <mode>       auto (gVisor if it works), gvisor (required) or
                           container (shared kernel, trusted code only)
  --tls-cert <file>        serve the API over HTTPS with this certificate
  --tls-key <file>         (PEM, with its chain) and this private key; give
                           both, as full paths
  --no-tls                 go back to plain HTTP on a machine set up for HTTPS
  --tls-domain <name>      serve the API over HTTPS for this domain name, with
                           a certificate that certbot gets and renews. The
                           name must point at this machine, and port 80 must
                           be open to the internet. Without --listen, an API
                           on the loopback address moves to 0.0.0.0:443. With
                           this option you accept the terms of the certificate
                           authority (Let's Encrypt, unless --tls-acme-server
                           is given)
  --tls-email <address>    an e-mail for the account at the authority; with
                           none, certbot makes the account without one
  --tls-acme-server <url>  the ACME directory to ask instead of Let's
                           Encrypt, such as its staging service:
                           https://acme-staging-v02.api.letsencrypt.org/directory
  --extra-args "<flags>"   more flags for "boxfork serve", such as
                           "--max-sandboxes 50"; replaces the ones given before
  --no-docker              do not install Docker if it is missing
  --no-gvisor              do not install gVisor
  --no-nvidia-toolkit      do not install the NVIDIA Container Toolkit
  --no-service             install the binary only; no service
  --no-self-test           do not start a test sandbox at the end
  --require-daemon         fail, where this only warns, when the service does
                           not answer at the end
  --engine-only            set up Docker, gVisor and the GPU tools and stop:
                           no boxfork binary, no service. For a machine that
                           runs the daemon as a container
  --uninstall              remove the service and the binary; keeps the data
                           in /var/lib/boxfork, Docker, gVisor and a
                           certificate of certbot
  -h, --help               show this

Run again, it upgrades in place: sandboxes keep running, and the service
keeps the settings (--listen, --isolation, the certificate of --tls-cert and
--tls-key or of --tls-domain, --extra-args) it was not given anew.

Every option can also be given as an environment variable, which is how a
cloud startup script passes them: BOXFORK_FROM, BOXFORK_SHA256,
BOXFORK_LISTEN, BOXFORK_ISOLATION, BOXFORK_TLS_CERT, BOXFORK_TLS_KEY,
BOXFORK_TLS_DOMAIN, BOXFORK_TLS_EMAIL, BOXFORK_TLS_ACME_SERVER,
BOXFORK_EXTRA_ARGS, and BOXFORK_INSTALL_DOCKER, BOXFORK_INSTALL_GVISOR,
BOXFORK_INSTALL_NVIDIA_TOOLKIT, BOXFORK_SERVICE, BOXFORK_SELF_TEST set to
"no", BOXFORK_ENGINE_ONLY, BOXFORK_NO_TLS, BOXFORK_REQUIRE_DAEMON set to
"yes". An empty BOXFORK_TLS_CERT or BOXFORK_TLS_KEY is the same as none.
EOF
}

need_value() {
	[ "$#" -ge 2 ] || die "$1 needs a value"
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--from) need_value "$@"; FROM="$2"; shift 2 ;;
	--from=*) FROM="${1#*=}"; shift ;;
	--sha256) need_value "$@"; SHA256="$2"; shift 2 ;;
	--sha256=*) SHA256="${1#*=}"; shift ;;
	--listen) need_value "$@"; LISTEN="$2"; shift 2 ;;
	--listen=*) LISTEN="${1#*=}"; shift ;;
	--isolation) need_value "$@"; ISOLATION="$2"; shift 2 ;;
	--isolation=*) ISOLATION="${1#*=}"; shift ;;
	--extra-args) need_value "$@"; EXTRA_ARGS="$2"; EXTRA_ARGS_SET=yes; shift 2 ;;
	--extra-args=*) EXTRA_ARGS="${1#*=}"; EXTRA_ARGS_SET=yes; shift ;;
	--tls-cert) need_value "$@"; TLS_CERT="$2"; TLS_SET=yes; NO_TLS=no; shift 2 ;;
	--tls-cert=*) TLS_CERT="${1#*=}"; TLS_SET=yes; NO_TLS=no; shift ;;
	--tls-key) need_value "$@"; TLS_KEY="$2"; TLS_SET=yes; NO_TLS=no; shift 2 ;;
	--tls-key=*) TLS_KEY="${1#*=}"; TLS_SET=yes; NO_TLS=no; shift ;;
	--no-tls) NO_TLS=yes; shift ;;
	--tls-domain) need_value "$@"; TLS_DOMAIN="$2"; shift 2 ;;
	--tls-domain=*) TLS_DOMAIN="${1#*=}"; shift ;;
	--tls-email) need_value "$@"; TLS_EMAIL="$2"; shift 2 ;;
	--tls-email=*) TLS_EMAIL="${1#*=}"; shift ;;
	--tls-acme-server) need_value "$@"; ACME_SERVER="$2"; shift 2 ;;
	--tls-acme-server=*) ACME_SERVER="${1#*=}"; shift ;;
	--engine-only) ENGINE_ONLY=yes; shift ;;
	--no-docker) INSTALL_DOCKER=no; shift ;;
	--no-gvisor) INSTALL_GVISOR=no; shift ;;
	--no-nvidia-toolkit) INSTALL_NVIDIA_TOOLKIT=no; shift ;;
	--no-service) SERVICE=no; shift ;;
	--no-self-test) SELF_TEST=no; shift ;;
	--require-daemon) REQUIRE_DAEMON=yes; shift ;;
	--uninstall) UNINSTALL=yes; shift ;;
	-h | --help) usage; exit 0 ;;
	*) die "unknown option $1 (see --help)" ;;
	esac
done

# A switch given through the environment is yes or no. Anything else, such
# as "true", would otherwise be read as one of the two without a word.
for sw in "BOXFORK_ENGINE_ONLY=$ENGINE_ONLY" "BOXFORK_INSTALL_DOCKER=$INSTALL_DOCKER" "BOXFORK_INSTALL_GVISOR=$INSTALL_GVISOR" \
	"BOXFORK_INSTALL_NVIDIA_TOOLKIT=$INSTALL_NVIDIA_TOOLKIT" "BOXFORK_SERVICE=$SERVICE" "BOXFORK_SELF_TEST=$SELF_TEST" \
	"BOXFORK_NO_TLS=$NO_TLS" "BOXFORK_REQUIRE_DAEMON=$REQUIRE_DAEMON"; do
	case "${sw#*=}" in
	yes | no) ;;
	*) die "${sw%%=*} must be yes or no, not \"${sw#*=}\"" ;;
	esac
done
case "$TLS_DOMAIN$TLS_EMAIL$ACME_SERVER" in
*[[:space:]]* | *\\*) die "--tls-domain, --tls-email and --tls-acme-server cannot contain a blank or a backslash" ;;
esac
if [ -n "$TLS_DOMAIN" ]; then
	[ -z "$TLS_CERT$TLS_KEY" ] || die "give --tls-domain, for a certificate that certbot gets, or --tls-cert and --tls-key, for a certificate that you have: not both"
	[ "$NO_TLS" = no ] || die "--tls-domain turns HTTPS on and --no-tls turns it off: give one of the two"
	[ "$ENGINE_ONLY" = no ] || die "--tls-domain is a setting of the daemon, and --engine-only installs no daemon"
	TLS_DOMAIN="$(printf '%s' "$TLS_DOMAIN" | tr 'A-Z' 'a-z')"
	# A name with a dot and a letter in it: an IP address or a wildcard
	# gets no certificate through the check on port 80.
	case "$TLS_DOMAIN" in
	*[!a-z0-9.-]* | [.-]* | *[.-] | *..* | *.-* | *-.*) bad_name=yes ;;
	*[a-z]*.* | *.*[a-z]*) bad_name=no ;;
	*) bad_name=yes ;;
	esac
	[ "$bad_name" = no ] || die "--tls-domain must be a domain name such as box.example.com, not \"$TLS_DOMAIN\". An IP address or a name with \"*\" gets no certificate this way."
	case "$TLS_EMAIL" in
	-* | *[!A-Za-z0-9._%+@-]*) die "--tls-email must be an e-mail address, not \"$TLS_EMAIL\"" ;;
	'' | ?*@?*.?*) ;;
	*) die "--tls-email must be an e-mail address, not \"$TLS_EMAIL\"" ;;
	esac
	case "$ACME_SERVER" in
	'' | https://?*) ;;
	*) die "--tls-acme-server must be the https address of an ACME directory, such as https://acme-staging-v02.api.letsencrypt.org/directory, not \"$ACME_SERVER\"" ;;
	esac
	TLS_CERT="/etc/letsencrypt/live/$TLS_DOMAIN/fullchain.pem"
	TLS_KEY="/etc/letsencrypt/live/$TLS_DOMAIN/privkey.pem"
	TLS_SET=yes
	DOMAIN_GIVEN=yes
elif [ -n "$TLS_EMAIL$ACME_SERVER" ]; then
	die "--tls-email and --tls-acme-server are for the certificate of --tls-domain: give them with it"
fi
if [ "$NO_TLS" = yes ]; then
	TLS_CERT=""
	TLS_KEY=""
	TLS_SET=yes
fi
# Given in this run, an address is not changed by --tls-domain.
LISTEN_GIVEN="$LISTEN"
# Everything below runs in a folder that only root can write: a program
# that looks in the folder it runs in (Python with -c or -m, for one)
# finds nothing of the person's there. A file named by a relative path is
# read from where the person was.
case "$FROM" in
'' | /* | http://* | https://*) ;;
*) FROM="$(pwd)/$FROM" ;;
esac
cd /

# ---------------------------------------------------------------- the machine

if [ "$(uname -s)" != "Linux" ]; then
	# On a Mac, a person most likely wants the client: the release has an
	# installer of its own for it, which needs no root.
	if [ "$(uname -s)" = Darwin ] && [ -n "$RELEASE_URL" ]; then
		die "boxfork runs sandboxes on Linux; this machine is Darwin. To install the client on this Mac (the CLI and \"boxfork mcp\"), run without sudo: curl -fsSL ${RELEASE_URL%/}/install-client.sh | sh"
	fi
	die "boxfork runs sandboxes on Linux; this machine is $(uname -s). On a Mac, install-client.sh of a release installs the client (the CLI and \"boxfork mcp\")."
fi
if [ -z "$ROOT" ] && [ "$(id -u)" != "0" ]; then
	die "run this as root, for example: sudo sh install.sh"
fi
case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64; GVISOR_ARCH=x86_64 ;;
aarch64 | arm64) ARCH=arm64; GVISOR_ARCH=aarch64 ;;
*) die "unsupported chip type $(uname -m); boxfork is built for x86_64 and arm64" ;;
esac

systemd_running() { [ -d "$ROOT/run/systemd/system" ] && have systemctl; }

# What the service was set to by an earlier run, for the settings that were
# not given this time. The file is read the way systemd reads it: blanks
# before a name and around its "=" do not count, the last line for a name is
# the one in force, and a value may be in quotes, which are not part of it.
setting() {
	[ -f "$ETC_DIR/boxfork.env" ] || return 0
	sed -n "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*//p" "$ETC_DIR/boxfork.env" | sed -n '$p' |
		sed -e 's/[[:space:]]*$//' -e 's/^"\([^"]*\)"$/\1/' -e "s/^'\([^']*\)'\$/\1/"
}

# certbot_name <certificate file>: the name of the certificate of certbot
# that the file is, or nothing for a certificate of another origin.
certbot_name() {
	case "$1" in
	/etc/letsencrypt/live/?*/fullchain.pem)
		n="${1#/etc/letsencrypt/live/}"
		printf '%s' "${n%/fullchain.pem}"
		;;
	esac
}

# certbot_kept <name>: what stays of a certificate of certbot that the
# service no longer uses, and how to remove it.
certbot_kept() {
	say "Kept: the certificate for $1 in /etc/letsencrypt."
	say "certbot renews it, and each renewal needs port 80. To remove it and stop"
	say "its renewal, run: certbot delete --cert-name $1"
	say "The timer of certbot stays with the package certbot (apt-get remove certbot)."
	say "The key of your account at the authority stays in /etc/letsencrypt/accounts:"
	say "certbot unregister closes the account."
}

# ------------------------------------------------------------------ uninstall

if [ "$UNINSTALL" = yes ]; then
	was_certbot="$(setting BOXFORK_TLS_DOMAIN)"
	step "Removing boxfork"
	if systemd_running; then
		systemctl disable --now boxfork.service >/dev/null 2>&1 || true
	fi
	rm -f "$UNIT_DIR/boxfork.service" "$BIN_DIR/boxfork"
	# A cloud that runs its startup script at every boot would otherwise
	# install boxfork again at the next one. The mark is left whether or
	# not that script has left one before: a first boot that did not finish
	# leaves none, and the machine may have been set up by hand since.
	mkdir -p "$ETC_DIR"
	echo "removed=yes" >"$ETC_DIR/installed-by-startup"
	if systemd_running; then
		systemctl daemon-reload || true
	fi
	say "Removed the service and the binary."
	say "Kept: sandboxes that are running, the data in $DATA_DIR (the API key and the"
	say "record of sandboxes), the settings in $ETC_DIR, Docker and gVisor."
	if [ -n "$was_certbot" ]; then certbot_kept "$was_certbot"; fi
	exit 0
fi

# ------------------------------------------------------------------- settings

# A line that ends in a backslash goes on in the next one. This script
# rewrites the settings file line by line and would cut such a setting in
# two.
if [ -f "$ETC_DIR/boxfork.env" ] && grep -q '^[[:space:]]*BOXFORK_[A-Z_]*[[:space:]]*=.*\\$' "$ETC_DIR/boxfork.env"; then
	die "a setting in /etc/boxfork/boxfork.env goes on in the next line (it ends in a backslash), which this installer cannot rewrite safely. Put it on one line and run this again. Nothing was changed."
fi
# The certificate of certbot that the service had, if it had one: a run that
# leaves it says what stays of it, and a run that keeps it renews it when
# it is due.
WAS_CERTBOT="$(setting BOXFORK_TLS_DOMAIN)"
# The address that --tls-domain moved the API from, recorded by the run that
# moved it; empty where a person chose the address.
LISTEN_BEFORE_TLS="$(setting BOXFORK_LISTEN_BEFORE_TLS)"
[ -n "$LISTEN" ] || LISTEN="$(setting BOXFORK_LISTEN)"
[ -n "$LISTEN" ] || LISTEN=127.0.0.1:7070
[ -z "$LISTEN_GIVEN" ] || LISTEN_BEFORE_TLS=""
MOVED=no
loopback() {
	case "${1%:*}" in
	127.* | localhost | '[::1]') return 0 ;;
	esac
	return 1
}
# HTTPS for a domain is for clients on other machines: an address on this
# machine's loopback, from before or by default, gives way to port 443 on
# all addresses. An address given in this run is kept. Plain HTTP never
# stays on an address that the installer and not a person chose.
if [ "$DOMAIN_GIVEN" = yes ] && [ -z "$LISTEN_GIVEN" ] && loopback "$LISTEN"; then
	LISTEN_BEFORE_TLS="$LISTEN"
	LISTEN=0.0.0.0:443
	MOVED=yes
elif [ "$NO_TLS" = yes ] && [ -n "$LISTEN_BEFORE_TLS" ]; then
	LISTEN="$LISTEN_BEFORE_TLS"
	LISTEN_BEFORE_TLS=""
	MOVED=back
fi
[ -n "$ISOLATION" ] || ISOLATION="$(setting BOXFORK_ISOLATION)"
[ -n "$ISOLATION" ] || ISOLATION=auto
[ -n "$EXTRA_ARGS_SET" ] || EXTRA_ARGS="$(setting BOXFORK_EXTRA_ARGS)"
if [ -z "$TLS_SET" ]; then
	TLS_CERT="$(setting BOXFORK_TLS_CERT)"
	TLS_KEY="$(setting BOXFORK_TLS_KEY)"
	# The certificate of certbot stays: the run sees that it is renewed.
	TLS_DOMAIN="$WAS_CERTBOT"
fi

case "$ISOLATION" in
auto | gvisor | container) ;;
*) die "--isolation must be auto, gvisor or container, not \"$ISOLATION\"" ;;
esac
case "$LISTEN" in
*:*) ;;
*) die "--listen must be host:port, such as 127.0.0.1:7070, not \"$LISTEN\"" ;;
esac
# These values are written into a file that systemd reads line by line, and
# systemd takes a backslash out of what it reads.
case "$LISTEN$ISOLATION$EXTRA_ARGS$TLS_CERT$TLS_KEY" in
*'
'*) die "options cannot contain a line break" ;;
*\\*) die "options cannot contain a backslash: systemd, which reads the service's settings, would take it out. (Settings kept from /etc/boxfork/boxfork.env count too.)" ;;
esac
# HTTPS is a setting of its own. Among the extra flags it would be lost the
# next time other extra flags were given, and the API would be back on plain
# HTTP at the same address without anyone having asked for that.
case " $EXTRA_ARGS" in
*" --tls-"* | *" -tls-"*) die "give the certificate with --tls-cert and --tls-key, not inside --extra-args (the service's saved settings count too: pass --extra-args again without them)" ;;
esac
if [ -n "$TLS_CERT$TLS_KEY" ]; then
	{ [ -n "$TLS_CERT" ] && [ -n "$TLS_KEY" ]; } || die "--tls-cert and --tls-key go together: give both, or --no-tls for plain HTTP"
	for f in "$TLS_CERT" "$TLS_KEY"; do
		case "$f" in
		/*) ;;
		*) die "give $f as a full path: the service does not start in the folder you are in" ;;
		esac
		# certbot makes the files of --tls-domain further down.
		[ -n "$TLS_DOMAIN" ] || [ -f "$ROOT$f" ] || [ -f "$f" ] || die "$f is not a file; the service would not start without it"
	done
fi
https() { [ -n "$TLS_CERT" ]; }

# ------------------------------------------------------------------- download

# fetch <url> <file>
fetch() {
	if have curl; then
		curl -fsSL --retry 3 -o "$2" "$1"
	elif have wget; then
		wget -q --tries=3 -O "$2" "$1"
	else
		die "neither curl nor wget is installed; install one and run this again"
	fi
}

# sha_of <256|512> <file>
sha_of() {
	if have "sha${1}sum"; then
		"sha${1}sum" "$2" | cut -d' ' -f1
	elif have shasum; then
		shasum -a "$1" "$2" | cut -d' ' -f1
	else
		die "neither sha${1}sum nor shasum is installed, so the download cannot be checked"
	fi
}

# is_hex <length> <text>: whether the text is a checksum of that length. One
# that is not could never match, and must not be taken for "nothing to check".
is_hex() {
	[ "${#2}" -eq "$1" ] || return 1
	case "$2" in
	*[!0-9a-fA-F]*) return 1 ;;
	esac
}

lower() { printf '%s' "$1" | tr 'A-F' 'a-f'; }

# The folder of this run. Its name tells a later run which folders are this
# installer's, and the number in it which run made it.
TMP="${TMPDIR:-/tmp}"
WORK="$(mktemp -d "$TMP/boxfork-install.XXXXXX")"
echo "$$" >"$WORK/pid"
# The program that answers on port 80 for check_name, while it runs.
PROBE_PID=""
cleanup() {
	trap - EXIT INT TERM HUP
	if [ -n "$PROBE_PID" ]; then kill "$PROBE_PID" 2>/dev/null || true; fi
	rm -rf "$WORK"
}
trap cleanup EXIT
# Some shells, dash among them, skip the EXIT trap when a signal ends them.
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP
# The folder of a run that ended without its trap, as a "kill -9" ends it.
for d in "$TMP"/boxfork-install.*; do
	[ -d "$d" ] && [ "$d" != "$WORK" ] || continue
	other="$(cat "$d/pid" 2>/dev/null || true)"
	if [ -n "$other" ] && kill -0 "$other" 2>/dev/null; then continue; fi
	rm -rf "$d"
	say "Removed $d, which an earlier run of this installer left."
done

# -------------------------------------------------------------------- Docker

docker_ready() { have docker && docker info >/dev/null 2>&1; }

# This script changes Docker's settings and then asks systemd to have Docker
# read them, and the boxfork service is started after Docker's. Both need
# Docker to be a systemd service of that name. A Docker from snap, or another
# engine answering to the docker command, is not.
need_docker_unit() {
	systemd_running || return 0
	systemctl cat docker.service >/dev/null 2>&1 || die "Docker on this machine is not run by a systemd service named docker.service (it may be a snap package, or another engine standing in for Docker). Nothing was changed. Install Docker Engine from https://docs.docker.com/engine/install/ and run this again."
}

install_docker() {
	step "Docker"
	if docker_ready; then
		need_docker_unit
		say "Docker is running: $(docker version --format '{{.Server.Version}}' 2>/dev/null || echo 'version unknown')"
		return
	fi
	if have docker && half_installed_docker; then
		[ "$INSTALL_DOCKER" = yes ] || die "Docker's command is on this machine but its service is not, and --no-docker was given. Finish installing Docker Engine and run this again."
		say "Docker's command is on this machine but its service is not: an install that was cut short. Finishing it with Docker's own script from https://get.docker.com"
		run_docker_script
	elif have docker; then
		need_docker_unit
		if systemd_running; then
			say "Docker is installed but not running; starting it."
			systemctl enable --now docker >/dev/null 2>&1 || true
		fi
		docker_ready && return
		die "Docker is installed but \"docker info\" fails. Start Docker, check \"docker info\" as root, and run this again."
	fi
	if ! have docker; then
		[ "$INSTALL_DOCKER" = yes ] || die "Docker is not installed and --no-docker was given. Install Docker and run this again."
		say "Docker is not installed. Installing it with Docker's own script from https://get.docker.com"
		run_docker_script
	fi
	need_docker_unit
	if systemd_running; then
		systemctl enable --now docker
	fi
	docker_ready || die "Docker was installed but \"docker info\" still fails. Check \"systemctl status docker\"."
	say "Docker is running: $(docker version --format '{{.Server.Version}}' 2>/dev/null || echo 'version unknown')"
}

# Docker's command without Docker's engine: what an install leaves when
# something stops it between its packages, the command's being the first.
# Not a snap, not another engine under that name, not Docker Desktop, and
# not an engine that is here and run some other way than by systemd: those
# are whole, and are refused further down, not installed over.
half_installed_docker() {
	systemd_running || return 1
	! have dockerd || return 1
	! systemctl cat docker.service >/dev/null 2>&1 || return 1
	[ ! -e "$ROOT/opt/docker-desktop" ] || return 1
	case "$(command -v docker)" in
	/snap/* | /var/lib/snapd/*) return 1 ;;
	esac
	case "$(docker --version 2>/dev/null)" in
	*podman* | *Podman*) return 1 ;;
	"Docker version "*) return 0 ;;
	esac
	return 1
}

# Docker's script installs packages. Right after a machine's first boot
# other things do too, and only one can at a time: it is given three goes.
#
# The script runs "apt-get update" itself and stops when any source fails.
# apt_update runs first: where a source that boxfork does not need is
# broken, the script then reads the needed sources only, as apt does for the
# rest of this run.
run_docker_script() {
	if have apt-get; then apt_update; fi
	fetch https://get.docker.com "$WORK/get-docker.sh"
	i=1
	until sh "$WORK/get-docker.sh"; do
		[ "$i" -lt 3 ] || die "Docker's install script failed $i times; see its messages above. Nothing of boxfork was installed."
		i=$((i + 1))
		say "Docker's install script failed; trying again shortly."
		sleep 20
	done
}

# Runtimes are part of what Docker reads again on a reload, so containers
# that are running are not disturbed.
reload_docker() {
	if systemd_running; then
		if ! systemctl reload docker 2>/dev/null; then
			# A restart stops every container, sandboxes included. That is
			# only done where there is none to stop, and Docker not saying
			# which run is not Docker saying that none does.
			if ! running="$(docker ps -q 2>/dev/null)" || [ -n "$running" ]; then
				die "Docker did not take a reload of its settings, and restarting it would stop the containers that are running (or it would not say whether any are). When that is acceptable, run \"systemctl restart docker\" and then this installer again."
			fi
			systemctl restart docker
		fi
	elif have pkill; then
		pkill -HUP -x dockerd || true
	else
		warn "Docker could not be told to read its settings again here (no systemd, no pkill): restart Docker yourself for the change to count."
	fi
	# Give Docker a moment to take the change in.
	i=0
	while [ "$i" -lt 20 ]; do
		docker_ready && return 0
		i=$((i + 1))
		sleep 1
	done
	return 0
}

# The package sources this installer needs, as the names of their files in
# sources.list.d: the distribution's, Docker's (written by Docker's own
# script), gVisor's and NVIDIA's. /etc/apt/sources.list is read as always.
NEEDED_SOURCES="ubuntu.sources debian.sources docker.list docker.sources gvisor.list nvidia-container-toolkit.list"

# Which sources apt reads in this run: "all", or "needed" once a source that
# boxfork does not need has failed.
APT_SOURCES=all

# apt_update brings the package lists up to date. When that fails for a
# source that boxfork does not need, such as a third party's server that
# refuses, apt is set to read the needed sources only for the rest of this
# run, Docker's script included, and the lists of the others are kept as
# they are.
apt_update() {
	failed=""
	if [ "$APT_SOURCES" = all ]; then
		lists_update && return 0
		failed="$(failed_sources)"
		APT_SOURCES=needed
		# Linked by name, also where the file is not there yet: the
		# installer and Docker's script write theirs after this.
		mkdir -p "$WORK/sources.list.d"
		for f in $NEEDED_SOURCES; do
			ln -sf "$APT_DIR/$f" "$WORK/sources.list.d/$f"
		done
		printf 'Dir::Etc::sourceparts "%s";\nAPT::Get::List-Cleanup "false";\n' "$WORK/sources.list.d" >"$WORK/apt.conf"
		export APT_CONFIG="$WORK/apt.conf"
	fi
	lists_update || die "\"apt-get update\" keeps failing; see its message above. It fails for $(failed_sources), which boxfork needs. Nothing more was installed."
	[ -n "$failed" ] || return 0
	warn "\"apt-get update\" failed for $failed$(source_files $failed), which boxfork does not need. The package lists of the sources that boxfork needs were brought up to date without it, and the install goes on. Repair or remove that source later: until then, \"apt-get update\" fails on this machine."
}

# lists_update runs "apt-get update". Right after a machine's first boot
# other things fetch the package lists too, and only one fetch runs at a
# time: that is waited for. A source that fails is not: lists_update then
# fails at once, and failed_sources names the source.
lists_update() {
	i=0
	until apt-get update -qq 2>"$WORK/apt.err"; do
		cat "$WORK/apt.err" >&2
		[ -z "$(failed_sources)" ] || return 1
		i=$((i + 1))
		[ "$i" -lt 20 ] || die "\"apt-get update\" keeps failing; see its message above. Nothing more was installed."
		say "The package lists are busy or unreachable; trying again shortly."
		sleep 6
	done
	cat "$WORK/apt.err" >&2
}
# Likewise the package database: wait for whoever holds it.
apt_install() { apt-get -o DPkg::Lock::Timeout=300 install -y -qq "$@"; }

# failed_sources prints the address of each source that the last "apt-get
# update" says it could not fetch or trust, without the path of a file in
# it, on one line. The lock of the package lists names none.
failed_sources() {
	grep -e '^E: .*[a-z]:/' -e '^W: Failed to fetch ' "$WORK/apt.err" | grep -o "[a-z][a-z0-9+.-]*:/[^ ']*" |
		sed -e 's#/dists/.*##' -e 's#/*$##' | sort -u | tr '\n' ' ' | sed 's/ $//'
}

# source_files <address>...: " (in <file>...)", the files of sources.list.d
# that name one of the addresses; nothing where none does.
source_files() {
	found=""
	for f in "$APT_DIR"/*.list "$APT_DIR"/*.sources; do
		[ -f "$f" ] || continue
		for a in "$@"; do
			if grep -qF -- "$a" "$f"; then
				found="$found ${f#"$ROOT"}"
				break
			fi
		done
	done
	[ -z "$found" ] || printf ' (in%s)' "$found"
}

# ------------------------------------------------------------------- NVIDIA

GPU_COUNT=0
GPU_DRIVER=""
# Set when gVisor was meant to be set up here: the daemon is then expected
# to say that sandboxes run under it.
GVISOR_WANTED=no
GVISOR_MISSING=no

detect_gpus() {
	if have nvidia-smi; then
		if out="$(nvidia-smi --query-gpu=driver_version --format=csv,noheader 2>/dev/null)" && [ -n "$out" ]; then
			GPU_COUNT="$(printf '%s\n' "$out" | grep -c .)"
			GPU_DRIVER="$(printf '%s\n' "$out" | head -n 1 | tr -d ' ')"
			return
		fi
		warn "nvidia-smi is installed but does not answer, and the daemon does not start until it does. Check the NVIDIA driver with \"nvidia-smi\"."
		return
	fi
	if have lspci && lspci 2>/dev/null | grep -qi 'nvidia'; then
		warn "this machine has an NVIDIA device but no NVIDIA driver (nvidia-smi is missing), so no GPU will be offered. Install the driver, or start from a machine image that includes it, and run this again."
	fi
}

install_nvidia_toolkit() {
	[ "$GPU_COUNT" -gt 0 ] || return 0
	step "NVIDIA Container Toolkit"
	if have nvidia-ctk || have nvidia-container-runtime; then
		say "The NVIDIA Container Toolkit is installed."
	else
		if [ "$INSTALL_NVIDIA_TOOLKIT" != yes ]; then
			warn "the NVIDIA Container Toolkit is not installed and --no-nvidia-toolkit was given: GPU sandboxes will fail to start until it is installed."
			return 0
		fi
		say "Installing the NVIDIA Container Toolkit from NVIDIA's package repository."
		if have apt-get; then
			export DEBIAN_FRONTEND=noninteractive
			apt_update
			apt_install --no-install-recommends ca-certificates curl gnupg2
			fetch https://nvidia.github.io/libnvidia-container/gpgkey "$WORK/nvidia.gpg"
			mkdir -p "$KEYRING_DIR" "$APT_DIR"
			gpg --batch --yes --dearmor -o "$KEYRING_DIR/nvidia-container-toolkit-keyring.gpg" "$WORK/nvidia.gpg"
			fetch https://nvidia.github.io/libnvidia-container/stable/deb/nvidia-container-toolkit.list "$WORK/nvidia.list"
			sed 's#deb https://#deb [signed-by=/usr/share/keyrings/nvidia-container-toolkit-keyring.gpg] https://#g' "$WORK/nvidia.list" >"$APT_DIR/nvidia-container-toolkit.list"
			apt_update
			apt_install nvidia-container-toolkit
		elif have dnf || have yum; then
			mkdir -p "$YUM_DIR"
			fetch https://nvidia.github.io/libnvidia-container/stable/rpm/nvidia-container-toolkit.repo "$YUM_DIR/nvidia-container-toolkit.repo"
			if have dnf; then dnf install -y nvidia-container-toolkit; else yum install -y nvidia-container-toolkit; fi
		else
			warn "this system has neither apt nor dnf, so the NVIDIA Container Toolkit was not installed: GPU sandboxes will fail to start until it is. See https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html"
			return 0
		fi
	fi
	if have nvidia-ctk; then
		# Adds the "nvidia" runtime to Docker's settings; running it again
		# changes nothing.
		nvidia-ctk runtime configure --runtime=docker >/dev/null
		reload_docker
	else
		warn "the NVIDIA Container Toolkit's \"nvidia-ctk\" is not on this machine, so Docker was not told about the NVIDIA runtime here. If Docker does not have it already, GPU sandboxes will fail to start: see \"docker info\"."
	fi
}

# ------------------------------------------------------------------- gVisor

kernel_at_least() {
	want_major="$1"
	want_minor="$2"
	rel="$(uname -r)"
	major="${rel%%.*}"
	rest="${rel#*.}"
	minor="${rest%%[!0-9]*}"
	case "$major$minor" in
	'' | *[!0-9]*) return 0 ;; # unreadable: do not block on it
	esac
	[ "$major" -gt "$want_major" ] || { [ "$major" -eq "$want_major" ] && [ "$minor" -ge "$want_minor" ]; }
}

install_gvisor() {
	step "gVisor"
	if [ "$ISOLATION" = container ]; then
		say "Skipped: --isolation container was chosen. Sandboxes will share this machine's kernel; run only code you trust."
		return 0
	fi
	if ! have runsc; then
		if [ "$INSTALL_GVISOR" != yes ]; then
			if [ "$ISOLATION" = gvisor ]; then
				die "gVisor is not installed, --no-gvisor was given, and --isolation gvisor requires it."
			fi
			warn "gVisor is not installed and --no-gvisor was given: sandboxes will share this machine's kernel. Run only code you trust."
			return 0
		fi
		if ! kernel_at_least 5 6; then
			warn "gVisor needs Linux 5.6 or newer and this kernel is $(uname -r); it may not work here."
		fi
		if have apt-get; then
			say "Installing gVisor from its apt repository."
			export DEBIAN_FRONTEND=noninteractive
			apt_update
			apt_install apt-transport-https ca-certificates curl gnupg
			fetch https://gvisor.dev/archive.key "$WORK/gvisor.key"
			mkdir -p "$KEYRING_DIR" "$APT_DIR"
			gpg --batch --yes --dearmor -o "$KEYRING_DIR/gvisor-archive-keyring.gpg" "$WORK/gvisor.key"
			echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/gvisor-archive-keyring.gpg] https://storage.googleapis.com/gvisor/releases release main" >"$APT_DIR/gvisor.list"
			apt_update
			apt_install runsc
		else
			say "Installing gVisor from its latest release archive."
			url="https://storage.googleapis.com/gvisor/releases/release/latest/$GVISOR_ARCH"
			fetch "$url/gvisor.tar.bz2" "$WORK/gvisor.tar.bz2"
			fetch "$url/gvisor.tar.bz2.sha512" "$WORK/gvisor.tar.bz2.sha512"
			want="$(cut -d' ' -f1 "$WORK/gvisor.tar.bz2.sha512" | head -n 1)"
			is_hex 128 "$want" || die "the checksum published for the gVisor download is not a SHA-512; nothing was installed from it"
			[ "$(sha_of 512 "$WORK/gvisor.tar.bz2")" = "$(lower "$want")" ] || die "the gVisor download did not match its checksum; nothing was installed from it"
			have bzip2 || die "the gVisor download is a .tar.bz2 and this machine has no bzip2 to unpack it; install bzip2 (for example \"dnf install bzip2\") and run this again"
			# Unpacked aside first and then copied in. The copies are new
			# files made by root under this script's umask: whoever the
			# archive names as an owner, and whatever modes it carries (a
			# set-user-ID bit, write access for all), do not reach the folder
			# Docker runs programs from, and the folder itself is not touched.
			mkdir -p "$WORK/gvisor" "$BIN_DIR"
			tar -xjf "$WORK/gvisor.tar.bz2" -C "$WORK/gvisor" --no-same-owner --no-same-permissions
			{ [ -f "$WORK/gvisor/runsc" ] && [ ! -L "$WORK/gvisor/runsc" ]; } || die "the gVisor download holds no \"runsc\" program; nothing was installed from it"
			cp -R "$WORK/gvisor/." "$BIN_DIR/"
		fi
		have runsc || die "gVisor was installed but \"runsc\" is not on the PATH"
	fi
	say "gVisor is installed: $(runsc --version 2>/dev/null | head -n 1)"
	GVISOR_WANTED=yes

	# Docker is told about the runtime here, also when gVisor was already
	# installed, because the settings below matter:
	#   --overlay2=none  a sandbox's file changes are written where Docker
	#                    keeps them, which snapshot, fork and suspend rely on.
	#                    gVisor's default keeps them inside the sandbox, where
	#                    a snapshot would miss them.
	#   --nvproxy        lets a sandbox use an NVIDIA GPU. Only on a machine
	#                    that has one.
	set -- --overlay2=none
	if [ "$GPU_COUNT" -gt 0 ]; then
		set -- "$@" --nvproxy=true
		check_gpu_driver
	fi
	runsc install -- "$@"
	reload_docker
	if docker info 2>/dev/null | grep -q 'runsc'; then
		say "Docker now has the \"runsc\" runtime, with: $*"
	else
		GVISOR_MISSING=yes
		warn "gVisor was set up but Docker does not list the \"runsc\" runtime. Until it does, sandboxes share this machine's kernel (or, with --isolation gvisor, do not start). Check \"docker info\" and /etc/docker/daemon.json, then run this again."
	fi
}

# Says so when gVisor does not know this machine's NVIDIA driver: a GPU
# sandbox would then fail to start under gVisor.
check_gpu_driver() {
	supported="$(runsc nvproxy list-supported-drivers 2>/dev/null || true)"
	[ -n "$supported" ] || return 0
	if printf '%s\n' "$supported" | tr ' ' '\n' | tr ',' '\n' | grep -qxF "$GPU_DRIVER"; then
		say "NVIDIA driver $GPU_DRIVER is one this gVisor supports."
		return 0
	fi
	warn "NVIDIA driver $GPU_DRIVER is not one this gVisor supports, so GPU sandboxes will fail to start under gVisor. Supported: $(printf '%s' "$supported" | tr '\n' ' '). Install one of those drivers; or, for code you trust, run with --isolation container."
}

# --------------------------------------------------------------- certificate

LE_DIR="$ROOT/etc/letsencrypt"
# Said when certbot fails, if the check before it could not tell.
PROBE_HINT=""
# How long the server for the check on port 80 runs at most, whatever
# happens to this script: even a "kill -9" of it leaves port 80 free after
# that.
PROBE_SECONDS=60

# The server for the check: it answers the token of this run on port 80,
# on IPv6 and IPv4 where the machine has both, and ends by itself. It is a
# program of its own and not "python3 -m http.server", which serves a
# folder and binds IPv4 only on most machines.
PROBE_PY='
import errno, http.server, signal, socket, sys
token, seconds = sys.argv[1], int(sys.argv[2])
signal.alarm(seconds)
path = "/.well-known/acme-challenge/" + token
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        ok = self.path == path
        body = (token + "\n").encode() if ok else b"not found\n"
        self.send_response(200 if ok else 404)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def log_message(self, *args):
        pass
class DualStack(http.server.ThreadingHTTPServer):
    address_family = socket.AF_INET6
    def server_bind(self):
        self.socket.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
        super().server_bind()
try:
    server = DualStack(("::", 80), Handler)
except OSError as e:
    if e.errno == errno.EADDRINUSE:
        sys.exit("port 80: Address already in use")
    server = http.server.ThreadingHTTPServer(("0.0.0.0", 80), Handler)
server.serve_forever()
'

# get_certificate has certbot get a certificate for TLS_DOMAIN. Where certbot
# has one from the same authority, certbot renews it only if it ends within
# its own window. It runs before anything of boxfork is changed: when it
# fails, the machine is as it was, but for the package of certbot, and the
# next run starts it again.
get_certificate() {
	step "Certificate for $TLS_DOMAIN"
	if [ "$MOVED" = yes ]; then
		say "The API moves from $LISTEN_BEFORE_TLS to $LISTEN. It is then open to the internet on port $(port_of "$LISTEN"), and each holder of the API key can use it. Give --listen for another address."
	fi
	check_address
	install_certbot
	renewal="$LE_DIR/renewal/$TLS_DOMAIN.conf"
	again=no
	if [ -f "$LE_DIR/live/$TLS_DOMAIN/fullchain.pem" ] && [ -f "$renewal" ]; then
		had="$(sed -n 's/^[[:space:]]*server[[:space:]]*=[[:space:]]*//p' "$renewal" | head -n 1)"
		if [ -z "$ACME_SERVER" ] || [ "$ACME_SERVER" = "$had" ]; then
			say "certbot has a certificate for $TLS_DOMAIN from ${had:-its default authority}. It renews it now if it ends within its window."
			if ! certbot renew --cert-name "$TLS_DOMAIN" --no-random-sleep-on-renew >"$WORK/certbot.out" 2>&1; then
				cat "$WORK/certbot.out" >&2
				die "certbot could not renew the certificate for $TLS_DOMAIN; its message is above. Nothing of boxfork was changed. Correct the cause and run this again."
			fi
			check_renewal
			return 0
		fi
		say "certbot has a certificate for $TLS_DOMAIN from $had; getting one from $ACME_SERVER in its place."
		# A certificate of a staging service may replace one that browsers
		# trust: --tls-acme-server asked for that.
		again=yes
	fi
	check_name
	set -- certonly --standalone --non-interactive --agree-tos --cert-name "$TLS_DOMAIN" -d "$TLS_DOMAIN"
	if [ -n "$ACME_SERVER" ]; then set -- "$@" --server "$ACME_SERVER"; fi
	if [ "$again" = yes ]; then set -- "$@" --force-renewal --break-my-certs; fi
	if [ -n "$TLS_EMAIL" ]; then
		set -- "$@" --email "$TLS_EMAIL"
	else
		set -- "$@" --register-unsafely-without-email
		say "No e-mail was given (--tls-email): the authority can write to nobody about this certificate or the account."
	fi
	directory="${ACME_SERVER:-https://acme-v02.api.letsencrypt.org/directory}"
	say "With this run you accept, in your name, the terms of service of the certificate authority at $directory."
	say "Asking it for a certificate for $TLS_DOMAIN. certbot answers its check on port 80."
	if ! certbot "$@" >"$WORK/certbot.out" 2>&1; then
		cat "$WORK/certbot.out" >&2
		die "certbot got no certificate for $TLS_DOMAIN; its message is above.$PROBE_HINT Nothing of boxfork was changed. Correct the cause and run this again."
	fi
	[ -f "$LE_DIR/live/$TLS_DOMAIN/fullchain.pem" ] || die "certbot ended without an error but made no $TLS_CERT; see its log in /var/log/letsencrypt. Nothing of boxfork was changed."
	say "certbot got a certificate for $TLS_DOMAIN: $TLS_CERT"
	check_renewal
}

install_certbot() {
	if have certbot && have curl; then return 0; fi
	have apt-get || die "--tls-domain needs certbot and curl, and this installer installs them with apt only. Install certbot (https://certbot.eff.org) and run this again. Nothing of boxfork was changed."
	say "Installing certbot from the packages of the distribution."
	export DEBIAN_FRONTEND=noninteractive
	apt_update
	apt_install certbot curl
	have certbot || die "certbot was installed but is not on the PATH"
}

# holder <port>: "<program> (process <pid>)" for what listens on the TCP
# port, where ss can say; nothing otherwise.
holder() {
	have ss || return 0
	ss -Hltnp "sport = :$1" 2>/dev/null | sed -n 's/.*users:(("\([^"]*\)",pid=\([0-9]*\).*/\1 (process \2)/p' | head -n 1
}

# check_address makes sure, before the authority is asked, that the daemon
# can listen on its new address: a program other than boxfork on that port
# would leave the service failing, and the certificate asked for nothing.
check_address() {
	who="$(holder "$(port_of "$LISTEN")")"
	case "$who" in
	'' | 'boxfork '*) ;;
	*) die "port $(port_of "$LISTEN") of this machine is taken by $who, so the API cannot listen on $LISTEN. Stop that program, or give --listen with another address. Nothing was asked of the authority, and nothing of boxfork was changed." ;;
	esac
}

# check_name makes sure, before the authority is asked, that its check can
# reach certbot here: each address of the name is this machine's, as far as
# this machine can tell, and port 80 is free for certbot. A request that
# fails at the authority counts against its limits.
check_name() {
	addrs="$(getent ahosts "$TLS_DOMAIN" 2>/dev/null | cut -d' ' -f1 | sort -u | tr '\n' ' ' | sed 's/ $//')"
	[ -n "$addrs" ] || die "$TLS_DOMAIN has no address: DNS gives no A or AAAA record for it. Make a record that points it at the public address of this machine, wait until \"getent hosts $TLS_DOMAIN\" gives that address, and run this again. Nothing was asked of the authority, and nothing of boxfork was changed."
	# certbot is a Python program, so the server for the check is there.
	if ! have python3; then
		say "No python3 here to check port 80 with; the authority checks it."
		return 0
	fi
	stop_earlier_probe
	token="boxfork-check-$$-$(date +%s)"
	path=".well-known/acme-challenge/$token"
	# -I: Python reads no variable, no folder and no module of the caller.
	python3 -I -c "$PROBE_PY" "$token" "$PROBE_SECONDS" >"$WORK/probe.log" 2>&1 &
	PROBE_PID=$!
	i=0
	until answers 127.0.0.1; do
		if ! kill -0 "$PROBE_PID" 2>/dev/null; then
			PROBE_PID=""
			if grep -q 'Address already in use' "$WORK/probe.log"; then
				who="$(holder 80)"
				die "port 80 of this machine is taken${who:+ by $who}. certbot must answer the authority on port 80, now and at each renewal. Stop that server or move it to another port, and run this again. Nothing was asked of the authority, and nothing of boxfork was changed."
			fi
			die "the server for the check on port 80 did not start: $(tr '\n' ' ' <"$WORK/probe.log"). Nothing was asked of the authority, and nothing of boxfork was changed."
		fi
		i=$((i + 1))
		[ "$i" -lt 20 ] || die "the server for the check on port 80 did not answer here: $(tr '\n' ' ' <"$WORK/probe.log")"
		sleep 1
	done
	here="" none=""
	for a in $addrs; do
		case "$a" in
		*:*) record=AAAA ;;
		*) record=A ;;
		esac
		if answers "$a"; then
			here="$here $a"
		elif [ "$ANSWER" = other ]; then
			die "the $record record of $TLS_DOMAIN gives $a, and the server that answers there on port 80 is not this machine. Correct that record, and run this again. Nothing was asked of the authority, and nothing of boxfork was changed."
		else
			none="$none $a"
		fi
	done
	stop_probe
	if [ -n "$here" ]; then
		say "This machine answers for $TLS_DOMAIN on port 80 at$here, as seen from itself. Only the authority can see whether the internet reaches it."
	fi
	if [ -n "$none" ]; then
		# Some networks do not let a machine reach its own public address,
		# so this is not a reason to stop: the authority decides.
		PROBE_HINT=" From this machine, nothing answered on port 80 at$none either: a firewall closes port 80 to the internet (the security group of the cloud, a router, or a firewall of this machine), or the name points to another machine."
		say "From this machine, nothing answers for $TLS_DOMAIN on port 80 at$none. Some networks do not let a machine reach its own public address, so the authority decides."
	fi
	check_firewall
}

# answers <address>: whether the server for the check of this run answers
# for the name at that address. ANSWER is "here", "other" (a server that
# is not this one) or "none".
answers() {
	case "$1" in
	*:*) at="[$1]" ;;
	*) at="$1" ;;
	esac
	ANSWER=none
	curl -s --max-time 10 --noproxy '*' --resolve "$TLS_DOMAIN:80:$at" -o "$WORK/probe.out" "http://$TLS_DOMAIN/$path" || return 1
	ANSWER=other
	[ "$(cat "$WORK/probe.out")" = "$token" ] || return 1
	ANSWER=here
}

stop_probe() {
	if [ -n "$PROBE_PID" ]; then
		kill "$PROBE_PID" 2>/dev/null || true
		wait "$PROBE_PID" 2>/dev/null || true
		PROBE_PID=""
	fi
}

# stop_earlier_probe stops the server for the check that an earlier run of
# this installer left on port 80, as a "kill -9" of that run does: its
# command line holds a token of this installer.
stop_earlier_probe() {
	who="$(holder 80)"
	pid="${who##*process }"
	pid="${pid%)}"
	case "$who" in
	python3*) ;;
	*) return 0 ;;
	esac
	if tr '\000' ' ' <"$ROOT/proc/$pid/cmdline" 2>/dev/null | grep -q 'boxfork-check-'; then
		kill "$pid" 2>/dev/null || true
		say "Stopped the server for the check that an earlier run of this installer left on port 80 (process $pid)."
		i=0
		while [ "$i" -lt 10 ] && kill -0 "$pid" 2>/dev/null; do
			i=$((i + 1))
			sleep 1
		done
	fi
}

# check_firewall says, before the authority is asked, where a firewall of
# this machine plainly keeps port 80 closed. It cannot see a firewall in
# front of the machine.
check_firewall() {
	if have ufw && ufw status 2>/dev/null | grep -q '^Status: active'; then
		ufw status 2>/dev/null | grep -Eq '^(80|80/tcp|[0-9,]*,80(,[0-9]*)*/tcp)[[:space:]]+ALLOW|^(Nginx|Apache|WWW)[^[:space:]]*( Full| HTTP)?[[:space:]]+ALLOW' ||
			warn "ufw is active and has no rule that lets port 80 in, so the authority cannot reach certbot: \"ufw allow 80/tcp\" opens it. The authority is asked all the same, as ufw is not the only judge."
	elif have nft && nft list ruleset 2>/dev/null | grep -q 'hook input.*policy drop'; then
		nft list ruleset 2>/dev/null | grep -Eq 'dport (80|\{[^}]*\b80\b)' ||
			warn "the input chain of nftables drops what no rule lets in, and no rule names port 80, so the authority cannot reach certbot. The authority is asked all the same."
	elif have iptables && iptables -S INPUT 2>/dev/null | grep -q '^-P INPUT DROP'; then
		iptables -S INPUT 2>/dev/null | grep -Eq -- '--dport 80( |$)|--dports [0-9,]*\b80\b' ||
			warn "iptables drops what no rule lets in, and no rule names port 80, so the authority cannot reach certbot. The authority is asked all the same."
	fi
}

# check_renewal makes sure that something runs "certbot renew": a timer of
# the package of certbot, or its cron job where systemd does not run.
check_renewal() {
	if systemd_running; then
		for timer in certbot.timer snap.certbot.renew.timer certbot-renew.timer; do
			systemctl cat "$timer" >/dev/null 2>&1 || continue
			if systemctl enable --now "$timer" >/dev/null 2>&1; then
				say "certbot renews the certificate before it expires: $timer runs \"certbot renew\" twice a day."
			else
				warn "the timer $timer of certbot could not be turned on (\"systemctl enable --now $timer\" failed): until it runs, nothing renews the certificate for $TLS_DOMAIN."
			fi
			return 0
		done
	elif [ -f "$ROOT/etc/cron.d/certbot" ]; then
		say "certbot renews the certificate before it expires: /etc/cron.d/certbot runs \"certbot renew\" twice a day where cron runs."
		return 0
	fi
	warn "nothing on this machine runs \"certbot renew\" (no timer of certbot, no /etc/cron.d/certbot), so the certificate for $TLS_DOMAIN stops working when it expires. Run \"certbot renew\" each day, for example from cron."
}

# ------------------------------------------------------------------ boxfork

install_binary() {
	step "boxfork"
	src="$FROM"
	if [ -z "$src" ]; then
		[ -n "$RELEASE_URL" ] || die "say where to take boxfork from: --from <file or URL> (a release archive or the binary). No release address is set in this script yet."
		RELEASE_URL="${RELEASE_URL%/}"
		src="$RELEASE_URL/boxfork-linux-$ARCH.tar.gz"
		if [ -z "$SHA256" ]; then
			# The checksum comes from the same place as the file, so it is
			# only worth anything over a connection that cannot be altered.
			case "$RELEASE_URL" in
			https://*) ;;
			*) die "the release address $RELEASE_URL is not https; over plain HTTP anyone on the way could swap both the file and its checksum. Use https, or give --sha256 yourself" ;;
			esac
			fetch "$src.sha256" "$WORK/release.sha256"
			SHA256="$(cut -d' ' -f1 "$WORK/release.sha256" | head -n 1)"
			[ -n "$SHA256" ] || die "the checksum file $src.sha256 is empty; nothing was installed"
		fi
	fi
	case "$src" in
	http://* | https://*)
		[ -n "$SHA256" ] || die "a downloaded file is only installed with a checksum: add --sha256 <hex> for $src"
		say "Downloading $src"
		fetch "$src" "$WORK/download"
		file="$WORK/download"
		;;
	*)
		[ -f "$src" ] || die "$src is not a file"
		file="$src"
		;;
	esac
	if [ -n "$SHA256" ]; then
		is_hex 64 "$SHA256" || die "checksum mismatch for $src: \"$SHA256\" is not a SHA-256 (64 hex characters). Nothing was installed."
		got="$(sha_of 256 "$file")"
		[ "$got" = "$(lower "$SHA256")" ] || die "checksum mismatch for $src: expected $SHA256, got $got. Nothing was installed."
		say "Checksum matches."
	fi
	# An archive holds the binary under the name "boxfork"; anything else is
	# taken to be the binary itself.
	if tar -tzf "$file" >/dev/null 2>&1; then
		mkdir -p "$WORK/unpacked"
		tar -xzf "$file" -C "$WORK/unpacked"
		[ -f "$WORK/unpacked/boxfork" ] || die "$src is an archive without an \"boxfork\" file in it"
		file="$WORK/unpacked/boxfork"
	fi
	mkdir -p "$BIN_DIR"
	# Written beside the old one and moved over it, so a daemon that is
	# running keeps a whole binary. The name is this run's own: two runs at
	# once do not write into each other's file.
	new="$BIN_DIR/boxfork.new.$$"
	cp "$file" "$new"
	chmod 755 "$new"
	if ! version="$("$new" version 2>/dev/null)"; then
		rm -f "$new"
		die "$src does not run on this machine (it must be the Linux $ARCH build)"
	fi
	mv -f "$new" "$BIN_DIR/boxfork"
	say "Installed $BIN_DIR/boxfork, version $version"
}

# The command that runs the daemon with the settings chosen, for where no
# service does it.
serve_command() {
	printf 'boxfork serve --listen %s --isolation %s --data-dir %s' "$LISTEN" "$ISOLATION" "$DATA_DIR"
	if https; then printf ' --tls-cert %s --tls-key %s' "$TLS_CERT" "$TLS_KEY"; fi
	if [ -n "$EXTRA_ARGS" ]; then printf ' %s' "$EXTRA_ARGS"; fi
}

# Whether a service runs the daemon when this script is done.
SERVICE_RUNS=no

install_service() {
	step "Service"
	mkdir -p "$ETC_DIR" "$UNIT_DIR"
	# The settings live in a file of their own so that an upgrade keeps them
	# and a person can change them: edit, then "systemctl restart boxfork".
	# Lines a person added to it are kept; the installer's own are rewritten.
	touch "$ETC_DIR/boxfork.env"
	# Every line systemd would read as one of the installer's settings goes,
	# wherever a person put it: the value in force was read above, from the
	# last of them, and is written once.
	grep -v -e '^#boxfork# ' -e '^[[:space:]]*BOXFORK_LISTEN[[:space:]]*=' -e '^[[:space:]]*BOXFORK_ISOLATION[[:space:]]*=' \
		-e '^[[:space:]]*BOXFORK_TLS_CERT[[:space:]]*=' -e '^[[:space:]]*BOXFORK_TLS_KEY[[:space:]]*=' -e '^[[:space:]]*BOXFORK_EXTRA_ARGS[[:space:]]*=' \
		-e '^[[:space:]]*BOXFORK_TLS_DOMAIN[[:space:]]*=' -e '^[[:space:]]*BOXFORK_LISTEN_BEFORE_TLS[[:space:]]*=' \
		-e '^# Settings for the boxfork service\.' -e '^# Sandboxes keep running across a restart\.' -e '^# More flags for "boxfork serve"' \
		"$ETC_DIR/boxfork.env" >"$WORK/kept.env" || true
	{
		cat <<EOF
#boxfork# Settings for the boxfork service. After a change: systemctl restart boxfork
#boxfork# Sandboxes keep running across a restart. The installer rewrites the lines
#boxfork# below when it is given new values, and keeps any other line in this file.
#boxfork# A line further down that sets one of these again is taken as the
#boxfork# value in force and folded into its line here at the next install.
BOXFORK_LISTEN=$LISTEN
BOXFORK_ISOLATION=$ISOLATION
#boxfork# The certificate and key the API is served with over HTTPS; empty for plain HTTP.
#boxfork# The daemon reads them again when they change, as when certbot renews them.
BOXFORK_TLS_CERT=$TLS_CERT
BOXFORK_TLS_KEY=$TLS_KEY
#boxfork# More flags for "boxfork serve", as on a command line. See: boxfork serve --help
BOXFORK_EXTRA_ARGS=$EXTRA_ARGS
#boxfork# For the installer only: the name that certbot keeps the certificate for
#boxfork# (--tls-domain), and the address that --tls-domain moved the API from, which
#boxfork# --no-tls goes back to. Empty when they do not apply.
BOXFORK_TLS_DOMAIN=$(if [ -n "$(certbot_name "$TLS_CERT")" ]; then printf %s "$TLS_DOMAIN"; fi)
BOXFORK_LISTEN_BEFORE_TLS=$(if https; then printf %s "$LISTEN_BEFORE_TLS"; fi)
EOF
		cat "$WORK/kept.env"
	} >"$ETC_DIR/boxfork.env.new"
	chmod 644 "$ETC_DIR/boxfork.env.new"
	mv -f "$ETC_DIR/boxfork.env.new" "$ETC_DIR/boxfork.env"
	cat >"$UNIT_DIR/boxfork.service" <<'EOF'
[Unit]
Description=boxfork: isolated CPU and GPU sandboxes for AI agents
After=docker.service network-online.target
Wants=docker.service network-online.target

[Service]
EnvironmentFile=/etc/boxfork/boxfork.env
# The two certificate flags are always passed; empty values mean plain HTTP.
ExecStart=/usr/local/bin/boxfork serve --listen ${BOXFORK_LISTEN} --isolation ${BOXFORK_ISOLATION} --data-dir /var/lib/boxfork --tls-cert ${BOXFORK_TLS_CERT} --tls-key ${BOXFORK_TLS_KEY} $BOXFORK_EXTRA_ARGS
# Docker being stopped does not stop this service: it carries on and finds
# Docker again when Docker is back. Where Docker is not up yet, it leaves
# and is started again until Docker is.
Restart=on-failure
RestartSec=2
# Sandboxes are containers that Docker runs, not children of this service:
# stopping or restarting it leaves them running, and the daemon picks them
# up again when it starts.

[Install]
WantedBy=multi-user.target
EOF
	chmod 644 "$UNIT_DIR/boxfork.service"
	if ! systemd_running; then
		warn "systemd is not running here, so the service was written but not started. Start the daemon yourself: $(serve_command)"
		return 0
	fi
	systemctl daemon-reload
	systemctl enable boxfork.service >/dev/null 2>&1
	# restart, not start: on an upgrade the new binary has to take over.
	systemctl restart boxfork.service
	SERVICE_RUNS=yes
	say "The boxfork service is enabled and started."
}

port_of() { printf '%s' "${1##*:}"; }

# The address a program on this machine reaches the daemon at.
local_url() {
	host="${LISTEN%:*}"
	case "$host" in
	'' | 0.0.0.0 | '[::]' | '::') host=127.0.0.1 ;;
	esac
	scheme=http
	if https; then scheme=https; fi
	printf '%s://%s:%s' "$scheme" "$host" "$(port_of "$LISTEN")"
}

# cli runs the installed boxfork against the daemon on this machine. The
# key is passed, because the CLI reads the key file by itself only for an
# address that is plainly this machine's. Over HTTPS the daemon's certificate
# is for its public name, not the local address, so the CLI is told to
# accept exactly the certificate the service was given and no other.
cli() {
	key="$(cat "$ROOT$DATA_DIR/api-key" 2>/dev/null || true)"
	if https; then
		BOXFORK_URL="$(local_url)" BOXFORK_API_KEY="$key" BOXFORK_PIN_CERT="$TLS_CERT" "$BIN_DIR/boxfork" "$@"
	else
		BOXFORK_URL="$(local_url)" BOXFORK_API_KEY="$key" "$BIN_DIR/boxfork" "$@"
	fi
}

wait_for_daemon() {
	i=0
	while [ "$i" -lt 60 ]; do
		if cli info >"$WORK/info" 2>"$WORK/info.err"; then
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	return 1
}

self_test() {
	step "Test sandbox"
	if ! id="$(cli create --timeout 2m 2>"$WORK/test.err")"; then
		warn "a test sandbox could not be created: $(tr '\n' ' ' <"$WORK/test.err")"
		return 0
	fi
	out="$(cli exec "$id" 'echo sandbox-ok' 2>&1 || true)"
	cli kill "$id" >/dev/null 2>&1 || true
	case "$out" in
	*sandbox-ok*) say "A sandbox was created, ran a command and was removed." ;;
	*) warn "a test sandbox was created but its command did not answer as expected: $out" ;;
	esac
}

summary() {
	step "Done"
	if [ -s "$WORK/info" ]; then
		cat "$WORK/info"
		say ""
	fi
	if [ "$SERVICE_RUNS" != yes ]; then
		# Nothing runs the daemon here, so nothing is served yet: say how
		# to start it, and no more than that.
		say "No service runs the daemon on this machine. Start it yourself:"
		say ""
		say "    $(serve_command)"
		say ""
		say "The API key is written to $DATA_DIR/api-key when the daemon first starts."
		if [ "$SERVICE" = yes ]; then
			say "Settings for the service, once systemd runs it: /etc/boxfork/boxfork.env"
		fi
		certificate_left
		closing_warnings
		return 0
	fi
	if https && ! loopback "$LISTEN"; then
		say "API address:                  $(public_url)"
	else
		say "API address on this machine:  $(local_url)"
	fi
	say "API key (root can read it):   $DATA_DIR/api-key"
	say "Settings:                     /etc/boxfork/boxfork.env"
	say "Logs:                         journalctl -u boxfork"
	say ""
	if https && loopback "$LISTEN"; then
		say "The API is served over HTTPS on this machine only ($LISTEN), with $TLS_CERT."
		say "Its certificate is for a name and not for that address. To serve it to other"
		say "machines, run this again with --listen 0.0.0.0:$(port_of "$LISTEN") or another address."
	elif https; then
		if [ "$MOVED" = yes ]; then
			say "The API moved from $LISTEN_BEFORE_TLS to $LISTEN: it is open to the internet on"
			say "port $(port_of "$LISTEN"), and each holder of the API key can use it."
			say ""
		fi
		say "The API is served over HTTPS, with $TLS_CERT. From your own computer:"
		say ""
		say "    export BOXFORK_URL=$(public_url)"
		say "    export BOXFORK_API_KEY=<the key from $DATA_DIR/api-key>"
		say "    boxfork info"
		say ""
		if [ -n "$(certbot_name "$TLS_CERT")" ]; then
			say "certbot renews the certificate before it expires. Each renewal needs port 80"
			say "open to the internet."
		fi
		say "The daemon serves a certificate that is renewed in its files from the next"
		say "connection on, with no restart: sandboxes and their sessions are not touched."
	else
	if [ "$MOVED" = back ]; then
		say "--no-tls: the API is back on $LISTEN, the address it had before --tls-domain."
		say ""
	fi
	case "${LISTEN%:*}" in
	127.0.0.1 | localhost | '[::1]')
		say "The API listens on this machine only. To use it from your own computer, open"
		say "a tunnel and point the SDK or CLI at it:"
		say ""
		say "    ssh -N -L $(port_of "$LISTEN"):127.0.0.1:$(port_of "$LISTEN") <user>@<this machine>"
		say "    export BOXFORK_URL=http://127.0.0.1:$(port_of "$LISTEN")"
		say "    export BOXFORK_API_KEY=<the key from $DATA_DIR/api-key>"
		;;
	*)
		say "The API listens on $LISTEN over plain HTTP: the key and everything sent travel"
		say "unencrypted. Reach it only over a private network or a tunnel, and keep the"
		say "port closed to the internet in the firewall."
		;;
	esac fi
	certificate_left
	closing_warnings
}

# public_url: the address of the API for a client on another machine, over
# HTTPS.
public_url() {
	name="$(certbot_name "$TLS_CERT")"
	if [ -z "$name" ]; then
		printf 'https://<the name the certificate is for>:%s' "$(port_of "$LISTEN")"
	elif [ "$(port_of "$LISTEN")" = 443 ]; then
		printf 'https://%s' "$name"
	else
		printf 'https://%s:%s' "$name" "$(port_of "$LISTEN")"
	fi
}

# certificate_left: when the service had a certificate of certbot and now has
# another or none, what stays of it.
certificate_left() {
	if [ -n "$WAS_CERTBOT" ] && [ "$WAS_CERTBOT" != "$(certbot_name "$TLS_CERT")" ]; then
		say ""
		say "The service no longer uses the certificate of certbot for $WAS_CERTBOT."
		certbot_kept "$WAS_CERTBOT"
	fi
}

closing_warnings() {
	if [ -n "$WARNINGS" ]; then
		say ""
		say "Warnings from this run:"
		printf '%s' "$WARNINGS"
	fi
}

# put_back: the daemon does not answer with the settings of --tls-domain.
# The settings from before come back and the service starts with them
# again, and the run is an error. A machine without settings before has
# none to go back to.
put_back() {
	why="$(tr '\n' ' ' <"$WORK/info.err" 2>/dev/null)"
	if [ ! -f "$WORK/boxfork.env.before" ]; then
		die "the daemon does not answer on $LISTEN with the certificate for $TLS_DOMAIN: $why. See: journalctl -u boxfork"
	fi
	cp "$WORK/boxfork.env.before" "$ETC_DIR/boxfork.env"
	systemctl restart boxfork.service || true
	LISTEN="$(setting BOXFORK_LISTEN)"
	TLS_CERT="$(setting BOXFORK_TLS_CERT)"
	if wait_for_daemon; then
		again="the service answers with them again on $(local_url)"
	else
		again="the service does not answer with them either"
	fi
	die "the daemon did not answer with the new settings ($why). The settings from before are back, and $again. The certificate stays with certbot. See: journalctl -u boxfork"
}

# ------------------------------------------------------------------- the run

if [ -n "$TLS_DOMAIN" ]; then get_certificate; fi
install_docker
detect_gpus
if [ "$GPU_COUNT" -gt 0 ]; then
	say ""
	say "Found $GPU_COUNT NVIDIA GPU(s), driver $GPU_DRIVER."
fi
install_nvidia_toolkit
install_gvisor
if [ "$ENGINE_ONLY" = yes ]; then
	step "Done"
	if [ "$GVISOR_MISSING" = yes ]; then
		say "Docker is set up; gVisor is not in use yet (see the warning below). Nothing of"
		say "boxfork was installed (--engine-only)."
	else
		say "Docker and gVisor are set up. Nothing of boxfork was installed (--engine-only):"
		say "run the daemon yourself, for example as a container (see docs/install.md)."
	fi
	closing_warnings
	exit 0
fi
install_binary
ANSWERED=yes
if [ "$SERVICE" = yes ]; then
	# The settings before this run, for a run of --tls-domain that leaves a
	# daemon that does not answer: they are put back.
	if [ -f "$ETC_DIR/boxfork.env" ]; then cp "$ETC_DIR/boxfork.env" "$WORK/boxfork.env.before"; fi
	install_service
	if systemd_running; then
		if wait_for_daemon; then
			if https; then say "The daemon answers over HTTPS with the certificate it was given."; fi
			# gVisor was set up and "auto" lets the daemon go on without it:
			# that must not pass without a word.
			if [ "$GVISOR_WANTED" = yes ] && ! grep -q '^isolation[: ] *gvisor' "$WORK/info" 2>/dev/null; then
				warn "gVisor was set up on this machine, but the daemon says sandboxes do not run under it: they share this machine's kernel. Run only code you trust until this is put right. The daemon's log says why: journalctl -u boxfork"
			fi
			if grep -q '^sandboxes kept from the cloud metadata service  *no$' "$WORK/info" 2>/dev/null; then
				warn "sandboxes on this machine can reach the cloud's metadata service (169.254.169.254), which hands out the machine's credentials where it has any. The daemon's log says why it could not block that: journalctl -u boxfork"
			fi
			if [ "$SELF_TEST" = yes ]; then self_test; fi
		elif [ "$DOMAIN_GIVEN" = yes ]; then
			put_back
		else
			ANSWERED=no
			warn "the daemon did not answer within a minute: $(tr '\n' ' ' <"$WORK/info.err" 2>/dev/null). See: journalctl -u boxfork"
		fi
	fi
fi
summary
# For a caller that must know, such as a script run at a machine's first
# boot: a service that does not answer is not an install to call done.
if [ "$ANSWERED" = no ] && [ "$REQUIRE_DAEMON" = yes ]; then
	die "the service was installed but the daemon does not answer (--require-daemon)"
fi
