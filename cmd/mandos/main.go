// Command mandos is the keyholder: the internal CLI for client ACCESS — who our clients
// are, how to reach their servers (SSH target + key onboarding), and where each client
// lives (server path, Google Drive project folder). Other tools (wpsite, aule, …) shell
// out to it and keep their own, tool-specific settings in their own registries.
//
// Machine-readable by design: plain output for humans, --json where it helps, clean
// exit codes (e.g. `cloud available` exits non-zero when unavailable).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"mandos/client"
	"mandos/config"
	"mandos/drive"
	"mandos/remote"
)

const version = "0.2.0"

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		usage()
		os.Exit(1)
	}
	switch args[0] {
	case "help", "-h", "--help":
		// `mandos help` → overview; `mandos help client [get]` → that command's help.
		if len(args) > 1 {
			if t, ok := helpTexts[strings.Join(args[1:], " ")]; ok {
				fmt.Print(t)
				return
			}
			die("no help for %q (try: mandos help)", strings.Join(args[1:], " "))
		}
		usage()
	case "client":
		cmdClient(args[1:])
	case "ssh":
		cmdSSH(args[1:])
	case "cloud":
		cmdCloud(args[1:])
	case "config":
		cmdConfig(args[1:])
	case "askpass":
		cmdAskpass(args[1:])
	case "version", "-v", "--version":
		fmt.Println("mandos", version)
	default:
		die("unknown command %q (try: mandos help)", args[0])
	}
}

// ---------------------------------------------------------------------------
// client
// ---------------------------------------------------------------------------

func cmdClient(args []string) {
	if len(args) == 0 {
		die("usage: mandos client <list|get|set|unset|add|remove|setup-key|has> … (try: mandos client --help)")
	}
	helpIfFirst(args, "client")
	if len(args) > 1 && args[0] != "rm" {
		helpIfFirst(args[1:], "client "+args[0])
	} else if len(args) > 1 {
		helpIfFirst(args[1:], "client remove")
	}
	switch args[0] {
	case "list":
		clientList(args[1:])
	case "get":
		clientGet(args[1:])
	case "set":
		clientSet(args[1:])
	case "unset":
		clientUnset(args[1:])
	case "add":
		clientAdd(args[1:])
	case "edit":
		clientEdit(args[1:])
	case "remove", "rm":
		clientRemove(args[1:])
	case "setup-key":
		clientSetupKey(args[1:])
	case "has":
		clientHas(args[1:])
	default:
		die("unknown client subcommand %q (try: mandos client --help)", args[0])
	}
}

func clientList(args []string) {
	_, asJSON := popBool(args, "--json")
	names, err := client.List()
	if err != nil {
		die("%v", err)
	}
	if asJSON {
		printJSON(names)
		return
	}
	for _, n := range names {
		fmt.Println(n)
	}
}

func clientGet(args []string) {
	args, asJSON := popBool(args, "--json")
	if len(args) < 1 {
		die("usage: mandos client get <name> [<key>] [--json]")
	}
	name := args[0]
	if len(args) >= 2 { // single field
		v, err := client.GetField(name, args[1])
		if err != nil {
			die("%v", err)
		}
		fmt.Println(v)
		return
	}
	m, err := client.GetMap(name)
	if err != nil {
		die("%v", err)
	}
	if asJSON {
		printJSON(m)
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("%s: %v\n", k, m[k])
	}
}

func clientSet(args []string) {
	if len(args) != 3 {
		die("usage: mandos client set <name> <key> <value>")
	}
	if err := client.Set(args[0], args[1], args[2]); err != nil {
		die("%v", err)
	}
}

func clientUnset(args []string) {
	if len(args) != 2 {
		die("usage: mandos client unset <name> <key>")
	}
	if err := client.Unset(args[0], args[1]); err != nil {
		die("%v", err)
	}
}

