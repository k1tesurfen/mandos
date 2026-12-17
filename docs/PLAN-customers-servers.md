# Plan: customers with several servers (mandos + wpsite)

Status: design agreed 2026-12-17, being implemented. Phases are ticked off below as they are
done.

## Start here (for the session that implements this)

**Answered by the user (2026-12-17):**

1. wpsite is installed on **one Mac only** (no second Mac either). The rollout and the
   backup move stay as planned.
2. There **are other mandos admins**. The user updates their mandos together with them,
   before the migration (Phase 4, step 1).

**Order:** Phase 1 in `~/git/wpsite`, then Phase 2 and 3, then stop. Phase 4 changes the
real team file and the real Drive: each step only when the user says so. Same for releases
and version bumps. Build and test against throwaway configs and folders only, never with
`--apply` on the real ones.

**Read before changing code:** both `CLAUDE.md` files, `docs/CLI-CONTRACT.md`,
`docs/schema.md`. Update both `CLAUDE.md` files and the READMEs along with the code.

**Starting state (2026-12-17):** both repos on `main`, clean. mandos 0.5.1: `make test`,
`make vet` pass. wpsite 0.2.0: `bats test/` 618 ok (about 3 minutes); also run
`shellcheck -x bin/wpsite lib/*.sh install.sh`. `/usr/local/bin/wpsite` runs the installed
app, so test changes with `bin/wpsite` from the repo. `wpsite-gui/src-tauri/resources/cli`
is a git-ignored copy of the CLI; don't edit it.

**Where things are in wpsite:**

| What | Where |
|---|---|
| Drive backup folder, availability check | `lib/common.sh`: `client_cloud_dir`, `cloud_available` |
| Sync, push, delete, manifest | `lib/cloud.sh`: `_cloud_sync_client`, `_cloud_push_one`, `_do_delete_backup` |
| Retention | `lib/cmd_prune.sh`: `_prune_candidates`; `lib/cmd_backup.sh`: `_backup_autoprune` |
| Drive folder follows the domain | `lib/cmd_backup.sh`: `_backup_track_domain` |
| WP Staging copy (keeps 1) | `lib/wpstaging.sh`: `_wpstg_cloud_dir`, `_wpstg_store` |
| Registration, registry writes | `lib/common.sh`: `wclient_register`, `wclient_set`, `_wkey` |
| Name → id, local folder links | `lib/common.sh`: `client_id`, `client_link` |
| Replica address | `lib/common.sh`: `client_local_host`; `lib/cmd_build_multisite.sh`: `_ms_local_host` |
| Container names `wp_<name>_app/_db`, project `wpsite_<name>` | build, proxy, php, lifecycle, db, inject, upgrade, status, forget, multisite (`grep -rn 'wp_\${\|wpsite_\${' lib`) |
| Model for a dry-run migration command | `lib/cmd_migrate_ids.sh` |
| mandos stand-in for tests | `test/fixtures/mandos-stub` (its `team list --ids` prints the name `team` for every id; extend it) |

**Where things are in mandos:** `team/team.go` (`Parse`, `Plan`: never changes local names
today), `team/write.go` (`Modify`, `Rename`, `dropAccess`), `team/people.go` (`personFrom`,
`Allows`), `client/ids.go` (`ApplyTeam`, `Rename`), `cmd/mandos/sync.go`, `import.go`,
`teamcmd.go`, `peoplecmd.go` (`buildKeysPlan`), `servercmd.go` (`cloudFollow`); GUI:
`mandos-gui/src/App.tsx`, `NewTeamClient.tsx`, `ClientCompletion.tsx`, `AccessView.tsx`,
`TeamView.tsx`.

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
| 3 | Drive folder | Belongs to the customer. mandos also keeps writing it on each of its servers, so mandos 0.5.1 and the CLI contract keep working. `domain` stays per server. |
| 4 | Server names | Neutral (`ksk-2026`). The app suggests `<customer>-<year>`. |
| 5 | Personal names | Everyone may rename customers and servers for themselves. The original is shown small next to it. |
| 6 | Not renamed = follows | Admin renames reach everyone who has not chosen an own name. |
| 7 | Original name always works | In every mandos and wpsite command, on every Mac. |
| 8 | Shared things use the original name | Backup folders, team file, key management. |
| 9 | Plain customer name | `mandos ssh ksk` works if ksk has exactly one server. Otherwise: list the servers, exit 1. Never guess. |
| 10 | Keys | One key per person, as today. Access per customer (including future servers) or per server. |
| 11 | Backups | `<project>/100_Backup/<server name>/`, each server with its own newest 5 and its own `wp-staging/`. |
| 12 | Existing backups | Moved once with a wpsite command, on the only Mac that uses wpsite. |
| 13 | Replica address | `<server name>.test`, so two servers of one customer can run side by side. |
| 14 | Old server ends | Admin removes it from the team file. Its backups stay in the Drive as an archive. |
| 15 | No forced update | Colleagues stay on mandos 0.5.1 as long as they like. Only admins must update before the migration. |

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
    cloud_folder: ksk.de       # copy, written by mandos (for 0.5.1)
    wp_root: /…
    domain: ksk.de
  ksk-2026:
    id: 91bc…
    customer: 7c1e…
    ssh: p9876@new-host.example
    cloud_folder: ksk.de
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

