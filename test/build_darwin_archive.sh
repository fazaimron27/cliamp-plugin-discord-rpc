#!/bin/sh
# Stages the macOS release archive: the daemon built for one Darwin
# architecture, the plugin, the installer pair, and the README. The tarball
# holds one directory named for the archive, because install.sh installs from
# the files beside itself and the extracted directory is what the user enters.
#
# The archive is built on the Linux release job like the Linux tarballs, so the
# script avoids the GNU-only tar flags the release step uses for them; CI builds
# the same file on Linux and installs it on a macOS runner.
#
# Usage: sh test/build_darwin_archive.sh VERSION ARCH OUTPUT_DIR

set -eu

if [ "$#" -ne 3 ]; then
  printf 'usage: %s VERSION ARCH OUTPUT_DIR\n' "$0" >&2
  exit 1
fi

version=$1
arch=$2
output=$3
case "$arch" in
  amd64|arm64) ;;
  *)
    printf 'unsupported architecture: %s\n' "$arch" >&2
    exit 1
    ;;
esac

root=$(cd -- "$(dirname -- "$0")/.." && pwd)
package="cliamp-plugin-discord-rpc_${version}_darwin_${arch}"
stage="${output}/${package}"

rm -rf "$stage" "${output}/${package}.tar.gz"
mkdir -p "$stage"
(
  cd "$root"
  CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build \
    -trimpath \
    -ldflags="-s -w" \
    -o "${stage}/cliamp-rpcd" \
    ./daemon/cmd/cliamp-rpcd
  cp discord-rpc.wasm install.sh uninstall.sh README.md "$stage/"
  chmod 755 "${stage}/install.sh" "${stage}/uninstall.sh"
)
tar -czf "${output}/${package}.tar.gz" -C "$output" "$package"
rm -rf "$stage"
printf '%s\n' "${output}/${package}.tar.gz"