func clientAdd(args []string) {
	// On a terminal, anything short of a complete flag set runs the wizard (see
	// wizard.go) — including `mandos client add` with no name at all. Scripts and the
	// GUI pass every flag and never get a prompt.
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Print(helpTexts["client add"])
			return
		}
	}
	if interactive() && !hasFlag(args, "ssh") {
		name := ""
		if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			name = args[0]
		}
		wizardAdd(name)
		return
	}
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		die("usage: mandos client add <name> --ssh <user@host> (--wp-root <path> | --no-wordpress) [options] (on a terminal: just mandos client add <name>)")
	}
	name := args[0]
	fs := flag.NewFlagSet("client add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sshTarget := fs.String("ssh", "", "SSH target (user@host)")
	wpRoot := fs.String("wp-root", "", "absolute path to the WordPress install")
	noWP := fs.Bool("no-wordpress", false, "not a WordPress client (no wp_root)")
	port := fs.String("port", "", "SSH port, only if not 22")
	cloudFolder := fs.String("cloud-folder", "", "portable Drive project-folder name")
	domain := fs.String("domain", "", "production domain")
	identity := fs.String("identity", "", "SSH private key to install")
	noKey := fs.Bool("no-key", false, "skip installing the SSH key")
	parseFlags(fs, args[1:], "client add")

	if !client.ValidName(name) {
		die("invalid client name %q (lowercase letters, digits, hyphens; not starting/ending with '-')", name)
	}
	if *sshTarget == "" {
		die("--ssh is required")
	}
	// Explicit either way, so a forgotten --wp-root can't silently turn a WordPress site
	// into a "not WordPress" client that wpsite then refuses.
	switch {
	case *wpRoot == "" && !*noWP:
		die("pass --wp-root <path>, or --no-wordpress for a client that isn't a WordPress site")
	case *wpRoot != "" && *noWP:
		die("--wp-root and --no-wordpress contradict each other")
	case *wpRoot != "" && !filepath.IsAbs(*wpRoot):
		die("--wp-root must be an absolute path, got %q", *wpRoot)
	}
	if !validPort(*port) {
		die("--port must be a number between 1 and 65535, got %q", *port)
	}
	if exists, err := client.Has(name); err != nil {
		die("%v", err)
	} else if exists {
		die("client %q already exists", name)
	}

	// Write the entry first (recoverable/editable even if key install later fails).
	// ACCESS fields only: mandos is the keyholder. WordPress/maintenance settings belong
	// to the tools' own registries (wpsite: wpsite show|hold|manual), never here.
	must(client.Set(name, "ssh", *sshTarget))
	if *wpRoot != "" {
		must(client.Set(name, "wp_root", *wpRoot))
	}
	if *port != "" && *port != "22" {
		must(client.Set(name, "port", *port))
	}
	for key, val := range map[string]string{
		"cloud_folder": *cloudFolder,
		"domain":       *domain,
	} {
		if val != "" {
			must(client.Set(name, key, val))
		}
	}
	fmt.Printf("Added client %q.\n", name)

	if *noKey {
		return
	}
	fmt.Printf("Installing SSH key on %s …\n", *sshTarget)
	if err := remote.SetupKey(*sshTarget, *port, *identity); err != nil {
		// Non-fatal: the entry is kept; fix access and re-run `mandos client setup-key`.
		warn("SSH key install failed: %v", err)
		warn("the client entry was kept — fix access and run: mandos client setup-key %s", name)
	}
}

func clientRemove(args []string) {
	if len(args) != 1 {
		die("usage: mandos client remove <name>")
	}
	if err := client.Remove(args[0]); err != nil {
		die("%v", err)
	}
	fmt.Printf("Removed client %q.\n", args[0])
}

// parseSetupKeyArgs pulls the client name and the optional --identity out of
// `client setup-key` arguments, accepting the name either before or after the flags.
//
// Go's flag package stops parsing at the first non-flag argument, so the documented
// order (`setup-key <name> --identity <key>`, which is also how wpsite's
// _client_setup_ssh_key calls us) would otherwise leave --identity unparsed and land
// in the usage error. Parse in a loop instead, collecting positionals as we go.
func parseSetupKeyArgs(args []string) (name, identity string, err error) {
	fs := flag.NewFlagSet("client setup-key", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	id := fs.String("identity", "", "SSH private key to install")
	var pos []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			return "", "", err
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		rest = rest[1:]
	}
	if len(pos) != 1 {
		return "", "", fmt.Errorf("usage: mandos client setup-key <name> [--identity <key>]")
	}
	return pos[0], *id, nil
}

