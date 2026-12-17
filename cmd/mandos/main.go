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

const version = "0.6.0"

func main() {
	args := os.Args[1:]
	initIdentity() // your key for client servers: the only one mandos logs in with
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
	case "wp":
		cmdWP(args[1:])
	case "mux":
		cmdMux(args[1:])
	case "customer":
		cmdCustomer(args[1:])
	case "team":
		cmdTeam(args[1:])
	case "cloud":
		cmdCloud(args[1:])
	case "server":
		cmdServer(args[1:])
	case "config":
		cmdConfig(args[1:])
	case "key":
		cmdKey(args[1:])
	case "askpass":
		cmdAskpass(args[1:])
	case "version", "-v", "--version":
		fmt.Println("mandos", version)
		updateHint()
	default:
		die("unknown command %q (try: mandos help)", args[0])
	}
}

// ---------------------------------------------------------------------------
// client
// ---------------------------------------------------------------------------

func cmdClient(args []string) {
	if len(args) == 0 {
		die("usage: mandos client <list|find|get|set|unset|add|edit|rename|remove|setup-key|keys|remove-key|has|name|import> … (try: mandos client --help)")
	}
	helpIfFirst(args, "client")
	if len(args) > 1 && args[0] != "rm" {
		helpIfFirst(args[1:], "client "+args[0])
	} else if len(args) > 1 {
		helpIfFirst(args[1:], "client remove")
	}
	switch args[0] {
	case "list", "find", "get", "has", "name", "setup-key", "edit", "keys", "remove-key", "rename":
		teamSync() // read with the current team data (silent, cheap, never fails)
	}
	if args[0] != "import" {
		setupHint()
	}
	switch args[0] {
	case "list":
		clientList(args[1:])
	case "find":
		clientFind(args[1:])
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
	case "keys":
		clientKeys(args[1:])
	case "remove-key":
		clientRemoveKey(args[1:])
	case "has":
		clientHas(args[1:])
	case "name":
		clientName(args[1:])
	case "rename":
		clientRename(args[1:])
	case "import":
		clientImport(args[1:])
	default:
		die("unknown client subcommand %q (try: mandos client --help)", args[0])
	}
}

func clientList(args []string) {
	args, asJSON := popBool(args, "--json")
	args, withIDs := popBool(args, "--ids")
	_, servers := popBool(args, "--servers")
	if servers && !asJSON {
		clientListServers()
		return
	}
	if withIDs && !asJSON {
		pairs, err := client.ListIDs()
		if err != nil {
			die("%v", err)
		}
		for _, p := range pairs {
			fmt.Printf("%s\t%s\n", p.ID, p.Name)
		}
		return
	}
	if asJSON {
		if withIDs {
			must(client.EnsureIDs())
		}
		all, err := client.All()
		if err != nil {
			die("%v", err)
		}
		printJSON(summaries(all))
		return
	}
	names, err := client.List()
	if err != nil {
		die("%v", err)
	}
	for _, n := range names {
		fmt.Println(n)
	}
}

// clientSummary is the --json view of a client for list/find: the access fields only.
// (--json shape is not part of the CLI contract.)
type clientSummary struct {
	Name        string `json:"name"`
	ID          string `json:"id,omitempty"`
	Origin      string `json:"origin,omitempty"`
	SSH         string `json:"ssh,omitempty"`
	Port        string `json:"port,omitempty"`
	WPRoot      string `json:"wp_root,omitempty"`
	Domain      string `json:"domain,omitempty"`
	CloudFolder string `json:"cloud_folder,omitempty"`
	TeamName    string `json:"team_name,omitempty"`
	CustomerID  string `json:"customer_id,omitempty"`
	Customer    string `json:"customer,omitempty"` // the name shown for the customer
}

// summary is the --json view of one client; cu is its customer (nil = none).
func summary(c client.Client, cu *client.Customer) clientSummary {
	s := clientSummary{Name: c.Name, ID: c.ID, Origin: c.Origin, SSH: c.SSH, Port: c.Port, WPRoot: c.WPRoot,
		Domain: c.Domain, CloudFolder: c.CloudFolder, TeamName: c.TeamName}
	if cu != nil {
		s.CustomerID, s.Customer = cu.ID, cu.Display()
	}
	return s
}

func customersByID() map[string]*client.Customer {
	all, err := client.Customers()
	if err != nil {
		die("%v", err)
	}
	m := map[string]*client.Customer{}
	for i := range all {
		m[all[i].ID] = &all[i]
	}
	return m
}

// clientListServers: `client list --servers` — contract, parsed by wpsite. One line per
// client: id, local name, team name, customer id, customer name shown, customer's team
// name. Columns that don't apply are empty.
func clientListServers() {
	must(client.EnsureIDs())
	all, err := client.All()
	if err != nil {
		die("%v", err)
	}
	byID := customersByID()
	for _, c := range all {
		cu := byID[c.Customer]
		if cu == nil {
			cu = &client.Customer{}
		}
		fmt.Println(strings.Join([]string{c.ID, c.Name, c.TeamName, cu.ID, cu.Display(), cu.TeamName}, "\t"))
	}
}

func summaries(cs []client.Client) []clientSummary {
	out := make([]clientSummary, 0, len(cs))
	byID := customersByID()
	for _, c := range cs {
		out = append(out, summary(c, byID[c.Customer]))
	}
	return out
}

// clientFind prints the clients matching a name, domain (any spelling: URL, www., …)
// or ssh target — best match first, one per line. Exit 1 when nothing matches.
func clientFind(args []string) {
	args, asJSON := popBool(args, "--json")
	if len(args) != 1 {
		die("usage: mandos client find <text> [--json]")
	}
	found, err := client.Find(args[0])
	if err != nil {
		die("%v", err)
	}
	if asJSON {
		printJSON(summaries(found))
	} else {
		for _, c := range found {
			fmt.Println(c.Name)
		}
	}
	if len(found) == 0 {
		fmt.Fprintf(os.Stderr, "mandos: no client matches %q (all clients: mandos client list --json)\n", args[0])
		os.Exit(1)
	}
}

func clientGet(args []string) {
	args, asJSON := popBool(args, "--json")
	if len(args) < 1 {
		die("usage: mandos client get <name> [<key>] [--json]")
	}
	name := localName(args[0])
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
	args[0] = localName(args[0])
	if err := client.Set(args[0], args[1], args[2]); err != nil {
		die("%v", err)
	}
	noteTeamLinked(args[0], args[1])
}

