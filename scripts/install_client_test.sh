#!/bin/sh
# Tests for install-client.sh. Nothing is installed outside a scratch
# folder: each test has a Mac of its own there, whose uname, sysctl and curl
# are stand-ins, and whose archives hold a stand-in boxfork that only says
# its version.
#
#   sh scripts/install_client_test.sh
#   TEST_SH=dash sh scripts/install_client_test.sh
set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/install-client.sh"
SH="$(command -v "${TEST_SH:-sh}")" || { echo "no such shell: ${TEST_SH:-sh}" >&2; exit 2; }
TOP="$(mktemp -d)"
trap 'rm -rf "$TOP"' EXIT

FAILED=0
COUNT=0
REL=https://releases.example.com/v1

sum256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }

# new_mac makes an empty Mac: $M is its folder, $M/home the home folder,
# $M/bin the stand-ins, $M/calls what they were asked, $M/urls what the
# network serves.
new_mac() {
	M="$TOP/m$COUNT"
	mkdir -p "$M/home" "$M/tmp" "$M/bin" "$M/urls" "$M/tools" "$M/files"
	: >"$M/calls"
	for t in sh cat sed grep tar gzip mktemp cp mv chmod cut head tr printf mkdir rm env ls test true false shasum sha256sum; do
		real="$(command -v "$t" 2>/dev/null || true)"
		case "$real" in /*) ln -sf "$real" "$M/tools/$t" ;; esac
	done
	stub uname 'case "$1" in -s) echo "${STUB_OS:-Darwin}" ;; -m) echo "${STUB_ARCH:-arm64}" ;; esac'
	# As macOS: the key exists on an Apple chip only.
	stub sysctl '[ "$*" = "-in sysctl.proc_translated" ] || exit 1; echo "${STUB_TRANSLATED:-}"'
	stub curl '
out=""; url=""
while [ "$#" -gt 0 ]; do
	case "$1" in
	-o) out="$2"; shift 2 ;;
	--retry) shift 2 ;;
	-*) shift ;;
	*) url="$1"; shift ;;
	esac
done
echo "curl $url" >>"$M/calls"
f="$M/urls/$(printf %s "$url" | tr "/:" "__")"
[ -f "$f" ] || { echo "curl: (22) not found: $url" >&2; exit 22; }
cp "$f" "$out"'
}

stub() {
	printf '%s\n' '#!/bin/sh' "M='$M'" "$2" >"$M/bin/$1"
	chmod +x "$M/bin/$1"
}

serve() { cp "$2" "$M/urls/$(printf %s "$1" | tr '/:' '__')"; }

# program <file> <version>: a stand-in boxfork. "version" says the version,
# or fails when the version is "broken".
program() {
	printf '%s\n' '#!/bin/sh' "[ \"\$1\" = version ] || exit 2" "[ '$2' != broken ] || exit 1" "echo '$2'" >"$1"
	chmod 755 "$1"
}

# archive <name> <version>: $M/files/<name>, an archive of a release.
archive() {
	mkdir -p "$M/files/$1.d"
	program "$M/files/$1.d/boxfork" "$2"
	echo license >"$M/files/$1.d/LICENSE"
	(cd "$M/files/$1.d" && tar -czf "../$1" boxfork LICENSE)
}

# a_release: both archives on the network, and $M/install-client.sh, the
# copy of the script with the address and the checksums of the release, as
# "make dist" writes it.
a_release() {
	archive boxfork-darwin-arm64.tar.gz 0.9.0-arm64
	archive boxfork-darwin-amd64.tar.gz 0.9.0-amd64
	serve "$REL/boxfork-darwin-arm64.tar.gz" "$M/files/boxfork-darwin-arm64.tar.gz"
	serve "$REL/boxfork-darwin-amd64.tar.gz" "$M/files/boxfork-darwin-amd64.tar.gz"
	sed -e "s|^RELEASE_URL=.*|RELEASE_URL=\"\${BOXFORK_RELEASE_URL:-$REL}\"|" \
		-e "s|^SHA256_ARM64=.*|SHA256_ARM64=\"$(sum256 "$M/files/boxfork-darwin-arm64.tar.gz")\"|" \
		-e "s|^SHA256_AMD64=.*|SHA256_AMD64=\"$(sum256 "$M/files/boxfork-darwin-amd64.tar.gz")\"|" \
		"$SCRIPT" >"$M/install-client.sh"
	RUN="$M/install-client.sh"
}

# run [options...]: runs the script on the Mac. Its output goes to $M/out,
# its exit status to $STATUS. $EXTRA_PATH goes before the stand-ins on the
# PATH.
run() {
	(
		cd "$M" || exit 99
		env -i PATH="${EXTRA_PATH:+$EXTRA_PATH:}$M/bin:$M/tools" HOME="$M/home" TMPDIR="$M/tmp" \
			STUB_OS="${STUB_OS:-Darwin}" STUB_ARCH="${STUB_ARCH:-arm64}" STUB_TRANSLATED="${STUB_TRANSLATED:-}" \
			"$SH" "$RUN" "$@"
	) >"$M/out" 2>&1
	STATUS=$?
}

t() {
	COUNT=$((COUNT + 1))
	NAME="$1"
	OK=1
	unset STUB_OS STUB_ARCH STUB_TRANSLATED EXTRA_PATH
	RUN="$SCRIPT"
	new_mac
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
# before <a> <b>: the output says a on an earlier line than b.
before() {
	a="$(grep -nF -- "$1" "$M/out" | head -n 1 | cut -d: -f1)"
	b="$(grep -nF -- "$2" "$M/out" | head -n 1 | cut -d: -f1)"
	{ [ -n "$a" ] && [ -n "$b" ] && [ "$a" -lt "$b" ]; } || fail "\"$1\" is not said before \"$2\""
}
called() { grep -qF -- "$1" "$M/calls" || fail "never asked: $1"; }
not_called() { ! grep -qF -- "$1" "$M/calls" || fail "asked: $1"; }
# installed <path> <version>: the program at the path says that version.
installed() {
	[ -x "$1" ] || { fail "no program at $1"; return; }
	got="$("$1" version 2>/dev/null)"
	[ "$got" = "$2" ] || fail "$1 says version $got, want $2"
}
absent() { [ ! -e "$1" ] || fail "should not exist: $1"; }
# only_files <folder> <path...>: the folder holds these files and no other.
only_files() {
	dir="$1"
	shift
	want="$(for p in "$@"; do echo "$p"; done | sort)"
	got="$(cd "$dir" && find . -type f | sed 's|^\./||' | sort)"
	[ "$got" = "$want" ] || fail "$dir holds: $(echo "$got" | tr '\n' ' '), want: $(echo "$want" | tr '\n' ' ')"
}
# no_work: the script left nothing in the temporary folder.
no_work() { [ -z "$(ls -A "$M/tmp")" ] || fail "left in TMPDIR: $(ls -A "$M/tmp")"; }

BIN=.local/bin/boxfork

# ------------------------------------------------------------------ installs

t "a Mac with an Apple chip gets the arm64 program in ~/.local/bin"
a_release
run
status 0
installed "$M/home/$BIN" 0.9.0-arm64
called "curl $REL/boxfork-darwin-arm64.tar.gz"; not_called "darwin-amd64"
# The steps come first, then the work.
before "This script does these steps:" "Downloading $REL/boxfork-darwin-arm64.tar.gz"
before "uses no sudo" "Downloading"
says "Make the folder $M/home/.local/bin"
says "Installed $M/home/$BIN, version 0.9.0-arm64."
says "$M/home/.local/bin is not on your PATH"
says "echo 'export PATH=\"$M/home/.local/bin:\$PATH\"' >> ~/.zprofile"
# The program and nothing else: no shell file changed, nothing left over.
only_files "$M/home" "$BIN"
no_work
done_t

t "an Intel Mac gets the amd64 program"
a_release
STUB_ARCH=x86_64 run
status 0
installed "$M/home/$BIN" 0.9.0-amd64
called "curl $REL/boxfork-darwin-amd64.tar.gz"; not_called "darwin-arm64"
says "boxfork client for macOS (amd64)"
done_t

t "a shell under Rosetta gets the program for the Apple chip"
a_release
STUB_ARCH=x86_64 STUB_TRANSLATED=1 run
status 0
installed "$M/home/$BIN" 0.9.0-arm64
called "curl $REL/boxfork-darwin-arm64.tar.gz"; not_called "darwin-amd64"
done_t

t "a second run replaces the program"
a_release
mkdir -p "$M/home/.local/bin"
program "$M/home/$BIN" 0.8.0
run
status 0
says "in place of the boxfork that is there"
installed "$M/home/$BIN" 0.9.0-arm64
only_files "$M/home" "$BIN"
done_t

t "--bin-dir on the PATH: no hint, and a boxfork that the shell finds first is named"
a_release
mkdir -p "$M/first" "$M/mine"
program "$M/first/boxfork" 0.1.0
EXTRA_PATH="$M/first:$M/mine" run --bin-dir "$M/mine"
status 0
installed "$M/mine/boxfork" 0.9.0-arm64
says_not "is not on your PATH"
says "WARNING: your shell finds $M/first/boxfork first"
absent "$M/home/.local"
done_t

t "--bin-dir on the PATH, and no other boxfork: no warning"
a_release
mkdir -p "$M/mine"
EXTRA_PATH="$M/mine" run --bin-dir "$M/mine/"
status 0
installed "$M/mine/boxfork" 0.9.0-arm64
says_not "WARNING"; says_not "is not on your PATH"
done_t

t "--from an archive that a browser downloaded: no download"
a_release
run --from "$M/files/boxfork-darwin-arm64.tar.gz"
status 0
installed "$M/home/$BIN" 0.9.0-arm64
says "1. Read $M/files/boxfork-darwin-arm64.tar.gz."
not_called "curl"
done_t

t "the copy in the repository installs with --from and --sha256"
archive boxfork-darwin-arm64.tar.gz 0.9.0-arm64
run --from "$M/files/boxfork-darwin-arm64.tar.gz" --sha256 "$(sum256 "$M/files/boxfork-darwin-arm64.tar.gz" | tr 'a-f' 'A-F')"
status 0
installed "$M/home/$BIN" 0.9.0-arm64
done_t

t "--dry-run says the steps and does nothing"
a_release
run --dry-run
status 0
says "This script does these steps:"
says "1. Download $REL/boxfork-darwin-arm64.tar.gz."
says "Nothing was done: --dry-run."
not_called "curl"
absent "$M/home/.local"
no_work
done_t

# ------------------------------------------------------------------ refusals

t "an archive that does not match its checksum installs nothing"
a_release
archive other.tar.gz 6.6.6
serve "$REL/boxfork-darwin-arm64.tar.gz" "$M/files/other.tar.gz"
mkdir -p "$M/home/.local/bin"
program "$M/home/$BIN" 0.8.0
run
refused
says "checksum mismatch for $REL/boxfork-darwin-arm64.tar.gz"
says "Nothing was installed."
installed "$M/home/$BIN" 0.8.0
only_files "$M/home" "$BIN"
no_work
done_t

t "the archive of the other chip is named as such"
a_release
run --from "$M/files/boxfork-darwin-amd64.tar.gz"
refused
says "is the archive for amd64, and this Mac needs boxfork-darwin-arm64.tar.gz"
absent "$M/home/.local"
done_t

t "a program that does not run on the Mac is not installed"
archive boxfork-darwin-arm64.tar.gz broken
mkdir -p "$M/home/.local/bin"
program "$M/home/$BIN" 0.8.0
run --from "$M/files/boxfork-darwin-arm64.tar.gz" --sha256 "$(sum256 "$M/files/boxfork-darwin-arm64.tar.gz")"
refused
says "does not run on this Mac"
installed "$M/home/$BIN" 0.8.0
only_files "$M/home" "$BIN"
no_work
done_t

t "an archive without the program is not installed"
mkdir -p "$M/files/x"
echo license >"$M/files/x/LICENSE"
(cd "$M/files/x" && tar -czf ../empty.tar.gz LICENSE)
run --from "$M/files/empty.tar.gz" --sha256 "$(sum256 "$M/files/empty.tar.gz")"
refused
says "holds no program boxfork"
absent "$M/home/.local"
done_t

t "a download that fails installs nothing"
a_release
rm -f "$M/urls/"*
run
refused
says "could not download $REL/boxfork-darwin-arm64.tar.gz"
absent "$M/home/.local"
no_work
done_t

t "only macOS"
a_release
STUB_OS=Linux run
refused
says "installs the client on macOS, and this machine is Linux"
not_called "curl"
absent "$M/home/.local"
done_t

t "an unknown chip type"
a_release
STUB_ARCH=ppc run
refused
says "unsupported chip type ppc"
done_t

t "the copy in the repository has no release address"
run
refused
says "has no release address"
not_called "curl"
done_t

t "the copy in the repository installs nothing without a checksum"
archive boxfork-darwin-arm64.tar.gz 0.9.0-arm64
run --from "$M/files/boxfork-darwin-arm64.tar.gz"
refused
says "has no checksum for boxfork-darwin-arm64.tar.gz"
absent "$M/home/.local"
done_t

t "a checksum that is not a SHA-256"
archive boxfork-darwin-arm64.tar.gz 0.9.0-arm64
run --from "$M/files/boxfork-darwin-arm64.tar.gz" --sha256 abc
refused
says "is not a SHA-256"
done_t

t "--from takes a file, not an address"
a_release
run --from "$REL/boxfork-darwin-arm64.tar.gz"
refused
says "--from takes a file on this Mac"
not_called "curl"
done_t

t "an unknown option"
a_release
run --bindir x
refused
says "unknown option --bindir"
done_t

echo
if [ "$FAILED" = 0 ]; then
	echo "install-client.sh: $COUNT tests passed (run with $SH)"
else
	echo "install-client.sh: $FAILED of $COUNT tests FAILED (run with $SH)"
	exit 1
fi