func clientSetupKey(args []string) {
	name, identity, err := parseSetupKeyArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(helpTexts["client setup-key"])
		return
	}
	if err != nil {
		die("%v", err)
	}
	target, err := client.GetField(name, "ssh")
	if err != nil {
		die("%v", err)
	}
	if target == "" {
		die("client %q has no ssh target", name)
	}
	port, _ := client.GetField(name, "port")
	if err := remote.SetupKey(target, port, identity); err != nil {
		die("%v", err)
	}
	fmt.Printf("SSH key OK for %s.\n", target)
}

func clientHas(args []string) {
	if len(args) != 1 {
		die("usage: mandos client has <name>")
	}
	ok, err := client.Has(args[0])
	if err != nil {
		die("%v", err)
	}
	if !ok {
		os.Exit(1)
	}
}

// ---------------------------------------------------------------------------
// ssh
// ---------------------------------------------------------------------------

func cmdSSH(args []string) {
	if len(args) < 1 {
		die("usage: mandos ssh <name> [--] <command> [args…] (try: mandos ssh --help)")
	}
	helpIfFirst(args, "ssh") // only BEFORE the name: `ssh acme -- --help` goes to the server
	name := args[0]
	rest := args[1:]
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	target, err := client.GetField(name, "ssh")
	if err != nil {
		die("%v", err)
	}
	if target == "" {
		die("client %q has no ssh target", name)
	}
	port, _ := client.GetField(name, "port")
	err = remote.Run(target, port, rest...)
	remote.CloseMux()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			os.Exit(ee.ExitCode())
		}
		die("%v", err)
	}
}

// ---------------------------------------------------------------------------
// cloud
// ---------------------------------------------------------------------------

func cmdCloud(args []string) {
	if len(args) < 1 {
		die("usage: mandos cloud <base|path|available> [<name>] (try: mandos cloud --help)")
	}
	helpIfFirst(args, "cloud")
	if len(args) > 1 {
		helpIfFirst(args[1:], "cloud "+args[0])
	}
	// `cloud base` prints the Drive root (no client arg); may be empty when unset.
	if args[0] == "base" {
		base, err := config.CloudBase()
		if err != nil {
			die("%v", err)
		}
		fmt.Println(base)
		return
	}
	if args[0] != "path" && args[0] != "available" {
		die("unknown cloud subcommand %q (try: mandos cloud --help)", args[0])
	}
	if len(args) < 2 {
		die("usage: mandos cloud %s <name>", args[0])
	}
	c, err := client.Get(args[1])
	if err != nil {
		die("%v", err)
	}
	switch args[0] {
	case "path":
		dir, err := drive.ProjectDir(c)
		if err != nil {
			die("%v", err)
		}
		fmt.Println(dir)
	case "available":
		if drive.Available(c) {
			fmt.Println("available")
			return
		}
		fmt.Println("unavailable")
		os.Exit(1)
	}
}

// ---------------------------------------------------------------------------
// config
// ---------------------------------------------------------------------------

func cmdConfig(args []string) {
	if len(args) == 0 {
		die("usage: mandos config <path|get|init> … (try: mandos config --help)")
	}
	helpIfFirst(args, "config")
	if len(args) > 1 {
		helpIfFirst(args[1:], "config "+args[0])
	}
	switch args[0] {
	case "path":
		configPath()
	case "get":
		configGet(args[1:])
	case "init":
		configInit(args[1:])
	default:
		die("unknown config subcommand %q (try: mandos config --help)", args[0])
	}
}

