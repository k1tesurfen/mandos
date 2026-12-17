package main

// `mandos team …`: the team file (the import source on Drive). `team list` is for
// everyone; every write needs `admin: true` in the local settings (a soft gate against
// accidents — Drive permissions are the real one).

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mandos/client"
	"mandos/config"
	"mandos/remote"
	"mandos/team"
)

func cmdTeam(args []string) {
	if len(args) == 0 {
		die("usage: mandos team <list|assign-ids|tidy|add|edit|set|unset|rename|remove|customer|migrate-customers|people|person|keys> … (try: mandos team --help)")
	}
	helpIfFirst(args, "team")
	if len(args) > 1 {
		sub := args[0]
		if sub == "rm" {
			sub = "remove"
		}
		helpIfFirst(args[1:], "team "+sub)
		if (sub == "person" || sub == "keys" || sub == "customer") && len(args) > 2 { // team person add --help
			nested := args[1]
			if nested == "rm" {
				nested = "remove"
			}
			helpIfFirst(args[2:], "team "+sub+" "+nested)
		}
	}
	path, err := config.TeamPath()
	if err != nil {
		die("%v", err)
	}
	if path == "" {
		die("no team file configured — run: mandos config init --team-config <…/01_Global/mandos/mandos.team.yml>")
	}
	reads := args[0] == "list" || (args[0] == "customer" && len(args) > 1 && args[1] == "list")
	if !reads && !config.IsAdmin() {
		die("changing the team file is for admins — on an admin's machine: mandos config init --admin yes")
	}
	rest := args[1:]
	switch args[0] {
	case "list":
		teamList(path, rest)
	case "assign-ids":
		if len(rest) != 0 {
			die("usage: mandos team assign-ids")
		}
		names, err := team.AssignIDs(path)
		if err != nil {
			die("%v", err)
		}
		if len(names) == 0 {
			fmt.Println("Every team client already has an id.")
			return
		}
		fmt.Printf("Gave %d client(s) an id: %s\n", len(names), strings.Join(names, ", "))
	case "tidy":
		teamTidy(path, rest)
	case "add":
		teamAdd(path, rest)
	case "edit":
		teamEdit(path, rest)
	case "customer":
		teamCustomer(path, rest)
	case "migrate-customers":
		teamMigrateCustomers(path, rest)
	case "people":
		teamPeople(path, rest)
	case "person":
		teamPerson(path, rest)
	case "keys":
		teamKeys(path, rest)
	case "set":
		if len(rest) != 3 {
			die("usage: mandos team set <name> <key> <value>")
		}
		must(team.Set(path, rest[0], rest[1], rest[2]))
	case "unset":
		if len(rest) != 2 {
			die("usage: mandos team unset <name> <key>")
		}
		must(team.Unset(path, rest[0], rest[1]))
	case "rename":
		if len(rest) != 2 {
			die("usage: mandos team rename <name> <new-name>")
		}
		must(team.Rename(path, rest[0], rest[1]))
		fmt.Printf("Renamed %q to %q in the team file (same id). It arrives everywhere; only names somebody chose themselves stay.\n", rest[0], rest[1])
	case "remove", "rm":
		if len(rest) != 1 {
			die("usage: mandos team remove <name>")
		}
		before, _ := team.LoadFile(path)
		must(team.Remove(path, rest[0]))
		fmt.Printf("Removed %q from the team file. Colleagues are asked at their next import whether to remove it too; your own copy stays (mandos client remove).\n", rest[0])
		for _, e := range before.Entries {
			if cu := before.CustomerByID(e.Customer); e.Name == rest[0] && cu != nil && len(before.ServersOf(cu.ID)) == 1 {
				fmt.Printf("The customer %q has no servers left — remove it too: mandos team customer remove %s\n", cu.Name, cu.Name)
			}
		}
	default:
		die("unknown team subcommand %q (try: mandos team --help)", args[0])
	}
}

// teamEntryJSON is the --json view of a team entry (not contract).
type teamEntryJSON struct {
	Name        string `json:"name"`
	ID          string `json:"id,omitempty"`
	SSH         string `json:"ssh,omitempty"`
	Mstudio     string `json:"mstudio,omitempty"`
	Port        string `json:"port,omitempty"`
	WPRoot      string `json:"wp_root,omitempty"`
	Domain      string `json:"domain,omitempty"`
	CloudFolder string `json:"cloud_folder,omitempty"`
	Problem     string `json:"problem,omitempty"`
	Local       string `json:"local_name,omitempty"` // your client linked to it, if any
	CustomerID  string `json:"customer_id,omitempty"`
	Customer    string `json:"customer,omitempty"` // the customer's team name
}

