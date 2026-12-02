# Task: make mandos work well for AI agents (Claude Code)

**Date:** 2026-12-02 · **Status:** done (mandos 0.3.0) — see "Implementation notes" at the end
**Context:** Colleagues will use Claude Code to build and maintain WordPress sites. The agent
connects to Mittwald servers (mStudio + agency server) over SSH and works with WP-CLI.
mandos should be the source of truth for "how do I reach client X".

**Finding (analysis by Claude Code, 2026-12-02):** For an agent, mandos is currently *not more
efficient* than `ssh user@host "wp --path=… …"`. The only gain is the lookup (`client get`),
not the execution. The tasks below aim to change that.

> ⚠️ Keep every change **additive** — read `docs/CLI-CONTRACT.md` first.
> wpsite / wpsite.app depend on `client get/set/list/has`, `ssh`, exit codes and stdout.

---

## P1 – Reuse the SSH connection across invocations

**Problem:** `remote/remote.go` creates the ControlPath per process
(`/tmp/mandos-ssh.<PID>/%C`), and `cmdSSH` calls `remote.CloseMux()` afterwards. An agent runs
every command as a separate process → **every `mandos ssh` call is a fresh handshake**.
`ControlPersist=120` therefore never takes effect across calls.

**Proposal:**
- Stable per-user ControlPath, e.g. `/tmp/mandos-ssh-<UID>/%C` (directory `0700`; mind the
  104-byte socket path limit on macOS).
- Do **not** call `CloseMux()` at the end of `mandos ssh` (and the new `mandos wp`); let the
  master expire via `ControlPersist` (60–120 s).
- Keep the current behaviour for wpsite backups/apply, or explicitly verify whether wpsite
  relies on the connection being closed immediately.
- Optional: `mandos ssh --close <name>` / `mandos mux close [<name>]` to close on demand.

**Acceptance:** Two consecutive `mandos ssh client -- true` calls → the second is measurably
faster (no new auth round-trip; verifiable with `ssh -O check`).

---

## P1 – `mandos wp <name> [--] <wp-args…>`

**Problem:** `mandos ssh` does not change into `wp_root`. The agent has to fetch the path via
`client get` first and append `--path=…` every time.

**Proposal:** New command that runs remotely:

```sh
wp --path=<wp_root> <wp-args…>
```

- **Shell-quote each argument individually** (`shQuote` already exists in `remote/remote.go`)
  so that `wp search-replace 'old url' 'new url'` or `wp post create --post_title='About us'`
  work without double quoting. (A real advantage over raw `ssh`.)
- No `wp_root` set → stderr `client "x" has no wp_root (not a WordPress site?)`, exit 1.
- Pass through the exit code of `wp`; leave stdout untouched (important for `--format=json`).
- Optional `--dry`: print the remote command to stderr instead of running it.
- Connection reuse as in P1 above.

**Acceptance:** `mandos wp client -- option get blogname` returns the site title;
`mandos wp client -- post list --format=json | jq length` works.

---

## P2 – Find clients by domain

**Problem:** Colleagues say "do something on muster-gmbh.de", not "muster-gmbh" (client ID).

**Proposal:**
- `mandos client find <text>` → matching client IDs (matches in ID, `domain`, `ssh`), one per
  line; exit 1 when nothing matches.
- And/or `mandos client list --json` additionally returns `domain` and `ssh` (additive; the
  output without `--json` stays unchanged, see contract).

**Acceptance:** `mandos client find muster-gmbh.de` → `muster-gmbh`.

---

## P2 – Usage guide for agents

**Problem:** The existing `CLAUDE.md` and `docs/CLI-CONTRACT.md` target agents that *develop*
mandos. There is no guidance for agents that *use* mandos.

**Proposal:**
- `mandos help agents` (or a "For agents" section in the README) describing the flow:
  `client find` → `client get` → `mandos wp` / `mandos ssh`, and what does not work without a
  terminal.