// configGet prints one resolved local-config value (machine-readable, for other
// tools). Empty output + exit 0 when the value is unset.
func configGet(args []string) {
	if len(args) != 1 {
		die("usage: mandos config get <team-config|cloud-base|local>")
	}
	switch args[0] {
	case "team-config":
		t, err := config.TeamPath()
		if err != nil {
			die("%v", err)
		}
		fmt.Println(t)
	case "cloud-base":
		b, err := config.CloudBase()
		if err != nil {
			die("%v", err)
		}
		fmt.Println(b)
	case "local":
		fmt.Println(config.LocalPath())
	default:
		die("unknown config key %q (want: team-config|cloud-base|local)", args[0])
	}
}

func configPath() {
	fmt.Printf("local:      %s\n", config.LocalPath())
	team, err := config.TeamPath()
	if err != nil {
		die("%v", err)
	}
	if team == "" {
		fmt.Println("team:       (none — clients live in the local file)")
	} else {
		status := "ok"
		if _, err := os.Stat(team); err != nil {
			status = "MISSING (Drive unmounted?)"
		}
		fmt.Printf("team:       %s  [%s]\n", team, status)
	}
	base, _ := config.CloudBase()
	if base == "" {
		fmt.Println("cloud_base: (unset)")
	} else {
		fmt.Printf("cloud_base: %s\n", base)
	}
}

func configInit(args []string) {
	fs := flag.NewFlagSet("config init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	team := fs.String("team-config", "", "path to the shared clients YAML on Drive")
	cloudBase := fs.String("cloud-base", "", "Google Drive projects root")
	parseFlags(fs, args, "config init")

	l, err := config.LoadLocal()
	if err != nil {
		die("%v", err)
	}
	if *team != "" {
		l.TeamConfig = *team
	}
	if *cloudBase != "" {
		l.CloudBase = *cloudBase
	}
	if err := config.WriteLocal(l); err != nil {
		die("%v", err)
	}
	fmt.Printf("Wrote %s\n", config.LocalPath())
}

// ---------------------------------------------------------------------------
// askpass (internal SSH_ASKPASS helper — intentionally not shown in usage)
// ---------------------------------------------------------------------------

// cmdAskpass is the SSH_ASKPASS bridge: OpenSSH runs `mandos askpass "<prompt>"` when it
// needs a password/passphrase and has no controlling terminal (e.g. a GUI launched it).
// It shows a native macOS password dialog and prints the secret to stdout for ssh to read
// (ssh captures that pipe, so it never reaches a console). A cancelled dialog exits
// non-zero so ssh treats it as a failed prompt. Undocumented on purpose — it's an internal
// bridge for GUI callers, wired up automatically by remote.askpassSetup, not a user command.
func cmdAskpass(args []string) {
	prompt := "Passwort:"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		prompt = args[0]
	}
	secret, err := askpassDialog(prompt)
	if err != nil {
		os.Exit(1) // cancelled, or osascript unavailable → ssh sees a failed prompt
	}
	fmt.Println(secret)
}

// askpassDialog shows a hidden-answer macOS dialog via osascript and returns the entry.
// Cancel (or any osascript error) returns an error.
func askpassDialog(prompt string) (string, error) {
	// `cancel button` makes "Abbrechen" raise the standard cancel error (osascript exits
	// non-zero) instead of returning the empty field as if it were the password.
	dialog := fmt.Sprintf(
		`display dialog %s default answer "" with hidden answer with title "mandos" buttons {"Abbrechen", "OK"} default button "OK" cancel button "Abbrechen"`,
		appleQuote(prompt),
	)
	out, err := exec.Command("osascript", "-e", dialog, "-e", "text returned of result").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// appleQuote renders s as an AppleScript double-quoted string literal (escaping \ and ").
func appleQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// popBool removes a boolean flag (e.g. --json) from args wherever it appears, so it
// can follow positionals — Go's flag package stops at the first positional.
func popBool(args []string, name string) ([]string, bool) {
	out := make([]string, 0, len(args))
	found := false
	for _, a := range args {
		if a == name {
			found = true
			continue
		}
		out = append(out, a)
	}
	return out, found
}

func printJSON(v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		die("%v", err)
	}
	fmt.Println(string(b))
}

func must(err error) {
	if err != nil {
		die("%v", err)
	}
}

