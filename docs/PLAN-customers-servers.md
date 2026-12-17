# Plan: customers with several servers (mandos + wpsite)

Status: **DRAFT**, open choices decided 2026-12-17. Nothing is built yet.

## Why

A customer can have more than one server: the running site, a relaunch on another host
built in parallel for 2–6 months, a Nextcloud. Today one mandos client is one server, and
the Drive has one project folder per customer.

Two clients pointing at the same Drive folder is **not** a workaround. mandos allows it,
but wpsite would mix both sites in `100_Backup`: sync downloads each site's backups into
the other, retention ("newest 5") deletes across both, `build` may pick the wrong site,
and each WP Staging backup replaces the other's.

**Until this plan is rolled out: never give two clients the same Drive folder.**

## The model

```
Customer  ksk                  one Drive folder, one entry in the app's sidebar
 ├─ Server  ksk-2022           own SSH target, authorized_keys, wp_root, backups
 ├─ Server  ksk-2026
 └─ Server  ksk-nextcloud      no wp_root: keys and SSH only, wpsite ignores it
```

- A **server** is what a client entry is today. Its name is what you type:
  `mandos ssh ksk-2026`, `wpsite backup ksk-2026`.
- A **customer** groups servers and owns the Drive project folder.
- Both have a UUID that never changes. Names are labels on top of it.
- **Going live changes nothing here.** It is a DNS change: SSH target, UUID, name and
  backup folder stay. So names should not describe a role (`-live`, `-relaunch`), because
  that becomes wrong on the day of the switch. Use a year or the host.

## Decisions

| # | Topic | Decision |
|---|---|---|
| 1 | Structure | Customer → servers. Only admins add customers and servers to the team file. |
| 2 | Team file | Servers stay flat under `clients:`; each gets `customer: <uuid>`. New section `customers:`. Existing commands and the CLI contract keep working. |
| 3 | Drive folder | `cloud_folder` moves to the customer. `client get <server> cloud_folder` still answers it. `domain` stays per server. |
| 4 | Server names | Neutral (`ksk-2026`). The app suggests `<customer>-<year>`. |
| 5 | Personal names | Everyone may rename customers and servers for themselves. The original is shown small next to it. |
| 6 | Not renamed = follows | Admin renames reach everyone who has not chosen an own name. |
| 7 | Original name always works | In every mandos and wpsite command, on every Mac. |
| 8 | Shared things use the original name | Backup folders, team file, key management. |
| 9 | Plain customer name | `mandos ssh ksk` works if ksk has exactly one server. Otherwise: list the servers, exit 1. Never guess. |
| 10 | Keys | One key per person, as today. Access per customer (including future servers) or per server. |
| 11 | Backups | `<project>/100_Backup/<server name>/`, each server with its own newest 5 and its own `wp-staging/`. |
| 12 | Existing backups | Moved once, by one admin, with a wpsite command. |
| 13 | Replica address | `<server name>.test`, so two servers of one customer can run side by side. |
| 14 | Old server ends | Admin removes it from the team file. Its backups stay in the Drive as an archive. |

## Data model

### Team file

```yaml
customers:
  ksk:
    id: 7c1e…
    cloud_folder: ksk.de
clients:                       # = servers
  ksk-2022:
    id: 3f2a…                  # existing ids stay
    customer: 7c1e…
    ssh: p1234@old-host.example
    wp_root: /…
    domain: ksk.de
  ksk-2026:
    id: 91bc…
    customer: 7c1e…
    ssh: p9876@new-host.example
    wp_root: /…
people:
  anna:
    access: all                # unchanged
  bob:
    access: [3f2a…]            # unchanged: single servers
  carla:
    access:                    # new form, written only when a customer is selected
      customers: [7c1e…]
      servers: [91bc…]
```

The mapping form of `access` is deliberate. An outdated mandos reports it as a problem and
refuses `team keys apply`. A customer id inside today's list would look like an unknown
server to it, and it would **remove** that person's keys.