// noteTeamLinked tells (on stderr) that an access field of a team-linked client is
// overwritten by the next import if the team file sets it.
func noteTeamLinked(name, key string) {
	if !client.IsTeamField(key) {
		return
	}
	if o, _ := client.GetField(name, "origin"); o == client.OriginTeam {
		if key == "port" { // the port goes with the team's target (team.Entry.Fields)
			fmt.Fprintf(os.Stderr, "mandos: note: %s is linked to the team registry — the next mandos client import resets the port to the team's\n", name)
			return
		}
		fmt.Fprintf(os.Stderr, "mandos: note: %s is linked to the team registry — if the team sets %s, the next mandos client import overwrites it\n", name, key)
	}
}

// clientName prints the local name of the client with this id; exit 1 if none.
func clientName(args []string) {
	if len(args) != 1 {
		die("usage: mandos client name <id>")
	}
	n, err := client.NameOf(strings.ToLower(args[0]))
	if err != nil {
		die("%v", err)
	}
	if n == "" {
		die("no client with id %s", args[0])
	}
	fmt.Println(n)
}

func clientRename(args []string) {
	reset := len(args) == 2 && args[1] == "--reset"
	if len(args) != 2 {
		die("usage: mandos client rename <name> (<new-name> | --reset)")
	}
	args[0] = localName(args[0])
	if reset {
		n, err := client.ResetName(args[0])
		if err != nil {
			die("%v", err)
		}
		fmt.Printf("%q has the team's name %q again and follows the team's renames.\n", args[0], n)
		return
	}
	if err := client.Rename(args[0], args[1]); err != nil {
		die("%v", err)
	}
	fmt.Printf("Renamed client %q to %q (same id).\n", args[0], args[1])
}

func clientUnset(args []string) {
	if len(args) != 2 {
		die("usage: mandos client unset <name> <key>")
	}
	args[0] = localName(args[0])
	if err := client.Unset(args[0], args[1]); err != nil {
		die("%v", err)
	}
	noteTeamLinked(args[0], args[1])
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
	refuseTeamName(name)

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
	if *identity == "" {
		chooseKeyOnce(nil)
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
	args[0] = localName(args[0])
	origin, _ := client.GetField(args[0], "origin")
	if err := client.Remove(args[0]); err != nil {
		die("%v", err)
	}
	fmt.Printf("Removed client %q.\n", args[0])
	if origin == client.OriginTeam {
		fmt.Fprintln(os.Stderr, "mandos: it came from the team registry — mandos client import won't bring it back (unless: mandos client import --include-ignored)")
	}
}

// parseSetupKeyArgs pulls the client name, the optional --identity and --all out of
// `client setup-key` arguments, accepting the name either before or after the flags.
//
// Go's flag package stops parsing at the first non-flag argument, so the documented
// order (`setup-key <name> --identity <key>`, which is also how wpsite's
// _client_setup_ssh_key calls us) would otherwise leave --identity unparsed and land
// in the usage error. Parse in a loop instead, collecting positionals as we go.
func parseSetupKeyArgs(args []string) (name, identity string, all bool, err error) {
	fs := flag.NewFlagSet("client setup-key", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	id := fs.String("identity", "", "SSH private key to install")
	allFlag := fs.Bool("all", false, "every client whose server doesn't know the key yet")
	var pos []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			return "", "", false, err
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		rest = rest[1:]
	}
	if *allFlag && len(pos) == 0 {
		return "", *id, true, nil
	}
	if len(pos) != 1 || *allFlag {
		return "", "", false, fmt.Errorf("usage: mandos client setup-key <name> [--identity <key>]  |  mandos client setup-key --all [--identity <key>]")
	}
	return pos[0], *id, false, nil
}

func clientSetupKey(args []string) {
	name, identity, all, err := parseSetupKeyArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(helpTexts["client setup-key"])
		return
	}
	if err != nil {
		die("%v", err)
	}
	if identity == "" {
		chooseKeyOnce(nil)
	}
	if all {
		setupKeyAll(identity)
		return
	}
	name = localName(name)
	target, err := client.GetField(name, "ssh")
	if err != nil {
		die("%v", err)
	}
	if target == "" {
		die("client %q has no ssh target", name)
	}
	if remote.IsMstudio(target) {
		die("%s is an mStudio site — your key belongs in your mStudio profile (onboarding), mandos can't install it there", name)
	}
	port, _ := client.GetField(name, "port")
	already, err := remote.InstallKey(target, port, identity)
	if err != nil {
		if errors.Is(err, remote.ErrPromptTimeout) {
			die("%v after %s — run it yourself in a terminal: mandos client setup-key %s", err, remote.PromptTimeout, name)
		}
		die("%v", err)
	}
	which := ""
	if k := identity; k != "" || remote.DefaultIdentity != "" {
		if k == "" {
			k = remote.DefaultIdentity
		}
		which = ": " + filepath.Base(k)
	}
	if already {
		fmt.Printf("SSH key OK for %s (it already worked%s — nothing installed).\n", target, which)
		return
	}
	fmt.Printf("SSH key OK for %s (installed%s).\n", target, which)
}

func clientHas(args []string) {
	if len(args) != 1 {
		die("usage: mandos client has <name>")
	}
	ok, err := client.Has(localName(args[0]))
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
	teamSync()
	setupHint()
	name := args[0]
	rest := args[1:]
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	c := sshClient(name)
	// The connection stays open for ControlPersist after we exit: the next call (an
	// agent runs each command as a new process) reuses it without a new handshake.
	batch := batchMode()
	code, tail, err := remote.Exec(c.SSH, c.Port, remote.ExecOpts{Batch: batch}, rest...)
	if err != nil {
		die("%v", err)
	}
	explainSSHFailure(name, code, tail, batch)
	os.Exit(code)
}

// sshClient loads a client that must have an ssh target.
func sshClient(name string) *client.Client {
	c, err := client.Get(localName(name))
	if err != nil {
		die("%v", err)
	}
	if c.SSH == "" {
		die("client %q has no ssh target", name)
	}
	return c
}

// batchMode: never let ssh prompt when nobody can answer. Without a terminal on stdin
// (an agent, a script, a pipe) a passphrase/password prompt would hang instead of
// failing. MANDOS_BATCH=1|0 overrides.
func batchMode() bool {
	switch strings.ToLower(os.Getenv("MANDOS_BATCH")) {
	case "1", "yes", "on", "true":
		return true
	case "0", "no", "off", "false":
		return false
	}
	return !remote.StdinIsTerminal()
}