func warn(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "mandos: warning: "+format+"\n", a...)
}

func die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "mandos: "+format+"\n", a...)
	os.Exit(1)
}

// isHelp reports whether an argument asks for help.
func isHelp(a string) bool { return a == "-h" || a == "--help" || a == "help" }

// helpIfFirst prints the help for <key> and exits 0 when the FIRST argument asks for it.
// Only the first position counts, so later arguments stay literal values
// (`client set acme note --help` sets the value "--help").
func helpIfFirst(args []string, key string) {
	if len(args) > 0 && isHelp(args[0]) {
		if t, ok := helpTexts[key]; ok {
			fmt.Print(t)
			os.Exit(0)
		}
	}
}

// parseFlags parses a flag set whose output is discarded: -h/--help prints OUR help for
// <key> to stdout and exits 0; any other flag error is a usage error on stderr.
func parseFlags(fs *flag.FlagSet, args []string, key string) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(helpTexts[key])
			os.Exit(0)
		}
		die("%v (try: mandos %s --help)", err, key)
	}
}

// Help for every command and subcommand — printed on stdout with exit 0.
var helpTexts = map[string]string{
	"client": `Usage: mandos client <subcommand> …

  list [--json]                          client names, one per line
  get <name> [<key>] [--json]            all fields, or one value (empty if unset)
  set <name> <key> <value>               set one field (comment-preserving)
  unset <name> <key>                     remove one field (comment-preserving)
  add [<name>]                           add a client — on a terminal a wizard asks for
                                         everything (see: mandos client add --help)
  edit <name>                            change a client, guided (Enter keeps a value)
  remove <name>                          delete a client entry (alias: rm)
  setup-key <name> [--identity <key>]    (re)install your SSH key on the client's server
  has <name>                             exit 0 if the client exists, else 1

mandos holds ACCESS only: ssh, port (only if not 22), wp_root (absent = not a
WordPress site), cloud_folder, domain. Tool settings belong in the tools' own registries.
`,
	"client list": `Usage: mandos client list [--json]

Prints every client name, one per line, in registry order.
`,
	"client get": `Usage: mandos client get <name> [<key>] [--json]

Without <key>: every field of the client ("key: value" per line, or --json).
With <key>: just that value. A field that isn't set prints an empty line and exits 0;
an unknown client exits 1.
`,
	"client set": `Usage: mandos client set <name> <key> <value>

Sets one field, creating the client if needed. Comments in the registry survive.
`,
	"client unset": `Usage: mandos client unset <name> <key>

Removes one field (no-op if it isn't set). Comments in the registry survive.
`,
	"client add": `Usage: mandos client add [<name>]                       (on a terminal: the wizard)
       mandos client add <name> --ssh <user@host> (--wp-root <path> | --no-wordpress) [options]

On a terminal, without --ssh, a wizard asks step by step: SSH user + host (paste
user@host or a whole ssh command — it's split for you), checks the connection (asks for
a port only if 22 doesn't answer), lets you pick the key (a = automatic, 1-9 from
~/.ssh) and installs it, asks whether it's a WordPress site and lets you pick the
install found on the server, then the live domain and the Drive project folder. It shows
a summary before anything is written, and tests the connection at the end.

With flags (scripts, the GUI) nothing is asked:
  --ssh <user@host>       SSH target (required)
  --wp-root <path>        absolute path of the WordPress install on that server
  --no-wordpress          not a WordPress site (no wp_root) — one of the two is required
  --port <n>              SSH port, only if it isn't 22
  --cloud-folder <name>   project-folder NAME under cloud_base (portable)
  --domain <domain>       production domain (fallback for the Drive folder)
  --identity <key>        SSH private key to install (default: your usual key)
  --no-key                only write the entry; install the key later with setup-key

<name> must be a DNS label: lowercase letters, digits, hyphens.
`,
	"client edit": `Usage: mandos client edit <name>

Walks through the same steps as the add wizard with the current values as defaults —
Enter keeps a value, "-" clears an optional one. It can refresh your SSH key and search
the server again for the WordPress install. Shows what changes before writing anything.
Needs a terminal; without one use mandos client set|unset.
`,
	"client remove": `Usage: mandos client remove <name>      (alias: rm)

Deletes the client's entry. Access only — tools' own data about the client stays.
`,
	"client setup-key": `Usage: mandos client setup-key <name> [--identity <key>]

(Re)installs your personal SSH key on the client's server: probes key auth first,
then ssh-copy-id, then a manual authorized_keys append. Creates a local key if you
have none. Password prompts go to the terminal, or a native dialog without one.
`,
	"client has": `Usage: mandos client has <name>

Exits 0 if the client exists, 1 if not. Prints nothing.
`,
	"ssh": `Usage: mandos ssh <name> [--] <command> [args…]

Runs a command on the client's server over a multiplexed SSH connection and exits with
its exit code. Everything after the name (or after --) goes to the server unchanged.
`,
	"cloud": `Usage: mandos cloud <subcommand>

  base                 the Drive projects root (cloud_base); empty when unset
  path <name>          the client's project folder: <cloud_base>/<cloud_folder|domain>
  available <name>     exit 0 if that folder exists (Drive mounted), else 1

mandos never creates a project folder, and doesn't know what tools keep inside it.
`,
	"cloud base": `Usage: mandos cloud base

Prints the Drive projects root (cloud_base). Empty line + exit 0 when it isn't set.
`,
	"cloud path": `Usage: mandos cloud path <name>

Prints the client's project folder: <cloud_base>/<cloud_folder>, else
<cloud_base>/<domain>. Exits 1 if neither is set or cloud_base is unset.
`,
	"cloud available": `Usage: mandos cloud available <name>

Prints "available" + exit 0 when the client's project folder exists; otherwise
"unavailable" + exit 1 (folder missing, Drive unmounted, or not configured).
`,
	"config": `Usage: mandos config <subcommand>

  path                                     show the resolved config files + cloud_base
  get <team-config|cloud-base|local>       print one resolved value (empty if unset)
  init [--team-config <p>] [--cloud-base <p>]   write the local config
`,
	"config path": `Usage: mandos config path

Shows the local config, the team registry (and whether it's reachable) and cloud_base.
`,
	"config get": `Usage: mandos config get <team-config|cloud-base|local>

Prints one resolved value, machine-readable. Empty line + exit 0 when unset.
`,
	"config init": `Usage: mandos config init [--team-config <path>] [--cloud-base <path>]

Writes the local config (~/.config/mandos/mandos.yml, or MANDOS_CONFIG). Only the
flags you pass are changed.

  --team-config <path>   the shared registry file on Google Drive (mandos.team.yml)
  --cloud-base <path>    the Drive projects root (parent of every project folder)
`,
}