Names: a customer may share its name with one of its **own** servers (today's `ksk`), never
with another customer's server.

### Local registry (`clients.yml`)

Each team server additionally stores `team_name` (the last team name seen) and `customer`.
A local `customers:` section stores id, team name, Drive folder and the personal name.

- Local name = `team_name`: not renamed, follows the team.
- Local name ≠ `team_name`: personal, stays.
- First sync after the update: any name that differs from the team's counts as personal.

Personal **server** names follow today's rule (lowercase letters, digits, hyphens).
Personal **customer** names are display text only, so "Sparkasse" is fine.

### wpsite registry (`wpsite.team.yml`)

Per server: `backup_folder: ksk-2022` and `backup_moved: <timestamp>`.

- No `backup_folder` = the old location, directly in `100_Backup`.
- wpsite never derives the folder from a name at runtime. A rename alone can therefore
  never point it at a different folder.

## Name rules

Lookup order: local name → team name → customer name (decision 9).

- `client rename` refuses a name that is another team server's or customer's team name.
- An admin rename onto someone's personal name for a **different** server: the team name
  wins, the personal one returns to its team name, and the user gets a notice.
- All renames of one sync are applied together, so two servers can swap names.
- Only exception to decision 7: a private, local-only client already has that name. The
  local client keeps it, the team server is imported as `<name>-team` (as today), and
  mandos says so.
- `mandos client rename <name> --reset` returns to the team name.

## Phases

### Phase 1: wpsite

1. **Backup folder.** `client_cloud_dir` appends `backup_folder`. `cloud_available` must
   then check the *project* folder; it now checks the parent, which would be `100_Backup`.
   Backups and `wp-staging/` follow automatically. A `cloud_dir` override stays verbatim.
2. **New servers** get `backup_folder` when they are registered (first `test`/`backup`),
   but only once the shared registry says `settings.backup_layout: servers` (set by the
   first real move, see 4). Before that they use `100_Backup` directly, as today. The
   folder name is the team name from `mandos team list --ids`; local-only clients use their name.
3. **Guard.** If two servers resolve to the same backup folder, every command that writes,
   syncs or prunes in the Drive refuses and names both.
4. **`wpsite move-backups <server>|--all [--apply]`.** Dry run by default. Moves only
   timestamp folders and `wp-staging/`; anything else in `100_Backup` stays. Sets
   `backup_folder` last. `--all` also sets `settings.backup_layout: servers` (so does the
   first single move). Can be re-run after an interruption. After an admin rename, the
   same command renames the folder.
5. **Protection while Drive syncs a move.** Today, a known backup missing from the Drive
   means "deleted", and sync deletes the local copy. On another Mac the registry can arrive
   before the moved folders. For 24 h after `backup_moved`, a missing backup is neither
   deleted locally nor uploaded again; wpsite only reports it.
6. **Replica address** `<team name>.test`, multisite subsites `<sub>.<team name>.test`
   (`_ms_local_host` has this form already). `local_host` still wins. The address is
   **recorded at build**; replicas built earlier keep theirs until the next build.
7. **Container names** follow the local name today, so a renamed client needs a rebuild.
   With admin renames arriving by themselves, that would break built replicas without
   warning. The project name is recorded at build, and every command reads it from there.
8. **Names.** Commands translate the typed name to the local one first, so folder links and
   containers never depend on which name was typed. Output shows `sparkasse-web (ksk-2026)`,
   always before `apply`.
9. **Drive folder switch.** `_backup_track_domain` does nothing when the customer has more
   than one server. It prints a hint instead, and an admin changes the folder by hand.
   This also has to skip its local fallback (`client_set cloud_folder`).
10. `doctor` reports backups lying in `100_Backup` although their server has moved (written
    by an outdated wpsite).

### Phase 2: mandos CLI

1. Parse, write and validate `customers:`, `customer:` and the new `access` form.
2. `mandos team customer add|rename|remove|list`; `mandos team add … --customer <name>`.
   Removing a customer is refused while it has servers.
3. `mandos team migrate-customers`: one customer per existing entry (same name), moves
   `cloud_folder` up. Dry run by default. Entries without a customer keep working and are
   shown as a customer with one server.
4. Import/sync: `team_name`, following renames, name conflicts (see above). Still silent,
   never asks, never writes the team file.
5. Name lookup in every command that takes a client name.
6. Access per customer in `team person access` and `team keys`.
7. `cloud follow` changes nothing for a customer with several servers.
8. `docs/CLI-CONTRACT.md`, `docs/schema.md`, `help agents`, README. All additions:
   `client list` still prints one server per line, and existing keys keep their meaning.

### Phase 3: apps

- **mandos.app:** the sidebar lists customers; search also finds servers and original names.
  The customer page shows its servers, each with its target, your key, WordPress and people.
  "Server hinzufügen" reuses the *Neuer Kunde* flow (scan, key, WordPress search), with the
  Drive folder already known. Personal names are edited inline, original shown small.
  *Personen & Schlüssel*: tick a whole customer or single servers.
- **wpsite.app:** servers grouped by customer, original name shown small.
- **Migration buttons, admins only** (`admin: true`), shown until the step is done:
  - mandos.app: "Auf Kunden umstellen" = `team migrate-customers`.
  - wpsite.app: "Backups umziehen" = `move-backups`, for one customer or all. Available
    after the first step (wpsite reads the admin flag with `mandos config get admin`).
  - Two buttons because mandos knows nothing about backups. Each shows the dry run first,
    asks to confirm that everyone has updated, copies the shared file it changes, then
    runs and lists the result.
  - Customer functions ("Server hinzufügen", access per customer) appear only after the
    first step.

### Phase 4: rollout

The new versions work with the old data. Until an admin starts the migration, team file,
Drive folders and daily work stay as they are, also next to colleagues on the old version,
and new clients can be added as today. Only local things change earlier: replica addresses
(at the next build) and original names next to personal ones.

1. Release both. Everyone updates mandos and wpsite at their own pace.
2. Admin checks with the team that **everyone** has updated (the apps cannot know this).
3. Admin, mandos.app: "Auf Kunden umstellen".
4. Admin, wpsite.app: "Backups umziehen" for one customer. Check the Drive and a second
   Mac, then all.
5. Add the first second server.

If someone still runs an old wpsite after step 4, it drops its local copies and writes new
backups into `100_Backup` directly. The Drive copies are safe, `doctor` finds the stray
ones, and `move-backups` picks them up. With two servers, `meta.env` tells whose they are.

## Tests

- wpsite: two servers in one project folder never see, prune or build each other's backups;
  move (dry run, interrupted, repeated, foreign files); 24 h protection; guard; rename with
  a built replica; two replicas side by side; multisite addresses.
- mandos: old team file unchanged in behaviour; follow vs. personal name; swapped names;
  every conflict case; lookup order; ambiguous customer name; access per customer against
  the fake ssh; the released mandos refuses `keys apply` on the new `access` form.
- The contract tests (`cli_test.go`, wpsite's `mandos-stub`) are extended, not changed.

## Decided on review (2026-12-17)

1. All replica addresses change to the server name at their next build.
2. All existing backups are moved, not only those of customers with a second server.
3. A server marked "keine WordPress-Website" has no `wp_root`: access only, no backups.
4. Only admins add team servers. "Nur für dich" stays as it is.

## Out of scope

- Backups of non-WordPress servers.
- Detecting which server a domain currently points to ("live" badge). Possible later.
