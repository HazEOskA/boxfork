#!/bin/sh
# Proves the client for macOS of a release on a Mac, before and after the
# release is published. The release workflow runs it on a Mac of each chip
# type; it runs the same on your own Mac.
#
#   sh scripts/macos_client_check.sh <dist folder> <version>
#     The files of "make dist" (with SHA256SUMS, if the folder has one):
#     checks each checksum, installs the archive for this Mac with the
#     install-client.sh of the folder, as a user does, and checks the
#     program. It unpacks and checks the archive of the other chip type too,
#     where this Mac can run it (an Apple chip with Rosetta).
#
#   sh scripts/macos_client_check.sh --program <boxfork> <version>
#     Checks a program that is installed already.
#
# The check of a program: "boxfork version" says the version, and "boxfork
# mcp" answers an MCP initialize request on standard input and lists its
# tools. No daemon is needed for these, and none is started.
set -eu

die() {
	printf 'macos_client_check.sh: %s\n' "$*" >&2
	exit 1
}
say() { printf '%s\n' "$*"; }

[ "$(uname -s)" = Darwin ] || die "this check runs on macOS, and this machine is $(uname -s)"
command -v jq >/dev/null 2>&1 || die "this check needs jq, which macOS 15 and later have"

TMP="${TMPDIR:-/tmp}"
WORK="$(mktemp -d "${TMP%/}/boxfork-check.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

# sum_check <file>: checks a file of checksums in the folder it is in.
sum_check() {
	(cd "$(dirname "$1")" && shasum -a 256 -c "$(basename "$1")") || die "a checksum in $1 does not match"
}

# check_program <boxfork> <version> <chip>: the program is for the chip,
# says the version, and serves MCP.
check_program() {
	prog="$1" want="$2" chip="$3"
	case "$chip" in
	arm64) mach=arm64 ;;
	amd64) mach=x86_64 ;;
	*) die "unknown chip type $chip" ;;
	esac
	file "$prog" | grep -q "Mach-O 64-bit executable $mach\$" || die "$prog is not a program for macOS on $chip: $(file "$prog")"

	got="$("$prog" version)" || die "$prog version failed"
	[ "$got" = "$want" ] || die "$prog version says $got, not $want"
	say "$prog version: $got"

	# An agent opens with initialize, says that it is ready, and asks for
	# the tools. The notification gets no answer, so two lines come back.
	printf '%s\n' \
		'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"macos_client_check","version":"1"}}}' \
		'{"jsonrpc":"2.0","method":"notifications/initialized"}' \
		'{"jsonrpc":"2.0","id":2,"method":"tools/list"}' >"$WORK/mcp.in"
	# No daemon answers at this address, and the key is not a key: neither
	# is used before a tool call. The input ends after the requests, and the
	# server then stops by itself. One that does not stop in 30 seconds is
	# ended, and fails the check.
	BOXFORK_URL=http://127.0.0.1:9 BOXFORK_API_KEY=not-a-key "$prog" mcp <"$WORK/mcp.in" >"$WORK/mcp.out" 2>"$WORK/mcp.err" &
	pid=$!
	n=0
	while kill -0 "$pid" 2>/dev/null; do
		n=$((n + 1))
		[ "$n" -le 300 ] || { kill "$pid" 2>/dev/null || true; break; }
		sleep 0.1
	done
	status=0
	wait "$pid" || status=$?
	if [ "$status" != 0 ]; then
		cat "$WORK/mcp.err" >&2
		die "$prog mcp stopped with status $status"
	fi
	[ "$(wc -l <"$WORK/mcp.out" | tr -d ' ')" = 2 ] || { cat "$WORK/mcp.out" "$WORK/mcp.err" >&2; die "$prog mcp did not give two answers"; }
	jq -e --arg v "$want" 'select(.id == 1) | .result
		| .protocolVersion == "2025-06-18" and .serverInfo.name == "boxfork"
		  and .serverInfo.version == $v and .capabilities.tools != null' "$WORK/mcp.out" >/dev/null ||
		{ cat "$WORK/mcp.out" >&2; die "$prog mcp did not answer initialize as boxfork $want"; }
	jq -e 'select(.id == 2) | .result.tools
		| length > 0 and all(.[]; (.name | length > 0) and .inputSchema.type == "object")
		  and (map(.name) | index("sandbox_create") != null and index("sandbox_exec") != null)' "$WORK/mcp.out" >/dev/null ||
		{ cat "$WORK/mcp.out" >&2; die "$prog mcp did not list the tools"; }
	say "$prog mcp: answered initialize as boxfork $want, and listed $(jq -r 'select(.id == 2) | .result.tools | length' "$WORK/mcp.out") tools: $(jq -r 'select(.id == 2) | [.result.tools[].name] | join(" ")' "$WORK/mcp.out")"
}

