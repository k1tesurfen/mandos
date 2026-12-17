package main

// `mandos customer …` — the customers on this Mac: the list with their servers, and your
// own names for them. `mandos team customer …` and `mandos team migrate-customers`
// (admins) change the team file's customers (team/customers.go).

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"mandos/client"
	"mandos/team"
)

// popValues removes every "<flag> <value>" pair from args and returns the values.
func popValues(args []string, name, usage string) (rest, values []string) {
	for i := 0; i < len(args); i++ {
		if args[i] != name {
			rest = append(rest, args[i])
			continue
		}
		if i+1 == len(args) {
			die("%s", usage)
		}
		i++
		values = append(values, args[i])
	}
	return rest, values
}

// customerJSON is the --json view of a customer (not contract; the GUI's sidebar).
type customerJSON struct {
	ID          string          `json:"id,omitempty"`        // "" = a client without a customer
	Name        string          `json:"name"`                // the name shown (yours, else the team's)
	TeamName    string          `json:"team_name,omitempty"` // "" = a private client
	CloudFolder string          `json:"cloud_folder,omitempty"`
	Servers     []clientSummary `json:"servers"`
}

func cmdCustomer(args []string) {
	if len(args) == 0 {
		die("usage: mandos customer <list|rename> … (try: mandos customer --help)")
	}
	helpIfFirst(args, "customer")
	if len(args) > 1 {
		helpIfFirst(args[1:], "customer "+args[0])
	}
	teamSync()
	setupHint()
	switch args[0] {
	case "list":
		customerList(args[1:])
	case "rename":
		customerRename(args[1:])
	default:
		die("unknown customer subcommand %q (try: mandos customer --help)", args[0])
	}
}

func customerList(args []string) {
	args, asJSON := popBool(args, "--json")
	if len(args) != 0 {
		die("usage: mandos customer list [--json]")
	}
	groups, err := client.Groups()
	if err != nil {
		die("%v", err)
	}
	if !asJSON {
		for _, g := range groups {
			name := g.Customer.Display()
			if name != g.Customer.TeamName {
				name += " (" + g.Customer.TeamName + ")"
			}
			var servers []string
			for _, s := range g.Servers {
				servers = append(servers, s.Label())
			}
			fmt.Printf("%-28s %s\n", name, strings.Join(servers, ", "))
		}
		return
	}
	out := make([]customerJSON, 0, len(groups))
	for _, g := range groups {
		c := customerJSON{ID: g.Customer.ID, Name: g.Customer.Display(), CloudFolder: g.Customer.CloudFolder}
		cu := &g.Customer
		if cu.ID == "" { // a client standing for itself
			cu = nil
			c.TeamName = g.Servers[0].TeamName
		} else {
			c.TeamName = cu.TeamName
		}
		for _, s := range g.Servers {
			c.Servers = append(c.Servers, summary(s, cu))
		}
		out = append(out, c)
	}
	printJSON(out)
}

func customerRename(args []string) {
	if len(args) != 2 {
		die("usage: mandos customer rename <customer> (<your name for it> | --reset)")
	}
	c, err := client.FindCustomer(args[0])
	if err != nil {
		die("%v", err)
	}
	name := args[1]
	if name == "--reset" {
		name = ""
	} else if strings.TrimSpace(name) == "" {
		die("the name is empty — to get the team's back: mandos customer rename %s --reset", args[0])
	}
	must(client.RenameCustomer(c.ID, name))
	if name == "" {
		fmt.Printf("%s has the team's name again.\n", c.TeamName)
		return
	}
	fmt.Printf("%s is shown as %q on this Mac. %s still works everywhere.\n", c.TeamName, strings.Join(strings.Fields(name), " "), c.TeamName)
}

// ---------------------------------------------------------------------------
// team customer … / team migrate-customers (admins; `team customer list` is for everyone)
// ---------------------------------------------------------------------------

type teamCustomerJSON struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	CloudFolder string   `json:"cloud_folder,omitempty"`
	Servers     []string `json:"servers"`
	Problem     string   `json:"problem,omitempty"`
}

