#!/bin/bash
# mandos installer — run in Terminal:
#
#   curl -fsSL https://github.com/k1tesurfen/mandos/releases/latest/download/install.sh | bash
#
# Downloads the newest mandos.app from GitHub Releases into /Applications and links the
# mandos command (it lives inside the app) to /usr/local/bin/mandos — the path
# wpsite.app relies on. Downloaded with curl, so macOS doesn't quarantine it (the app
# isn't signed by Apple; this avoids the "unidentified developer" block). Re-runnable:
# it only ever installs the newest version. Later updates come from inside the app.
# macOS on Apple Silicon only.

set -euo pipefail

REPO="k1tesurfen/mandos"
APP="mandos.app"
APPS_DIR="/Applications"
BIN_DIR="/usr/local/bin"
URL="https://github.com/$REPO/releases/latest/download/mandos.app.tar.gz"

c_ok=$'\033[32m'; c_err=$'\033[31m'; c_dim=$'\033[2m'; c_off=$'\033[0m'
step() { printf '\n%s▶ %s%s\n' "$c_dim" "$1" "$c_off"; }
ok()   { printf '%s✓ %s%s\n' "$c_ok" "$1" "$c_off"; }
die()  { printf '%s✗ %s%s\n' "$c_err" "$1" "$c_off" >&2; exit 1; }
# Run as the user when DIRECTORY $1 is writable, else with sudo (asks once for the password).
# Always the directory, never the file: replacing or removing an entry needs write access to
# the folder — a symlink pointing at a file you own says nothing about that.
as_root() { if [ -w "$1" ]; then shift; "$@"; else shift; sudo "$@"; fi; }

[ "$(uname -s)" = Darwin ] && [ "$(uname -m)" = arm64 ] || die "mandos runs on macOS with Apple Silicon (M1 or newer) only."

echo "mandos — Installation"

step "Lade die neueste Version …"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
curl -fSL --progress-bar "$URL" -o "$tmp/mandos.tgz" || die "Download fehlgeschlagen: $URL"
tar -xzf "$tmp/mandos.tgz" -C "$tmp" || die "Das Archiv ist beschädigt."
[ -d "$tmp/$APP" ] || die "$APP fehlt im Archiv."

step "Installiere $APP nach $APPS_DIR …"
pkill -x mandos-gui 2>/dev/null || true
as_root "$APPS_DIR" rm -rf "$APPS_DIR/$APP"
as_root "$APPS_DIR" mv "$tmp/$APP" "$APPS_DIR/$APP"
# The in-app updater replaces the bundle in place, so it must belong to the user.
[ -O "$APPS_DIR/$APP" ] || sudo chown -R "$(id -un)" "$APPS_DIR/$APP"
xattr -dr com.apple.quarantine "$APPS_DIR/$APP" 2>/dev/null || true
ok "$APP installiert."

step "Verknüpfe den Befehl mandos (evtl. Passwort-Abfrage) …"
cli="$(find "$APPS_DIR/$APP/Contents/Resources" -type f -name mandos -path '*/bin/*' | head -1)"
[ -n "$cli" ] || die "Die mandos-Kommandozeile fehlt im App-Bundle."
[ -d "$BIN_DIR" ] || sudo mkdir -p "$BIN_DIR"
as_root "$BIN_DIR" ln -sfn "$cli" "$BIN_DIR/mandos"
ok "$("$BIN_DIR/mandos" version) → $BIN_DIR/mandos"

echo
ok "Fertig."
echo "  • Starte 'mandos' (Programme / Spotlight) und richte unter Konfiguration die"
echo "    Team-Datei, Google Drive und deinen mStudio-Login ein — oder im Terminal:"
echo "      mandos config init --team-config \"<…/01_Global/mandos/mandos.team.yml>\" \\"
echo "        --cloud-base \"<Drive-Projektordner>\" --mstudio-user <dein mStudio-Login>"
echo "  • Dann die Kunden des Teams holen und deinen Schlüssel verteilen:"
echo "      mandos client import && mandos client setup-key --all"
echo "  • Updates bietet die App selbst an."