if [ "${1:-}" = --program ]; then
	[ "$#" = 3 ] || die "usage: macos_client_check.sh --program <boxfork> <version>"
	case "$(file "$2")" in
	*x86_64*) chip=amd64 ;;
	*) chip=arm64 ;;
	esac
	check_program "$2" "$3" "$chip"
	say "ok: $2"
	exit 0
fi

[ "$#" = 2 ] || die "usage: macos_client_check.sh <dist folder> <version>"
DIST="$(cd "$1" && pwd)" || die "$1 is not a folder"
VERSION="$2"

# The chip type of this Mac, as install-client.sh finds it.
case "$(uname -m)" in
arm64) ARCH=arm64 ;;
x86_64) if [ "$(sysctl -in sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then ARCH=arm64; else ARCH=amd64; fi ;;
*) die "unsupported chip type $(uname -m)" ;;
esac
if [ "$ARCH" = arm64 ]; then OTHER=amd64; else OTHER=arm64; fi

# 1. The checksums of the folder.
[ ! -f "$DIST/SHA256SUMS" ] || sum_check "$DIST/SHA256SUMS"
for f in boxfork-darwin-arm64.tar.gz boxfork-darwin-amd64.tar.gz install-client.sh; do
	[ -f "$DIST/$f.sha256" ] || die "$DIST has no $f.sha256"
	sum_check "$DIST/$f.sha256"
done
for f in boxfork-darwin-arm64.tar.gz boxfork-darwin-amd64.tar.gz; do
	got="$(tar -tzf "$DIST/$f" | tr '\n' ' ')"
	[ "$got" = "boxfork LICENSE " ] || die "$f holds: $got; want: boxfork LICENSE"
done

# 2. The archive of this Mac, installed with the installer of the folder.
# The address of the release goes to the folder, so the installer downloads
# with curl as it does from the release, and compares the archive with the
# checksums that make dist wrote into it.
say ""
say "== the $ARCH archive, installed with install-client.sh"
if ! BOXFORK_RELEASE_URL="file://$DIST" sh "$DIST/install-client.sh" --bin-dir "$WORK/bin" >"$WORK/install.out" 2>&1; then
	cat "$WORK/install.out"
	die "install-client.sh failed"
fi
cat "$WORK/install.out"
grep -qx 'Checksum matches.' "$WORK/install.out" || die "install-client.sh did not compare the checksum"
check_program "$WORK/bin/boxfork" "$VERSION" "$ARCH"

# 3. The archive of the other chip type, where this Mac can run it.
say ""
say "== the $OTHER archive"
if [ "$OTHER" = amd64 ] && arch -x86_64 /usr/bin/true 2>/dev/null; then
	mkdir "$WORK/other"
	tar -xzf "$DIST/boxfork-darwin-$OTHER.tar.gz" -C "$WORK/other"
	check_program "$WORK/other/boxfork" "$VERSION" "$OTHER"
	say "It ran under Rosetta."
else
	say "Not run: this Mac cannot run a program for $OTHER. Only its checksum and its list of files were checked."
fi

say ""
say "ok: the client for macOS of $DIST, version $VERSION"