func teamCustomer(path string, args []string) {
	if len(args) == 0 {
		die("usage: mandos team customer <list|add|rename|move|remove> … (try: mandos team customer --help)")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		teamCustomerList(path, rest)
	case "add":
		name := ""
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			name, rest = rest[0], rest[1:]
		}
		fs := flag.NewFlagSet("team customer add", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		folder := fs.String("cloud-folder", "", "")
		parseFlags(fs, rest, "team customer add")
		if name == "" && fs.NArg() == 1 {
			name = fs.Arg(0)
		} else if fs.NArg() > 0 || name == "" {
			die("usage: mandos team customer add <name> [--cloud-folder <folder>]")
		}
		id, err := team.CustomerAdd(path, name, *folder)
		if err != nil {
			die("%v", err)
		}
		fmt.Printf("Added the customer %q (id %s). Add its servers: mandos team add <server> --customer %s …\n", name, id, name)
	case "rename":
		if len(rest) != 2 {
			die("usage: mandos team customer rename <name> <new-name>")
		}
		must(team.CustomerRename(path, rest[0], rest[1]))
		fmt.Printf("Renamed the customer %q to %q (same id). It arrives everywhere; only names somebody chose themselves stay.\n", rest[0], rest[1])
	case "move":
		if len(rest) != 2 {
			die("usage: mandos team customer move <server> <customer>")
		}
		changes, err := team.CustomerMove(path, rest[0], rest[1])
		if err != nil {
			die("%v", err)
		}
		if len(changes) == 0 {
			fmt.Println("No changes.")
			return
		}
		fmt.Printf("%s belongs to the customer %s now.\n", rest[0], rest[1])
		for _, c := range changes {
			switch c.Key {
			case "cloud_folder":
				fmt.Printf("  Drive folder: %s → %s (backups already made stay where they are)\n", orNone(c.From), c.To)
			case "access_kept":
				fmt.Printf("  still reach it, now as a single server: %s\n", c.From)
			case "customer_removed":
				fmt.Printf("  the customer %s had no other servers and was removed\n", c.From)
			}
		}
	case "remove", "rm":
		if len(rest) != 1 {
			die("usage: mandos team customer remove <name>")
		}
		must(team.CustomerRemove(path, rest[0]))
		fmt.Printf("Removed the customer %q from the team file.\n", rest[0])
	default:
		die("unknown team customer subcommand %q (try: mandos team customer --help)", sub)
	}
}

func teamCustomerList(path string, args []string) {
	args, asJSON := popBool(args, "--json")
	if len(args) != 0 {
		die("usage: mandos team customer list [--json]")
	}
	file, err := team.LoadFile(path)
	if err != nil {
		die("%v", err)
	}
	out := []teamCustomerJSON{}
	for _, c := range file.Customers {
		j := teamCustomerJSON{ID: c.ID, Name: c.Name, CloudFolder: c.CloudFolder, Servers: []string{}}
		for _, e := range file.ServersOf(c.ID) {
			j.Servers = append(j.Servers, e.Name)
			if e.CloudFolder != c.CloudFolder { // an outdated mandos changed one server only
				j.Problem = fmt.Sprintf("%s has another Drive folder (%s) than the customer (%s) — write one for all: mandos team edit %s --cloud-folder <folder>",
					e.Name, orNone(e.CloudFolder), orNone(c.CloudFolder), e.Name)
			}
		}
		out = append(out, j)
	}
	if asJSON {
		printJSON(out)
		return
	}
	if len(out) == 0 {
		fmt.Println("The team file has no customers yet — an admin sets them up once: mandos team migrate-customers")
		return
	}
	for _, c := range out {
		fmt.Printf("%-24s %-28s %s\n", c.Name, orNone(c.CloudFolder), strings.Join(c.Servers, ", "))
		if c.Problem != "" {
			fmt.Printf("    ✗ %s\n", c.Problem)
		}
	}
}

type migrateJSON struct {
	Items  []team.Migration `json:"items"` // entries without a customer ([] = all done)
	Backup string           `json:"backup,omitempty"`
}

func teamMigrateCustomers(path string, args []string) {
	args, apply := popBool(args, "--apply")
	args, asJSON := popBool(args, "--json")
	if len(args) != 0 {
		die("usage: mandos team migrate-customers [--apply] [--json]")
	}
	items, backup, err := team.MigrateCustomers(path, !apply)
	if err != nil {
		die("%v", err)
	}
	if asJSON {
		if items == nil {
			items = []team.Migration{}
		}
		printJSON(migrateJSON{items, backup})
		return
	}
	if len(items) == 0 {
		fmt.Println("Every team client already belongs to a customer.")
		return
	}
	done, skipped := 0, 0
	for _, it := range items {
		if it.Skipped != "" {
			skipped++
			fmt.Printf("  ✗ %-24s %s\n", it.Server, it.Skipped)
			continue
		}
		done++
		what := "new customer"
		if it.Joins {
			what = "joins customer"
		}
		fmt.Printf("  + %-24s %s %s, Drive folder %s\n", it.Server, what, it.Customer, orNone(it.CloudFolder))
		if it.Note != "" {
			fmt.Printf("    ! %s\n", it.Note)
		}
	}
	if !apply {
		fmt.Printf("Dry run — nothing was written. %d client(s) would get a customer, %d skipped. Do it: mandos team migrate-customers --apply\n", done, skipped)
		return
	}
	fmt.Printf("%d client(s) got a customer, %d skipped.\n", done, skipped)
	if backup != "" {
		fmt.Printf("The team file as it was: %s\n", backup)
	}
}
