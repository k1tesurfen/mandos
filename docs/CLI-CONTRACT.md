# mandos CLI contract (for downstream consumers)

**Status: STABLE. Do not break without a coordinated migration.**

`mandos` is a shared foundation. Other tools — chiefly **`wpsite`** (`~/git/wpsite`),
and its Tauri GUI **wpsite.app** — shell out to the `mandos` CLI and parse its output.
They do **not** import mandos code and do **not** talk to the mandos GUI; the CLI's
command surface, output format, and exit codes ARE the integration API.

This document is the frozen surface. If you are an agent or contributor changing mandos,
**treat everything in the "Guaranteed surface" section below as an API you must not
break.** You may freely change anything under "Explicitly NOT part of the contract".
When a guaranteed behavior genuinely must change, that is a breaking change: update this
file, bump a version, and update every consumer in the same change set (grep the wpsite
repo for `MANDOS_BIN` and `/usr/local/bin/mandos`).

---

## Invocation basics (guaranteed)

- **Binary name:** `mandos`, resolvable on `PATH`.
- **Install location:** `/usr/local/bin/mandos`. wpsite.app (the GUI) **hardcodes this
  absolute path** in `src-tauri/src/lib.rs`. The wpsite CLI resolves it via `PATH`
  (`MANDOS_BIN`, default `mandos`). Do not move the installed binary elsewhere.
- **Stream discipline (critical):** machine-readable values go to **stdout only**.
  All diagnostics, warnings, and errors go to **stderr**. Consumers parse stdout and
  will break if a warning/log line ever leaks into it. Keep `warn()`/`die()` on stderr.
- **Exit codes are semantic:** `0` = success; non-zero = failure (with `has`/`available`
  using the exit code itself as the answer — see below). Do not change a command from
  "empty output + exit 0" to "error + exit 1" or vice versa.
- **Background team sync (0.4.2):** `client list|find|get|has|name|rename|setup-key|edit`, `customer …`,
  `ssh`, `wp` and `cloud path|available` first apply team changes that need no
  decision (like `client import --auto`) to the local registry. It never writes to
  stdout, writes to stderr only when stderr is a terminal, never changes an exit code
  and is skipped silently on any problem (Drive offline: 3 s read limit). Consequence
  for consumers: a field the **team file sets** that was changed locally with
  `client set` is restored by the next read — the team wins. Fields the team leaves
  empty stay local. `MANDOS_NO_SYNC=1` switches it off.

---

## Guaranteed surface

Each row is a promise: the command name, its arguments, its **stdout** shape, and its
**exit code** must stay as described. Column "Consumer" notes who depends on it.

### `client`