// explainSSHFailure adds a one-line "what now" to stderr when ssh itself failed
// (exit 255) for a reason the user can fix.
func explainSSHFailure(name string, code int, stderrTail string, batch bool) {
	if code != 255 {
		return
	}
	switch remote.Classify(stderrTail) {
	case remote.FailAuth:
		if id := remote.DefaultIdentity; id != "" {
			if t, _ := client.GetField(name, "ssh"); remote.IsMstudio(t) {
				fmt.Fprintf(os.Stderr, "mandos: mStudio refused your key %s (mandos logs in with this key only) → add %s.pub to your mStudio profile\n", tildePath(id), tildePath(id))
			} else {
				fmt.Fprintf(os.Stderr, "mandos: the server refused your key %s (mandos logs in with this key only) → mandos client setup-key %s\n", tildePath(id), name)
			}
		} else {
			fmt.Fprintf(os.Stderr, "mandos: the server refused key login → mandos client setup-key %s\n", name)
		}
		if batch {
			fmt.Fprintln(os.Stderr, "mandos: if your key has a passphrase, it must be in the ssh agent (no prompts without a terminal) → ssh-add --apple-use-keychain ~/.ssh/id_ed25519")
		}
	case remote.FailHostKey:
		fmt.Fprintf(os.Stderr, "mandos: the server's host key is unknown or has CHANGED — a person must verify it (run mandos ssh %s once in a terminal); don't delete known_hosts entries blindly\n", name)
	}
}

// ---------------------------------------------------------------------------
// wp
// ---------------------------------------------------------------------------

// cmdWP runs WP-CLI in the client's WordPress install:
//
//	mandos wp [--dry] <name> [--dry --] <wp-args…>   →   ssh <target> wp --path=<wp_root> <wp-args…>
//
// Every argument is quoted for the remote shell on its own, so values with spaces or
// quotes arrive as they were given. stdout is wp's, untouched (--format=json pipes);
// the exit code is wp's.
func cmdWP(args []string) {
	if len(args) < 1 {
		die("usage: mandos wp <name> [--] <wp-cli args…> (try: mandos wp --help)")
	}
	helpIfFirst(args, "wp")
	teamSync()
	setupHint()
	dry := false
	for len(args) > 0 && args[0] == "--dry" {
		dry, args = true, args[1:]
	}
	if len(args) < 1 {
		die("usage: mandos wp [--dry] <name> [--] <wp-cli args…>")
	}
	name, rest := args[0], args[1:]
	// Between the name and an explicit "--" only mandos options may stand; without "--"
	// everything after the name belongs to wp.
	for i, a := range rest {
		if a != "--" {
			continue
		}
		for _, o := range rest[:i] {
			if o != "--dry" {
				die("unknown option %q before -- (wp's arguments go after --; try: mandos wp --help)", o)
			}
			dry = true
		}
		rest = rest[i+1:]
		break
	}
	if len(rest) == 0 {
		die("nothing to run — e.g. mandos wp %s -- option get home", name)
	}
	c := sshClient(name)
	if c.WPRoot == "" {
		die("client %q has no wp_root (not a WordPress site?)", name)
	}
	line := remote.Quote(append([]string{"wp", "--path=" + c.WPRoot}, rest...)...)
	if dry {
		where := c.SSH
		if c.Port != "" && c.Port != "22" {
			where += " (port " + c.Port + ")"
		}
		fmt.Fprintf(os.Stderr, "mandos: would run on %s: %s\n", where, line)
		return
	}
	batch := batchMode()
	opts := remote.ExecOpts{Batch: batch, TTY: !batch && stdoutIsTerminal()} // `wp shell` needs a tty
	code, tail, err := remote.Exec(c.SSH, c.Port, opts, line)
	if err != nil {
		die("%v", err)
	}
	explainSSHFailure(name, code, tail, batch)
	if code == 127 && strings.Contains(tail, "not found") {
		fmt.Fprintln(os.Stderr, "mandos: is WP-CLI installed on that server (wp in the PATH of a non-interactive shell)?")
	}
	os.Exit(code)
}

