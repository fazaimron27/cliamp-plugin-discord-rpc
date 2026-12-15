#!/bin/sh
# Installs from an unpacked macOS release archive and removes it again. The
# archive is the file users download, so this checks the tarball's layout, the
# installer's beside-the-archive branch, and the uninstaller, none of which the
# source-checkout installer test covers on the Linux runner.
#
# launchctl is stubbed: a CI runner is not the user's GUI session, and the
# default install must not load the agent anyway. The version is read from the
# archive name, and the optional second argument has to agree with it, so the
# release job's misnamed archive fails before publish.
#
# Usage: sh test/archive_test.sh ARCHIVE [VERSION]

set -eu

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  printf 'usage: %s ARCHIVE [VERSION]\n' "$0" >&2
  exit 1
fi

archive=$1
expected=${2:-}

fail() {
  printf 'archive_test.sh: %s\n' "$*" >&2
  exit 1
}

[ "$(uname -s)" = Darwin ] || fail "this archive installs on macOS; run the test there"

leaf=$(basename "$archive")
case "$leaf" in
  cliamp-plugin-discord-rpc_v*_darwin_*.tar.gz) ;;
  *) fail "unexpected archive name: $leaf" ;;
esac
version=${leaf#cliamp-plugin-discord-rpc_}
version=${version%%_darwin_*}
if [ -n "$expected" ] && [ "$version" != "$expected" ]; then
  fail "archive is named $version, want $expected"
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/cliamp-archive.XXXXXX")
cleanup() {
  rm -rf "$work"
}
trap cleanup EXIT HUP INT TERM

tar -xzf "$archive" -C "$work"
directory="$work/${leaf%.tar.gz}"
for file in cliamp-rpcd discord-rpc.wasm install.sh uninstall.sh README.md; do
  [ -f "$directory/$file" ] || fail "the archive is missing $file"
done

stub="$work/bin"
mkdir -p "$stub" "$work/home"
cat >"$stub/launchctl" <<'STUB'
#!/bin/sh
exit 0
STUB
chmod 755 "$stub/launchctl"

bin="$work/prefix/bin"
service="$work/prefix/service"
log="$work/install.out"
if ! HOME="$work/home" PATH="$stub:$PATH" \
  sh "$directory/install.sh" --bin-dir "$bin" --service-dir "$service" >"$log" 2>&1; then
  fail "install.sh failed:\n$(cat "$log")"
fi
reported=$("$bin/cliamp-rpcd" --version)
if [ "v$reported" != "$version" ]; then
  fail "the installed binary reports $reported, want $version"
fi
[ -f "$service/cliamp-rpcd.plist" ] || fail "install.sh did not stage the launch agent"

if ! HOME="$work/home" PATH="$stub:$PATH" \
  sh "$directory/uninstall.sh" --bin-dir "$bin" --service-dir "$service" >"$log" 2>&1; then
  fail "uninstall.sh failed:\n$(cat "$log")"
fi
[ ! -e "$bin/cliamp-rpcd" ] || fail "uninstall.sh left the executable behind"
[ ! -e "$service/cliamp-rpcd.plist" ] || fail "uninstall.sh left the agent behind"

printf 'archive_test.sh: ok\n'
