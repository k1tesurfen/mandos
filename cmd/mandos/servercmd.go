package main

// `mandos server scan` — everything mandos can find out about a server from its SSH
// login alone, for the GUI's "Neuer Kunde": is it reachable (port 22, else 2222/222),
// does key login work (installing the key once, with the password dialog, if not),
// which WordPress installs live there (the single real one picked), the live domain
// from its home URL, and the matching Drive project folders. Nothing is written.
//
// `mandos cloud folders` — the Drive project folders (matching a domain).
// `mandos cloud follow` — point a client at the project folder of its new domain
// (wpsite calls it when a site moved); team clients are changed in the team file.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mandos/client"
	"mandos/config"
	"mandos/remote"
	"mandos/team"
)

// fallbackPorts are tried, in order, when the server doesn't answer on 22 and no port
// was given (the usual alternatives of the hosters we see).
var fallbackPorts = []string{"2222", "222"}

type scanWP struct {
	Root    string `json:"root"`
	Version string `json:"version"`
	URL     string `json:"url"`
	Domain  string `json:"domain"`
	Copy    bool   `json:"copy"`
}

// folderSuggest: the Drive project folders that fit a domain.
type folderSuggest struct {
	Base    string   `json:"base"`    // cloud_base ("" = not configured)
	Mounted bool     `json:"mounted"` // cloud_base exists (Drive is mounted)
	Domain  string   `json:"domain"`  // what was matched
	Exact   string   `json:"exact"`   // the folder named exactly like the domain ("" = none)
	Matches []string `json:"matches"` // similar folders, the exact one first (max 9)
}

type scanResult struct {
	Target     string         `json:"target"`
	Port       string         `json:"port"`  // "" = 22
	Reach      string         `json:"reach"` // ok | unreachable
	ReachError string         `json:"reach_error,omitempty"`
	Login      string         `json:"login"` // ok | installed | missing | mstudio | failed | timeout | skipped
	LoginError string         `json:"login_error,omitempty"`
	Searched   bool           `json:"searched"` // the WordPress search ran
	WordPress  []scanWP       `json:"wordpress"`
	WPError    string         `json:"wordpress_error,omitempty"`
	Pick       int            `json:"pick"`   // index of the one real install; -1 = none or several
	Domain     string         `json:"domain"` // of the picked install ("" = none / unknown)
	Cloud      *folderSuggest `json:"cloud"`  // folders for Domain (null without a domain)
}

func cmdServer(args []string) {
	if len(args) == 0 {
		die("usage: mandos server scan <ssh-login> [--port <n>] [--identity <key>] [--no-key] [--json] (try: mandos server --help)")
	}
	helpIfFirst(args, "server")
	if len(args) > 1 {
		helpIfFirst(args[1:], "server "+args[0])
	}
	switch args[0] {
	case "scan":
		serverScan(args[1:])
	default:
		die("unknown server subcommand %q (try: mandos server --help)", args[0])
	}
}