func stdoutIsTerminal() bool {
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// ---------------------------------------------------------------------------
// mux
// ---------------------------------------------------------------------------

// cmdMux inspects / closes the shared SSH connections that mandos ssh|wp leave open
// for a short while (ControlPersist).
func cmdMux(args []string) {
	if len(args) < 1 {
		die("usage: mandos mux <status|close> [<name>] (try: mandos mux --help)")
	}
	helpIfFirst(args, "mux")
	if len(args) > 1 {
		helpIfFirst(args[1:], "mux "+args[0])
	}
	switch args[0] {
	case "status":
		if len(args) != 2 {
			die("usage: mandos mux status <name>")
		}
		setupHint()
		c := sshClient(args[1])
		if remote.MasterRunning(c.SSH, c.Port) {
			fmt.Println("open")
			return
		}
		fmt.Println("closed")
		os.Exit(1)
	case "close":
		switch len(args) {
		case 1:
			remote.CloseMux()
		case 2:
			setupHint()
			c := sshClient(args[1])
			_ = remote.CloseMaster(c.SSH, c.Port) // not open = nothing to close
		default:
			die("usage: mandos mux close [<name>]")
		}
	default:
		die("unknown mux subcommand %q (try: mandos mux --help)", args[0])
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
	switch args[0] {
	case "folders":
		cloudFolders(args[1:])
		return
	case "follow":
		teamSync()
		cloudFollow(args[1:])
		return
	}
	if args[0] != "path" && args[0] != "available" {
		die("unknown cloud subcommand %q (try: mandos cloud --help)", args[0])
	}
	if len(args) < 2 {
		die("usage: mandos cloud %s <name>", args[0])
	}
	teamSync()
	setupHint()
	c, err := client.Get(localName(args[1]))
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
		die("usage: mandos config get <team-config|cloud-base|local|clients|mstudio-user|admin|identity>")
	}
	switch args[0] {
	case "admin":
		if config.IsAdmin() {
			fmt.Println("yes")
		} else {
			fmt.Println()
		}
	case "clients":
		fmt.Println(config.ClientsPath())
	case "mstudio-user":
		u, err := config.MstudioUser()
		if err != nil {
			die("%v", err)
		}
		fmt.Println(u)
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
	case "identity":
		fmt.Println(config.Identity())
	default:
		die("unknown config key %q (want: team-config|cloud-base|local|clients|mstudio-user|admin|identity)", args[0])
	}
}

func configPath() {
	fmt.Printf("local:      %s\n", config.LocalPath())
	clients := config.ClientsPath()
	if _, err := os.Stat(clients); err != nil {
		fmt.Printf("clients:    %s  [not created yet]\n", clients)
	} else {
		fmt.Printf("clients:    %s\n", clients)
	}
	team, err := config.TeamPath()
	if err != nil {
		die("%v", err)
	}
	if team == "" {
		fmt.Println("team:       (none — nothing to import from)")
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
	if u, _ := config.MstudioUser(); u == "" {
		fmt.Println("mStudio:    (no mstudio_user — mStudio sites can't be imported)")
	} else {
		fmt.Printf("mStudio:    %s\n", u)
	}
	if id := config.Identity(); id == "" {
		fmt.Println("key:        (none chosen — mandos key use <name>)")
	} else {
		fmt.Printf("key:        %s\n", tildePath(id))
	}
	if config.IsAdmin() {
		fmt.Println("admin:      yes (may write the team registry)")
	}
}

func configInit(args []string) {
	fs := flag.NewFlagSet("config init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	team := fs.String("team-config", "", "path to the shared clients YAML on Drive")
	cloudBase := fs.String("cloud-base", "", "Google Drive projects root")
	mstudio := fs.String("mstudio-user", "", "your mStudio login (the per-user SSH prefix)")
	admin := fs.String("admin", "", "yes|no: may this machine write the team registry")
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
	if *mstudio != "" {
		l.MstudioUser = strings.TrimSpace(*mstudio)
	}
	switch strings.ToLower(*admin) {
	case "":
	case "yes", "true", "1", "on":
		l.Admin = true
	case "no", "false", "0", "off":
		l.Admin = false
	default:
		die("--admin takes yes or no, got %q", *admin)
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

// setupHint prints one line on stderr when this machine was never set up (no local
// config, no MANDOS_TEAM_CONFIG) — so "client not found" & co. come with what to do.
func setupHint() {
	switch {
	case !config.Configured():
		fmt.Fprintln(os.Stderr, "mandos: "+config.SetupHint)
	case config.NeedsImport():
		fmt.Fprintln(os.Stderr, "mandos: "+config.ImportHint)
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

  list [--json] [--ids] [--servers]      client names, one per line (--ids: "id<TAB>name")
  find <text> [--json]                   clients matching a name, domain or ssh target
  get <name> [<key>] [--json]            all fields, or one value (empty if unset)
  set <name> <key> <value>               set one field (comment-preserving)
  unset <name> <key>                     remove one field (comment-preserving)
  add [<name>]                           add a client — on a terminal a wizard asks for
                                         everything (see: mandos client add --help)
  edit <name>                            change a client, guided (Enter keeps a value)
  rename <name> (<new-name> | --reset)   your own name for it (--reset: the team's again)
  remove <name>                          delete a client entry (alias: rm)
  setup-key <name> [--identity <key>]    (re)install your SSH key on the client's server
  setup-key --all                        … on every server that doesn't know it yet
  keys <name> [--json]                   does your key log in there? which OTHER keys of yours do?
  remove-key <name> <key>                take one of your other keys off that server
  has <name>                             exit 0 if the client exists, else 1
  name <id>                              the local name of the client with this id
  import [--dry-run] [--json] …          bring the team's clients into your registry

mandos holds ACCESS only: ssh, port (only if not 22), wp_root (absent = not a
WordPress site), cloud_folder, domain. Tool settings belong in the tools' own registries.
The registry is local (mandos config get clients). Every client has an immutable id
(UUID); names are yours to change. origin: team marks a client linked to the team file.

<name> is the local name or the team's — both always work. A customer's name works too
when it has exactly one server; with several, mandos lists them and exits 1.
`,
	"customer": `Usage: mandos customer <subcommand>

A customer groups its servers (each one a client: mandos client …) and owns one Drive
project folder.

  list [--json]                          the customers here with their servers
  rename <customer> (<name> | --reset)   your own name for a customer, shown on this Mac

Customers and their servers come from the team file; admins change them with
mandos team customer … / mandos team add … --customer <name>.
`,
	"customer list": `Usage: mandos customer list [--json]

Prints one customer per line with its servers. A name you chose is followed by the
team's in brackets. A client without a customer stands for itself.
`,
	"customer rename": `Usage: mandos customer rename <customer> (<your name for it> | --reset)

Sets the name shown for a customer on this Mac — any text ("Sparkasse Köln"). The team's
name keeps working everywhere. --reset goes back to the team's name.
`,
	"client list": `Usage: mandos client list [--json] [--ids] [--servers]

Prints every client name, one per line, in registry order. --ids: "id<TAB>name" per
line (tools key their own data by the id, which survives renames). --servers: six
tab-separated columns per line — id, name, team name, customer id, customer name (yours,
else the team's), customer's team name; empty where it doesn't apply. --json: a list of
objects with the access fields (name, id, origin, ssh, port, wp_root, domain,
cloud_folder) plus team_name and customer.
`,
	"client name": `Usage: mandos client name <id>

Prints the local name of the client with this id; exits 1 when no client has it.
`,
	"client import": `Usage: mandos client import [--dry-run] [--json] [--include-ignored] [--no-probe]
                          [--link <id>] [--as <id>=<name>] [--drop <name>] | --auto

Brings the clients of the team file (mandos config get team-config) into your local
registry. Run it any time — it matches by id, so clients you renamed stay linked.
The team's names work on every Mac: if the team starts using a name you gave another
client, yours goes back to its team name (with a notice).

  new in the team        → added under the team's name (origin: team)
  linked, team changed   → the fields the team sets are updated (yours stay otherwise)
  renamed in the team    → your copy follows, unless you gave it a name of your own
  you removed it before  → skipped (--include-ignored brings it back)
  no longer in the team  → asked: remove it here? (default: keep)
  name taken locally     → asked: same site (link it) or import under another name
  mStudio site           → ssh is <your mStudio login>@<the team's mstudio part>;
                           asks for your login once (mandos config init --mstudio-user)

Afterwards every imported server is tested (unless --no-probe): servers that don't know
your key yet → mandos client setup-key --all.

Without a terminal nothing is asked: clashes are imported as <name>-team, dropped
clients are kept. The GUI decides instead with:
  --link <id>          link the same-named local client to that team entry
  --as <id>=<name>     import that team entry under <name>
  --drop <name>        remove that client the team no longer has
--dry-run shows the plan without writing; --json prints it (or the result) as JSON.

--auto applies only what needs no decision — new team clients and changed team fields —
and leaves name clashes, dropped clients and the mStudio question untouched (listed with
their plan action, as in --dry-run). It never asks. The GUI runs it on its own so team
changes arrive without anyone opening the import.
`,
	"client rename": `Usage: mandos client rename <name> (<new-name> | --reset)

Changes a client's local name. Its id, fields and comments stay — tools that key their
data by the id keep working, and a team-linked client stays linked. The team's name for it
still works in every command. A name the team uses for another client or customer is
refused. --reset: the team's name again, following the team's renames.
`,
	"client find": `Usage: mandos client find <text> [--json]

Prints the clients whose name (yours or the team's), customer, domain, Drive folder or
ssh target contains <text>
(case-insensitive), one name per line — exact hits first. A domain may be given any
way it's written: muster-gmbh.de, www.muster-gmbh.de, https://muster-gmbh.de/kontakt.
Exits 1 (and prints nothing on stdout) when no client matches.
`,
	"client get": `Usage: mandos client get <name> [<key>] [--json]

Without <key>: every field of the client ("key: value" per line, or --json).
With <key>: just that value. A field that isn't set prints an empty line and exits 0;
an unknown client exits 1.
`,
	"client set": `Usage: mandos client set <name> <key> <value>

Sets one field, creating the client (with a new id) if needed. Comments in the registry
survive. The id can't be set. On a team-linked client, an access field the team file
sets is overwritten again by the next mandos client import.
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
A client imported from the team registry is remembered as removed, so mandos client
import doesn't bring it back (unless --include-ignored).
`,
	"client setup-key": `Usage: mandos client setup-key <name> [--identity <key>]
       mandos client setup-key --all [--identity <key>]

(Re)installs your key for client servers (mandos key show) on the client's server:
probes key auth with exactly that key first, then ssh-copy-id, then a manual
authorized_keys append. With several keys and none chosen it asks once on a terminal
which one is yours and remembers it (mandos key use); without a terminal ssh's default
key is used. --identity installs another key this one time. Creates a local key if you
have none. Password prompts go to the terminal, or a native dialog without one.

--all: tests every client's server at once and installs the key only where it's
missing — one password per server account, asked one after another, with the client
named before each prompt. mStudio sites are never touched: their keys live in your
mStudio profile. Exits 1 if any server still refuses your key afterwards.
`,
	"client keys": `Usage: mandos client keys <name> [--json]

Checks your keys against the client's server, each on its own (no password, nothing
changed): does YOUR key for client servers log in, and which of your OTHER keys in
~/.ssh still get in there too. Status of your key: ok | missing (the server answers
but doesn't take it → mandos client setup-key <name>) | unreachable | host-key | none
(no key chosen → mandos key use) | gone (the chosen file is missing). Other keys are
listed only for agenturserver accounts (mStudio keys live in your mStudio profile).
`,
	"client remove-key": `Usage: mandos client remove-key <name> <key>

Removes one of your OTHER keys (a name in ~/.ssh or a path) from the server's
~/.ssh/authorized_keys, so only your key for client servers stays. Refuses unless your
own key logs in first; never removes your chosen key, nor a line the team placed
(comment mandos:<person> — an admin removes that in the people section). Every other
line stays byte for byte; refuses if the file changed while it ran; keeps
authorized_keys.mandos-backup and restores it if your login fails afterwards.
`,
	"client has": `Usage: mandos client has <name>

Exits 0 if the client exists, 1 if not. Prints nothing.
`,
	"ssh": `Usage: mandos ssh <name> [--] <command> [args…]

Runs a command on the client's server and exits with its exit code. Everything after
the name (or after --) goes to the server unchanged — ssh joins it with spaces and the
remote shell parses it, so quote as you would for ssh. For WP-CLI use mandos wp.

The connection stays open ~2 minutes after the last command, so the next mandos ssh /
mandos wp to the same server skips the handshake (see: mandos mux --help).
Without a terminal on stdin nothing is ever prompted (BatchMode): a key that needs a
passphrase must be in the ssh agent, otherwise it fails at once with a hint.
MANDOS_BATCH=1|0 forces this on/off.
`,
	"wp": `Usage: mandos wp [--dry] <name> [--] <wp-cli args…>

Runs WP-CLI in the client's WordPress install:  wp --path=<wp_root> <wp-cli args…>
Each argument is quoted for the server on its own, so values with spaces or quotes
need no extra quoting:

  mandos wp acme -- option get blogname
  mandos wp acme -- search-replace 'http://old url' 'https://new url' --dry-run
  mandos wp acme -- post list --format=json | jq length

stdout is WP-CLI's, untouched; the exit code is WP-CLI's. A client without wp_root is
refused (not a WordPress site). --dry prints the command line the server would run
(to stderr) instead of running it. Connection reuse and the no-prompt rule as for mandos ssh.
`,
	"mux": `Usage: mandos mux <subcommand>

  status <name>    "open" + exit 0 if a shared connection to the client's server is
                   open, else "closed" + exit 1
  close [<name>]   close that client's shared connection — or, without a name, all of
                   yours

mandos ssh / mandos wp leave the connection open for ~2 minutes after the last command
so the next one skips the handshake. Closing is never required.
`,
	"mux status": `Usage: mandos mux status <name>

Prints "open" (exit 0) when a shared SSH connection to the client's server is open,
else "closed" (exit 1).
`,
	"mux close": `Usage: mandos mux close [<name>]

Closes the shared SSH connection to the client's server; without a name, all of yours.
`,
	"agents": `Usage: mandos for AI agents (Claude Code & co.)

mandos is the source of truth for how to reach a client's server. Never guess SSH
addresses, users, ports or WordPress paths — ask mandos.

1. Find the client (people say domains, mandos wants the client ID):
     mandos client find muster-gmbh.de          → muster-gmbh   (exit 1: no match)
     mandos client list --json                  → every client with its access fields
     mandos customer list                       → customers with their servers
   A customer can have several servers (the running site, a relaunch, a Nextcloud); each
   is a client of its own. When mandos says "… has several servers" it lists them: ask
   the user which one, never pick one yourself.
2. Look at it (optional):
     mandos client get muster-gmbh --json
3. Run WP-CLI in its WordPress install (quoting is handled per argument):
     mandos wp muster-gmbh -- option get blogname
     mandos wp muster-gmbh -- post list --format=json
4. Anything else on the server:
     mandos ssh muster-gmbh -- 'cd html && ls -la'

Consecutive calls reuse one SSH connection (open ~2 min). Exit codes are the remote
command's; mandos' own messages go to stderr, prefixed "mandos:".

Needs a person (a terminal or a dialog), so don't run these on your own:
  client add / client edit without flags (wizards), client setup-key (password
  dialog — gives up after 2 minutes). To change a field: mandos client set|unset.
When mandos prints "→ mandos client setup-key <name>" or a passphrase/host-key hint,
stop and tell the user — don't work around it with raw ssh. mandos logs in with the
user's chosen key only (mandos key show); never change it (mandos key use) yourself.

Snippet for ~/.claude/CLAUDE.md (everything else lives here, in the installed mandos):

  ## Client servers
  Access to client servers only via mandos — run "mandos help agents" before the first use.
  Never guess SSH addresses; never run mandos client add/edit/setup-key yourself.
`,
	"team": `Usage: mandos team <subcommand>

The team file (mandos config get team-config) is the shared list colleagues import
from (mandos client import). Everyone may list it; changes need admin: true in your
local settings (mandos config init --admin yes).

  list [--ids] [--json]                 team clients, one per line (--ids: "id<TAB>name")
  assign-ids                            give every entry without an id one (once, admin)
  tidy [--dry-run]                      mandos header, stray comments removed, data unchanged
  add <name> (--ssh … | --mstudio …) (--wp-root <p> | --no-wordpress) [options]
  add --from-local <client> [<name>]    publish one of your clients (keeps its id)
  edit <name> [--ssh … | --mstudio …] [options]
                                        change several fields in one safe write; can
                                        switch agenturserver ↔ mStudio (the id stays)
  set <name> <key> <value>              change one field (ssh, mstudio, port, wp_root,
  unset <name> <key>                    domain, cloud_folder)
  rename <name> <new-name>              change the team name (the id stays)
  remove <name>                         delete an entry (alias: rm)

  customer list|add|rename|move|remove  customers: one Drive folder, one or more servers
  migrate-customers [--apply]           once: give every client a customer of its own

  people [--json]                       who may reach which servers, with key fingerprints
  person add|add-key|remove-key|access|remove …
                                        manage people and their public keys (pasted by you)
  keys plan [--json]                    compare every server's authorized_keys with the list
  keys apply [--yes]                    put keys on / take keys off the servers

Every change re-reads the file and refuses to write if it changed meanwhile (Drive has
no locking).
`,
	"team tidy": `Usage: mandos team tidy [--dry-run]

Rewrites the team file in mandos's own form: the "Managed by mandos" header on top and
no other comments (left-overs from hand edits or older tools). Data is never changed —
the result is checked to hold exactly the same values, otherwise nothing is written.
--dry-run prints the result instead. The team file is changed only through mandos,
never by hand.
`,
	"team list": `Usage: mandos team list [--ids] [--json]

Prints the team file's client names, one per line. --ids: "id<TAB>name" (entries
without an id are left out). --json: every entry with its fields, any problem that
keeps it from being imported, and the name of your client linked to it.
`,
	"team assign-ids": `Usage: mandos team assign-ids

Gives every team entry without an id a new one (comments survive). Run once by an
admin before colleagues import — import refuses entries without an id.
`,
	"team add": `Usage: mandos team add <name> (--ssh <user@host> | --mstudio <app@ssh.<cluster>.project.host>)
                       (--wp-root <path> | --no-wordpress) [--port <n>] [--domain <d>] [--cloud-folder <f>]
                       [--customer <customer> | --new-customer <customer>]
       mandos team add --from-local <client> [<name>] [--customer <c> | --new-customer <c>]

Adds a client to the team file with a new id. Agenturserver: --ssh with the shared
account. mStudio: --mstudio with the target WITHOUT a login — every colleague's import
puts their own mStudio login in front.

--customer adds it as another server of that customer: the Drive folder is the customer's.
Name servers neutrally (ksk-2026, not ksk-live — the role changes on the day of the
switch). --new-customer creates the customer along with its first server. With neither, a
customer of the same name is created (once the team file has customers).

--from-local publishes one of YOUR clients under its id (an mStudio target loses your
login prefix) and links it (origin: team), so nothing is duplicated.
`,
	"team edit": `Usage: mandos team edit <name> [--ssh <user@host> | --mstudio <app@ssh.<cluster>.project.host>]
                        [--port <n>] [--wp-root <path> | --no-wordpress] [--domain <d>]
                        [--cloud-folder <f>] [--dry-run] [--json]

Changes several fields of a team entry in ONE write: either all of them are saved or
none (the entry must stay importable). Only the flags you give change anything; an
empty value removes the field (--domain "", --port "").

Switching the access type is one step and keeps the id: --mstudio on an agenturserver
entry drops its ssh and port, --ssh on an mStudio entry drops its mstudio target.
Colleagues get the new target (and port) at their next mandos client import.

A Drive folder belongs to the customer: --cloud-folder changes it for the customer and all
its servers in the same write.

--dry-run prints what would change without writing; --json prints the changes as
[{"Key","From","To"}] (for the GUI). Prints "No changes." when nothing differs.
`,
	"team people": `Usage: mandos team people [--json]

Lists the people in the team file: their public keys (type, SHA256 fingerprint,
comment) and which clients they may reach ("all" includes clients added later).
`,
	"team person": `Usage: mandos team person <subcommand>

People are colleagues whose public key an ADMIN pasted into the team file. Nothing
here touches a server — that is mandos team keys apply.

  add <name> <public key>               add someone (name: lowercase, e.g. anna)
  add-key <name> <public key>           another key for them (a second Mac)
  remove-key <name> <SHA256:…>          drop one key (by fingerprint)
  access <name> (--all | --none | [--customer <customer>]… [<client>…])
                                        set which clients they may reach
  remove <name>                         delete them (alias: rm)

Give "-" instead of the key to read it from stdin.
`,
	"team person add": `Usage: mandos team person add <name> <public key>

Adds a person with one public key (the contents of their ~/.ssh/id_ed25519.pub) and no
access yet. Private keys, damaged or truncated keys are refused. Prints the key's
fingerprint — compare it with the sender's: ssh-keygen -lf ~/.ssh/id_ed25519.pub
`,
	"team person add-key": `Usage: mandos team person add-key <name> <public key>

Adds another public key to a person (e.g. a second Mac).
`,
	"team person remove-key": `Usage: mandos team person remove-key <name> <SHA256:fingerprint>

Removes one key from a person (fingerprints: mandos team people). The key leaves the
servers at the next mandos team keys apply.
`,
	"team person access": `Usage: mandos team person access <name> (--all | --none | [--customer <customer>]… [<client>…])

Sets which agenturserver clients the person may reach (team names or ids; replaces the
previous list). --customer: every server of that customer, also ones added later. --all
also covers clients added later. mStudio sites can't be given —
access there comes from the person's mStudio profile.
`,
	"team person remove": `Usage: mandos team person remove <name>      (alias: rm)

Deletes the person from the team file. Their keys leave the servers at the next
mandos team keys apply.
`,
	"team keys": `Usage: mandos team keys <plan|apply>

  plan [--json]     read every agenturserver account's ~/.ssh/authorized_keys (with
                    YOUR key) and show what would change
  apply [--yes]     show the plan, ask, then write the accounts that differ
                    (--yes --json: no output but a JSON result per account)

mandos only ever removes lines it wrote itself (comment "mandos:<person>") and never
your own keys; other keys are shown and left alone. Each write keeps
~/.ssh/authorized_keys.mandos-backup, refuses if the file changed meanwhile, and logs
in again afterwards — if your login fails, the backup is restored. mStudio sites are
never touched.
`,
	"team keys plan": `Usage: mandos team keys plan [--json]

Reads every agenturserver account's authorized_keys and shows, per account: keys to
add (+), keys already there that get the mandos marker (~), keys to remove (−), your
own keys that stay (!) and other keys mandos leaves alone (?). Writes nothing.
`,
	"team keys apply": `Usage: mandos team keys apply [--yes] [--json]

Shows the plan, asks for confirmation (--yes: don't ask — needed without a terminal),
then writes each account that differs. See mandos team keys --help for the safeguards.

--json (with --yes): prints the plan as JSON instead, each account with its "outcome":
written | failed (see "error") | unchanged | skipped (not reachable/checkable). Exits 0
once the servers were looked at; failures are in the JSON.
`,
	"team set": `Usage: mandos team set <name> <key> <value>

Changes one access field of a team entry: ssh, mstudio, port, wp_root, domain,
cloud_folder (for all servers of the customer). Refused if the entry would become unimportable. Colleagues get the change
at their next mandos client import.
`,
	"team unset": `Usage: mandos team unset <name> <key>

Removes one field of a team entry. Refused if the entry would become unimportable.
`,
	"team rename": `Usage: mandos team rename <name> <new-name>

Changes the team name. The id stays, so colleagues' clients stay linked. The new name
reaches everyone who hasn't chosen an own name for it.
`,
	"team customer": `Usage: mandos team customer <subcommand>

A customer groups servers (the team file's clients) and owns the Drive project folder.

  list [--json]                         customers, Drive folder, servers (for everyone)
  add <name> [--cloud-folder <f>]       a customer without servers yet
  rename <name> <new-name>              change its team name (the id stays)
  move <server> <customer>              put a server into another customer
  remove <name>                         delete a customer without servers (alias: rm)

A customer may have the same name as one of its own servers, never as another's.
`,
	"team customer list": `Usage: mandos team customer list [--json]

Prints the team file's customers with their Drive folder and servers.
`,
	"team customer add": `Usage: mandos team customer add <name> [--cloud-folder <folder>]

Adds a customer without servers. Usually you create it with its first server instead:
mandos team add <server> --new-customer <name> …
`,
	"team customer rename": `Usage: mandos team customer rename <name> <new-name>

Changes the customer's team name. Its id and its servers (and their names) stay.
`,
	"team customer move": `Usage: mandos team customer move <server> <customer>

Puts a server into another customer, whose Drive folder it takes over (backups already
made stay where they are). People who reached it through the old customer keep their access
to it. An old customer left without servers is removed.
`,
	"team customer remove": `Usage: mandos team customer remove <name>      (alias: rm)

Deletes a customer. Refused while it has servers (mandos team remove <server>).
`,
	"team migrate-customers": `Usage: mandos team migrate-customers [--apply] [--json]

Gives every client without a customer one of the same name, with its Drive folder. It
only adds to the team file — nothing is renamed or removed — and keeps a copy of it next
to it. Colleagues don't have to update. Shows what it would do; --apply does it. Running
it again only looks at clients that still have no customer.
`,
	"team remove": `Usage: mandos team remove <name>      (alias: rm)

Deletes the entry from the team file. Colleagues are asked at their next import whether
to remove their copy; nobody loses anything silently.
`,
	"cloud": `Usage: mandos cloud <subcommand>

  base                 the Drive projects root (cloud_base); empty when unset
  path <name>          the client's project folder: <cloud_base>/<cloud_folder|domain>
  available <name>     exit 0 if that folder exists (Drive mounted), else 1
  folders [--match <domain>] [--json]
                       the project folders on the Drive (those that fit a domain)
  follow <name> <domain>
                       the site moved: use the existing folder <domain> from now on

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
	"cloud folders": `Usage: mandos cloud folders [--match <domain>] [--json]

Lists the project folders under cloud_base, one per line. With --match only those that
fit the domain (separator-insensitive, the folder named exactly like it first, max 9).
--json: {"base", "mounted", "domain", "exact", "matches"} — exact is the folder named
like the domain ("" = none); mounted false = Google Drive isn't mounted (exit 0).
`,
	"cloud follow": `Usage: mandos cloud follow <name> <new-domain>

The site moved to <new-domain> and its project folder <cloud_base>/<new-domain> exists:
sets cloud_folder and domain to it. For a team client the team file is changed — for
everyone, so the next import doesn't undo it (no admin switch needed: it only ever
follows a folder that exists). Exits 1 and changes nothing when the folder is missing,
or when the customer has several servers: they share one folder, so an admin decides.
wpsite runs it when a backup shows that the site lives on a new domain.
`,
	"server": `Usage: mandos server <subcommand>

  scan <ssh-login> [--port <n>] [--identity <key>] [--no-key] [--json]
                       find out what the server holds: reachable, key login,
                       WordPress installs, live domain, Drive project folder
`,
	"server scan": `Usage: mandos server scan <ssh-login> [--port <n>] [--identity <key>] [--no-key] [--json]

Everything mandos can learn from an SSH login, for a new client — nothing is written:

  1. reachable?   port 22 (or the one given); without a port also 2222 and 222
  2. key login    installs your key once if it doesn't work yet (the server may ask for
                  its password — a dialog without a terminal); --no-key: don't
  3. WordPress    every install below the usual web roots; copies (staging, backup, old …)
                  are marked; exactly one real site = the pick
  4. domain       from the pick's home URL (wp-cli on the server), without www.
  5. folder       the Drive project folders that fit the domain (exact one first)

<ssh-login> is what you'd paste: user@host, user@host:2222, ssh://user@host:2222,
"ssh -p 2222 user@host". Progress lines go to stderr ("scan: <step> …"). --json prints
{target, port, reach, login, searched, wordpress[], pick, domain, cloud} and exits 0
whenever the scan ran — also when the server didn't answer (reach: "unreachable").
`,
	"config": `Usage: mandos config <subcommand>

  path                                     show the resolved config files + settings
  get <key>                                print one resolved value (empty if unset)
  init [--team-config <p>] [--cloud-base <p>] [--mstudio-user <login>] [--admin yes|no]
                                           write the local settings
`,
	"config path": `Usage: mandos config path

Shows the local settings, the client registry, the team file (and whether it's
reachable), cloud_base, the mStudio login and the admin switch.
`,
	"config get": `Usage: mandos config get <key>

Prints one resolved value, machine-readable. Empty line + exit 0 when unset.

  team-config     the team file on Google Drive (import source for mandos client import)
  cloud-base      the Drive projects root
  local           the local settings file
  clients         the local client registry
  mstudio-user    your mStudio login
  admin           "yes" when this machine may change the team file, else empty
  identity        your key for client servers (private key path), empty if none chosen
`,
	"key": `Usage: mandos key <subcommand>

Your key for client servers. You may have several SSH keys (GitHub, deploy, private…);
exactly one belongs on client servers. Once chosen, mandos installs only that key and
logs in only with it — mandos ssh, mandos wp, scans, setup-key (ssh -i <key> -o
IdentitiesOnly=yes). Stored in the local settings as identity: (env MANDOS_IDENTITY).

  list [--json]        your keys in ~/.ssh (* = chosen; [team file: x] = an admin
                       stored this public key for person x — likely the right one)
  show                 the chosen key's path (empty + exit 0 if none)
  use <name|path>      choose your key (a name in ~/.ssh, ~/… or an absolute path)
  unset                forget the choice (ssh picks again: default keys / agent)

After choosing: mandos client setup-key --all puts it on every server that lacks it;
mandos client keys <name> shows which other keys of yours still get in somewhere.
`,
	"key list": `Usage: mandos key list [--json]

Your SSH keys in ~/.ssh that have both halves (name + name.pub), usual defaults first.
* marks your key for client servers. --json: {chosen, chosen_name, missing, keys:
[{name, path, type, comment, fingerprint, chosen, team}]}.
`,
	"key show": `Usage: mandos key show

Prints the path of your key for client servers. Empty line + exit 0 if none is chosen.
`,
	"key use": `Usage: mandos key use <name|path>

Chooses your key for client servers: a file name in ~/.ssh (agentur_ed25519), ~/… or
an absolute path; the .pub next to it must exist. From then on mandos installs and logs
in with this key only. Put it everywhere: mandos client setup-key --all
`,
	"key unset": `Usage: mandos key unset

Forgets your chosen key: mandos lets ssh pick again (its default keys and the agent).
`,
	"config init": `Usage: mandos config init [--team-config <path>] [--cloud-base <path>]
                          [--mstudio-user <login>] [--admin yes|no]

Writes the local settings (~/.config/mandos/mandos.yml, or MANDOS_CONFIG). Only the
flags you pass are changed.

  --team-config <path>     the team file on Google Drive (mandos.team.yml) — the source
                           mandos client import reads; mandos never writes it except
                           through the admin commands (mandos team …)
  --cloud-base <path>      the Drive projects root (parent of every project folder)
  --mstudio-user <login>   your mStudio login (e-mail): the per-user part of every
                           mStudio SSH target (<login>@<app>@ssh.<cluster>.project.host)
  --admin yes|no           allow this machine to change the team file (mandos team …)
`,
}

func usage() {
	fmt.Print(`mandos — the keyholder: who our clients are, how to reach their servers, and where
they live (server path, Google Drive project folder). Tools keep their own settings.

Usage: mandos <command> …

  client list [--json] [--ids]               list client names (--ids: with their ids)
  customer list [--json]                     the customers with their servers
  customer rename <customer> <name>          your own name for a customer
  client get <name> [<key>] [--json]         show a client (all fields, or one)
  client set <name> <key> <value>            set one field (comment-preserving)
  client unset <name> <key>                  remove one field (comment-preserving)
  client add [<name>]                        add a client (guided wizard on a terminal)
  client edit <name>                         change a client (guided)
  client rename <name> <new-name>            change the local name (the id stays)
  client remove <name>                       delete a client entry
  client setup-key <name> [--identity <key>] (re)install your SSH key on the server
  client setup-key --all                     … on every server that doesn't know it yet
  client keys <name> [--json]                your key there? other keys of yours that get in?
  client remove-key <name> <key>             take one of your other keys off that server
  client has <name>                          exit 0 if the client exists, else 1
  client name <id>                           the local name of the client with this id
  client import [--dry-run]                  bring the team's clients into your registry

  client find <text> [--json]                find clients by name, domain or ssh target

  team list [--ids] [--json]                 the team file's clients (import source)
  team assign-ids | add | set | unset | rename | remove   change the team file (admin)
  team customer … | migrate-customers        customers with one or more servers (admin)

  ssh <name> [--] <command> [args…]          run a command on the client's server
  wp [--dry] <name> [--] <wp-cli args…>      run WP-CLI in the client's WordPress install
  mux status <name> | mux close [<name>]     the shared SSH connection (kept ~2 min)

  cloud base                                 print the Drive projects root (cloud_base)
  cloud path <name>                          print the client's Drive project folder
  cloud available <name>                     exit 0 if that folder exists, else 1
  cloud folders [--match <domain>]           the Drive project folders (fitting a domain)
  cloud follow <name> <domain>               the site moved: use the folder <domain>

  server scan <ssh-login> [--json]           reachable? key login, WordPress, domain, folder

  key list | show | use <name> | unset         your ONE key for client servers (mandos key --help)

  config path                                show resolved config + cloud paths
  config get <key>                           print one resolved value (machine-readable)
  config init [--team-config p] [--cloud-base p] [--mstudio-user u] [--admin yes|no]

  version | help [<command>]                 e.g. mandos help client add
  help agents                                how AI agents should use mandos

Every command also takes -h / --help. Env overrides: MANDOS_CONFIG, MANDOS_CLIENTS,
MANDOS_TEAM_CONFIG, MANDOS_CLOUD_BASE, MANDOS_IDENTITY
`)
}
