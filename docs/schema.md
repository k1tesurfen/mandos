# Config schema

mandos uses three YAML files (since 0.4.0).

| File | Where | Who writes it | What |
|---|---|---|---|
| local settings | `~/.config/mandos/mandos.yml` (`MANDOS_CONFIG`) | `mandos config init`, the GUI | machine settings |
| **client registry** | `~/.config/mandos/clients.yml` (`MANDOS_CLIENTS`) | `mandos client …`, the GUI | **your** clients — authoritative |
| team file | on Google Drive (`team_config`, `MANDOS_TEAM_CONFIG`) | admins: `mandos team …` | the shared list everyone imports from |

## Local settings

```yaml
team_config:  /path/on/Drive/01_Global/mandos/mandos.team.yml   # import source
cloud_base:   /path/on/Drive/LIVE_WEB                           # Drive projects root
mstudio_user: vorname@agentur.de                                # your mStudio login
admin: true                                                     # may change the team file
identity:     ~/.ssh/agentur_ed25519                            # your ONE key for client servers
```

- **`team_config`** — the team file on your mounted Drive. Read by `mandos client
  import`; written only by `mandos team …`. Per-user path (every Drive mount differs).
  `mandos config get team-config` prints it (wpsite derives its own registry's location
  from it, and wpsite.app's first-run screen checks it).
- **`cloud_base`** — the parent of every client's project folder.
- **`mstudio_user`** — your mittwald mStudio login: the per-user prefix of every mStudio
  SSH target. Without it, import skips mStudio sites.
- **`identity`** — your key for client servers (a private key path; its `.pub` must sit
  next to it). When set, mandos installs only this key and logs in only with it
  (`-i … -o IdentitiesOnly=yes` on every connection); unset = ssh's default keys / agent.
  `mandos key use <name>` writes it (the CLI and GUI ask once when you have several keys
  and none is chosen); `mandos key show` / `config get identity` print it;
  `MANDOS_IDENTITY` overrides it.
- **`admin`** — unlocks `mandos team …` (and the GUI's team view). A guard against
  accidents; the Drive's permissions are the real access control.

## Client registry (local, authoritative)

```yaml
clients:
  <name>:                      # YOUR name for it — a DNS label, renamable (client rename)
    id: 3f2a9c1e-…             # immutable UUID; minted on add, or the team's on import
    origin: team               # team = linked to the team file by id; absent/local = yours
    team_name: example-2026    # team clients: the last team name seen (written by the sync)
    customer: 7c1e0b2d-…       # team clients: the customer's id
    ssh: user@host             # REQUIRED to connect
    port: "2222"               # optional — ONLY when the SSH port isn't 22
    wp_root: /abs/path         # absent = not a WordPress client (wpsite skips it)
    domain: example.com        # optional — production domain (never decides the Drive folder)
    cloud_folder: example.de   # optional — Drive project-folder NAME under cloud_base
customers:                     # the team's customers, by id (written by the sync)
  7c1e0b2d-…:
    team_name: example
    cloud_folder: example.de
    name: Beispiel AG          # only if you chose a name: display text, yours alone
ignored_team_ids:              # team clients you removed — import skips them
  - 8b1d0f3a-…
```

Access fields only — tool settings live in each tool's own registry, keyed by `id`.
Unknown keys and comments are preserved on edit. Entries from before 0.4.0 get an `id`
the first time one is needed. mStudio targets contain two `@`
(`<login>@<app>@ssh.<cluster>.project.host`); ssh splits on the last one.

**Names.** `<name>` = `team_name`: you never renamed it, so it follows the team's renames.
Different: your own name, it stays (`client rename <name> --reset` undoes it). A client
without `team_name` (from before this version) with another name than the team's counts as
renamed by you. Every command accepts your name, the team's name, and a customer's name
when the customer has exactly one server — looked up in this order. Conflicts:

| Situation | Result |
|---|---|
| the team now uses your personal name for another server or customer | your client returns to its team name, with a notice |
| the team renames a client to the name of one of your private clients | the private one keeps it, the team's is called `<name>-team`, with a notice |
| … to the name of a client the team has removed, but you still have | the removed one is called `<name>-old`, with a notice |
| several renames at once (even swapped names) | applied together, in one write |

Notices are kept in `.team-notices` next to the registry until a terminal or the app shows
them.

## Team file (shared on Google Drive — import source)

```yaml
customers:
  example:                     # the customer's name: one entry in the app's sidebar
    id: 7c1e0b2d-…
    cloud_folder: example.de   # the Drive project folder of ALL its servers
clients:                       # = servers
  <name>:                      # the team's name (default local name on import)
    id: 3f2a9c1e-…             # REQUIRED for import (mandos team assign-ids)
    customer: 7c1e0b2d-…       # optional — without it the client stands for itself
    ssh: account@host          # agenturserver: one shared account per client …
    mstudio: a-xxxx@ssh.cluster.project.host   # … OR mStudio: without the login
    port: "2222"               # optional, never with mstudio
    wp_root: /abs/path
    domain: example.com
    cloud_folder: example.de
```

**Never edit the team file by hand** — only through `mandos team …` or the app (admins).
mandos puts a "Managed by mandos" header on it with its first write.

**Customers.** A customer has one or more servers and one Drive folder. mandos writes the
folder to the customer and, as a copy, to each of its servers in the same write — mandos
0.5.1 and older only read the copy. `domain` stays per server. A customer may have the same
name as one of its own servers, never as another customer's. Server names should be neutral
(`example-2026`): going live is a DNS change, nothing here changes. `mandos team
migrate-customers` gives every existing client a customer of its own name; the id is what
links everything, so nothing else changes.

Exactly one of `ssh` / `mstudio`. `mandos team …` refuses any write that would break
that, and any key outside these.

### People (who may reach which agenturserver account)

```yaml
people:                        # admins only: mandos team person … / GUI "Personen & Schlüssel"
  anna:                        # lowercase; ends up in the key's comment as mandos:anna
    keys:                      # public keys, pasted by an admin (never read from machines)
      - ssh-ed25519 AAAA… anna@macbook
    access: all                # every agenturserver client, also future ones …
  bob:
    keys: [ssh-ed25519 AAAA… bob@mac]
    access:                    # … or exactly these client ids
      - 3f2a9c1e-…
  carla:
    keys: [ssh-ed25519 AAAA… carla@mac]
    access:                    # … or whole customers (also their future servers) + servers
      customers: [7c1e0b2d-…]
      servers: [3f2a9c1e-…]
```

The last form is written only when a customer is selected. mandos 0.5.1 reports it as a
problem and refuses `team keys apply` — on purpose: a customer id in the plain list would
look like an unknown server to it, and it would remove that person's keys.

Import never reads this section. `mandos team keys plan` reads every agenturserver
account's `~/.ssh/authorized_keys` with the admin's own key; `team keys apply` writes it:
missing keys are appended as `<type> <key> mandos:<person>`; only lines with that marker
are ever removed (and never the admin's own keys); every other line stays byte for byte.
A plain line that already holds a wanted key gets the marker (so it can be revoked).
Each write keeps `authorized_keys.mandos-backup`, refuses if the file changed since it
was read, and is followed by a fresh login test — on failure the backup is restored.
mStudio entries (also an mStudio target typed into `ssh:`) are never touched.

### Import rules (`mandos client import`)

Matched by `id`, never by name.

| Situation | Result |
|---|---|
| id not local yet, name free | created under the team's name, `origin: team` |
| id linked locally (any local name) | fields the team SETS overwrite yours; fields it leaves out stay — except `port`: it goes with the target, so a port the team doesn't have is removed |
| id in `ignored_team_ids` | skipped (`--include-ignored` brings it back) |
| name taken by an unrelated local client | asked: link yours (`--link <id>`) or another name (`--as <id>=<name>`); no terminal → `<name>-team` |
| linked locally, gone from the team | asked: remove here too? (`--drop <name>`); no terminal → kept |
| mStudio entry, no `mstudio_user` | asked once on a terminal; else skipped |
| entry without id / broken | reported, skipped |

The team file is never written by import. Afterwards every imported server is probed:
`key missing` → `mandos client setup-key --all`; `mStudio refused` → your key isn't in
your mStudio profile.

### Project folder resolution

`mandos cloud path <name>` prints the client's **project folder**:

`<cloud_base>/<cloud_folder>`. The folder is always set by hand — never derived from the
domain, which can move to another server or be a staging address.

It errors if `cloud_folder` isn't set, or `cloud_base` is unset. `mandos cloud available
<name>` exits 0 only when that folder exists. mandos **never creates** a project folder
(it's the site's shared working folder, made by humans) and knows nothing about what
tools keep inside it — wpsite, for example, resolves its own `100_Backup` subfolder.
