#!/bin/bash
# Installs the CURRENT working tree as mandos.app on this Mac — for testing a development
# build before a release. Builds the app (the CLI goes inside, as in a release), replaces
# /Applications/mandos.app and points /usr/local/bin/mandos at the CLI inside it (the
# path wpsite.app relies on). No signing key needed: the updater artifacts are skipped.
#
#   scripts/dev-install.sh
#
# The version stays whatever the sources say; the next real release replaces this build
# through the in-app updater as usual.

set -euo pipefail
cd "$(dirname "$0")/.."

GUI=mandos-gui
APP_SRC="$GUI/src-tauri/target/release/bundle/macos/mandos.app"
APP_DST="/Applications/mandos.app"
BIN="/usr/local/bin/mandos"

step() { echo; echo "▶ $1"; }
fail() { echo "✗ $1" >&2; exit 1; }
as_root() { if [ -w "$1" ]; then shift; "$@"; else shift; sudo "$@"; fi; }

[[ "$(uname -m)" == arm64 ]] || fail "Nur auf einem Mac mit Apple Silicon bauen"

step "Tests"
go test ./...
go vet ./...
(cd $GUI && npx tsc --noEmit)

step "App bauen"
(cd $GUI && CI=true npx tauri build --bundles app --config '{"bundle":{"createUpdaterArtifacts":false}}')
[[ -d "$APP_SRC" ]] || fail "$APP_SRC fehlt"

step "Installieren"
pkill -x mandos-gui 2>/dev/null || true
as_root /Applications rm -rf "$APP_DST"
as_root /Applications cp -R "$APP_SRC" "$APP_DST"
xattr -dr com.apple.quarantine "$APP_DST" 2>/dev/null || true
CLI=$(find "$APP_DST/Contents/Resources" -type f -name mandos -path '*/bin/*' | head -1)
[[ -x "$CLI" ]] || fail "Die Kommandozeile fehlt in der App"
if [[ "$(readlink "$BIN" 2>/dev/null)" != "$CLI" ]]; then
  as_root "$(dirname "$BIN")" ln -sfn "$CLI" "$BIN"
fi
echo "✓ $("$BIN" version) → $BIN ($(git rev-parse --short HEAD)$(git diff --quiet || echo ', mit lokalen Änderungen'))"
open "$APP_DST"