| Command | Args | stdout on success | Exit codes | Consumer |
|---|---|---|---|---|
| `client list` | — | client names, **one per line** | `0` ok | `access_clients` (who has access) |
| `client list --ids` | — | `id<TAB>name` per line, registry order (ids minted first if missing) | `0` ok | `wclient_list`, `client_orphans`, `migrate-ids` (0.4.0) |
| `client list --servers` | — | one line per client, **six tab-separated columns**: `id`, local name, team name, customer id, customer name shown, customer's team name. Columns that don't apply are empty (a private client has no team name and no customer) | `0` ok | wpsite `client_servers` (names, siblings, backup folders) and wpsite.app (grouping). Additive in 0.6.0 — see "Names and customers" |
| `client name <id>` | id | the local name, single line | `0`; no client with that id → stderr + exit `1` | (wpsite: id → name) |
| `client has <name>` | name | *(none required)* | `0` exists / `1` missing | `access_has`, `require_access` |
| `client get <name> <key>` | name, key | the field value, single line | `0`; **field missing but client exists → empty stdout + exit `0`**; client not found → stderr + exit `1` | `client_get` (ssh, wp_root, cloud_folder) |
| `client get <name>` | name | all fields (`key: value` per line) | `0` | (human/inspection) |
| `client set <name> <key> <value>` | name, key, value | *(none required)* | `0` ok | `client_set` |
| `client unset <name> <key>` | name, key | *(none required)* | `0` ok | `client_unset` (`wpsite migrate-registry`) |
| `client remove <name>` | name | human confirmation (stdout ok) | `0` ok; missing client → exit `1` | user-invoked (wpsite never removes access) |
| `client setup-key <name> [--identity <key>]` | name (+ flag) | human confirmation | `0` ok / non-zero on failure | user-invoked (wpsite no longer installs keys) |
| `client add <name> …` | see flags below | human confirmation | `0` ok | mandos GUI (flags); users (wizard) |
| `client rename <name> <new>` | names | human confirmation | `0` ok; unknown / taken / invalid → `1` | users, mandos GUI |
| `client import [flags]` | see `client import --help` | human summary (or `--json`) | `0` when the import ran (failed probes don't change it); no/missing team file → `1` | users, mandos GUI |
| `client edit <name>` | name | human output | `0` ok | users only (interactive; refuses without a terminal) |

**`client get` field-missing semantics are load-bearing.** wpsite reads *optional*
fields (e.g. `cloud_folder`) and relies on "absent field → empty string, exit 0" to
apply its default. Returning a non-zero exit for a missing-but-optional field would
change behavior. (Client-not-found → exit 1 is fine and expected.)

**Client field keys must remain free-form and stable.** `set`/`get`/`unset` accept
arbitrary keys today (no whitelist). wpsite reads these access keys — do not rename
them or stop accepting them:

```
ssh          port          wp_root       cloud_folder  domain        id
```

**`id` (0.4.0)** is every client's immutable UUID (lowercase, 36 chars). `client get
<name> id` always answers it (minting it for a pre-0.4.0 entry); `client set|unset
<name> id` is refused (exit 1). wpsite keys its shared registry and its local client
folders by it, so a local `client rename` loses nothing. `origin` (`team`|`local`) is
informational, not pinned.

`port` is present ONLY when the SSH port isn't 22 — consumers must treat "absent" as 22
and pass `-p` otherwise (wpsite: `_ssh_use_client` → `wpsite_ssh`). `wp_root` absent means
**not a WordPress client** — wpsite refuses to manage such a client.

WordPress/maintenance keys (`remote_tmp`, `local_host`, `cloud_dir`, `login_path`,
`deactivate_plugins`, `review_*`, hold lists) are NOT mandos's: they live in wpsite's own
registry since the registry split (`wpsite migrate-registry` moved them once, via
`client get` + `client unset`).

`client add` in **flag mode** (any `--ssh` given, or no terminal) never prompts. `--ssh`
is required, plus EXACTLY ONE of `--wp-root <abs path>` / `--no-wordpress` (so a
forgotten flag can't silently create a "not WordPress" client). Without `--ssh` on a
terminal it runs the wizard. Flags:

```
--ssh <user@host>   --wp-root <abs path>   --no-wordpress   --port <n>
--cloud-folder      --domain               --identity       --no-key
```

### Names and customers (0.6.0, all additive)

- **A `<name>` argument** of any command that takes a client accepts, in this order: the
  local name, the team's name (`team_name`), a customer's name when that customer has
  exactly one server here. A customer with several servers → the list on **stderr**, exit
  `1` (`client has` too). A local name always wins, so everything that worked keeps its
  meaning; only names that used to be "not found" can now be found. Output (`client list`,
  `client list --ids`, `client name`) is always the **local** name.
- **`client list` stays one server per line.** Customers are never listed there.
- **New client keys**, written by the sync for team clients: `team_name` (the last team
  name seen) and `customer` (the customer's id). `client get <name> team_name` answers
  empty + exit 0 for a private client. The existing keys keep their meaning;
  `cloud_folder` is the customer's Drive folder, present on every one of its servers.
- **Local names can change by themselves:** a client nobody renamed here follows the
  team's renames. Consumers must key their data by `id` (wpsite does).
- **`client rename`** refuses a name the team uses for another client or customer;
  `client rename <name> --reset` returns to the team's name.
- A mandos without `--servers` (≤ 0.5.1) ignores the flag and prints bare names with
  exit 0. Consumers drop lines that don't have six columns.

### `team` (0.4.0)

| Command | stdout on success | Exit codes | Consumer |
|---|---|---|---|
| `team list --ids` | `id<TAB>name` per line of the TEAM file (entries without id left out) | `0`; no team file configured / unreachable → `1` | wpsite `forget` (warns when the team still has the client) |

All other `team` subcommands (`assign-ids`, `add`, `set`, `unset`, `rename`, `remove`,
`customer …`, `migrate-customers`, `list --json`) and `mandos customer …` aren't consumed by wpsite.

### `cloud`

| Command | stdout on success | Exit codes | Consumer |
|---|---|---|---|
| `cloud base` | the Drive projects root (`cloud_base`); **may be empty** | `0` (even when empty) | `config_cloud_base`, GUI `get_setup_status` |
| `cloud path <name>` | the client's Drive **project folder** (`<cloud_base>/<cloud_folder>`) | `0`; `1` if no `cloud_folder` / no cloud_base | mandos GUI (wpsite resolves its own dirs) |
| `cloud available <name>` | `available` / `unavailable` | `0` project folder exists / `1` not | mandos GUI |
| `cloud follow <name> <domain>` | nothing (a line on stderr) | `0` changed or already so; `1` the folder `<cloud_base>/<domain>` doesn't exist, the customer has several servers (they share one folder; an admin switches it), or the team file couldn't be written — **nothing changed** | none any more (wpsite 0.2.0 called it after a domain change) |

`cloud follow` (0.5.x, additive) sets `cloud_folder` and `domain` to `<domain>`; for a
team client in the TEAM file (no admin switch needed), so the next import keeps it. On
exit 1 the caller may fall back to `client set` (local only) — but not for a customer with
several servers (wpsite doesn't call it then).

**After 0.6.0 (behaviour change, coordinated):** `cloud path`/`cloud available` no longer
fall back to `<cloud_base>/<domain>`: the Drive folder is only ever the one set by hand.
wpsite doesn't derive it from a backup's domain either, and doesn't follow domain changes.

**0.2.0 (breaking, coordinated):** `cloud path` used to print `<…>/100_Backup` — wpsite's
backup subfolder — and honoured a `cloud_dir` override and `MANDOS_CLOUD_SUBDIR`. Backups
are the tool's business, so mandos now answers only "where does this client live on the
Drive". The only consumer, the mandos GUI, was updated in the same change; wpsite never
called it.

`cloud base` returning **empty + exit 0** when unset is the "cloud sync off / not
configured yet" signal. Keep it. Do not make it error when unset.

### `config`

| Command | stdout on success | Exit codes | Consumer |
|---|---|---|---|
| `config get team-config` | resolved team-file path; **may be empty** | `0` | `_team_config_path`, GUI `get_setup_status` |
| `config get cloud-base` | resolved `cloud_base`; may be empty | `0` | (parity with `cloud base`) |
| `config get local` | local config path | `0` | (inspection) |
| `config get clients` / `mstudio-user` / `admin` | registry path / mStudio login / `yes` or empty | `0` (empty when unset) | mandos GUI (0.4.0, additive) |
| `config get identity` | your key for client servers (private key path); may be empty | `0` (empty when unset) | (0.5.x, additive — e.g. a tool that wants the same key) |
| `config init --team-config <p> [--cloud-base <p>]` | human confirmation | `0` ok | `wpsite setup` + wpsite.app first-run screen |

`config get team-config` and `cloud base` are how **wpsite.app's first-run setup screen**
decides whether the machine is onboarded (empty = not configured → show setup). Both must
stay empty-on-unset + exit 0.

`config init` is the write path both `wpsite setup` (CLI) and the wpsite.app setup screen
drive. Keep the flag names `--team-config` and `--cloud-base` and the "only overwrite the
flags you pass" merge behavior. (0.4.0 adds `--mstudio-user` and `--admin yes|no`.)

### 0.4.0: the registry is local (breaking, coordinated with wpsite 0.2.0)

- **Where clients live:** every `client` read and write uses the LOCAL registry
  (`~/.config/mandos/clients.yml`, `MANDOS_CLIENTS`). The team file is only the source
  of `client import`; reads never depend on the Drive any more, and **writes no longer
  refuse when the Drive is unmounted** (that rule existed to keep the shared file
  authoritative). `config get team-config` keeps its output and exit semantics — it now
  means "the import source", and wpsite still derives its registry location from it.
- **Ids:** see `id` above; wpsite 0.2.0 reads `client list --ids` / `client get <n> id`
  and `team list --ids`, and its stub (`test/fixtures/mandos-stub`) implements them.
- Before the first import a configured machine has an empty registry: `client list`
  prints nothing (exit 0) plus a stderr hint.

---

## Explicitly NOT part of the contract (free to change)

- **The mandos GUI** (`mandos-gui/`, its bundle name/identifier, e.g. renaming to
  `mandos.app`). wpsite never references it. Rename/restructure freely — just give it a
  bundle identifier distinct from `com.beren.wpsite`.
- **Human-facing wording** of confirmation lines and usage/help text (anything not
  parsed: `Added client "x".`, `SSH key OK for …`, `usage()`, `helpTexts`). What IS
  guaranteed: every command and subcommand answers `-h`/`--help` (first argument) with
  its help on **stdout** and exit `0` — and only the FIRST argument counts, so a later
  `--help` is a literal value (`client set acme note --help`) and everything after
  `ssh <name>` goes to the server.
- **`--json` output shape** (wpsite parses the plain line-based output, not `--json`).
  `client list --json` became a list of objects with the access fields in 0.3.0 (it was
  a list of names); the mandos GUI uses only `client get --json`.
- **The `askpass` internal subcommand** (SSH_ASKPASS bridge; undocumented, not consumed).
- **`ssh <name> -- <cmd>`** exists but wpsite does **not** route through it (it runs its
  own SSH connection layer). Changing it won't affect wpsite today.
  Since 0.3.0 it leaves the shared connection open (ControlPersist, per-user socket dir)
  instead of closing it on exit, and runs with `BatchMode=yes` when stdin isn't a
  terminal.
- **Your key for client servers** (0.5.x, additive): `key list|show|use|unset`,
  `client keys <name>`, `client remove-key <name> <key>`. With a key chosen (config
  `identity`), every mandos connection uses only it and `client setup-key` / `client
  add` install it when no `--identity` is given (an explicit `--identity` still wins, so
  the pinned `setup-key <name> --identity <key>` behaves as before). Without a choice and
  without a terminal nothing changes except a stderr hint.
- **`server scan` and `cloud folders`** (0.5.x) serve the GUI's *Neuer Kunde*; their
  `--json` shape and wording are free to change.
- **The agent-facing commands added in 0.3.0** — `wp`, `client find`, `mux status|close`,
  `help agents` — are additive and not consumed by wpsite. Agents rely on them (see
  `mandos help agents`), so change them deliberately, but they aren't frozen here.
  `client find` prints names one per line and exits 1 on no match.
- **Hints on stderr** (`→ mandos client setup-key <name>`, "not set up on this machine —
  run: mandos config init …") — wording is free; they never touch stdout or exit codes.
- **Internal implementation, config file layout, `version` string, added NEW commands or
  NEW optional flags** (additive changes are safe). `mandos version` may print an
  "update available" line on **stderr** (daily GitHub check; `MANDOS_NO_UPDATE_CHECK=1`
  turns it off) — stdout stays `mandos <version>`.

---

## How to check you haven't broken it

`cmd/mandos/cli_test.go` runs the real CLI (the test binary re-executes itself as
`mandos`) against a throwaway config and pins the surface above: help on every command,
"empty + exit 0" for unset values, exit 1 + stderr for unknown clients, stdout/stderr
discipline, comment-preserving writes, `cloud path` = project folder, and `client add`
accepting access fields only. `make test` runs it.

From the wpsite repo, its test suite pins this same interface via a stub
(`test/fixtures/mandos-stub`) that must stay in sync with these adapters — so wpsite's
`bats test/` is effectively a contract test for the shape above. The exact call sites:

- wpsite CLI adapters: `~/git/wpsite/lib/common.sh` (grep `MANDOS_BIN`).
- wpsite GUI: `~/git/wpsite/wpsite-gui/src-tauri/src/lib.rs` (grep `mandos`).

Quick manual smoke (should all behave as tabled above):

```sh
mandos client list                       # names, one per line, exit 0
mandos client has <name>; echo $?        # 0 or 1
mandos client get <name> cloud_folder    # value or empty, exit 0
mandos cloud base                         # path or empty, exit 0
mandos config get team-config             # path or empty, exit 0
```
