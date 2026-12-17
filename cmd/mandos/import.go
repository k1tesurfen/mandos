package main

// `mandos client import`: bring the team's clients into this machine's local registry.
// Re-runnable. A team entry is matched to a local client by id (names are local and
// renamable); for a linked client the fields the team sets win, fields it leaves unset
// stay local. Questions (name clash, a site the team dropped, the mStudio login) are
// asked on a terminal; the GUI decides through --link / --as / --drop after showing
// the --dry-run --json plan. Prompts go to stderr, the result to stdout.

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"

	"mandos/client"
	"mandos/config"
	"mandos/remote"
	"mandos/team"
)

// multiFlag collects a repeatable flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// importResult is one line of the outcome (also the --json shape; not contract).
type importResult struct {
	Action  string        `json:"action"` // created, updated, unchanged, linked, renamed, removed, kept, ignored, skipped, invalid, + the plan kinds on --dry-run
	Name    string        `json:"name"`   // local name
	Team    string        `json:"team_name,omitempty"`
	ID      string        `json:"id,omitempty"`
	SSH     string        `json:"ssh,omitempty"`
	Changes []team.Change `json:"changes,omitempty"`
	Note    string        `json:"note,omitempty"`
	Probe   string        `json:"probe,omitempty"` // ok, key-missing, mstudio-refused, unreachable
	Detail  string        `json:"probe_detail,omitempty"`
	mstudio bool
}

