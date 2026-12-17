# mandos-gui

A Tauri + React/TypeScript desktop front-end for the `mandos` CLI — the visual
counterpart to the `wpsite` GUI, in the same aule-inspired style (dark sidebar, light
neumorphic workspace, a full-width console at the bottom). **German-only UI.**

The CLI stays the source of truth: the GUI only shells out to `/usr/local/bin/mandos`
and streams its output. No logic lives in the GUI — install/build `mandos` first.

## What it does

- **KUNDEN** — your customers with their servers (`mandos customer list --json`), each marked
  **Team** (linked to the team file by id) or **Lokal**. The search (⌘K) also finds servers, the
  team's names, domains and SSH targets. A customer with one server opens that server; one
  with several has its own page: Drive folder, and per server its target, your key, website
  and who may reach it. The pencil next to a name gives it your own name (only on this Mac;
  the team's name stays visible and keeps working); a red dot when the team's values differ (they
  come in with the next import). Selecting one shows its id and fields in an editable
  form; **Speichern** applies only the changed fields via `mandos client set` / `unset`.
  An empty WordPress path means "not a WordPress site".
- Per-client actions: **SSH-Schlüssel installieren** (`client setup-key`; disabled for
  mStudio sites — their key lives in the mStudio profile), **SSH testen**, **Cloud prüfen**,
  **Server hinzufügen** (admins, `team add … --customer`) and **Entfernen** (`client remove`,
  typed confirmation).
- **Vom Team importieren** — shows the plan (`client import --dry-run --json`), asks
  about name clashes and sites the team dropped, then imports with those answers
  (`--link` / `--as` / `--drop`) and shows the connection test. **Schlüssel überall
  installieren** runs `client setup-key --all` (one password dialog per server account).
- **Neuer Kunde** — `mandos client add …` (WordPress or not; optional key install).
- **Team-Datei** (only with `admin: true`) — the team file: assign ids, add (agenturserver
  or mStudio), edit, rename, remove entries, rename customers, move a server to another
  customer, publish one of your clients (`mandos team …`). **Auf Kunden umstellen** gives
  every entry a customer, once (`team migrate-customers`: preview, then run).
- **Personen & Schlüssel** (admins) — who may reach which server: everything, whole customers
  (future servers included) or single servers. Saving puts the keys on the servers.
- **Konfiguration** — your registry, the team file (import source, with a reachability
  badge), the Drive root, your mStudio login and the admin switch (`mandos config init`).
- **Updates** — a banner offers new releases and installs them in place (Tauri updater;
  the bundled CLI updates with the app).

> **Password prompts work from the GUI.** When a key install (or first-time key
> generation) needs a server password/passphrase, mandos routes the prompt through a
> native macOS dialog via `SSH_ASKPASS` (see the mandos README) — no terminal needed. If
> the key already works, there's no prompt at all.

## Develop

```sh
npm install
npm run tauri dev
```

## Release

`../scripts/release.sh` builds, signs the update and uploads a GitHub release (see the
main README). Install for colleagues: the one-liner in the main README.

## Build the distributable

```sh
npm install
npm run tauri build      # → mandos.app / mandos_<ver>_aarch64.dmg under src-tauri/target/release/bundle/
```

The build product is **`mandos.app`** (`productName: "mandos"`, id `com.beren.mandos` —
distinct from wpsite's `com.beren.wpsite`). `beforeBuildCommand` runs `npm run build:app`,
which first `scripts/stage-cli.sh` **builds the `mandos` Go binary and stages it into the
app** (`src-tauri/resources/cli/bin/mandos` → `Contents/Resources/cli/bin/mandos`), so the
bundle carries its own CLI. This needs a Go toolchain on the packager's machine (colleagues
don't — they receive the prebuilt binary). The wpsite suite installer (`wpsite` repo →
`dist/install.command`) symlinks `/usr/local/bin/mandos` from inside this bundle.

## Validation

```sh
npx tsc --noEmit                     # frontend types
npm run build                        # vite production build
(cd src-tauri && cargo check)        # Tauri/Rust backend
```

## Icon

`public/mandos-logo.png` (framed, app icon/favicon) and `public/mandos-logo-solo.png`
(transparent, in-app on the dark sidebar) are simple placeholder marks. To rebrand,
replace them and regenerate the icon set:

```sh
npx @tauri-apps/cli icon public/mandos-logo.png
```
