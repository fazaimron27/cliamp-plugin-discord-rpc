#!/bin/sh
# Exercises install.sh's flags against a staging directory, a temporary HOME, and
# stub cliamp and systemctl commands on PATH.
#
# Every outside effect is replaced, because the commands and their order are the
# behavior: a stub that records its own argv is the transcript these assertions
# read. The staged binary is the real one, so the preflight gate under test is
# the gate a release archives.
set -eu

root=$(cd -- "$(dirname -- "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/cliamp-install-test.XXXXXX")
cleanup() {
  rm -rf "$work"
}
trap cleanup EXIT HUP INT TERM

fail() {
  printf 'install_test.sh: %s\n' "$*" >&2
  exit 1
}

stage="$work/stage"
mkdir -p "$stage"
(cd "$root" && go build -o "$stage/cliamp-rpcd" ./daemon/cmd/cliamp-rpcd)
cp "$root/cliamp-rpcd.service" "$root/install.sh" "$stage/"
printf 'test wasm\n' >"$stage/discord-rpc.wasm"
chmod 755 "$stage/cliamp-rpcd" "$stage/install.sh"

# The stubs record their full argv so an assertion can prove both which binary
# was reached and what it was asked. STUB_PLAYER_LINE=2 makes the cliamp stub
# answer --help without the reload subcommand, which is how a Cliamp 2.x player
# looks to the preflight.
stub_dir="$work/bin"
system_only="$work/systemonly"
mkdir -p "$stub_dir" "$system_only"
cat >"$stub_dir/cliamp" <<'STUB'
#!/bin/sh
printf '%s\n' "$0 $*" >>"$CALLS"
case "$1 $2" in
  "plugins --help")
    if [ "${STUB_PLAYER_LINE:-3}" = 2 ]; then
      printf 'COMMANDS:\n   install      install a plugin\n   remove       remove a plugin\n'
    else
      printf 'COMMANDS:\n   reload       reload approved code for active plugins\n'
    fi
    ;;
  "plugins install")
    if [ "${STUB_INSTALL_FAIL:-0}" = 1 ]; then
      printf 'approval required\n' >&2
      exit 1
    fi
    ;;
esac
exit 0
STUB
cat >"$stub_dir/systemctl" <<'STUB'
#!/bin/sh
printf '%s\n' "$0 $*" >>"$CALLS"
exit 0
STUB
cp "$stub_dir/systemctl" "$system_only/systemctl"
chmod 755 "$stub_dir/cliamp" "$stub_dir/systemctl" "$system_only/systemctl"

# old_stage is a release archive that predates --preflight, which is what a
# pinned older version looks like to a newer installer. Its cliamp-rpcd answers
# --preflight by failing and recording the call, so the probe skipping the gate
# is proved by the transcript rather than by the install succeeding.
old_stage="$work/oldstage"
mkdir -p "$old_stage"
cp "$root/install.sh" "$root/cliamp-rpcd.service" "$old_stage/"
printf 'test wasm\n' >"$old_stage/discord-rpc.wasm"
cat >"$old_stage/cliamp-rpcd" <<'STUB'
#!/bin/sh
printf '%s\n' "$0 $*" >>"$CALLS"
case "${1:-}" in
  --help) printf 'Usage: cliamp-rpcd [options]\n\nOptions:\n  --version  print the version\n' ;;
  --preflight) printf 'flag provided but not defined: -preflight\n' >&2; exit 2 ;;
  --version) printf '1.18.0\n' ;;
esac
exit 0
STUB
chmod 755 "$old_stage/cliamp-rpcd" "$old_stage/install.sh"

# run_install runs the given installer with stdin closed and every outside
# program either stubbed or taken from the system, so a prompt cannot hang a test.
run_install() {
  script=$1
  path=$2
  shift 2
  HOME="$work/home" PATH="$path" CALLS="$work/calls" \
    sh "$script" "$@" </dev/null
}

new_prefix() {
  prefix=$work/prefix-$1
  mkdir -p "$prefix/bin" "$prefix/systemd"
  printf '%s\n' "$prefix"
}