Per server: `backup_folder: ksk-2022`.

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

### Phase 1: wpsite — done (2026-12-17)

**Built differently, or added** (nothing decided was changed):

- The backup folder is `<name>-2` when another server, or the archive of a removed one,
  already uses `<name>` in that project.
- The project and container names are read from the generated compose file instead of a
  separate record, so replicas built before this version are covered too. A new build adds a
  piece of the id when another built site still uses the name.
- A new client is registered (with its `backup_folder`) after the local backup and before the
  push, so nothing reaches the Drive without a folder of its own.
- The guard also refuses while a move is unfinished. Sync stops when a server's own folder
  has vanished from the Drive although backups are known.
- `--undo` also takes backups made since the move, undoes one move at a time, and is refused
  when another server uses the old place by now.
- Changing the Drive folder by hand for a customer with several servers: the server folders
  in `100_Backup` must be moved along by hand.


1. **Backup folder.** `client_cloud_dir` appends `backup_folder`. `cloud_available` must
   then check the *project* folder; it now checks the parent, which would be `100_Backup`.
   Backups and `wp-staging/` follow automatically. A `cloud_dir` override stays verbatim.
2. **New servers** get `backup_folder` when they are registered (first `test`/`backup`):
   the team name from `mandos team list --ids`; local-only clients use their own name.
3. **Guard.** If two servers resolve to the same backup folder, every command that writes,
   syncs or prunes in the Drive refuses and names both.
4. **`wpsite move-backups <server>|--all [--apply | --undo]`.** Dry run by default. Moves
   only timestamp folders and `wp-staging/`; anything else in `100_Backup` stays. After an
   admin rename, the same command renames the folder.
5. **Safety of the move**, per server:
   - Starts only when the Drive is mounted and every Drive backup also exists locally
     (otherwise: `wpsite backup sync` first). So there are two copies of each. Exception:
     `wp-staging/` is in the Drive only; it is renamed in place, never copied or deleted.
   - Copies the shared wpsite registry first and writes a log of every move.
   - Compares file list and sizes before and after. `backup_folder` is written only if they
     match; otherwise that server is moved back and reported, and the run stops.
   - Can be re-run after an interruption. `--undo` moves everything back from the log.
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

### Phase 2: mandos CLI — done (2026-12-17)

**Built differently, or added** (nothing decided was changed):

- `client list --servers` (six columns) is how wpsite and the apps learn team names and
  customers. `mandos customer list|rename` holds the personal customer names.
- A client the team **removed** but a colleague still has makes room (`<name>-old`) when the
  team uses its name again. Otherwise `mandos ssh ksk` would reach the old server.
- A personal name also gives way to a new server or customer of that name, not only to a
  rename. Same reason: the team's names work on every Mac.
- Notices about names are kept until a terminal or the app shows them; the sync usually runs
  without either.
- `team customer move <server> <customer>`: needed when two existing clients turn out to be
  one customer. People keep the access they had; an emptied customer is removed.
- `team add` without `--customer` creates a customer of the same name once the file has
  customers. `--new-customer` creates one under another name, in the same write.
- The migration takes the domain as the Drive folder where none is set: that is the folder
  such a client uses today. It warns when two clients share a folder.
- Changing the folder with 0.5.1 changes one server only; `team customer list` reports it.
- `cloud follow` for several servers exits 1 ("nothing changed").


1. Parse, write and validate `customers:`, `customer:` and the new `access` form.
2. `mandos team customer add|rename|remove|list`; `mandos team add … --customer <name>`.
   Removing a customer is refused while it has servers.
3. `mandos team migrate-customers [--apply]`: one customer per existing entry (same name),
   with its `cloud_folder`. Only adds to the team file, removes and renames nothing; keeps a
   copy of it. Dry run by default. Entries without a customer keep working and are shown as
   a customer with one server. A changed Drive folder is written to the customer and all its
   servers in one write.
4. Import/sync: `team_name`, following renames, name conflicts (see above). Still silent,
   never asks, never writes the team file.
