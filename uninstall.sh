#!/bin/sh
# Removes what install.sh put down: the daemon binary and the user service, from
# the same directories install.sh defaults to and overridable the same way. Linux
# removes a systemd user unit; macOS boots out the launchd agent and removes both
# its staged and login copies.
#
# The service is stopped first, so nothing is left running a binary that is about
# to disappear, and nothing else is touched: the Cliamp plugin, the configuration,
# and the playback state belong to the user and are not this script's to remove.
set -eu

bin_dir="${CLIAMP_RPC_BIN_DIR:-${HOME:?HOME is not set}/.local/bin}"
target_os=$(uname -s)
if [ "$target_os" = Darwin ]; then
  service_dir="${CLIAMP_RPC_SERVICE_DIR:-${HOME}/.local/share/cliamp-rpcd}"
else
  service_dir="${CLIAMP_RPC_SERVICE_DIR:-${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user}"
fi
launch_label="com.fazaimron27.cliamp-rpcd"
launch_login_dir="${HOME}/Library/LaunchAgents"

usage() {
  cat <<'EOF'
Usage: uninstall.sh [options]

Remove the Cliamp Discord RPC daemon and its user service.

Options:
  --bin-dir DIRECTORY     Daemon installation directory (default: ~/.local/bin)
  --service-dir DIRECTORY service definition directory
  -h, --help              Show this help

The CLIAMP_RPC_BIN_DIR and CLIAMP_RPC_SERVICE_DIR environment variables
provide the same settings as the corresponding options.

The Cliamp plugin, configuration, and playback state are not removed.
EOF
}

fail() {
  printf 'uninstall.sh: %s\n' "$*" >&2
  exit 1
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --bin-dir)
      [ "$#" -ge 2 ] || fail "--bin-dir requires a value"
      bin_dir=$2
      [ -n "$bin_dir" ] || fail "--bin-dir cannot be empty"
      shift 2
      ;;
    --service-dir)
      [ "$#" -ge 2 ] || fail "--service-dir requires a value"
      service_dir=$2
      [ -n "$service_dir" ] || fail "--service-dir cannot be empty"
      shift 2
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

if [ "$target_os" = Darwin ]; then
  if command -v launchctl >/dev/null 2>&1; then
    launchctl bootout "gui/$(id -u)/$launch_label" >/dev/null 2>&1 || true
  else
    printf 'launchctl not found; stop any running cliamp-rpcd process manually.\n' >&2
  fi

  rm -f "$bin_dir/cliamp-rpcd" \
    "$service_dir/cliamp-rpcd.plist" \
    "$launch_login_dir/cliamp-rpcd.plist"

  printf '\nRemoved %s/cliamp-rpcd\n' "$bin_dir"
  printf 'Removed %s/cliamp-rpcd.plist\n' "$service_dir"
  printf 'Removed %s/cliamp-rpcd.plist\n' "$launch_login_dir"
else
  if command -v systemctl >/dev/null 2>&1; then
    systemctl --user disable --now cliamp-rpcd.service >/dev/null 2>&1 || true
  else
    printf 'systemctl not found; stop any running cliamp-rpcd process manually.\n' >&2
  fi

  rm -f "$bin_dir/cliamp-rpcd" "$service_dir/cliamp-rpcd.service"

  if command -v systemctl >/dev/null 2>&1; then
    systemctl --user daemon-reload
  fi

  printf '\nRemoved %s/cliamp-rpcd\n' "$bin_dir"
  printf 'Removed %s/cliamp-rpcd.service\n' "$service_dir"
fi
printf 'Configuration and playback state were preserved.\n'
printf 'The Cliamp plugin was preserved. To remove it too:\n'
printf '  cliamp plugins remove discord-rpc\n'
