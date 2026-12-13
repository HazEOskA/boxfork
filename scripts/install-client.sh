#!/bin/sh
# Installs the boxfork client on a Mac: the program "boxfork", which is the
# CLI and "boxfork mcp", the MCP server that a coding agent starts. The
# daemon runs on a Linux machine. This script installs no daemon, starts
# nothing, needs no sudo, and writes no file but the program.
#
#   curl -fsSL https://github.com/mvplab-ai/boxfork/releases/latest/download/install-client.sh | sh
#
# Run with --help for the options.
set -eu
umask 022

# The release this copy installs from, and the SHA-256 of its two archives
# for macOS. "make dist" writes all three into the copy of this script in a
# release, so that copy installs the archives of its own release or nothing.
# The copy in the repository has none: give it --from and --sha256.
RELEASE_URL="${BOXFORK_RELEASE_URL:-}"
SHA256_ARM64=""
SHA256_AMD64=""

BIN_DIR=""
FROM=""
SHA256=""
DRY_RUN=no

say() { printf '%s\n' "$*"; }
warn() { printf 'WARNING: %s\n' "$*" >&2; }
die() {
	printf 'install-client.sh: %s\n' "$*" >&2
	exit 1
}
have() { command -v "$1" >/dev/null 2>&1; }
lower() { printf '%s' "$1" | tr 'A-F' 'a-f'; }

usage() {
	cat <<'EOF'
Installs the boxfork client on this Mac: the CLI and "boxfork mcp".

  sh install-client.sh [options]

Options:
  --bin-dir <folder>   where to put the program (default ~/.local/bin)
  --from <file>        install this archive, for example one that a browser
                       downloaded, and download nothing
  --sha256 <hex>       the expected SHA-256 of the archive; needed where this
                       copy of the script holds no checksums of a release
  --dry-run            say what the script will do, and stop
  -h, --help           show this

The script installs only an archive whose SHA-256 it knows. It installs no
daemon, starts nothing and needs no sudo. Run it again to upgrade.
EOF
}

need_value() {
	[ "$#" -ge 2 ] || die "$1 needs a value"
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--bin-dir) need_value "$@"; BIN_DIR="$2"; shift 2 ;;
	--bin-dir=*) BIN_DIR="${1#*=}"; shift ;;
	--from) need_value "$@"; FROM="$2"; shift 2 ;;
	--from=*) FROM="${1#*=}"; shift ;;
	--sha256) need_value "$@"; SHA256="$2"; shift 2 ;;
	--sha256=*) SHA256="${1#*=}"; shift ;;
	--dry-run) DRY_RUN=yes; shift ;;
	-h | --help) usage; exit 0 ;;
	*) die "unknown option $1 (see --help)" ;;
	esac
done

# is_hex <length> <text>: whether the text is a checksum of that length.
is_hex() {
	[ "${#2}" -eq "$1" ] || return 1
	case "$2" in
	*[!0-9a-fA-F]*) return 1 ;;
	esac
}

sha_of() {
	if have shasum; then
		shasum -a 256 "$1" | cut -d' ' -f1
	elif have sha256sum; then
		sha256sum "$1" | cut -d' ' -f1
	else
		die "neither shasum nor sha256sum is installed, so the archive cannot be checked"
	fi
}

[ "$(uname -s)" = Darwin ] || die "this script installs the client on macOS, and this machine is $(uname -s). On Linux, install.sh of the release installs the daemon with the CLI, and the archive boxfork-linux-<chip>.tar.gz of the release holds the program alone."

case "$(uname -m)" in
arm64) ARCH=arm64 ;;
x86_64)
	# A shell under Rosetta on an Apple chip says x86_64 too. The program
	# for the chip itself is the one to install there.
	if [ "$(sysctl -in sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
		ARCH=arm64
	else
		ARCH=amd64
	fi
	;;
*) die "unsupported chip type $(uname -m); the client for macOS is built for arm64 and x86_64" ;;
esac
if [ "$ARCH" = arm64 ]; then
	KNOWN="$SHA256_ARM64" OTHER="$SHA256_AMD64" OTHER_ARCH=amd64
else
	KNOWN="$SHA256_AMD64" OTHER="$SHA256_ARM64" OTHER_ARCH=arm64
fi
NAME="boxfork-darwin-$ARCH.tar.gz"

if [ -z "$BIN_DIR" ]; then
	[ -n "${HOME:-}" ] || die "HOME is not set: give the folder for the program with --bin-dir"
	BIN_DIR="$HOME/.local/bin"
