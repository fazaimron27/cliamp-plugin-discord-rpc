#!/bin/sh
# Installs the daemon and its systemd user unit: the binary into ~/.local/bin and
# the unit into the systemd user directory, both overridable by flag or by
# environment variable.
#
# It runs from one of two places. Beside an unpacked release archive, where the
# binary and the unit already sit in the script's own directory, it installs what
# is there. Anywhere else it downloads the archive for the version pinned in the
# variable below and verifies that download before use — the GitHub attestation
# first, then the published checksum — so a tampered or truncated archive fails
# rather than being installed.
#
# The unit is installed but deliberately neither enabled nor started by default:
# whether the daemon should run, and whether it should run at login, is the
# user's decision. --start starts it for this session, --enable starts it now and
# at login, and a bare run prints the commands it did not run.
#
# --with-plugin installs the WebAssembly plugin from the same archive through the
# Cliamp 3 player --preflight resolves: the one that owns the daemon's socket, or
# the one on PATH. It is opt-in for the same reason as the service: it writes the
# player's plugin directory and records a trust approval, which `curl | sh` should
# not do on its own. Cliamp prints the declared permissions and asks for approval;
# when stdin is not a terminal the installer needs --yes, because that prompt
# cannot be answered.
#
# The extracted binary's own --preflight runs before the installed binary is
# replaced. It resolves the player the way --update does and refuses a Cliamp 2.x,
# which cannot load this release, so a refusal leaves the machine untouched.
set -eu

repository="fazaimron27/cliamp-plugin-discord-rpc"
version="${CLIAMP_RPC_VERSION:-v1.18.0}"
bin_dir="${CLIAMP_RPC_BIN_DIR:-${HOME:?HOME is not set}/.local/bin}"
service_dir="${CLIAMP_RPC_SERVICE_DIR:-${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user}"
script_dir=$(cd -- "$(dirname -- "$0")" && pwd)
tmp_dir=""

with_plugin=0
start_service=0
enable_service=0
assume_yes=0

usage() {
  cat <<'EOF'
Usage: install.sh [options]

Install the Cliamp Discord RPC daemon and systemd user service.

Options:
  --version VERSION       Release version to install (default: v1.18.0)
  --bin-dir DIRECTORY     Daemon installation directory (default: ~/.local/bin)
  --service-dir DIRECTORY systemd user unit directory
  --with-plugin           Install the Discord RPC plugin through Cliamp 3
  --start                 Start the user service now
  --enable                Start the user service now and at login
  --yes                   Approve the plugin trust without prompting
  -h, --help              Show this help

Nothing is started or enabled unless --start or --enable is given. A bare run
writes the binary and unit and prints the commands it did not run.

--with-plugin needs Cliamp 3. Cliamp prints the plugin's declared permissions
and asks for approval; when stdin is not a terminal, pass --yes.

The CLIAMP_RPC_VERSION, CLIAMP_RPC_BIN_DIR, and CLIAMP_RPC_SERVICE_DIR
environment variables provide the same settings.
EOF
}

fail() {
  printf 'install.sh: %s\n' "$*" >&2
  exit 1
}

cleanup() {
  if [ -n "$tmp_dir" ]; then
    rm -rf "$tmp_dir"
  fi
}
trap cleanup EXIT HUP INT TERM

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || fail "--version requires a value"
      version=$2
      shift 2
      ;;
    --bin-dir)
      [ "$#" -ge 2 ] || fail "--bin-dir requires a value"
      bin_dir=$2
      shift 2
      ;;
    --service-dir)
      [ "$#" -ge 2 ] || fail "--service-dir requires a value"
      service_dir=$2
      shift 2
      ;;
    --with-plugin)
      with_plugin=1
      shift
      ;;
    --start)
      start_service=1
      shift
      ;;
    --enable)
      enable_service=1
      shift
      ;;
    --yes)
      assume_yes=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      fail "unknown option: $1"
      ;;
  esac
done

# Cliamp's approval prompt reads stdin and fails when there is nothing to read.
# Answering that with a late error, after the binary is replaced, would be the
# worst moment to discover it, so it is refused before anything is written.
if [ "$with_plugin" = 1 ] && [ "$assume_yes" = 0 ] && [ ! -t 0 ]; then
  fail "--with-plugin needs --yes when stdin is not a terminal; Cliamp prints the plugin's permissions and asks for approval"
fi

