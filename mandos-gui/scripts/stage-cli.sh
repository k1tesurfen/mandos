#!/usr/bin/env bash
# Build the mandos CLI and stage it into the Tauri resources dir so `tauri build` bundles
# it INTO mandos.app. Runs from `beforeBuildCommand`, before Tauri packages resources.
# The GUI shells out to /usr/local/bin/mandos; the bundled copy is the SOURCE the installer
# symlinks from, so mandos.app carries its own CLI and stays self-contained in /Applications.
#
# Colleagues have no Go toolchain — that's fine: this builds on the packager's machine and
# ships the resulting binary. Built for the host arch, matching the native Tauri build.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # mandos-gui/scripts
GUI="$(dirname "$HERE")"                                # mandos-gui
REPO="$(dirname "$GUI")"                                # mandos (repo root)
DEST="$GUI/src-tauri/resources/cli"

command -v go >/dev/null 2>&1 || { echo "stage-cli: Go toolchain not found (needed to build the mandos CLI)" >&2; exit 1; }
[ -d "$REPO/cmd/mandos" ] || { echo "stage-cli: $REPO/cmd/mandos not found" >&2; exit 1; }

rm -rf "$DEST"
mkdir -p "$DEST/bin"
( cd "$REPO" && go build -o "$DEST/bin/mandos" ./cmd/mandos )
chmod +x "$DEST/bin/mandos"

echo "stage-cli: bundled mandos CLI → $DEST/bin/mandos ($(go env GOARCH))"
