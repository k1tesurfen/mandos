package main

// Names: what someone types for a client, and the notices when the team's names changed
// one of theirs.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"mandos/client"
	"mandos/config"
	"mandos/team"
)

// localName turns a typed name into the local client name: local name, else the team's
// name, else a customer with exactly one server (client.Resolve). A customer with
// several servers ends the command with the list; an unknown name is returned as it is,
// so every command keeps its own "not found".
func localName(ref string) string {
	n, err := client.Resolve(ref)
	if err != nil {
		die("%v", err)
	}
	if n == "" {
		return ref
	}
	return n
}

// refuseTeamName ends the command when a new local client would take a name the team
// uses for something else.
func refuseTeamName(name string) {
	why, err := client.NameConflict(name, "")
	if err != nil {
		die("%v", err)
	}
	if why != "" {
		die("%s — choose another name", why)
	}
}

// applyNames stores the team's customers and every name of a plan in one write.
func applyNames(f team.File, plan []team.Action) error {
	customers := make([]client.Customer, 0, len(f.Customers))
	for _, c := range f.Customers {
		customers = append(customers, client.Customer{ID: c.ID, TeamName: c.Name, CloudFolder: c.CloudFolder})
	}
	var labels []client.Label
	for _, a := range plan {
		if a.Label != nil {
			labels = append(labels, client.Label(*a.Label))
		}
	}
	return client.SyncTeam(customers, labels)
}

// Notices about changed names are kept until somebody can see them: the sync mostly runs
// without a terminal (wpsite, an agent, the GUI in the background).

func noticesPath() string { return filepath.Join(filepath.Dir(config.ClientsPath()), ".team-notices") }

func pendingNotices() []string {
	var ns []string
	if b, err := os.ReadFile(noticesPath()); err == nil {
		_ = json.Unmarshal(b, &ns)
	}
	return ns
}

func keepNotices(ns []string) {
	if len(ns) == 0 {
		return
	}
	if b, err := json.Marshal(append(pendingNotices(), ns...)); err == nil {
		_ = os.WriteFile(noticesPath(), b, 0o644)
	}
}

// takeNotices returns the pending notices and forgets them.
func takeNotices() []string {
	ns := pendingNotices()
	_ = os.Remove(noticesPath())
	return ns
}

func showNotices() {
	if !stderrIsTerminal() {
		return
	}
	for _, n := range takeNotices() {
		fmt.Fprintf(os.Stderr, "mandos: note: %s\n", n)
	}
}