source_dir=$script_dir
installed_version=$version
if [ -f "$source_dir/cliamp-rpcd" ] && [ -f "$source_dir/cliamp-rpcd.service" ]; then
  package_name=$(basename "$source_dir")
  case "$package_name" in
    cliamp-plugin-discord-rpc_v*_linux_*)
      installed_version=${package_name#cliamp-plugin-discord-rpc_}
      installed_version=${installed_version%_linux_*}
      ;;
  esac
fi

version_numbers=${version#v}
[ "$version_numbers" != "$version" ] || fail "invalid release version: $version"
# Split the dotted version into exactly three numeric components.
old_ifs=$IFS
IFS=.
# shellcheck disable=SC2086
set -- $version_numbers
IFS=$old_ifs
[ "$#" -eq 3 ] || fail "invalid release version: $version"
for component do
  case "$component" in
    ''|*[!0-9]*) fail "invalid release version: $version" ;;
  esac
done

if [ ! -f "$source_dir/cliamp-rpcd" ] || [ ! -f "$source_dir/cliamp-rpcd.service" ]; then
  for command in awk curl gh sha256sum tar uname mktemp; do
    command -v "$command" >/dev/null 2>&1 || fail "required command not found: $command"
  done

  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) fail "unsupported architecture: $(uname -m)" ;;
  esac

  package="cliamp-plugin-discord-rpc_${version}_linux_${arch}"
  archive="${package}.tar.gz"
  base_url="https://github.com/${repository}/releases/download/${version}"
  tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/cliamp-rpc-install.XXXXXX")

  printf 'Downloading %s...\n' "$archive"
  curl -fL --retry 3 -o "$tmp_dir/$archive" "$base_url/$archive"
  curl -fL --retry 3 -o "$tmp_dir/checksums.txt" "$base_url/checksums.txt"
  gh attestation verify "$tmp_dir/$archive" \
    --repo "$repository" \
    --signer-workflow "$repository/.github/workflows/release.yml" \
    --source-ref "refs/tags/$version" \
    --deny-self-hosted-runners \
    || fail "release provenance verification failed for $archive"

  expected=$(awk -v name="$archive" '$2 == name || $2 == "./" name { print $1; exit }' "$tmp_dir/checksums.txt")
  [ -n "$expected" ] || fail "checksum not found for $archive"
  printf '%s  %s\n' "$expected" "$tmp_dir/$archive" | sha256sum -c -

  tar -xzf "$tmp_dir/$archive" -C "$tmp_dir"
  source_dir="$tmp_dir/$package"
fi

[ -x "$source_dir/cliamp-rpcd" ] || fail "cliamp-rpcd is missing or not executable"
[ -f "$source_dir/cliamp-rpcd.service" ] || fail "cliamp-rpcd.service is missing"
if [ "$with_plugin" = 1 ]; then
  [ -f "$source_dir/discord-rpc.wasm" ] || fail "discord-rpc.wasm is missing from the release"
fi
command -v install >/dev/null 2>&1 || fail "required command not found: install"

# The extracted binary is the one about to be installed, so its own --preflight
# is the gate: it resolves the player the way --update does and refuses a Cliamp
# 2.x, which cannot load this release. It runs before install -Dm755 so a
# refusal leaves the existing binary and unit in place.
#
# The flag and the Cliamp 3 requirement arrived together, so a target release
# whose help does not list it has no such requirement to enforce. Probing keeps
# `--version v1.18.0` working through a newer installer, where an unconditional
# call would abort on an unknown flag and blame a Cliamp the release can use.
preflight_supported=0
help_text=$("$source_dir/cliamp-rpcd" --help 2>&1 || true)
case "$help_text" in
  *--preflight*) preflight_supported=1 ;;
esac

# A passing preflight has two shapes. The parser is deliberately suffix-based
# rather than field-based so a player path containing spaces survives intact.
player=""
if [ "$preflight_supported" = 1 ]; then
  if ! preflight_output=$("$source_dir/cliamp-rpcd" --preflight); then
    printf '%s\n' "$preflight_output" >&2
    fail "this release needs Cliamp 3; nothing was installed"
  fi
  case "$preflight_output" in
    "ok: no Cliamp is running"*) ;;
    "ok: "*" is a Cliamp 3 player")
      player=${preflight_output#ok: }
      player=${player% is a Cliamp 3 player}
      ;;
    *)
      fail "unexpected preflight answer: $preflight_output"
      ;;
  esac
