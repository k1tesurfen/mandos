# mandos

## Installieren

macOS mit Apple Silicon (M1 oder neuer). Im Terminal:

```sh
curl -fsSL https://github.com/k1tesurfen/mandos/releases/latest/download/install.sh | bash
```

Installiert **mandos.app** nach `/Programme` und den Befehl `mandos` nach
`/usr/local/bin`. Danach in der App unter *Konfiguration* die Team-Datei, Google Drive und
deinen mStudio-Login eintragen, dann *Vom Team importieren* →
*Schlüssel überall installieren*. Updates bietet die App selbst an.
([Neueste Version](https://github.com/k1tesurfen/mandos/releases/latest) ·
[DMG direkt](https://github.com/k1tesurfen/mandos/releases/latest/download/mandos.dmg) —
die App ist nicht von Apple signiert; beim DMG fragt macOS deshalb einmal unter
*Systemeinstellungen → Datenschutz & Sicherheit → Trotzdem öffnen* nach, und der Befehl
`mandos` fehlt dann noch. Der Einzeiler oben vermeidet beides.)

---

Internal **keyholder** — the shared foundation our tools build on. Named for the Vala
who keeps the records: Mandos knows **who our clients are**, **how to reach their
servers** (SSH target + your key), and **where each client lives** (the site's path on
the server, the project folder on Google Drive) — so tools like `wpsite` and `aule`
don't each reimplement access.

**Access only.** mandos knows nothing about WordPress updates, backups or maintenance;
each tool keeps its own settings in its own registry (wpsite:
`…/01_Global/wpsite/wpsite.team.yml`, next to mandos's). The two registries share only
the client ID.

> **Internal only.** The Go module path is the bare name `mandos` (not a URL), so it
> is never fetched by `go get`, never sent to `proxy.golang.org` / `sum.golang.org`,
> and can't be indexed by `pkg.go.dev`. It's a locally-built CLI; tools shell out to it.

**Used by `wpsite`** for access: it reads `ssh`, `wp_root` and `cloud_folder` per client
and `cloud base`, and keys its own data by the client's `id` (`client list --ids`), while
keeping its own SSH *connection* multiplexing for backups/apply.
SSH keys are installed with `mandos client setup-key` (wpsite never does it). A machine
is configured once with `mandos config init` (below).

## What it does

- **Client registry** — every colleague's OWN `clients:` map
  (`~/.config/mandos/clients.yml`) with ACCESS fields only (`ssh`, `port`, `wp_root`,
  `cloud_folder`, `domain`), edited comment-preservingly (like `yq -i`). Each client has
  an immutable **id** (UUID); names are local and renamable.
- **Customers** — a customer has one or more servers (the running site, a relaunch on
  another host, a Nextcloud) and one Drive folder. Each server is a client of its own:
  `mandos ssh ksk-2026`. `mandos ssh ksk` works while the customer has exactly one.
- **Team import** — the team file on Google Drive (`mandos.team.yml`) is the shared list
  everyone imports from (`mandos client import`, re-runnable, matched by id). Agenturserver
  sites carry their shared account (`ssh:`); mittwald **mStudio** sites carry only the
  per-site part (`mstudio: <app>@ssh.<cluster>.project.host`) and each colleague's own
  mStudio login is put in front. Only admins change the team file (`mandos team …`).
- **SSH access** — multiplexed connections to client servers (one auth, reused) and
  key onboarding (probe → `ssh-copy-id` → manual `authorized_keys` fallback on macOS).
- **Google Drive** — resolve each client's project folder and check it's reachable
  (never creating it). What tools store inside is their business.

## Setup (a new colleague)

```sh
mandos config init \
  --team-config "/…/GoogleDrive/…/01_Global/mandos/mandos.team.yml" \
  --cloud-base  "/…/GoogleDrive/…/LIVE_WEB" \
  --mstudio-user vorname@agentur.de      # your mStudio login (keys: mStudio profile)
mandos client import                     # the team's clients → your registry, tested
mandos key list                          # your SSH keys; * = your key for client servers
mandos key use agentur_ed25519           # choose the ONE key mandos installs + logs in with
mandos client setup-key --all            # your key onto every agenturserver lacking it
```

**Your key for client servers.** You may have several SSH keys (GitHub, deploy, private,
an old RSA); exactly one belongs on client servers. Once chosen (`mandos key use`, or the
one-time question in the wizard / the GUI when you have several and none is chosen),
mandos installs only that key and every mandos connection — `ssh`, `wp`, scans, key
installs — offers only that key (`IdentitiesOnly`). `mandos client keys <name>` shows
whether it works there and which of your OTHER keys still get in; `mandos client
remove-key <name> <key>` takes one of those off (only once your key works, never a line
the team placed, with a backup and a re-login check). wpsite runs its own SSH and isn't
pinned to this key.

From then on your connections are yours: `client add/edit/rename/remove` change only
your `clients.yml`. Re-run `mandos client import` whenever the team file changed — it
adds new sites, updates the fields the team sets (the port always follows the team's target), asks about sites the team dropped and
never brings back a client you removed (`--include-ignored` does).

Names: you may rename clients and customers for yourself (`mandos client rename`, `mandos
customer rename`); the team's name keeps working in every command. A client you never
renamed follows the team's renames. If the team starts using one of your own names for
something else, yours goes back to the team's name, with a notice.

Everything keeps itself in sync: the app whenever it starts, comes back to the front or
you press reload next to *Kunden*; the command line before every command that reads
clients (`client list/get/find/has`, `ssh`, `wp`, `cloud path` …) — silently, cheaply
(skipped when nothing changed) and never failing a command. Both apply only what needs
no decision (`mandos client import --auto`: new team clients, changed team fields); name
clashes and clients the team dropped still wait in *Vom Team importieren*.
`MANDOS_NO_SYNC=1` switches the command-line sync off.

A team client's access fields (SSH target, port, WordPress path, domain, Drive folder)
belong to the team file: colleagues see them read-only; admins edit them right on the
client's page, which writes the team file (one checked `mandos team edit`) and pulls the
change in at once. Only the names are per person. Clients that
exist only on your Mac stay fully editable.

See `mandos.yml.example` (local) and `mandos.team.yml.example` (team). Full schema in
[`docs/schema.md`](docs/schema.md).

### Admins: the team file

`admin: true` (`mandos config init --admin yes`) unlocks `mandos team …` and the GUI's
*Team-Datei* view:

```sh
mandos team assign-ids                   # once: give every entry an id (import needs it)
mandos team add shop --mstudio a-yyw56w@ssh.lashorst.project.host --wp-root /html/shop
mandos team add acme --ssh acme@agentur.example --wp-root /html/wordpress
mandos team add --from-local myclient    # publish one of your clients under its id
mandos team edit acme --mstudio a-x@ssh.lashorst.project.host   # several fields, one write;
                                         # switches agenturserver ↔ mStudio, keeps the id
mandos team set|unset|rename|remove …    # every write re-checks the file didn't change

mandos team migrate-customers            # once: a customer for every client (dry run; --apply)
mandos team add ksk-2026 --customer ksk --ssh k@new.example --no-wordpress   # a second server
mandos team customer list                # customers, Drive folders, servers
```

Name servers neutrally (`ksk-2026`, not `ksk-live`): going live is a DNS change, nothing in
mandos changes with it. Customers and several servers don't need an update from colleagues —
mandos 0.5.1 shows every server as a client of its own. **Admins** must all be on the new
version before the migration.

In the GUI, *Neuer Kunde* needs only a name and the SSH login: the client is in the team
file at once, and mandos finds the rest itself (`mandos server scan <login>`: port,
your key — the server password once —, the WordPress install, the live domain, the Drive
project folder). Anything ambiguous (several sites, several folders) is asked on the
client's page. *Server hinzufügen* on a customer's page does the same for another server; its
Drive folder is the customer's. The GUI's *Team-Datei* also has the migration (*Auf Kunden
umstellen*: preview, then run).

**Personen & Schlüssel (keys for colleagues, no passwords):** colleagues send you their
public key (`~/.ssh/id_ed25519.pub`); you paste it in the GUI's *Personen & Schlüssel*
view and tick whole customers or single servers — saving puts the keys on the servers right away. On the
CLI: `mandos team person add anna "<key>"`, `mandos team person access anna --all` /
`… --customer ksk acme` (all of ksk's servers, also future ones, plus acme), then `mandos team keys plan` and `mandos team keys apply`. mandos logs in with YOUR key,
adds/removes only the keys it placed (comment `mandos:<name>`), never yours, keeps a
backup on each server and restores it if your own login fails afterwards.

## Build from source / release

```sh
make install            # dev: builds the CLI into /usr/local/bin/mandos (replaces the
                        # installer's link into mandos.app — reinstall to undo)
scripts/release.sh      # build + sign + draft GitHub release (--publish: go live)
```

`release.sh` needs Go, Node, Rust, `gh` and the update key `~/.tauri/mandos.key`
(+ `.password`) — **back it up**: installed apps only accept updates signed with it.

## Usage

```sh
mandos client list [--json] [--ids]
mandos client import [--dry-run]       # bring in the team's clients (see Setup)
mandos client get acme                 # all fields
mandos client get acme ssh             # one field  -> ubuntu@acme-industrial.com
mandos client add acme                 # guided wizard (see below)
mandos client edit acme                # the same, with the current values as defaults
mandos client setup-key acme           # (re)install your SSH key on the server
mandos client setup-key --all          # … on every server that doesn't know it yet
mandos client keys acme                # your key there? which other keys of yours get in?
mandos client remove-key acme id_rsa   # take one of your other keys off that server
mandos client rename acme acme-shop    # the id (and every tool's data) stays; undo: --reset
mandos customer list                   # customers with their servers
mandos customer rename ksk "Sparkasse" # your own name for a customer
mandos client remove acme

mandos client find acme.com           # client ID(s) for a domain / name / ssh target
mandos ssh acme -- uptime              # run a command on the client's server
mandos wp acme -- option get blogname  # WP-CLI in the client's wp_root
mandos mux status acme                 # is a shared connection open? (mux close [acme])
mandos cloud path acme                 # -> …/LIVE_WEB/acme.com (the project folder)
mandos cloud available acme            # exit 0 if that folder exists, else 1
mandos config path
mandos help client add                 # every command also takes -h / --help
```

### The add / edit wizard

On a terminal, `mandos client add <name>` (or just `mandos client add`) asks step by
step instead of taking a long flag command:

1. **SSH user + host** — paste `user@host`, `user@host:2222` or a whole `ssh -p 2222
   user@host` command: it's split for you, and stray carriage returns, spaces and quotes
   from the paste are cleaned away.
2. **Connection check** — port 22 first; only if nothing answers does it ask for the
   port (stored only when it isn't 22).
3. **Key** — your key for client servers. With several keys in `~/.ssh` and none chosen
   yet, it asks once which one is yours (only keys with both halves are offered; one an
   admin stored in the team file is pre-selected) and remembers it (`mandos key use`).
   It's installed right away — the server may ask for its password once — because the
   next step needs key login.
4. **WordPress?** — yes: the server is searched for WordPress installs (several sites
   can share a host) and you pick one, each shown with path, WP version and URL; likely
   copies (staging clones, backup/old folders) are marked `(copy?)`. No: the client has
   no `wp_root`, and wpsite won't manage it.
5. **Live domain** — pre-filled from the chosen install's URL.
6. **Drive project folder** — picked from the folders that exist under `cloud_base`.
7. **Summary + confirm** — nothing is written to the registry before this; then a final
   connection test.

`mandos client edit <name>` walks the same steps with the current values as defaults
(Enter keeps, `-` clears). With flags (`--ssh … --wp-root …` / `--no-wordpress`), `add`
never prompts — that's what scripts and the GUI use.

### Password prompts (terminal or GUI)

`client add` / `client setup-key` may need a server password (for `ssh-copy-id`) or a
passphrase (when generating your first local key). mandos wires up OpenSSH's
`SSH_ASKPASS` so this works whether it's run from a terminal or a GUI:

- **From a terminal** — ssh prompts on the terminal as usual (unchanged).
- **Without a terminal on stdin** (launched by the mandos/wpsite GUI, or by an agent
  such as Claude Code) — mandos points `SSH_ASKPASS` at itself (`mandos askpass`, an
  internal subcommand) which pops a **native macOS password dialog**, and sets
  `SSH_ASKPASS_REQUIRE=force`: an agent's process may still have a controlling terminal
  that ssh would otherwise open and silently wait on. The secret goes straight to ssh and
  is never logged. If nobody answers within **2 minutes**, mandos gives up (exit 1, "run
  it yourself in a terminal") instead of hanging.

If the key already authenticates, mandos probes that first (`BatchMode=yes`) and skips
the prompt entirely.

Designed to be scripted: plain output by default, `--json` where it helps, and clean
exit codes. Example (Bash):

```sh
target="$(mandos client get acme ssh)"
if mandos cloud available acme; then
  project="$(mandos cloud path acme)"   # the tool decides what goes inside
  # …
fi
```

### SSH connections: shared, and never prompting without a terminal

`mandos ssh` and `mandos wp` share one SSH connection per server (ControlMaster, sockets
in `/tmp/mandos-ssh-<uid>/`, 0700). It stays open **~2 minutes** after the last command,
so a series of calls — typical for an agent, which starts a new process per command —
authenticates once (≈0.5 s) and every further call takes a few ms. `mandos mux close
[<name>]` closes it early; that's never required.

Without a terminal on stdin, `ssh`/`wp` run with `BatchMode=yes` (and accept a
first-seen host key, like onboarding does): a key whose passphrase isn't in the agent
fails at once instead of hanging, with a hint on stderr (`→ mandos client setup-key
<name>`, `ssh-add --apple-use-keychain …`). A **changed** host key is never accepted.
`MANDOS_BATCH=1|0` forces the mode either way.

### For AI agents (Claude Code & co.)

`mandos help agents` is the usage guide for agents that *use* mandos (this README and
`CLAUDE.md` are for working *on* it): `client find <domain>` → `client get` →
`mandos wp <client> -- …` / `mandos ssh <client> -- …`, and what needs a person
(`client add/edit` wizards, `setup-key`). Put this in each colleague's
`~/.claude/CLAUDE.md`:

```md
## Client servers
Access to client servers only via `mandos` — run `mandos help agents` before the first use.
Never guess SSH addresses; never run `mandos client add/edit/setup-key` yourself.
```

The snippet is deliberately tiny: it only has to say that mandos exists plus the two
rules that must hold from the first message on. Everything else comes from `mandos help
agents`, which ships with the binary and so always matches the installed version. (No
separate agent skill: a skill only loads when its description matches the request, and
"update the plugins on muster-gmbh.de" doesn't mention mandos.)

## GUI

A desktop front-end lives in [`mandos-gui/`](mandos-gui/) (Tauri + React/TS, same style
as the wpsite GUI) for browsing/editing clients, importing from the team, installing SSH keys,
the admins' team-file view and configuring the machine — all by shelling out to this CLI. See its [README](mandos-gui/README.md).

## Layout

```
config/   local settings, client registry + team file paths
client/   the local client registry (ids, names, customers, tombstones), comment-preserving
team/     the team file: import planning (plan.go), customers, the admin's safe writes
remote/   multiplexed SSH + key onboarding
drive/    Google Drive project-folder resolution + availability
cmd/mandos/  the CLI
mandos-gui/  Tauri + React desktop front-end (shells out to the CLI)
```

## Env overrides

`MANDOS_CONFIG`, `MANDOS_CLIENTS`, `MANDOS_TEAM_CONFIG`, `MANDOS_CLOUD_BASE`;
`MANDOS_NO_UPDATE_CHECK=1` (`mandos version` skips its daily GitHub check); `MANDOS_BATCH` (`1`/`0`:
force the no-prompt SSH mode on/off), `MANDOS_MUX_DIR` (the control-socket directory —
keep it short, macOS caps socket paths at 104 bytes).
