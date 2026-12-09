# Plan: local client registry, stable ids, team import (mandos 0.4.0 + wpsite)

Status: **APPROVED** 2026-12-02 — ALL PHASES IMPLEMENTED, released (mandos v0.4.0, wpsite v0.2.0) — rollout steps 0, 1, 3 done on this machine; open: 2 (mStudio sites) and 4 (colleagues)

## Why

mandos was built around one shared `mandos.team.yml` on Google Drive as the authoritative
client registry. That no longer fits:

- **mittwald mStudio VPS sites** have a *per-user* SSH target
  (`<mStudio login>@<app-id>@ssh.<cluster>.project.host`, only reachable with that
  user's key, which is already in their mStudio profile via onboarding).
- **Agenturserver sites** are reached through one shared account per client, with each
  colleague's own key in that account's `authorized_keys`.

So each colleague now manages their client registry **locally**. The team file becomes a
**read-only import source** (written only by explicit admin commands), and clients get a
**stable UUID** so colleagues can rename them freely and still match on re-import, with
wpsite keying its shared settings and local data by that id.

## Decisions (agreed one by one)

| # | Topic | Decision |
|---|---|---|
| 1 | Source of truth | Local registry per machine. team.yml is read only as an import source. |
| 2 | Import mode | Re-runnable `mandos client import`. |
| 3 | Matching key | `id` (UUID v4), not the name. Local renames are allowed. |
| 4 | Ids in team.yml | `mandos team assign-ids` (admin, one-time) writes missing ids. Import refuses id-less entries. |
| 5 | VPS sites | Shared by several colleagues, so they live in team.yml too (shared id). |
| 6 | mStudio target | team.yml stores `mstudio: a-yyw56w@ssh.lashorst.project.host`; the local config stores `mstudio_user:`; import composes `ssh: <mstudio_user>@<mstudio>`. |
| 7 | mStudio keys | Not mandos's job (onboarding). mandos only probes and reports. |
| 8 | Agenturserver keys | The colleague runs a bulk key install and types each account's password (askpass). One account per client. |
| 9 | `team_config` | Key and `config get team-config` are kept (meaning: import source). wpsite's registry derivation and wpsite.app's setup check keep working. |
| 10 | Local file | `~/.config/mandos/clients.yml` (override `MANDOS_CLIENTS`). |
| 11 | Upgrade | No auto-import. Only this machine has the team setup: run `client import` once. If team_config is set and clients.yml is missing, show a stderr hint. |
| 12 | New shared sites | `mandos team add/edit/remove/list` (admin). Also available in the GUI. |
| 13 | GUI | Import + bulk key; TEAM admin view; `mstudio_user` setting; origin/drift badge. |
| 14 | Admin gate | Local `admin: true` in mandos.yml shows the TEAM view and allows `team` write commands (soft gate; Drive permissions are the real one). |
| 15 | Local removal of a team client | Tombstone (`ignored_team_ids`). Re-import skips it. `--include-ignored` restores it. |
| 16 | Team removal of a site | Import asks per client (terminal/GUI). Without a terminal it reports only. |
| 17 | Re-import overwrite | Team wins for the fields the team entry sets. Fields the team leaves unset stay as local overrides — except `port` (D26). The name is never touched. |
| 18 | Name clash on import | Ask: link the local client to the team id, or import as `<name>-team`. Without a terminal: suffix + report. |
| 19 | wpsite | Same effort: shared registry + local data keyed by id; orphan handling. |
| 20 | wpsite local dirs | Real data in `~/websites/clients/.ids/<id>/`, with a readable `~/websites/clients/<name>` symlink (re-pointed on rename). |
| 21 | Shared wpsite entry | Never dropped automatically. Only `wpsite forget` drops it, with a warning if the id is still in team.yml. |
| 22 | Orphans (local) | Keep / Archive (`clients/.archived/<name>--<date>/`) / Delete (typed confirm). **Drive is never touched.** |
| 23 | Orphan check | `wpsite doctor` + wpsite.app list. Other commands print a one-line stderr notice and never block. |
| 24 | Releases | Separate per repo (many use only mandos). Built locally, **unsigned**, uploaded via `gh`. |
| 25 | First install | README one-liner: `curl -fsSL …/releases/latest/download/install.sh \| bash` (no quarantine). |
| 26 | Updates | Like wolfgang: `tauri-plugin-updater`, a minisign key per app, `latest.json` feed, in-app "Update installieren". `mandos version` prints a stderr hint when a newer release exists. |
| 27 | Stack | Keep Tauri. macOS Apple Silicon (M2+) only, no other OS. |

## Data model

### team.yml (Drive, read-only for everyone but admins)

```yaml
clients:
  acme:                                   # team's canonical name (default local name)
    id: 3f2a9c1e-…                        # REQUIRED for import (team assign-ids)
    ssh: acme@agentur.example.com         # agenturserver: fixed shared account
    # OR
    mstudio: a-yyw56w@ssh.lashorst.project.host   # mStudio: per-user prefix is added locally
    port: "2222"        # optional, only ≠ 22 (never with mstudio)
    wp_root: /abs/path  # optional (absent = not WordPress)
    domain: acme.com
    cloud_folder: acme.de
```

Exactly one of `ssh` / `mstudio`. Still access fields only.

### clients.yml (local, authoritative)

```yaml
clients:
  acme-shop:                 # local name (renamable)
    id: 3f2a9c1e-…           # immutable; minted locally for local-only clients
    origin: team             # team | local  (team = linked to team.yml by id)
    ssh: menken@…@a-yyw56w@ssh.lashorst.project.host
    wp_root: /html/acme
    domain: acme.com
ignored_team_ids: [ … ]      # tombstones (decision 15)
```

Legacy clients without `id` get one minted on the first load that can write
(comment-preserving).

### mandos.yml (local settings)

New keys: `mstudio_user:` and `admin: true|false`. `team_config` and `cloud_base` are unchanged.

## Phases

### Phase 0: Checks before building ✅
- Result: `ssh -G` → user `<login>@a-yyw56w`, host `ssh.lashorst.project.host`; BatchMode +
  ControlMaster login verified against a real mStudio app; `parseSSHSpec` splits on the last `@`
  (pinned in `TestParseSSHSpec`). No Go-side target validation to adjust.
- Verify that a double-`@` target (`a@b@host`) survives `parseSSHSpec`, `remote.Probe`,
  ControlPath hashing, `ssh -p`, the wizard and the GUI form. ssh splits on the **last** `@`.
- Confirm that mittwald mStudio SSH works with BatchMode + ControlMaster (agents use the mux).

### Phase 1: mandos core: local registry + ids ✅
- `config`: drop team-authoritative resolution. Reads and writes always use `clients.yml`.
  `team_config` is now only the import source path. Remove the "writes refuse when Drive is missing" rule.
- Ids: UUID v4 minted on `add`; `id` is immutable (`client set/unset <n> id` → error).
- New, additive CLI:
  - `client list --ids`: `id<TAB>name` per line
  - `client name <id>`: prints the local name, or exit 1 if none
  - `client rename <old> <new>`: keeps the id
  - `client get <name> id`: already works through the free-form get
- `client remove` on an `origin: team` client adds a tombstone.
- `client set` on a team-set field of a linked client prints a stderr note that the next import will overwrite it.
- `config init --mstudio-user <login> [--admin]`; `config get mstudio-user`.

### Phase 2: `mandos client import` ✅
- Added beyond the plan: `--link <id>`, `--as <id>=<name>`, `--drop <name>`, so the GUI can pass the
  decisions a terminal user answers interactively (GUI flow: `--dry-run --json` → dialog → run with flags).
- The real team file has no ids yet: every entry is reported `invalid` until `team assign-ids` (Phase 4).
- Reads team.yml (`team_config`), matches by id, and applies decisions 15–18.
- mStudio entries without `mstudio_user`: ask once on a terminal, otherwise skip with a hint.
- After writing, run a **parallel connectivity probe** (BatchMode, timeout) and print a result table
  (ok / key missing (agentur) / mStudio login failed → onboarding hint / unreachable).
- Flags: `--dry-run`, `--include-ignored`, `--json` (for the GUI). Exit 0 when the import succeeded,
  even if some probes failed.

### Phase 3: Bulk key install ✅
- `client setup-key --all [--identity k]`: probes every `ssh:` (non-mStudio) client, skips
  the ones that already work, dedupes per user@host:port, and installs the key with the existing
  askpass flow (one password per account). Prints a summary at the end. mStudio clients are reported, never touched.

### Phase 4: `mandos team …` (admin) ✅
- `team list [--ids]` (read-only, anyone; wpsite uses it for the forget warning).
- `team assign-ids`, `team add <name> --ssh|--mstudio … [--from-local <name>]` (promote a local
  client and keep its id), `team edit`, `team remove`. Write commands need `admin: true`.
- Safe writes: comment-preserving; re-read and compare mtime right before writing, abort if
  the file changed (Drive has no locking).

### Phase 5: GUI (mandos-gui) ✅
- Client list: origin badge (Team / Lokal) and a drift marker when the local values differ from the team's.
- "Vom Team importieren" with a dialog for clash/removal questions and a result table, then
  "Schlüssel überall installieren" (`setup-key --all`).
- Konfiguration: `mstudio_user`, the admin toggle, and the team file path (now labelled "Import-Quelle").
- TEAM view (only with `admin: true`): list/add/edit/remove + assign-ids.
- Rename action.

### Phase 6: wpsite adaptation (`~/git/wpsite`) ✅
- `wpsite.team.yml` re-keyed by id. Each entry gets a `name_hint:` (the last-known name, for
  humans editing the file).
- Helpers: `client_id <name>`, `client_by_id <id>` (via `client list --ids` / `client name`).
- Local data: `base_dir/clients/.ids/<id>/` + the `clients/<name>` symlink, refreshed on each run and
  re-pointed on rename.
- `wpsite migrate ids`: (a) re-keys the shared registry name→id (idempotent; run by one
  person), (b) moves this machine's `clients/<name>/` → `.ids/<id>/` + symlink.
- Orphans (decisions 21–23): `doctor`, wpsite.app list, stderr notice; Keep / Archive / Delete.
  `wpsite forget` warns when `mandos team list --ids` still has the id.
- Update `test/fixtures/mandos-stub` + bats tests and wpsite.app (`lib.rs`, client list, orphan UI).
- Installer: stop bundling mandos.app. Check for `/usr/local/bin/mandos` and point to the mandos release if it's missing.

### Phase 7: Release + install + updates (both repos) ✅
- `scripts/release.sh` per repo, modelled on wolfgang: checks (main, clean, version sync,
  tag free, key present, `gh` auth) → tests → `tauri build` (aarch64) → draft release, or
  `--publish`. Assets: `<App>.app.tar.gz` (+ `.sig`), `latest.json`, `.dmg`, `install.sh`.
- Update keys: `~/.tauri/mandos.key`, `~/.tauri/wpsite.key` (pubkeys in `tauri.conf.json`).
- `install.sh`: download the latest `.app.tar.gz` → `/Applications`, symlink the CLI into
  `/usr/local/bin` (sudo once). wpsite's also runs `brew bundle` and checks for mandos.
- In-app updater ("Update verfügbar → Update installieren"). The CLI updates with the app (symlink
  into the bundle). `mandos version` checks at most once a day and prints a stderr hint; it stays quiet offline.
- READMEs: an "Installieren" section at the top with the one-liner + a link to the latest release.

### Phase 8: Docs + contract ✅
- `docs/CLI-CONTRACT.md`: new pinned additions (`id` field, `client list --ids`, `client name`,
  `team list --ids`). Changed semantics: registry is local, writes never refuse, `team_config` = import
  source. Bump to **0.4.0** (breaking: registry location).
- `docs/schema.md`, README, CLAUDE.md, `help agents`, `helpTexts` + `TestHelpEverywhere` for
  every new (sub)command; extend `cli_test.go` (import, ids, tombstones, rename, team gate).

## Decision log (choices made during implementation)

- **D1 (P2)**: `client import` takes the GUI's answers as flags: `--link <id>`, `--as <id>=<name>`,
  `--drop <name>`. GUI flow: `--dry-run --json` → dialog → run with flags.
- **D2 (P2)**: A dropped client removed via import leaves no tombstone (its id is gone from the
  team anyway). Linking a clash (`--link`) replaces the local client's id with the team's.
- **D3 (P2)**: The connection test runs ≤ 8 probes in parallel and auto-accepts NEW host keys
  (`accept-new`, as the wizard already did). A CHANGED host key still fails.
- **D4 (P3)**: An mStudio target is recognised by its host ending in `.project.host`.
  `client setup-key <mStudio client>` is refused with the onboarding hint (it couldn't work).
- **D5 (P3)**: `setup-key --all` covers ALL local clients (not only team-linked ones), dedupes
  per `user@host:port`, re-probes after each install and exits 1 if any server still refuses.
- **D6 (P4)**: "team edit" became `team set|unset` (same shape as `client set|unset`, simpler
  for the GUI). Added `team rename` (ids make it harmless). `team list` is open to everyone;
  `--json` includes problems and the linked local name.
- **D7 (P4)**: The team file accepts ACCESS keys only (ssh, mstudio, port, wp_root, domain,
  cloud_folder); every write is refused if it would make the entry unimportable.
- **D8 (P4)**: Safe writes: re-stat before writing (mtime + size) and abort on change; write a
  temp file in the same folder, then rename (no half-synced file on Drive).
- **D9 (P4)**: `team add --from-local <client> [<team-name>]` publishes a local client under its
  OWN id (mStudio: strips the publisher's login) and links it; the publisher's next import is a no-op.
- **D10 (P4)**: `team add` needs `--wp-root` or `--no-wordpress`, like `client add`.
- **D11**: Fixed along the way: a `clients:` key with nothing under it (YAML null) swallowed new
  entries, in both the local registry and the team file.

- **D12 (P5)**: The GUI backend got two generic commands, `run_json` (parse stdout as JSON) and
  `run_sync` (run to completion), instead of one Rust function per CLI call. Added
  `mandos config get admin` (additive) so the GUI doesn't parse human text.
- **D13 (P5)**: The GUI's WordPress path is no longer required (empty = not a WordPress
  site; `--no-wordpress` checkbox in *Neuer Kunde*) — non-WordPress clients couldn't be
  saved before. The drift dot comes from the import dry run (best effort).
- **D14 (P6)**: wpsite's `_wkey` uses the id, but falls back to a legacy NAME key while the
  registry isn't migrated yet, and to the name without mandos ids (dev box/old mandos):
  wpsite works before, during and after the migration.
- **D15 (P6)**: Registry ids this machine's mandos doesn't know are hidden from `wpsite list`
  (no name to show). Writes add `name_hint` next to id keys for humans.
- **D16 (P6)**: Folders: `client_base` still prints `clients/<name>` (now a symlink);
  `client_link` (in `require_client` / `require_access`) creates/re-points links but NEVER
  moves data — legacy folders move only with `wpsite migrate-ids --apply` (stop replicas
  first: running containers keep the old mounts).
- **D17 (P6)**: `wpsite orphans` is the keep/archive/delete command (`--porcelain` and
  `--archive|--delete <id>` for the GUI). Orphan detection is silent while mandos knows no
  clients at all, so a not-yet-imported machine never calls everything an orphan.
  wpsite.app's "Behalten" hides an orphan for the session.
- **D18 (P6)**: Fixed: `forget --purge` would only have deleted the symlink — it now deletes
  the real folder and the link. `forget` warns when the team file still has the client.
- **D19 (P6)**: Known limit: Docker container/project names still follow the client NAME —
  after a rename in mandos, rebuild the replica (documented in the wpsite README).
- **D20 (P7)**: Versions: mandos **0.4.0** (CLI = app), wpsite **0.2.0** (CLI = app);
  `release.sh` refuses mismatched version strings. Update keys created:
  `~/.tauri/mandos.key` / `wpsite.key` (+ `.password`, `.pub`) — **back them up**.
- **D21 (P7)**: Release assets have fixed names (`<app>.app.tar.gz`, `.sig`, `latest.json`,
  `<app>.dmg`, `install.sh`) so `releases/latest/download/…` always resolves. Drafts by
  default; `--publish` makes it live. `install.sh` makes the app user-owned (the updater
  replaces it in place) and links the CLI with one sudo prompt.
- **D22 (P7)**: wpsite's installer installs mandos via mandos's own installer when missing
  and carries its Brewfile inline. The old `dist/install.command` stays as offline fallback.
- **D23 (P7)**: `mandos version` checks GitHub once a day (2 s timeout, cached in
  ~/Library/Caches/mandos), stderr only; `MANDOS_NO_UPDATE_CHECK=1` disables it (tests do).
- **D24 (P7)**: minimumSystemVersion 13.0, bundle targets app + dmg only, ad-hoc signing ("-").
- **D25 (P8)**: wpsite `setup` no longer claims to install keys; it points at
  `mandos client import && mandos client setup-key --all`.
- **D26 (0.4.1)**: The port belongs to the target, not to the colleague: on import a linked
  client's port always follows the team's (removed when the team has none). Before, a site
  moved off a port-2222 server kept 2222 in every colleague's copy and could never connect.
- **D27 (0.4.1)**: `team edit <name> [--ssh|--mstudio] [--port] [--wp-root|--no-wordpress]
  [--domain] [--cloud-folder] [--dry-run] [--json]` changes several fields in ONE checked
  write (all or nothing) and switches the access type in place, keeping the id. The GUI's
  team edit form uses it: server-type radio (only the matching target field), WordPress
  checkbox, a dry-run summary to confirm, then one write. The GUI used to run one
  `set`/`unset` per field (partial saves; switching the type was impossible). No locking is
  added: admins never edit at the same time (user, 2026-12-09); the mtime check stays.
- **D28 (0.4.1)**: Decision 8 superseded for colleagues: instead of typing every account's
  password, an admin pastes their PUBLIC key into the team file's `people:` section
  (decided 2026-12-09: in the team file so a second admin shares it; keys only by manual
  paste, no file drop-off) and syncs both ways with `team keys apply` using the admin's
  own key. Only lines marked `mandos:<person>` are ever removed, never the admin's keys.
  `setup-key --all` stays for anyone who has the passwords.

## Verified

- mandos: `go test ./...`, `go vet`, `gofmt` clean; GUI `tsc`, `vite build`, `cargo check`.
- wpsite: full bats suite 546/546 (12 new in `test/ids.bats`); wpsite.app `tsc` + `cargo check`.
- Real release builds of BOTH apps with update signing (`.app.tar.gz` + `.sig` produced; the
  bundled CLIs report 0.4.0 / 0.2.0; ad-hoc signature verifies).
- Real mStudio login with a double-`@` target, BatchMode + ControlMaster (Phase 0).
- **Not yet verified:** clicking through both GUIs against the 0.4.0 CLI (they call the
  installed `/usr/local/bin/mandos`, still 0.3.0); `install.sh` end-to-end (needs a
  published release); the in-app update (needs two releases).

## Rollout on this machine
0. Review + commit both repos; `scripts/release.sh` (draft) in mandos, then in wpsite;
   check the drafts, then `--publish` (or `gh release edit … --draft=false --latest`).
1. Install mandos 0.4.0 (one-liner) → `mandos config init --admin yes` →
   `mandos team assign-ids` → `mandos client import`.
2. `mandos config init --mstudio-user <login>`; add the mStudio sites with `team add`.
3. Update wpsite → `wpsite migrate ids`.
4. Publish both releases; colleagues run the one-liners, then `client import` + `setup-key --all`.

## Out of scope
- Apple Developer ID signing/notarization (can be added to release.sh later).
- Uploading keys to mStudio (onboarding handles that).
- Any change to Drive backups (never deleted by tools).