func serverScan(args []string) {
	spec := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		spec, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("server scan", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	port := fs.String("port", "", "")
	identity := fs.String("identity", "", "")
	noKey := fs.Bool("no-key", false, "")
	asJSON := fs.Bool("json", false, "")
	parseFlags(fs, args, "server scan")
	if spec == "" && fs.NArg() == 1 {
		spec = fs.Arg(0)
	} else if fs.NArg() > 0 {
		die("unexpected argument %q (try: mandos server scan --help)", fs.Arg(0))
	}
	sp := parseSSHSpec(spec)
	if sp.user == "" || sp.host == "" {
		die("give the SSH login as user@host (also: user@host:port, ssh -p <n> user@host), got %q", spec)
	}
	if *port != "" {
		sp.port = *port
	}
	if sp.port != "" && !validPort(sp.port) {
		die("the port must be a number between 1 and 65535, got %q", sp.port)
	}
	explicit := sp.port != ""
	if sp.port == "22" {
		sp.port = ""
	}
	r := scan(sp.user+"@"+sp.host, sp.port, !explicit, *identity, !*noKey)
	if *asJSON {
		printJSON(r)
		return
	}
	printScan(r)
}

// progress: one line per step on stderr ("scan: <step> …") — the GUI follows them.
func progress(step, format string, a ...any) {
	fmt.Fprintf(os.Stderr, "scan: %s %s\n", step, fmt.Sprintf(format, a...))
}

func scan(target, port string, tryOthers bool, identity string, installKey bool) scanResult {
	r := scanResult{Target: target, Port: port, Pick: -1, WordPress: []scanWP{}}

	// 1. Reachable? Without an explicit port, try the usual alternatives.
	progress("reach", "connecting to %s …", target)
	ports := []string{port}
	if tryOthers {
		ports = append(ports, fallbackPorts...)
	}
	res, msg := remote.ProbeUnreachable, ""
	for _, p := range ports {
		res, msg = remote.Probe(target, p, identity)
		if res != remote.ProbeUnreachable {
			r.Port = p
			break
		}
	}
	if res == remote.ProbeUnreachable {
		r.Reach, r.ReachError, r.Login = "unreachable", lastLine(msg), "skipped"
		progress("reach", "no SSH server answers (tried port %s)", strings.Join(portsShown(ports), ", "))
		return r
	}
	r.Reach = "ok"
	progress("reach", "ok (port %s)", portShown(r.Port))

	// 2. Key login — installed once (password dialog) when it doesn't work yet.
	progress("login", "checking key login …")
	switch {
	case res == remote.ProbeOK:
		r.Login = "ok"
	case remote.IsMstudio(target):
		r.Login, r.LoginError = "mstudio", lastLine(msg)
	case !installKey:
		r.Login, r.LoginError = "missing", lastLine(msg)
	default:
		progress("login", "installing your key (the server may ask for its password) …")
		_, err := remote.InstallKeyOut(target, r.Port, identity, os.Stderr)
		switch {
		case errors.Is(err, remote.ErrPromptTimeout):
			r.Login, r.LoginError = "timeout", err.Error()
		case err != nil:
			r.Login, r.LoginError = "failed", lastLine(err.Error())
		default:
			if res2, msg2 := remote.Probe(target, r.Port, identity); res2 == remote.ProbeOK {
				r.Login = "installed"
			} else {
				r.Login, r.LoginError = "failed", lastLine(msg2)
			}
		}
	}
	progress("login", "%s", r.Login)
	if r.Login != "ok" && r.Login != "installed" {
		return r
	}

	// 3. WordPress installs; exactly one real site = the pick.
	progress("wordpress", "searching for WordPress installs …")
	found, err := remote.FindWordPress(target, r.Port)
	r.Searched = true
	if err != nil {
		r.WPError = lastLine(err.Error())
	}
	real := 0
	for i, w := range found {
		r.WordPress = append(r.WordPress, scanWP{Root: w.Root, Version: w.Version, URL: w.URL, Domain: domainOf(w.URL), Copy: w.Copy})
		if !w.Copy {
			real++
			r.Pick = i
		}
	}
	if real != 1 {
		r.Pick = -1
	}
	if r.Pick >= 0 {
		r.Domain = r.WordPress[r.Pick].Domain
	}
	progress("wordpress", "%d found", len(found))

	// 4. Drive project folders for the domain.
	if r.Domain != "" {
		progress("cloud", "looking for the project folder %s …", r.Domain)
		s := suggestFolders(r.Domain)
		r.Cloud = &s
		progress("cloud", "exact: %q, similar: %d", s.Exact, len(s.Matches))
	}
	return r
}

func portShown(p string) string {
	if p == "" {
		return "22"
	}
	return p
}

func portsShown(ps []string) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = portShown(p)
	}
	return out
}

// domainOf: "https://www.Acme.de/shop" → "acme.de" ("" when there is no host).
func domainOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// normDomain accepts "https://www.acme.de/", "www.acme.de", "acme.de" → "acme.de".
func normDomain(s string) string {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	return domainOf(s)
}

func printScan(r scanResult) {
	fmt.Printf("target:    %s (port %s)\n", r.Target, portShown(r.Port))
	fmt.Printf("reachable: %s\n", r.Reach)
	if r.ReachError != "" {
		fmt.Printf("           %s\n", r.ReachError)
	}
	fmt.Printf("key login: %s\n", r.Login)
	if r.LoginError != "" {
		fmt.Printf("           %s\n", r.LoginError)
	}
	if !r.Searched {
		return
	}
	fmt.Println("WordPress:")
	if len(r.WordPress) == 0 {
		fmt.Println("  none found")
	}
	for i, w := range r.WordPress {
		mark := ""
		if i == r.Pick {
			mark = "  ← the site"
		} else if w.Copy {
			mark = "  (copy?)"
		}
		fmt.Printf("  %-40s WP %-8s %s%s\n", w.Root, w.Version, w.URL, mark)
	}
	if r.Domain != "" {
		fmt.Printf("domain:    %s\n", r.Domain)
	}
	if r.Cloud != nil {
		switch {
		case r.Cloud.Base == "":
			fmt.Println("folder:    (cloud_base isn't configured)")
		case !r.Cloud.Mounted:
			fmt.Println("folder:    (Google Drive isn't mounted)")
		case r.Cloud.Exact != "":
			fmt.Printf("folder:    %s (exists)\n", r.Cloud.Exact)
		case len(r.Cloud.Matches) > 0:
			fmt.Printf("folder:    none named %s; similar: %s\n", r.Domain, strings.Join(r.Cloud.Matches, ", "))
		default:
			fmt.Printf("folder:    none matches %s\n", r.Domain)
		}
	}
}

// driveFolders lists the project folders under cloud_base (sorted, no hidden ones).
func driveFolders() (base string, mounted bool, all []string) {
	base, _ = config.CloudBase()
	if base == "" {
		return "", false, nil
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return base, false, nil
	}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			all = append(all, e.Name())
		}
	}
	sort.Strings(all)
	return base, true, all
}

