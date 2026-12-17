# CLAUDE.md

Guidance for Claude Code when working in the `mandos` repo.

## What this is

`mandos` is an internal Go CLI — **the keyholder**: who our clients are, how to reach
their servers (SSH target + key onboarding), and where each client lives (`wp_root` on
the server, the Drive project folder). Other tools — chiefly **`wpsite`** and its GUI
**wpsite.app** — shell out to the `mandos` binary and parse its output. See `README.md`
for architecture and `docs/schema.md` for the config/registry layout.

**Access only, by design (split from wpsite 2026-09, see wpsite's HARDENING-PLAN.md).**
mandos knows nothing about WordPress updates, backups or maintenance, and must stay
usable without them: no tool settings in the registry, the `Client` struct, `client
add`, the GUI or the docs, and the Drive layer answers only "where does this client
live" (`cloud path` = project folder — what a tool keeps inside is the tool's business;
wpsite resolves its own `100_Backup`). `wp_root` stays here on purpose (user decision,
2026-09-23): it is part of "where the client lives", even though mandos itself never
reads it.

## ⚠️ The CLI is a public contract — read `docs/CLI-CONTRACT.md` FIRST

**Before changing anything that touches command names, arguments, flags, stdout output,
or exit codes, read [`docs/CLI-CONTRACT.md`](docs/CLI-CONTRACT.md) and treat its
"Guaranteed surface" as an API you MUST NOT break.**

Downstream tools (wpsite CLI + wpsite.app) do not import mandos code — the CLI's
behavior *is* the integration API. Breaking it silently breaks them. Specifically:

- Do **not** rename, remove, or change the exit-code/stdout semantics of the commands
  listed in the contract (`client list [--ids|--servers]/has/get/set/unset/remove/setup-key/name`,
  `team list --ids`, `cloud base`, `config get`, `config init`).
- Do **not** change "empty output + exit 0" to "error + exit 1" (or vice versa) for the
  optional-value lookups (`client get <name> <key>`, `cloud base`, `config get team-config`).
- Do **not** rename or start rejecting the client field keys the contract pins
  (`ssh`, `port`, `wp_root`, `cloud_folder`, `domain`, `id`). `id` is immutable.
- **mandos is the keyholder — access data only.** Never add WordPress/maintenance
  fields (login path, temp dirs, hold/deactivate lists, …) to the registry, the GUI or
  `client add`; they live in wpsite's own registry (`…/01_Global/wpsite/wpsite.team.yml`).
- Do **not** move the installed binary from `/usr/local/bin/mandos` (wpsite.app hardcodes it).
- Keep machine-readable values on **stdout** and all diagnostics on **stderr**.

**Safe to change freely:** the mandos GUI (`mandos-gui/`, its bundle name/identifier),
human-facing wording, `--json` shape, internal implementation, and any *additive* new
command or optional flag.

If a guaranteed behavior genuinely must change, that is a breaking change: update
`docs/CLI-CONTRACT.md`, and update every consumer in the same change set (grep the
wpsite repo for `MANDOS_BIN` and `/usr/local/bin/mandos`).

## Local registry, ids, the team file (0.4.0 — see `docs/PLAN-local-registry.md`)