func clientImport(args []string) {
	fs := flag.NewFlagSet("client import", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dry := fs.Bool("dry-run", false, "show what would change, write nothing")
	asJSON := fs.Bool("json", false, "machine-readable result")
	inclIgnored := fs.Bool("include-ignored", false, "also bring back clients you removed")
	noProbe := fs.Bool("no-probe", false, "skip the connection test")
	auto := fs.Bool("auto", false, "apply only what needs no decision (new team clients, changed team fields); never ask")
	var link, as, drop multiFlag
	fs.Var(&link, "link", "<id>: link the same-named local client to this team entry")
	fs.Var(&as, "as", "<id>=<name>: import this team entry under another local name")
	fs.Var(&drop, "drop", "<name>: remove this client the team no longer has")
	parseFlags(fs, args, "client import")
	if fs.NArg() > 0 {
		die("unexpected argument %q (try: mandos client import --help)", fs.Arg(0))
	}

	teamPath, err := config.TeamPath()
	if err != nil {
		die("%v", err)
	}
	if teamPath == "" {
		die("no team file configured — run: mandos config init --team-config <…/01_Global/mandos/mandos.team.yml>")
	}
	file, err := team.LoadFile(teamPath)
	if err != nil {
		die("%v", err)
	}
	if *auto && (len(link) > 0 || len(as) > 0 || len(drop) > 0 || *inclIgnored) {
		die("--auto applies only what needs no decision — it can't be combined with --link/--as/--drop/--include-ignored")
	}
	ask := interactive() && !*dry && !*asJSON && !*auto
	var p *prompter
	if ask {
		p = newPrompter()
	}

	mstudioUser, err := config.MstudioUser()
	if err != nil {
		die("%v", err)
	}
	if mstudioUser == "" && ask && hasMstudio(file.Entries) {
		p.say("Some team sites are on mittwald mStudio. Their SSH login starts with YOUR mStudio login.")
		u, err := p.ask("Your mStudio login (e-mail; Enter = skip those sites for now)", "")
		if err != nil {
			die("%v", err)
		}
		if u != "" {
			l, err := config.LoadLocal()
			if err != nil {
				die("%v", err)
			}
			l.MstudioUser = u
			must(config.WriteLocal(l))
			mstudioUser = u
		}
	}

	if !*dry {
		must(client.EnsureIDs())
	}
	locals, taken, err := planLocals()
	if err != nil {
		die("%v", err)
	}
	ignored, err := client.Ignored()
	if err != nil {
		die("%v", err)
	}
	plan := team.Plan(file, locals, ignored, mstudioUser, *inclIgnored)

	if !*dry { // the names first, all at once (clients may swap theirs)
		must(applyNames(file, plan))
		if _, taken, err = planLocals(); err != nil {
			die("%v", err)
		}
		for _, a := range plan {
			if a.Kind == team.Create {
				taken[a.Name] = true // a clash never gets the name of a client created below
			}
		}
	}

	links := map[string]bool{}
	for _, id := range link {
		links[strings.ToLower(id)] = true
	}
	renames := map[string]string{}
	for _, a := range as {
		id, name, ok := strings.Cut(a, "=")
		if !ok || !client.ValidName(name) {
			die("--as takes <id>=<name> with a valid client name, got %q", a)
		}
		renames[strings.ToLower(id)] = name
	}
	drops := map[string]bool{}
	for _, n := range drop {
		drops[n] = true
	}
	wasIgnored := map[string]bool{}
	for _, id := range ignored {
		wasIgnored[id] = true
	}

	var results []importResult
	for _, a := range plan {
		r := importResult{Name: a.Name, Team: a.Entry.Name, ID: a.Entry.ID, SSH: a.Fields["ssh"], Changes: a.Changes, mstudio: a.Entry.Mstudio != ""}
		if *dry || (*auto && a.Kind != team.Create && a.Kind != team.Update && a.Kind != team.Unchanged) {
			// --auto leaves every decision (clash, dropped site, mStudio login) untouched
			// and reports it as still pending, exactly like the dry run.
			r.Action = string(a.Kind)
			r.Note = joinNotes(a.Notice, planNote(a))
			results = append(results, r)
			continue
		}
		switch a.Kind {
		case team.Create, team.Update:
			must(client.ApplyTeam(a.Name, a.Entry.ID, a.Fields, a.Entry.Name, a.Entry.Customer))
			if wasIgnored[a.Entry.ID] {
				must(client.Unignore(a.Entry.ID))
			}
			r.Action = map[team.Kind]string{team.Create: "created", team.Update: "updated"}[a.Kind]
		case team.Unchanged:
			r.Action = "unchanged"
		case team.Clash:
			name, linkIt := resolveClash(p, a, links, renames, taken)
			taken[name] = true
			must(client.ApplyTeam(name, a.Entry.ID, a.Fields, a.Entry.Name, a.Entry.Customer))
			r.Name = name
			if linkIt {
				r.Action, r.Note = "linked", "your client "+name+" is now linked to the team entry (its id changed to the team's)"
			} else {
				r.Action, r.Note = "renamed", fmt.Sprintf("%q was taken locally — imported as %q (rename: mandos client rename)", a.Name, name)
			}
		case team.Gone:
			r.ID = a.Entry.ID
			if resolveGone(p, a, drops) || dropsOld(drops, locals, a) {
				must(client.Delete(a.Name))
				r.Action = "removed"
			} else {
				r.Action, r.Note = "kept", "no longer in the team registry (remove it with: mandos client remove "+a.Name+")"
			}
		case team.Ignored:
			r.Action, r.Note = "ignored", "you removed it before (bring it back: --include-ignored)"
		case team.NeedMstudio:
			r.Action, r.Note = "skipped", "mStudio site — set your login first: mandos config init --mstudio-user <login>"
		case team.Invalid:
			r.Action, r.Note = "invalid", a.Reason
		}
		r.Note = joinNotes(a.Notice, r.Note)
		results = append(results, r)
	}
	if *dry { // shown, not yet forgotten
		for _, n := range pendingNotices() {
			results = append(results, importResult{Action: "notice", Note: n})
		}
	}
	if *auto && !*dry { // what earlier background syncs changed about names (the GUI shows it)
		for _, n := range takeNotices() {
			results = append(results, importResult{Action: "notice", Note: n})
		}
	}

	if !*dry && !*noProbe {
		probeAll(results)
	}
	if *asJSON {
		if results == nil {
			results = []importResult{}
		}
		printJSON(results)
		return
	}
	printImport(results, *dry)
}

func hasMstudio(es []team.Entry) bool {
	for _, e := range es {
		if e.Mstudio != "" && e.Problem() == "" {
			return true
		}
	}
	return false
}

func joinNotes(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "; " + b
}

func planNote(a team.Action) string {
	switch a.Kind {
	case team.Clash:
		return fmt.Sprintf("the name %q is taken by a local client — link it (--link %s) or import under another name (--as %s=<name>; default %s-team)", a.Name, a.Entry.ID, a.Entry.ID, a.Name)
	case team.Gone:
		return "no longer in the team registry (remove it: --drop " + a.Name + ")"
	case team.Ignored:
		return "you removed it before (bring it back: --include-ignored)"
	case team.NeedMstudio:
		return "mStudio site — needs your mStudio login (mandos config init --mstudio-user <login>)"
	case team.Invalid:
		return a.Reason
	}
	return ""
}

// resolveClash decides a name clash: link the same-named local client, or import under
// another name. Flags decide first; then a question on a terminal; else <name>-team.
func resolveClash(p *prompter, a team.Action, links map[string]bool, renames map[string]string, taken map[string]bool) (string, bool) {
	isTaken := func(n string) bool { return taken[n] }
	def := team.FreeName(a.Name+"-team", isTaken)
	switch {
	case links[a.Entry.ID]:
		return a.Name, true
	case renames[a.Entry.ID] != "":
		n := renames[a.Entry.ID]
		if taken[n] {
			die("--as %s=%s: that name is taken too", a.Entry.ID, n)
		}
		return n, false
	case p == nil:
		return def, false
	}
	local, _ := client.Get(a.Name)
	p.say("")
	p.say("The team has a client %q, and you already have a different client with that name.", a.Name)
	if local != nil {
		p.say("  yours:  ssh %s", orNone(local.SSH))
	}
	p.say("  team's: ssh %s", orNone(a.Fields["ssh"]))
	same, err := p.yesNo("Are they the same site (link yours to the team entry)?", false)
	if err != nil {
		die("%v", err)
	}
	if same {
		return a.Name, true
	}
	for {
		n, err := p.ask("Import the team's client under the name", def)
		if err != nil {
			die("%v", err)
		}
		switch {
		case !client.ValidName(n):
			p.say("  lowercase letters, digits and hyphens only")
		case taken[n]:
			p.say("  %q is taken too", n)
		default:
			return n, false
		}
	}
}

// resolveGone decides whether to remove a client the team dropped: --drop, else a
// question on a terminal (default no), else keep.
func resolveGone(p *prompter, a team.Action, drops map[string]bool) bool {
	if drops[a.Name] {
		return true
	}
	if p == nil {
		return false
	}
	p.say("")
	ok, err := p.yesNo(fmt.Sprintf("%q is no longer in the team registry. Remove it here too?", a.Name), false)
	if err != nil {
		die("%v", err)
	}
	return ok
}

// dropsOld: --drop given with the name the client had before this import renamed it.
func dropsOld(drops map[string]bool, locals []team.Local, a team.Action) bool {
	for _, l := range locals {
		if l.ID == a.Entry.ID && drops[l.Name] {
			return true
		}
	}
	return false
}

// probeAll tests the connection of every imported/linked client, in parallel.
func probeAll(rs []importResult) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range rs {
		switch rs[i].Action {
		case "created", "updated", "unchanged", "linked", "renamed":
		default:
			continue
		}
		if rs[i].SSH == "" {
			continue
		}
		wg.Add(1)
		go func(r *importResult) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			port, _ := client.GetField(r.Name, "port")
			res, msg := remote.Probe(r.SSH, port, "")
			switch {
			case res == remote.ProbeOK:
				r.Probe = "ok"
			case res == remote.ProbeAuth && r.mstudio:
				r.Probe, r.Detail = "mstudio-refused", lastLine(msg)
			case res == remote.ProbeAuth:
				r.Probe, r.Detail = "key-missing", lastLine(msg)
			default:
				r.Probe, r.Detail = "unreachable", lastLine(msg)
			}
		}(&rs[i])
	}
	wg.Wait()
}