: >"$work/calls"
prefix=$(new_prefix default)
output=$(run_install "$stage/install.sh" "$stub_dir:$PATH" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd")
[ -x "$prefix/bin/cliamp-rpcd" ] || fail "the default install did not write the binary"
[ -f "$prefix/systemd/cliamp-rpcd.service" ] || fail "the default install did not write the unit"
if grep -q -- '--user start\|--user enable' "$work/calls"; then
  fail "the default install started or enabled the service: $(cat "$work/calls")"
fi
if grep -q 'plugins install' "$work/calls"; then
  fail "the default install installed the plugin: $(cat "$work/calls")"
fi
case "$output" in
  *"systemctl --user start cliamp-rpcd.service"*) ;;
  *) fail "the default install did not print the command it did not run: $output" ;;
esac

: >"$work/calls"
prefix=$(new_prefix plugin)
run_install "$stage/install.sh" "$stub_dir:$PATH" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" \
  --with-plugin --yes >/dev/null
if ! grep -Fq -- "$stub_dir/cliamp plugins install $stage/discord-rpc.wasm --yes" "$work/calls"; then
  fail "--with-plugin did not install the staged wasm through the resolved player: $(cat "$work/calls")"
fi
if ! grep -Fq -- "$stub_dir/cliamp plugins remove discord-rpc" "$work/calls"; then
  fail "--with-plugin did not clear the old copy first: $(cat "$work/calls")"
fi
if ! grep -Fq -- "$stub_dir/cliamp plugins reload discord-rpc" "$work/calls"; then
  fail "--with-plugin did not ask the player to load the new copy: $(cat "$work/calls")"
fi

: >"$work/calls"
prefix=$(new_prefix installfail)
STUB_INSTALL_FAIL=1
export STUB_INSTALL_FAIL
if run_install "$stage/install.sh" "$stub_dir:$PATH" --bin-dir "$prefix/bin" \
  --service-dir "$prefix/systemd" --with-plugin --yes >"$work/installfail.out" 2>&1; then
  fail "a failed plugin install was reported as a success"
fi
unset STUB_INSTALL_FAIL
if ! grep -q -- 'finish with: .* plugins install ' "$work/installfail.out"; then
  fail "a failed plugin install left the user without the finishing command: $(cat "$work/installfail.out")"
fi

: >"$work/calls"
prefix=$(new_prefix notty)
if run_install "$stage/install.sh" "$stub_dir:$PATH" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" \
  --with-plugin >"$work/notty.out" 2>&1; then
  fail "--with-plugin succeeded without --yes on a non-terminal stdin"
fi
if ! grep -q -- '--with-plugin needs --yes' "$work/notty.out"; then
  fail "the refusal did not explain the missing --yes: $(cat "$work/notty.out")"
fi
[ ! -e "$prefix/bin/cliamp-rpcd" ] || fail "a refused --with-plugin still wrote the binary"

: >"$work/calls"
prefix=$(new_prefix abort)
printf 'old binary\n' >"$prefix/bin/cliamp-rpcd"
chmod 755 "$prefix/bin/cliamp-rpcd"
STUB_PLAYER_LINE=2
export STUB_PLAYER_LINE
if run_install "$stage/install.sh" "$stub_dir:$PATH" --bin-dir "$prefix/bin" \
  --service-dir "$prefix/systemd" >"$work/abort.out" 2>&1; then
  fail "a Cliamp 2.x player did not abort the install"
fi
unset STUB_PLAYER_LINE
if [ "$(cat "$prefix/bin/cliamp-rpcd")" != "old binary" ]; then
  fail "a refused preflight replaced the binary before aborting"
fi
if [ -e "$prefix/systemd/cliamp-rpcd.service" ]; then
  fail "a refused preflight wrote the unit before aborting"
fi
if ! grep -qi 'Cliamp 3' "$work/abort.out"; then
  fail "the refusal did not name Cliamp 3: $(cat "$work/abort.out")"
fi

: >"$work/calls"
prefix=$(new_prefix oldtarget)
output=$(run_install "$old_stage/install.sh" "$system_only:/usr/bin:/bin" \
  --bin-dir "$prefix/bin" --service-dir "$prefix/systemd")