func teamList(path string, args []string) {
	args, asJSON := popBool(args, "--json")
	args, withIDs := popBool(args, "--ids")
	if len(args) != 0 {
		die("usage: mandos team list [--ids] [--json]")
	}
	file, err := team.LoadFile(path)
	if err != nil {
		die("%v", err)
	}
	entries := file.Entries
	if asJSON {
		linked := map[string]string{}
		if pairs, err := client.ListIDs(); err == nil {
			for _, p := range pairs {
				linked[p.ID] = p.Name
			}
		}
		out := []teamEntryJSON{}
		for _, e := range entries {
			j := teamEntryJSON{Name: e.Name, ID: e.ID, SSH: e.SSH, Mstudio: e.Mstudio, Port: e.Port, WPRoot: e.WPRoot,
				Domain: e.Domain, CloudFolder: e.CloudFolder, Problem: e.Problem(), Local: linked[e.ID], CustomerID: e.Customer}
			if cu := file.CustomerByID(e.Customer); cu != nil {
				j.Customer = cu.Name
			}
			out = append(out, j)
		}
		printJSON(out)
		return
	}
	for _, e := range entries {
		if withIDs {
			if e.ID == "" {
				continue // id-less entries can't be referred to by id
			}
			fmt.Printf("%s\t%s\n", e.ID, e.Name)
		} else {
			fmt.Println(e.Name)
		}
	}
}

func teamAdd(path string, args []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(args[1:], "--name", args[0]) // name first, flags after
	}
	fs := flag.NewFlagSet("team add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	name := fs.String("name", "", "")
	fromLocal := fs.String("from-local", "", "publish this local client (keeps its id)")
	sshT := fs.String("ssh", "", "agenturserver SSH target (user@host)")
	mstudio := fs.String("mstudio", "", "mStudio target WITHOUT the login: <app>@ssh.<cluster>.project.host")
	port := fs.String("port", "", "SSH port, only if not 22")
	wpRoot := fs.String("wp-root", "", "absolute WordPress path")
	noWP := fs.Bool("no-wordpress", false, "not a WordPress site")
	domain := fs.String("domain", "", "production domain")
	folder := fs.String("cloud-folder", "", "Drive project-folder name")
	customer := fs.String("customer", "", "add the server to this customer")
	newCustomer := fs.String("new-customer", "", "create this customer along with its first server")
	parseFlags(fs, args, "team add")
	if *name == "" && *fromLocal == "" && fs.NArg() == 1 { // flags first, name last
		*name = fs.Arg(0)
	} else if *fromLocal != "" && *name == "" && fs.NArg() == 1 { // --from-local <client> <team-name>
		*name = fs.Arg(0)
	} else if fs.NArg() > 0 {
		die("unexpected argument %q (try: mandos team add --help)", fs.Arg(0))
	}

	if *fromLocal != "" {
		teamPublish(path, *fromLocal, *name, *customer, *newCustomer)
		return
	}
	if *name == "" {
		die("usage: mandos team add <name> (--ssh <user@host> | --mstudio <app@ssh.….project.host>) (--wp-root <path> | --no-wordpress) [options]")
	}
	if strings.Count(*mstudio, "@") > 1 {
		die("--mstudio takes the target WITHOUT your login: %s", (*mstudio)[strings.Index(*mstudio, "@")+1:])
	}
	switch {
	case *wpRoot == "" && !*noWP:
		die("pass --wp-root <path>, or --no-wordpress for a client that isn't a WordPress site")
	case *wpRoot != "" && *noWP:
		die("--wp-root and --no-wordpress contradict each other")
	case *wpRoot != "" && !filepath.IsAbs(*wpRoot):
		die("--wp-root must be an absolute path, got %q", *wpRoot)
	case !validPort(*port):
		die("--port must be a number between 1 and 65535, got %q", *port)
	}
	p := *port
	if p == "22" {
		p = ""
	}
	id, err := team.AddServer(path, *name, "", map[string]string{
		"ssh": *sshT, "mstudio": *mstudio, "port": p, "wp_root": *wpRoot, "domain": *domain, "cloud_folder": *folder,
	}, *customer, *newCustomer)
	if err != nil {
		die("%v", err)
	}
	fmt.Printf("Added %q to the team file (id %s). Colleagues get it with: mandos client import\n", *name, id)
}

// teamPublish puts a local client into the team file under its id and links it.
func teamPublish(path, local, teamName, customer, newCustomer string) {
	local = localName(local)
	c, err := client.Get(local)
	if err != nil {
		die("%v", err)
	}
	must(client.EnsureIDs())
	c, _ = client.Get(local)
	if c.Origin == client.OriginTeam {
		die("%s is already linked to the team file", local)
	}
	if teamName == "" {
		teamName = local
	}
	f := map[string]string{"wp_root": c.WPRoot, "domain": c.Domain, "cloud_folder": c.CloudFolder}
	if remote.IsMstudio(c.SSH) {
		user, _ := config.MstudioUser()
		if user == "" || !strings.HasPrefix(c.SSH, user+"@") {
			die("%s is an mStudio site, but its ssh doesn't start with your mstudio_user (%q) — set it: mandos config init --mstudio-user <login>", local, user)
		}
		f["mstudio"] = strings.TrimPrefix(c.SSH, user+"@")
	} else {
		f["ssh"], f["port"] = c.SSH, c.Port
	}
	if _, err := team.AddServer(path, teamName, c.ID, f, customer, newCustomer); err != nil {
		die("%v", err)
	}
	must(client.Set(local, "origin", client.OriginTeam))
	fmt.Printf("Published %q to the team file as %q (id %s) and linked it. Colleagues get it with: mandos client import\n", local, teamName, c.ID)
}