func usage() {
	fmt.Print(`mandos — the keyholder: who our clients are, how to reach their servers, and where
they live (server path, Google Drive project folder). Tools keep their own settings.

Usage: mandos <command> …

  client list [--json]                       list client names
  client get <name> [<key>] [--json]         show a client (all fields, or one)
  client set <name> <key> <value>            set one field (comment-preserving)
  client unset <name> <key>                  remove one field (comment-preserving)
  client add [<name>]                        add a client (guided wizard on a terminal)
  client edit <name>                         change a client (guided)
  client remove <name>                       delete a client entry
  client setup-key <name> [--identity <key>] (re)install your SSH key on the server
  client has <name>                          exit 0 if the client exists, else 1

  ssh <name> [--] <command> [args…]          run a command on the client's server (muxed)

  cloud base                                 print the Drive projects root (cloud_base)
  cloud path <name>                          print the client's Drive project folder
  cloud available <name>                     exit 0 if that folder exists, else 1

  config path                                show resolved config + cloud paths
  config get <team-config|cloud-base|local>  print one resolved value (machine-readable)
  config init [--team-config p] [--cloud-base p]   write the local config

  version | help [<command>]                 e.g. mandos help client add

Every command also takes -h / --help. Env overrides: MANDOS_CONFIG, MANDOS_TEAM_CONFIG,
MANDOS_CLOUD_BASE
`)
}
