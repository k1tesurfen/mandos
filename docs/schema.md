# Config schema

Mandos uses two YAML files.

## Local config (per-user, per-machine)

`~/.config/mandos/mandos.yml` (override with `MANDOS_CONFIG`). Machine-specific only.

```yaml
team_config: /path/on/Drive/mandos/mandos.team.yml   # shared client registry (below)
cloud_base:  /path/on/Drive/LIVE_WEB             # Google Drive projects root
```

- **`team_config`** — path to the shared clients file on your mounted Drive. Per-user,
  because every Drive mount path differs. Omit to run solo (clients then live in this
  file under a `clients:` key).
- **`cloud_base`** — the Drive projects root: parent of every client's project folder.
  Omit if you don't use the Drive.

## Team config (shared on Google Drive — the source of truth)

Holds only the `clients:` map. Never put machine-specific paths here.

**mandos is the keyholder — ACCESS data only.** A client entry says how to reach the
server and where the client lives, nothing about WordPress or maintenance. Tool-specific
settings (e.g. wpsite's hold lists, deactivate lists, login path, backup temp dir) live
in each tool's OWN registry — for wpsite that's `…/01_Global/wpsite/wpsite.team.yml`,
next to this file. mandos must stay usable without any WordPress context.

```yaml
clients:
  <name>:
    ssh: user@host            # REQUIRED — SSH target for the production server
    port: "2222"              # optional — ONLY when the SSH port isn't 22
    wp_root: /abs/path        # where the WordPress install lives on that server;
                              # ABSENT = not a WordPress client (tools like wpsite skip it)
    domain: example.com       # optional — production domain (derives the Drive folder)
    cloud_folder: example.de  # optional — PORTABLE Drive project-folder NAME under cloud_base
    # mandos preserves unknown keys and comments on edit, but do NOT add tool/WordPress
    # settings here — put them in the tool's own registry.
```

`<name>` must be a DNS label: lowercase letters, digits and hyphens, not starting or
ending with a hyphen.

### Client-file resolution

| team_config set? | team file present? | reads use | writes use |
|---|---|---|---|
| no  | —       | local file      | local file |
| yes | yes     | team file       | team file  |
| yes | no      | error (degrade) | error (refuse) |

Team is authoritative — clients are never redefined locally, so there is no merge or
precedence logic. A configured-but-missing team file (Drive unmounted) makes reads
error and **writes refuse**, so a client is never silently written where the team
can't see it.

### Project folder resolution

`mandos cloud path <name>` prints the client's **project folder**:

1. `<cloud_base>/<cloud_folder>`
2. `<cloud_base>/<domain>`

It errors if neither field is set, or `cloud_base` is unset. `mandos cloud available
<name>` exits 0 only when that folder exists. mandos **never creates** a project folder
(it's the site's shared working folder, made by humans) and knows nothing about what
tools keep inside it — wpsite, for example, resolves its own `100_Backup` subfolder.