[ -x "$prefix/bin/cliamp-rpcd" ] || fail "a target without --preflight was not installed"
if grep -q -- '--preflight' "$work/calls"; then
  fail "the installer ran --preflight on a release that does not have it: $(cat "$work/calls")"
fi

: >"$work/calls"
prefix=$(new_prefix oldplugin)
if run_install "$old_stage/install.sh" "$stub_dir:$PATH" --bin-dir "$prefix/bin" \
  --service-dir "$prefix/systemd" --with-plugin --yes >"$work/oldplugin.out" 2>&1; then
  fail "--with-plugin succeeded on a target that cannot resolve the player"
fi
if ! grep -q -- 'predates --preflight' "$work/oldplugin.out"; then
  fail "the old-target refusal did not explain itself: $(cat "$work/oldplugin.out")"
fi
[ ! -e "$prefix/bin/cliamp-rpcd" ] || fail "a refused --with-plugin still wrote the binary"

: >"$work/calls"
prefix=$(new_prefix start)
run_install "$stage/install.sh" "$stub_dir:$PATH" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" \
  --start >/dev/null
if ! grep -q -- '--user start cliamp-rpcd.service' "$work/calls"; then
  fail "--start did not start the service: $(cat "$work/calls")"
fi
if grep -q -- '--user enable' "$work/calls"; then
  fail "--start enabled the service at login: $(cat "$work/calls")"
fi

: >"$work/calls"
prefix=$(new_prefix enable)
run_install "$stage/install.sh" "$stub_dir:$PATH" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" \
  --enable >/dev/null
if ! grep -q -- '--user enable --now cliamp-rpcd.service' "$work/calls"; then
  fail "--enable did not start and enable the service: $(cat "$work/calls")"
fi

: >"$work/calls"
prefix=$(new_prefix noplayer)
if run_install "$stage/install.sh" "$system_only:/usr/bin:/bin" --bin-dir "$prefix/bin" \
  --service-dir "$prefix/systemd" --with-plugin --yes >"$work/noplayer.out" 2>&1; then
  fail "--with-plugin succeeded without a Cliamp player"
fi
if ! grep -q -- 'no running Cliamp 3 was found' "$work/noplayer.out"; then
  fail "the missing player refusal did not explain the hint: $(cat "$work/noplayer.out")"
fi
[ ! -e "$prefix/bin/cliamp-rpcd" ] || fail "a refused --with-plugin still wrote the binary"

: >"$work/calls"
prefix=$(new_prefix noplayerplain)
output=$(run_install "$stage/install.sh" "$system_only:/usr/bin:/bin" --bin-dir "$prefix/bin" \
  --service-dir "$prefix/systemd")
[ -x "$prefix/bin/cliamp-rpcd" ] || fail "a missing player blocked a daemon-only install"
version=$("$stage/cliamp-rpcd" --version)
case "$output" in
  *"cliamp plugins install fazaimron27/cliamp-plugin-discord-rpc@v$version"*) ;;
  *) fail "the daemon-only install did not print the plugin command: $output" ;;
esac


# macOS has no systemd. The installer picks the branch from uname, so the shell
# half is exercised on the Linux runner with a stub uname and launchctl; the Go
# service seam has its own macOS job. The launchd agent is staged by default and
# only copied into ~/Library/LaunchAgents by --enable, because an agent there is
# loaded at every login whether or not this installer bootstrapped it.
darwin_dir="$work/darwin"
mkdir -p "$darwin_dir"
cat >"$darwin_dir/uname" <<'STUB'
#!/bin/sh
case "$1" in
  -m) printf 'arm64\n' ;;
  *) printf 'Darwin\n' ;;
esac
STUB
cat >"$darwin_dir/launchctl" <<'STUB'
#!/bin/sh
printf '%s\n' "$0 $*" >>"$CALLS"
case "$1" in
  print) exit "${STUB_PRINT_STATUS:-1}" ;;