func printImport(rs []importResult, dry bool) {
	if len(rs) == 0 {
		fmt.Println("The team registry has no clients.")
		return
	}
	if dry {
		fmt.Println("Dry run — nothing was written:")
	}
	sort.SliceStable(rs, func(i, j int) bool { return actionRank(rs[i].Action) < actionRank(rs[j].Action) })
	count := map[string]int{}
	keyMissing, mstudioRefused := 0, 0
	for _, r := range rs {
		if r.Action == "notice" {
			fmt.Printf("  note       %s\n", r.Note)
			continue
		}
		count[r.Action]++
		line := fmt.Sprintf("  %-10s %s", r.Action, r.Name)
		if r.Team != "" && r.Team != r.Name {
			line += "  (team: " + r.Team + ")"
		}
		switch r.Probe {
		case "ok":
			line += "  ✓ ssh"
		case "key-missing":
			line += "  ✗ key not installed"
			keyMissing++
		case "mstudio-refused":
			line += "  ✗ mStudio refused your key"
			mstudioRefused++
		case "unreachable":
			line += "  ✗ unreachable: " + r.Detail
		}
		fmt.Println(line)
		for _, c := range r.Changes {
			fmt.Printf("             %s: %s → %s\n", c.Key, orNone(c.From), orNone(c.To))
		}
		if r.Note != "" {
			fmt.Printf("             %s\n", r.Note)
		}
	}
	var parts []string
	for _, k := range []string{"created", "updated", "linked", "renamed", "unchanged", "removed", "kept", "ignored", "skipped", "invalid", "clash", "gone", "need-mstudio"} {
		if count[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count[k], k))
		}
	}
	if len(parts) > 0 {
		fmt.Println(strings.Join(parts, ", ") + ".")
	}
	if keyMissing > 0 {
		fmt.Fprintf(os.Stderr, "mandos: %d server(s) don't know your SSH key yet → mandos client setup-key --all\n", keyMissing)
	}
	if mstudioRefused > 0 {
		fmt.Fprintln(os.Stderr, "mandos: mStudio refused your key — check that it's in your mStudio profile (onboarding) and that your mstudio_user is right (mandos config path)")
	}
}

func actionRank(a string) int {
	for i, k := range []string{"created", "linked", "renamed", "updated", "removed", "kept", "unchanged", "ignored", "skipped", "invalid"} {
		if a == k {
			return i
		}
	}
	return 99
}

// planLocals is this Mac's registry in the shape team.Plan compares against, plus the
// taken names.
func planLocals() ([]team.Local, map[string]bool, error) {
	all, err := client.All()
	if err != nil {
		return nil, nil, err
	}
	locals := make([]team.Local, 0, len(all))
	taken := map[string]bool{}
	for _, c := range all {
		locals = append(locals, team.Local{Name: c.Name, ID: c.ID, Origin: c.Origin, TeamName: c.TeamName, Customer: c.Customer, Fields: map[string]string{
			"ssh": c.SSH, "port": c.Port, "wp_root": c.WPRoot, "domain": c.Domain, "cloud_folder": c.CloudFolder,
		}})
		taken[c.Name] = true
	}
	return locals, taken, nil
}