5. Name lookup in every command that takes a client name.
6. Access per customer in `team person access` and `team keys`.
7. `cloud follow` changes nothing for a customer with several servers.
8. `docs/CLI-CONTRACT.md`, `docs/schema.md`, `help agents`, README. All additions:
   `client list` still prints one server per line, and existing keys keep their meaning.

### Phase 3: apps — done (2026-12-17)

**Built differently, or added** (nothing decided was changed):

- A customer with one server has no page of its own: clicking it opens the server, with the
  customer's name above it. "Server hinzufügen" is in that page's "⋯" menu.
- mandos.app, *Team-Datei*: also renames customers, moves a server to another customer and
  removes customers without servers. "Auf Kunden umstellen" is there too.
- After the migration *Neuer Kunde* asks for two names: the customer and its first server
  (suggested: `<customer>-<year>`).
- Somebody's own name for a client becomes their own name for its new customer at the
  migration, once. Otherwise the sidebar would suddenly show the team's name.
- A new server of a customer also gets the keys of people with access to that customer, not
  only of those with "alle Kunden".
- Existing access stays per server after the migration. It only becomes "whole customer" when
  an admin ticks it; from then on 0.5.1 refuses `team keys apply` (see the table below).
- wpsite.app groups only customers with several servers. A mandos without `--servers` gives
  the plain list as before.
- Checked in a browser against the real CLI, with a throwaway team file and a fake ssh.
  Not checked: real servers, the real Drive, the built apps' own window.

- **mandos.app:** the sidebar lists customers; search also finds servers and original names.
  The customer page shows its servers, each with its target, your key, WordPress and people.
  "Server hinzufügen" reuses the *Neuer Kunde* flow (scan, key, WordPress search), with the
  Drive folder already known. Personal names are edited inline, original shown small.
  *Personen & Schlüssel*: tick a whole customer or single servers.
- **wpsite.app:** servers grouped by customer, original name shown small.
- **Migration button, admins only:** mandos.app "Auf Kunden umstellen" =
  `team migrate-customers`: preview, then run. "Server hinzufügen" and access per customer
  appear afterwards. The backups need no button: that is one command on one Mac.

### Phase 4: rollout (no waiting for colleagues)

Basis: wpsite is installed on **one Mac only**, so no outdated wpsite can interfere. mandos
updates do not install themselves: the app offers "Update installieren" when it starts, the
CLI only prints a hint with `mandos version`. So the migrated team file must work with 0.5.1.

Tried with the released 0.5.1 and a migrated team file (2026-12-17):

| On 0.5.1 | Result |
|---|---|
| Sync, `client list/get`, `cloud path` | Work. New sections are ignored. |
| A second server | Arrives as a normal client `ksk-2026`. |
| An admin's `team edit` | Works, keeps the new sections. |
| `team keys apply` with access per customer in the file | Refuses, changes nothing. |

What colleagues on 0.5.1 miss: grouping by customer, admin renames, original names.
What **admins** on 0.5.1 must not do: change a customer's Drive folder or a person's access
(it would overwrite the new form). So every admin updates first.

1. Install both new versions on the wpsite Mac. Update the other admins' mandos.
2. `wpsite backup sync --all`, then `wpsite move-backups <one server> --apply`. Check the
   Drive, run a backup and a build, then `--all`.
3. mandos.app: "Auf Kunden umstellen".
4. Release mandos. Colleagues update when they like.
5. Add the first second server.

Anyone who installs wpsite later gets the new version and starts with the new structure.

## Tests

- wpsite: two servers in one project folder never see, prune or build each other's backups;
  move (dry run, interrupted, repeated, size mismatch, undo, foreign files); guard; rename with
  a built replica; two replicas side by side; multisite addresses.
- mandos: old team file unchanged in behaviour; follow vs. personal name; swapped names;
  every conflict case; lookup order; ambiguous customer name; access per customer against
  the fake ssh; the migrated team file against the released 0.5.1 binary (table above).
- The contract tests (`cli_test.go`, wpsite's `mandos-stub`) are extended, not changed.

## Decided on review (2026-12-17)

1. All replica addresses change to the server name at their next build.
2. All existing backups are moved, not only those of customers with a second server.
3. A server marked "keine WordPress-Website" has no `wp_root`: access only, no backups.
4. Only admins add team servers. "Nur für dich" stays as it is.

5. (After the rollout) The Drive folder is never worked out from a domain, in mandos or
   wpsite: a second server runs on a staging domain, so guessing sent it nowhere. It is set
   by hand, once per customer. This replaces "follow the live domain" above; `cloud follow`
   stays as a command, but nothing calls it.

## Out of scope

- Backups of non-WordPress servers.
- Detecting which server a domain currently points to ("live" badge). Possible later.