esac
exit 0
STUB
chmod 755 "$darwin_dir/uname" "$darwin_dir/launchctl"
darwin_path="$darwin_dir:$stub_dir:$PATH"
login_dir="$work/home/Library/LaunchAgents"

: >"$work/calls"
prefix=$(new_prefix darwindefault)
output=$(run_install "$stage/install.sh" "$darwin_path" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd")
[ -x "$prefix/bin/cliamp-rpcd" ] || fail "the macOS install did not write the binary"
[ -f "$prefix/systemd/cliamp-rpcd.plist" ] || fail "the macOS install did not write the agent"
[ ! -e "$prefix/systemd/cliamp-rpcd.service" ] || fail "the macOS install wrote a systemd unit"
if grep -q launchctl "$work/calls"; then
  fail "the default macOS install loaded the agent: $(cat "$work/calls")"
fi
if [ -e "$login_dir/cliamp-rpcd.plist" ]; then
  fail "the default macOS install put the agent in the login directory"
fi
grep -Fq "<string>$prefix/bin/cliamp-rpcd</string>" "$prefix/systemd/cliamp-rpcd.plist" ||
  fail "the agent does not run the installed binary: $(cat "$prefix/systemd/cliamp-rpcd.plist")"
case "$output" in
  *"launchctl bootstrap gui/"*) ;;
  *) fail "the macOS install did not print the command it did not run: $output" ;;
esac

: >"$work/calls"
prefix=$(new_prefix darwinstart)
run_install "$stage/install.sh" "$darwin_path" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" \
  --start >/dev/null
if ! grep -Fq -- "$darwin_dir/launchctl bootstrap gui/$(id -u) $prefix/systemd/cliamp-rpcd.plist" "$work/calls"; then
  fail "--start did not bootstrap the staged agent: $(cat "$work/calls")"
fi
if [ -e "$login_dir/cliamp-rpcd.plist" ]; then
  fail "--start enabled the agent at login"
fi

: >"$work/calls"
prefix=$(new_prefix darwinenable)
run_install "$stage/install.sh" "$darwin_path" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" \
  --enable >/dev/null
[ -f "$login_dir/cliamp-rpcd.plist" ] || fail "--enable did not install the login agent"
if ! grep -Fq -- "$darwin_dir/launchctl bootstrap gui/$(id -u) $login_dir/cliamp-rpcd.plist" "$work/calls"; then
  fail "--enable did not bootstrap the login agent: $(cat "$work/calls")"
fi

# A reinstall, which is what --upgrade runs, has to keep the login choice: the
# staged agent changes with --bin-dir, and the copy launchd reads at login has
# to match it or the next login runs the old program path.
prefix=$(new_prefix darwinupgrade)
run_install "$stage/install.sh" "$darwin_path" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" \
  --enable >/dev/null
printf 'stale\n' >"$login_dir/cliamp-rpcd.plist"
run_install "$stage/install.sh" "$darwin_path" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" >/dev/null
if grep -q stale "$login_dir/cliamp-rpcd.plist"; then
  fail "a reinstall left the login agent stale"
fi
if ! grep -Fq "<string>$prefix/bin/cliamp-rpcd</string>" "$login_dir/cliamp-rpcd.plist"; then
  fail "a reinstall did not keep the login agent pointing at the installed binary"
fi

: >"$work/calls"
HOME="$work/home" PATH="$darwin_path" CALLS="$work/calls" \
  sh "$root/uninstall.sh" --bin-dir "$prefix/bin" --service-dir "$prefix/systemd" >/dev/null
if ! grep -Fq -- "$darwin_dir/launchctl bootout gui/$(id -u)/com.fazaimron27.cliamp-rpcd" "$work/calls"; then
  fail "the macOS uninstall did not boot out the agent: $(cat "$work/calls")"
fi
[ ! -e "$prefix/bin/cliamp-rpcd" ] || fail "the macOS uninstall left the binary"
[ ! -e "$prefix/systemd/cliamp-rpcd.plist" ] || fail "the macOS uninstall left the staged agent"
[ ! -e "$login_dir/cliamp-rpcd.plist" ] || fail "the macOS uninstall left the login agent"

printf 'install_test.sh: ok\n'