// teamEdit changes several fields of an entry in one checked write (team.Modify).
func teamEdit(path string, args []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		die("usage: mandos team edit <name> [--ssh … | --mstudio …] [--port <n>] [--wp-root <path> | --no-wordpress] [--domain <d>] [--cloud-folder <f>] [--dry-run] [--json]")
	}
	name := args[0]
	fs := flag.NewFlagSet("team edit", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sshT := fs.String("ssh", "", "")
	mstudio := fs.String("mstudio", "", "")
	port := fs.String("port", "", "")
	wpRoot := fs.String("wp-root", "", "")
	noWP := fs.Bool("no-wordpress", false, "")
	domain := fs.String("domain", "", "")
	folder := fs.String("cloud-folder", "", "")
	dry := fs.Bool("dry-run", false, "")
	asJSON := fs.Bool("json", false, "")
	parseFlags(fs, args[1:], "team edit")
	if fs.NArg() > 0 {
		die("unexpected argument %q (try: mandos team edit --help)", fs.Arg(0))
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })

	set := map[string]string{}
	for flagName, v := range map[string]*string{"ssh": sshT, "mstudio": mstudio, "port": port, "wp-root": wpRoot, "domain": domain, "cloud-folder": folder} {
		if given[flagName] {
			set[strings.ReplaceAll(flagName, "-", "_")] = strings.TrimSpace(*v)
		}
	}
	if given["ssh"] && given["mstudio"] {
		die("--ssh and --mstudio contradict each other — a client has one target")
	}
	if given["ssh"] && set["ssh"] == "" || given["mstudio"] && set["mstudio"] == "" {
		die("a team client needs a target — to switch the type, give the other one (--ssh or --mstudio)")
	}
	if strings.Count(set["mstudio"], "@") > 1 {
		die("--mstudio takes the target WITHOUT your login: %s", set["mstudio"][strings.Index(set["mstudio"], "@")+1:])
	}
	if *noWP {
		if given["wp-root"] && set["wp_root"] != "" {
			die("--wp-root and --no-wordpress contradict each other")
		}
		set["wp_root"] = ""
	}
	if set["wp_root"] != "" && !filepath.IsAbs(set["wp_root"]) {
		die("--wp-root must be an absolute path, got %q", set["wp_root"])
	}
	if given["port"] {
		if set["port"] != "" && !validPort(set["port"]) {
			die("--port must be a number between 1 and 65535, got %q", set["port"])
		}
		if set["port"] == "22" {
			set["port"] = "" // 22 is the default — never stored
		}
	}
	if len(set) == 0 {
		die("nothing to change — give at least one field (try: mandos team edit --help)")
	}

	changes, err := team.Modify(path, name, set, *dry)
	if err != nil {
		die("%v", err)
	}
	if *asJSON {
		if changes == nil {
			changes = []team.Change{}
		}
		printJSON(changes)
		return
	}
	if len(changes) == 0 {
		fmt.Println("No changes.")
		return
	}
	verb := "Changed"
	if *dry {
		verb = "Would change"
	}
	fmt.Printf("%s %q in the team file:\n", verb, name)
	for _, c := range changes {
		if c.Key == team.AccessDropped {
			fmt.Printf("  no longer in the access list of: %s (mStudio — access comes from their mStudio profile)\n", c.From)
			continue
		}
		if c.Key == team.FolderShared {
			fmt.Printf("  the same Drive folder for the customer's other servers: %s\n", c.From)
			continue
		}
		fmt.Printf("  %s: %s → %s\n", c.Key, orNone(c.From), orNone(c.To))
	}
	if !*dry {
		fmt.Println("Colleagues get it with: mandos client import")
	}
}

// teamTidy: `mandos team tidy [--dry-run]` — mandos's own header, no stray comments,
// data unchanged (team.Tidy refuses otherwise).
func teamTidy(path string, args []string) {
	fs := flag.NewFlagSet("team tidy", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dry := fs.Bool("dry-run", false, "show the result, write nothing")
	parseFlags(fs, args, "team tidy")
	if fs.NArg() > 0 {
		die("unexpected argument %q (try: mandos team tidy --help)", fs.Arg(0))
	}
	before, after, err := team.Tidy(path, *dry)
	if err != nil {
		die("%v", err)
	}
	if before == after {
		fmt.Println("The team file is already tidy.")
		return
	}
	if *dry {
		fmt.Print(after)
		fmt.Fprintln(os.Stderr, "(dry run — nothing was written; the data is unchanged, only comments differ)")
		return
	}
	fmt.Println("Tidied the team file: mandos header, stray comments removed, data unchanged.")
}