fi
case "$BIN_DIR" in
/*) ;;
*) BIN_DIR="$PWD/$BIN_DIR" ;;
esac
[ "$BIN_DIR" = / ] || BIN_DIR="${BIN_DIR%/}"

if [ -n "$FROM" ]; then
	case "$FROM" in
	*://*) die "--from takes a file on this Mac: download the archive first, or give no --from" ;;
	esac
	[ -f "$FROM" ] || die "$FROM is not a file"
	SRC="$FROM"
else
	[ -n "$RELEASE_URL" ] || die "this copy of the script has no release address: give --from <archive> and --sha256 <hex>, or use install-client.sh of a release"
	SRC="${RELEASE_URL%/}/$NAME"
fi
WANT="${SHA256:-$KNOWN}"
[ -n "$WANT" ] || die "this copy of the script has no checksum for $NAME: give --sha256 <hex>. The script installs no archive without a checksum."
is_hex 64 "$WANT" || die "\"$WANT\" is not a SHA-256 (64 hex characters)"
WANT="$(lower "$WANT")"

# What the script will do, before it does any of it.
say "boxfork client for macOS ($ARCH)"
say ""
say "This script does these steps:"
if [ -n "$FROM" ]; then
	say "  1. Read $SRC."
else
	say "  1. Download $SRC."
fi
say "  2. Compare its SHA-256 with $WANT."
say "     If they differ, it stops and installs nothing."
if [ -e "$BIN_DIR/boxfork" ]; then
	say "  3. Put the program boxfork in $BIN_DIR, in place of the boxfork that is there."
elif [ -d "$BIN_DIR" ]; then
	say "  3. Put the program boxfork in $BIN_DIR."
else
	say "  3. Make the folder $BIN_DIR, and put the program boxfork in it."
fi
say "It installs no daemon, starts nothing, uses no sudo and changes no other file."
if [ "$DRY_RUN" = yes ]; then
	say ""
	say "Nothing was done: --dry-run."
	exit 0
fi
say ""

TMP="${TMPDIR:-/tmp}"
WORK="$(mktemp -d "${TMP%/}/boxfork-client.XXXXXX")"
NEW=""
cleanup() {
	rm -rf "$WORK"
	[ -z "$NEW" ] || rm -f "$NEW"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

if [ -n "$FROM" ]; then
	file="$FROM"
else
	say "Downloading $SRC"
	curl -fsSL --retry 3 -o "$WORK/archive" "$SRC" || die "could not download $SRC. Nothing was installed."
	file="$WORK/archive"
fi
got="$(sha_of "$file")"
if [ "$got" != "$WANT" ]; then
	if [ -n "$OTHER" ] && [ "$got" = "$(lower "$OTHER")" ]; then
		die "$SRC is the archive for $OTHER_ARCH, and this Mac needs $NAME. Nothing was installed."
	fi
	die "checksum mismatch for $SRC: expected $WANT, got $got. Nothing was installed."
fi
say "Checksum matches."

mkdir "$WORK/unpacked"
tar -xzf "$file" -C "$WORK/unpacked" 2>/dev/null || die "$SRC is not a .tar.gz archive. Nothing was installed."
{ [ -f "$WORK/unpacked/boxfork" ] && [ ! -L "$WORK/unpacked/boxfork" ]; } ||
	die "$SRC holds no program boxfork. Nothing was installed."

mkdir -p "$BIN_DIR" 2>/dev/null || die "cannot make the folder $BIN_DIR: give a different folder with --bin-dir"
[ -w "$BIN_DIR" ] || die "cannot write to $BIN_DIR: give a folder of your own with --bin-dir, or run the script with sudo for a folder of the system"
# A new file, moved over the old one: macOS keeps the code signature of a
# program with its file, and a program written over in place can be killed
# when it starts. A boxfork that runs keeps its old file.
NEW="$BIN_DIR/.boxfork.new.$$"
cp "$WORK/unpacked/boxfork" "$NEW"
chmod 755 "$NEW"
if ! version="$("$NEW" version 2>/dev/null)" || [ -z "$version" ]; then
	die "the program in $SRC does not run on this Mac. Nothing was installed."
fi
mv -f "$NEW" "$BIN_DIR/boxfork"
NEW=""
say "Installed $BIN_DIR/boxfork, version $version."

case ":$PATH:" in
*":$BIN_DIR:"*)
	found="$(command -v boxfork 2>/dev/null || true)"
	if [ -n "$found" ] && [ "$found" != "$BIN_DIR/boxfork" ]; then
		warn "your shell finds $found first, and not this boxfork. Remove $found, or put $BIN_DIR before its folder in PATH."
	fi
	;;
*)
	say ""
	say "$BIN_DIR is not on your PATH. To add it for zsh, the shell of macOS, run this command, and open a new terminal:"
	say "  echo 'export PATH=\"$BIN_DIR:\$PATH\"' >> ~/.zprofile"
	;;
esac

say ""
say "Next, give the client the address and the API key of the daemon:"
say "  export BOXFORK_URL=http://127.0.0.1:7070   # for example, an SSH tunnel to the Linux machine"
say "  export BOXFORK_API_KEY=<the key>"
say "  boxfork info"
say "Then connect a coding agent, for example Claude Code:"
say "  claude mcp add boxfork -- boxfork mcp"
say "An app that does not read the PATH of your shell needs the full path: $BIN_DIR/boxfork"
say "The steps: https://boxfork.dev/install/#install-the-client-on-a-mac"
