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
  listed in the contract (`client list/has/get/set/unset/remove/setup-key`, `cloud base`,
  `config get`, `config init`).
- Do **not** change "empty output + exit 0" to "error + exit 1" (or vice versa) for the
  optional-value lookups (`client get <name> <key>`, `cloud base`, `config get team-config`).
- Do **not** rename or start rejecting the client field keys the contract pins
  (`ssh`, `wp_root`, `cloud_folder`, `domain`).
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
(`a` = automatic, `1`-`9` from `remote.ListKeys`) → key install (BEFORE the summary on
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