func suggestFolders(domain string) folderSuggest {
	base, mounted, all := driveFolders()
	s := folderSuggest{Base: base, Mounted: mounted, Domain: domain, Matches: []string{}}
	if domain == "" {
		return s
	}
	for _, n := range all {
		if l := strings.ToLower(n); l == domain || l == "www."+domain {
			s.Exact = n
			break
		}
	}
	if m := filterFolders(all, domainStem(domain), domain); m != nil {
		s.Matches = m
	}
	return s
}

// cloud folders [--match <domain>] [--json]
func cloudFolders(args []string) {
	fs := flag.NewFlagSet("cloud folders", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	match := fs.String("match", "", "")
	asJSON := fs.Bool("json", false, "")
	parseFlags(fs, args, "cloud folders")
	if fs.NArg() > 0 {
		die("unexpected argument %q (try: mandos cloud folders --help)", fs.Arg(0))
	}
	var s folderSuggest
	if *match != "" {
		s = suggestFolders(normDomain(*match))
	} else {
		base, mounted, all := driveFolders()
		s = folderSuggest{Base: base, Mounted: mounted, Matches: all}
		if s.Matches == nil {
			s.Matches = []string{}
		}
	}
	if *asJSON {
		printJSON(s)
		return
	}
	switch {
	case s.Base == "":
		die("cloud_base is not set in the local config")
	case !s.Mounted:
		die("%s isn't reachable — is Google Drive mounted?", s.Base)
	}
	for _, m := range s.Matches {
		fmt.Println(m)
	}
}

// customerServers: how many servers the client's customer has on this Mac.
func customerServers(c *client.Client) int {
	n := 1
	if c.Customer == "" {
		return n
	}
	all, err := client.All()
	if err != nil {
		return n
	}
	n = 0
	for _, o := range all {
		if o.Customer == c.Customer {
			n++
		}
	}
	return n
}

// cloud follow <name> <domain>: the site now lives on <domain>, whose project folder
// exists — point the client at it (cloud_folder + domain). For a team client the team
// file is changed (for everyone; the import would undo a local-only change), then the
// local entry. Deliberately allowed without admin: it only ever follows a folder that
// exists, and wpsite runs it on colleagues' machines after a backup. A customer with
// several servers is never switched: one site moving says nothing about the others.
func cloudFollow(args []string) {
	if len(args) != 2 {
		die("usage: mandos cloud follow <name> <new-domain>")
	}
	name, domain := localName(args[0]), normDomain(args[1])
	if domain == "" || !domainRe.MatchString(domain) {
		die("%q doesn't look like a domain (e.g. example.de)", args[1])
	}
	c, err := client.Get(name)
	if err != nil {
		die("%v", err)
	}
	base, _ := config.CloudBase()
	if base == "" {
		die("cloud_base is not set in the local config — nothing changed")
	}
	if info, err := os.Stat(filepath.Join(base, domain)); err != nil || !info.IsDir() {
		die("there is no project folder %s under %s — nothing changed", domain, base)
	}
	siblings := customerServers(c)
	if c.CloudFolder == domain && c.Domain == domain {
		fmt.Fprintf(os.Stderr, "mandos: %s already uses the project folder %s\n", name, domain)
		return
	}
	if siblings > 1 {
		die("%s's customer has %d servers sharing one Drive folder — mandos doesn't switch it by itself; nothing changed (an admin does it on purpose: mandos team edit %s --cloud-folder %s)", name, siblings, orNone(c.TeamName), domain)
	}
	set := map[string]string{"cloud_folder": domain, "domain": domain}
	where := "this Mac"
	if c.Origin == client.OriginTeam && c.ID != "" {
		path, err := config.TeamPath()
		if err != nil || path == "" {
			die("%s is a team client, but no team file is configured — nothing changed", name)
		}
		file, err := team.LoadFile(path)
		if err != nil {
			die("%v — nothing changed", err)
		}
		teamName := ""
		for _, e := range file.Entries {
			if e.ID == c.ID {
				teamName = e.Name
				if n := len(file.ServersOf(e.Customer)); n > 1 { // a server this Mac doesn't have
					die("%s's customer has %d servers sharing one Drive folder — mandos doesn't switch it by itself; nothing changed (an admin does it on purpose: mandos team edit %s --cloud-folder %s)", name, n, e.Name, domain)
				}
			}
		}
		if teamName == "" {
			die("%s is no longer in the team file — nothing changed", name)
		}
		if _, err := team.Modify(path, teamName, set, false); err != nil {
			die("%v — nothing changed", err)
		}
		where = "the team file (for everyone)"
	}
	for _, k := range []string{"cloud_folder", "domain"} {
		must(client.Set(name, k, set[k]))
	}
	fmt.Fprintf(os.Stderr, "mandos: %s now uses the project folder %s (was %q) — changed in %s\n", name, domain, c.CloudFolder, where)
}
