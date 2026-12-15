#!/bin/sh
# Stages the Windows release archive: the daemon built for windows/amd64, the
# plugin, the PowerShell installer pair, and the README. The zip holds one
# directory named for the archive, because install.ps1 expands the download and
# rejoins the archive name; any other layout installs from the wrong place.
#
# CI builds this archive and installs from it, and the release workflow
# publishes the same file, so the packaging is exercised before a tag exists.
#
# Usage: sh test/build_windows_archive.sh VERSION OUTPUT_DIR

set -eu

if [ "$#" -ne 2 ]; then
  printf 'usage: %s VERSION OUTPUT_DIR\n' "$0" >&2
  exit 1
fi

version=$1
output=$2
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
package="cliamp-plugin-discord-rpc_${version}_windows_amd64"
stage="${output}/${package}"

rm -rf "$stage" "${output}/${package}.zip"
mkdir -p "$stage"
(
  cd "$root"
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build \
    -trimpath \
    -ldflags="-s -w" \
    -o "${stage}/cliamp-rpcd.exe" \
    ./daemon/cmd/cliamp-rpcd
  cp discord-rpc.wasm install.ps1 uninstall.ps1 README.md "$stage/"
)
(
  cd "$output"
  zip -q -X -r "${package}.zip" "$package"
)
rm -rf "$stage"
printf '%s\n' "${output}/${package}.zip"