- Ship a ready-made snippet for the colleagues' global `~/.claude/CLAUDE.md`, e.g.:

  ```md
  ## Client servers
  Server access comes from `mandos`. Find a client: `mandos client find <domain>`.
  WordPress: `mandos wp <client> -- <wp-cli-args>`. Other commands: `mandos ssh <client> -- <cmd>`.
  Never guess SSH addresses. Use `client add/edit` only with flags, or `client set`.
  ```
- Optional: publish it as a Claude Code skill in the `agent-skills` repo.

---

## P3 – Fail clearly instead of hanging

- **`client setup-key` without a terminal** (run from Claude Code): verify that the
  `SSH_ASKPASS` dialog really appears. Add a **timeout** (e.g. 120 s) so the agent does not
  wait forever when nobody enters the password.
- **Auth errors with a hint:** on `Permission denied (publickey)` in `mandos ssh` / `wp`, print a
  hint to stderr: `→ mandos client setup-key <name>`.
- **Passphrase not in agent/keychain:** always set `BatchMode=yes` for `ssh`/`wp` (or via a
  flag) so the command fails immediately instead of waiting for a passphrase. Include a hint
  to `ssh-add --apple-use-keychain`.
- **Missing configuration:** without `config init`, every command should state in one line what
  to do (`run: mandos config init --team-config … --cloud-base …`).

---

## Non-goals

- No WordPress logic in mandos beyond `wp --path` (mandos stays the keyholder; maintenance
  belongs to wpsite).
- No changes to existing stdout formats or exit codes (contract).

---

## Implementation notes (0.3.0)

- **P1 reuse:** sockets in `/tmp/mandos-ssh-<uid>/%C` (0700, refused if it's a symlink or
  someone else's), ControlPersist 120 s, `ssh`/`wp` no longer call `CloseMux()`. wpsite
  never calls `mandos ssh` (checked: `lib/common.sh`, GUI `lib.rs`), so nothing relied on
  the immediate close. New `mandos mux status <name>` / `mux close [<name>]`.
  Measured against a real sshd: 1st call ≈0.2–0.6 s, following calls ≈0.02 s;
  `x=$(mandos wp … 2>&1)` returns immediately (the backgrounded master doesn't hold the pipe).
- **P1 `mandos wp`:** `wp --path=<wp_root> <args…>`, each argument quoted (`remote.Quote`);
  stdout and exit code are WP-CLI's; `--dry` before the name or before `--`; a remote
  pty only when stdin+stdout are terminals (for `wp shell`).
- **P2 find:** `client find <text> [--json]` matches name, domain, cloud_folder, ssh;
  a domain may be a URL / `www.`; exact hits first; exit 1 on no match.
  `client list --json` → objects with the access fields (plain output unchanged).
- **P2 guide:** `mandos help agents` (includes the CLAUDE.md snippet), README section
  "For AI agents". The CLAUDE.md snippet is reduced to existence + rules and points to
  `mandos help agents`. Decided against an agent-skills skill (would load unreliably,
  and would be a second copy of the guide); revisit only for a "work on a client's live
  site" workflow skill spanning wpsite + mandos.
- **P3:** BatchMode (+ `StrictHostKeyChecking=accept-new`) whenever stdin isn't a
  terminal, `MANDOS_BATCH=1|0` overrides; ConnectTimeout 15 s. Hints on stderr for
  refused keys (setup-key + ssh-add) and unknown/changed host keys. setup-key without a
  terminal forces the askpass dialog (`SSH_ASKPASS_REQUIRE=force`) and gives up after
  120 s, killing ssh + dialog. Unconfigured machine → one-line `config init` hint on
  stderr for registry commands (`cloud base` / `config get` stay silent: contract).
  **Not verified by hand:** that the macOS dialog actually pops up when setup-key runs
  from Claude Code — try once on a real client.