fi

if [ "$with_plugin" = 1 ] && [ -z "$player" ]; then
  if [ "$preflight_supported" = 0 ]; then
    fail "release $version predates --preflight, so --with-plugin cannot resolve the player; install the plugin with: cliamp plugins install ${repository}@${version}"
  fi
  fail "no running Cliamp 3 was found; start Cliamp 3, then rerun with --with-plugin (or install the plugin later with: cliamp plugins install ${repository}@${version})"
fi

install -Dm755 "$source_dir/cliamp-rpcd" "$bin_dir/cliamp-rpcd"
install -Dm644 "$source_dir/cliamp-rpcd.service" "$service_dir/cliamp-rpcd.service"

if command -v systemctl >/dev/null 2>&1; then
  systemctl --user daemon-reload
else
  printf 'systemctl not found; reload your systemd user manager yourself:\n  systemctl --user daemon-reload\n' >&2
fi

if [ "$with_plugin" = 1 ]; then
  printf '\nInstalling the Discord RPC plugin through %s\n' "$player"
  printf 'Cliamp prints the declared permissions and asks for approval.\n'
  # Cliamp's install refuses a plugin that is already there, so the old copy is
  # removed first. That removal is best effort: on a first install there is
  # nothing to remove, and install is the step that has to succeed.
  "$player" plugins remove discord-rpc >/dev/null 2>&1 || true
  if [ "$assume_yes" = 1 ]; then
    approval=--yes
  else
    approval=
  fi
  # The daemon is already replaced at this point, so a declined approval or a
  # write failure names the command that finishes the job rather than leaving
  # the summary to imply the plugin was installed.
  # shellcheck disable=SC2086
  "$player" plugins install "$source_dir/discord-rpc.wasm" $approval ||
    fail "the plugin was not installed; finish with: $player plugins install $source_dir/discord-rpc.wasm"
  # A running Cliamp keeps the code it loaded at startup. Ask it to reload; when
  # nothing is running the command fails harmlessly, and the next start reads the
  # file that was just written.
  if ! "$player" plugins reload discord-rpc >/dev/null 2>&1; then
    printf 'If Cliamp is running, restart it to load the plugin.\n'
  fi
fi

# --enable is a superset of --start: it starts now and at login. A bare --start
# deliberately leaves the unit disabled, because starting at login is a separate
# decision.
started=0
enabled=0
if command -v systemctl >/dev/null 2>&1; then
  if [ "$enable_service" = 1 ]; then
    if systemctl --user enable --now cliamp-rpcd.service; then
      started=1
      enabled=1
    else
      printf 'install.sh: could not enable the service; run it yourself: systemctl --user enable --now cliamp-rpcd.service\n' >&2
    fi
  elif [ "$start_service" = 1 ]; then
    if systemctl --user start cliamp-rpcd.service; then
      started=1
    else
      printf 'install.sh: could not start the service; run it yourself: systemctl --user start cliamp-rpcd.service\n' >&2
    fi
  fi
elif [ "$start_service" = 1 ] || [ "$enable_service" = 1 ]; then
  printf 'systemctl not found; the unit was installed but not started.\n' >&2
fi

printf '\nInstalled cliamp-rpcd %s\n' "$installed_version"
printf '  Daemon:  %s/cliamp-rpcd\n' "$bin_dir"
printf '  Service: %s/cliamp-rpcd.service\n' "$service_dir"

if [ "$enabled" = 1 ]; then
  printf 'Started and enabled cliamp-rpcd.service.\n'
elif [ "$started" = 1 ]; then
  printf 'Started cliamp-rpcd.service for this session.\n'
  printf 'To also start it at login:\n'
  printf '  systemctl --user enable cliamp-rpcd.service\n'
else
  printf 'The user service was installed but not started.\n'
  printf 'To start it now:\n'
  printf '  systemctl --user start cliamp-rpcd.service\n'
  printf 'To start it now and at login:\n'
  printf '  systemctl --user enable --now cliamp-rpcd.service\n'
fi

if [ "$with_plugin" = 0 ]; then
  printf '\nThe Discord RPC plugin was not installed by this run. To install it:\n'
  printf '  %s plugins install %s@%s\n' "${player:-cliamp}" "$repository" "$version"
fi

printf '\nConfiguration: %s/.config/cliamp/config.toml\n' "$HOME"