Every colleague's clients live in their OWN `~/.config/mandos/clients.yml` (package
`client`; `config.ClientsPath`). The team file on Drive (`team_config`) is only the source
of `client import` (package `team`: `Load` + the pure `Plan`), and only `mandos team …`
writes it — through `team.edit`, which re-stats before writing and replaces the file
atomically (Drive has no locking). Rule (user decision 2026-12): nobody edits the team
file by hand — CLI or GUI only; every write adds the `ManagedMarker` header once. Matching is by `id` (UUID, immutable, minted by
`fillIDs`), never by name: names are local and renamable. Import must never write the
team file, never resurrect a tombstoned id (`ignored_team_ids`), and never prompt without
a terminal — the GUI passes its decisions as `--link/--as/--drop`. mStudio targets are
`<mstudio_user>@<team's mstudio part>` (two `@`; `remote.IsMstudio`); their keys live in
the user's mStudio profile, so `setup-key` refuses them. In the GUI a team client's access
fields are read-only for colleagues (only the local name is editable, inline in its
form); admins edit them on the client's page through `TeamEntryEditor` (= one `team edit
--json`, no preview/confirm step — the result card lists the changes). Admins add team
clients from the sidebar's "Neuer Kunde": name + SSH login only (`NewTeamClient` → `team
add --no-wordpress`, import, open the page), then `ClientCompletion` fills in the rest
from `mandos server scan --json` (reachable — port 22, else 2222/222 —, the admin's key
installed once via the askpass dialog, `remote.FindWordPress`, domain from the home URL,
Drive folders): unambiguous answers go straight into the team file (`team edit`), the
rest is a question card; finally keys for `access: all` people. **The Drive folder is never
worked out from a domain (user decision 2026-12-17, replaces the one of 2026-12-14):** the
scan only suggests folders, a person picks (`FolderQuestion`, also when the scan failed);
unset = no project folder anywhere (`drive.ProjectDir`, wpsite), and the client page says
so. "Neuer Zugang · nur für dich" is
the LOCAL `client add` (never the team file). `mandos cloud follow <name> <domain>`
(no caller any more; kept for the contract) changes a team
client in the TEAM file, without the admin switch — a local `client set` would be undone
by the next import. The GUI runs `client import --auto` on start/focus/after team
edits, and the CLI runs the same before reading commands (`cmd/mandos/sync.go`:
silent, stamp-skipped, 3 s Drive read limit, flock, never fails a command,
`MANDOS_NO_SYNC=1` off): only Create/Update, every decision (clash, gone, mStudio
login) stays pending — never extend it to decide. `client set` on the CLI stays unrestricted
(contract) — the next import corrects it anyway. wpsite ≥ 0.2.0 keys its registry
and local folders by the id (`client list --ids`, `client get <n> id`, `team list --ids`).

## Customers with several servers (`docs/PLAN-customers-servers.md`)

A **customer** (team file `customers:`, local `customers:` keyed by id) groups servers — the
entries under `clients:`, each with `customer: <id>` — and owns the Drive folder. Rules:

- **Folder:** one per customer, written to the customer AND every server in ONE write
  (`team.shareFolder`, via `Modify`); the copies are what 0.5.1 and `client get
  cloud_folder` read. `cloud follow` refuses when the customer has several servers.
- **Names** (`team.Plan`/`planNames`, pure): local name = `team_name` → follows the team;
  different → personal, stays, unless the team uses it for something else. All labels of a
  sync are applied in one write (`client.SyncTeam`) — a new name with the old `team_name`
  would count as personal. Every command resolves names with `localName()`
  (`client.Resolve`: local → team → customer with exactly one server, else list + exit 1);
  use it in every new command that takes a client. Notices are kept (`.team-notices`) until
  a terminal or the GUI's `import --auto --json` (action `notice`) shows them.
- **Name rules on writes:** a customer shares a name only with its own servers
  (`serverNameFree`/`customerNameFree`); `client rename`/`add` refuse foreign team names.
- **Access:** the mapping form (`customers:`/`servers:`) is written only when a customer is
  selected (`setAccess`) — 0.5.1 must refuse it, never misread it. Never put a customer id
  into the plain list.
- **0.5.1 keeps working** with a migrated file: `MANDOS_OLD_BIN=<0.5.1 binary> go test
  ./cmd/mandos -run Released051` checks it. `team migrate-customers` only adds.
- **GUI:** the sidebar is `customer list --json` (`CustomerGroup`s; App's `clientList` is
  just their servers — a "client" in the code is one server). A customer with ONE server
  opens that server's page; several → `CustomerPage`. Own names are edited next to the name
  (`InlineName` → `client|customer rename`, `--reset`), team names only in *Team-Datei*.
  "Server hinzufügen" is `NewTeamClient` with `customer` set: the Drive folder is the
  customer's (`Completion.sharedFolder`), asked only when the customer has none yet. "Auf Kunden
  umstellen" (`MigrateCustomers`) is in *Team-Datei* while entries lack a customer; adding
  servers and access per customer appear only for entries that have one.

## People and keys (`mandos team person|people|keys`, GUI "Personen & Schlüssel")

Admins manage who may reach which agenturserver account: the team file's `people:`
section (package `team`, `people.go`; import never reads it) holds each person's PUBLIC
keys — pasted by the admin, never collected from machines — and `access: all | [ids] |
{customers, servers}`.
The decisions are pure (`access.Sync`); `team keys apply` writes over SSH with the
admin's key. Never weaken its rules: remove ONLY lines marked `mandos:<person>`, never
the admin's own keys (`ownKeyBlobs`), keep every other line byte for byte, refuse when
the file changed since it was read, keep `.mandos-backup`, re-login afterwards and
restore on failure, judge success by the scripts' end marker (some hosts exit 255 with
full output). mStudio targets are never touched. `keys_test.go` runs it all against a
fake ssh that executes the scripts for real. The GUI writes every people/access change
straight onto the servers (`team keys apply --yes --json`, one outcome per account) —
no separate check/confirm; "Stand prüfen" (`team keys plan --json`) is optional.

## Your key for client servers (`mandos key …`, config `identity`)

People have several SSH keys; exactly one belongs on client servers. `identity` in the
local settings (`config.Identity()`, `MANDOS_IDENTITY`) → `remote.DefaultIdentity`, set
once at start (`initIdentity`): when set, EVERY connection (`Exec`/`Output`/`Script`,
`Probe`, `InstallKeyOut`, ssh-copy-id) adds `-i <key> -o IdentitiesOnly=yes`; an explicit
identity still wins. Unset = the old behaviour (ssh's defaults/agent) — never pin a key
the user didn't choose (agent-only keys, 1Password). `chooseKeyOnce` asks ONCE on a
terminal when there are several keys and none is chosen (wizard key step, `setup-key`,
`client add` with a key install); without a terminal it only hints on stderr. Pinning
needs `-F` too: ssh ADDS ~/.ssh/config's IdentityFile keys (e.g. `Host *`) to `-i`, even
with IdentitiesOnly — tests of one key then succeed with another and ssh-copy-id skips
installs. So `identityOpts` also passes `-F <controlDir>/pinned_ssh_config`
(`pinnedConfig`: user + system config, Includes expanded inline, IdentityFile lines
dropped, everything else kept). A chosen
key whose file is gone stops installs (`requireIdentityFile`). `client keys` probes your
key and each OTHER key on its own (real logins — the GUI does it once per client and
session, fail2ban counts refused keys); `client remove-key` removes one of your other
keys only after your key logs in, never a team-placed `mandos:<person>` line
(`access.RemoveOwn`), via the same write path as `team keys apply` (checksum, backup,
re-login, restore). GUI: config card (`KeyPicker`), the one-time card before an install,
the key line in Neuer Kunde / Neuer Zugang, "Dein Schlüssel" on the client page and the
"Noch … Schlüssel von dir auf dem Server" card. `keycmd_test.go` runs it against a fake
ssh that checks the offered key against each server's authorized_keys. wpsite has its
own SSH layer and is NOT pinned (it could read `mandos config get identity`).

## Releases (`scripts/release.sh`, `scripts/install.sh`)

Built locally on Apple Silicon, ad-hoc signed (no Apple Developer ID), uploaded with `gh`.
The four version strings (`cmd/mandos/main.go`, `mandos-gui/src-tauri/tauri.conf.json`,
`Cargo.toml`, `package.json`) must match — release.sh refuses otherwise. Updates go
through the Tauri updater (`latest.json`, key `~/.tauri/mandos.key`); the CLI is inside
the app, so `/usr/local/bin/mandos` (a symlink into the bundle) updates with it.

## Agent-facing commands (`mandos help agents`)

`wp`, `client find`, `mux` and the `help agents` text exist for AI agents that *use*
mandos (Claude Code on colleagues' machines). Rules: `mandos ssh|wp` never close the
shared connection (per-user `/tmp/mandos-ssh-<uid>/`, ControlPersist) and never prompt
without a terminal on stdin (BatchMode; `remote.StdinIsTerminal`); `mandos wp` quotes
each argument with `remote.Quote` and leaves stdout/exit code to WP-CLI; anything that
may wait for a password (`remote.runPrompting`) forces the askpass dialog without a
terminal and gives up after `remote.PromptTimeout`. Hints go to stderr only. `help agents`
is the agents' only full guide — the CLAUDE.md snippet in it and the README just points
there, so keep the snippet minimal (existence + rules) and identical in both places.

## The client wizards (`cmd/mandos/wizard.go`)

`mandos client add [<name>]` without `--ssh` on a terminal, and `mandos client edit
<name>`, run a guided flow: name → SSH user + host (`parseSSHSpec` splits pasted
`user@host`, `host:port`, `ssh://…`, whole `ssh -p … -l …` commands) → `remote.Probe`
(asks for a port ONLY on `ProbeUnreachable`; a port is stored only when ≠ 22) → key
(`chooseKeyOnce`: your key for client servers, asked once) → key install (BEFORE the summary on
purpose: the WordPress search needs key login) → "WordPress site?" → `remote.FindWordPress`
(all installs, copies marked, real sites first; no default when several are real) →
domain (pre-filled from the chosen URL) → Drive folder picker (`filterFolders`,
separator-insensitive) → summary + confirm → write (`writeFields`: access fields only,
other keys untouched) → connection test. Rules: prompts go to STDERR; every answer goes
through `cleanInput` (CR/LF, bracketed-paste markers, spaces, quotes); invalid answers
are asked again; on a real terminal extra pasted lines are discarded (`dropExtra`) so a
multi-line paste can't answer the next questions. `interactive()` is a terminal on stdin
that isn't `/dev/null` (`MANDOS_WIZARD=force|off` overrides — tests use `force`).
`wizard_test.go` drives it end to end against a fake `ssh`/`ssh-copy-id` on PATH.

## Help convention

Every command and subcommand answers `-h` / `--help` / `help` **as its first argument**
with its entry from `helpTexts` on **stdout** and exit 0 (`mandos help <cmd…>` too).
Only the first position counts: later arguments are literal values, and everything
after `ssh <name>` goes to the server. Flag-parsing subcommands use
`flag.ContinueOnError` + `parseFlags`, never Go's default "Usage of …" on stderr. Add a
`helpTexts` entry and a `TestHelpEverywhere` case for every new (sub)command.

## Validation

```sh
make test    # go test ./...  (includes cmd/mandos/cli_test.go — the CLI contract)
make vet     # go vet
```

`cli_test.go` re-executes the test binary as `mandos` against a throwaway config, so it
tests stdout/stderr/exit codes exactly as wpsite sees them. Extend it whenever the
contract changes.
