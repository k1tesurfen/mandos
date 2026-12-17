// Package team reads the team file — the shared, read-only IMPORT SOURCE on Google
// Drive — and plans `mandos client import`: which local clients to create, update,
// leave alone or ask about. Planning is pure (no I/O, no prompts) so it can be tested
// on its own; the command applies the plan.
//
// A team entry is matched to a local client by its id, never by name: colleagues may
// rename clients locally. mStudio entries carry only the per-site part of the SSH
// target (`mstudio: <app>@ssh.<cluster>.project.host`); each colleague's own mStudio
// login is prefixed locally.
package team

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Entry is one client in the team file.
type Entry struct {
	Name        string // the team's canonical name (the default local name)
	ID          string
	SSH         string // agenturserver: the full target (one shared account per client)
	Mstudio     string // mStudio: the per-site part; the local login is prefixed
	Port        string
	WPRoot      string
	Domain      string
	CloudFolder string
	Customer    string // the customer's id ("" = none yet: shown as a customer with one server)
}

// Fields are the access fields an entry sets (ssh composed for mStudio by Target).
func (e Entry) Fields(mstudioUser string) map[string]string {
	f := map[string]string{}
	for k, v := range map[string]string{
		"ssh": e.Target(mstudioUser), "port": e.Port, "wp_root": e.WPRoot,
		"domain": e.Domain, "cloud_folder": e.CloudFolder,
	} {
		if v != "" {
			f[k] = v
		}
	}
	// The port belongs to the target, not to the colleague: when the team sets the
	// target, the team's port wins even when it has none (port: "" = remove a local
	// one) — otherwise a site moved off a port-2222 server would keep 2222 forever.
	if f["ssh"] != "" {
		f["port"] = e.Port
	}
	return f
}

// Target is the SSH target for this user ("" for an mStudio entry without a login).
func (e Entry) Target(mstudioUser string) string {
	if e.Mstudio == "" {
		return e.SSH
	}
	if mstudioUser == "" {
		return ""
	}
	return mstudioUser + "@" + e.Mstudio
}

// Problem returns why an entry can't be imported ("" when it can).
func (e Entry) Problem() string {
	switch {
	case e.ID == "":
		return "no id (an admin runs: mandos team assign-ids)"
	case e.SSH == "" && e.Mstudio == "":
		return "neither ssh nor mstudio"
	case e.SSH != "" && e.Mstudio != "":
		return "both ssh and mstudio — it must be one of them"
	case e.Mstudio != "" && e.Port != "":
		return "mstudio with a port — mStudio always uses 22"
	}
	return ""
}

// Load reads the team file's entries in file order.
func Load(path string) ([]Entry, error) {
	f, err := LoadFile(path)
	return f.Entries, err
}

// Parse reads entries from team file content already in memory.
func Parse(b []byte) ([]Entry, error) {
	f, err := ParseFile(b)
	return f.Entries, err
}

func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func str(m *yaml.Node, key string) string {
	if v := mapGet(m, key); v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

// FreeName returns base, or base-2, base-3 … — the first not in taken.
func FreeName(base string, taken func(string) bool) string {
	if !taken(base) {
		return base
	}
	for i := 2; ; i++ {
		if n := fmt.Sprintf("%s-%d", base, i); !taken(n) {
			return n
		}
	}
}
