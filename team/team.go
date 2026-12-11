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
	"os"
	"sort"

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
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("team file not found at %s — is your Google Drive mounted?", path)
		}
		return nil, err
	}
	es, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return es, nil
}

// Parse reads entries from team file content already in memory (the background sync
// reads the Drive file once, with a timeout).
func Parse(b []byte) ([]Entry, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	cn := mapGet(doc.Content[0], "clients")
	if cn == nil {
		return nil, nil
	}
	var out []Entry
	for i := 0; i+1 < len(cn.Content); i += 2 {
		m := cn.Content[i+1]
		out = append(out, Entry{
			Name: cn.Content[i].Value, ID: str(m, "id"), SSH: str(m, "ssh"), Mstudio: str(m, "mstudio"),
			Port: str(m, "port"), WPRoot: str(m, "wp_root"), Domain: str(m, "domain"), CloudFolder: str(m, "cloud_folder"),
		})
	}
	return out, nil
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

// ---------------------------------------------------------------------------
// Planning
// ---------------------------------------------------------------------------

// Local is what planning needs to know about one local client.
type Local struct {
	Name, ID, Origin string
	Fields           map[string]string // current access fields
}

// Kind of an import action.
type Kind string

const (
	Create      Kind = "create"       // new local client from the team entry
	Update      Kind = "update"       // linked client; team-set fields differ
	Unchanged   Kind = "unchanged"    // linked client, nothing to do
	Clash       Kind = "clash"        // new team entry, but its name is taken locally
	Gone        Kind = "gone"         // linked locally, no longer in the team file
	Ignored     Kind = "ignored"      // removed locally before (tombstone)
	NeedMstudio Kind = "need-mstudio" // mStudio entry, but no mstudio_user set
	Invalid     Kind = "invalid"      // broken team entry
)

// Change is one field an update rewrites.
type Change struct{ Key, From, To string }

// Action is one line of the plan.
type Action struct {
	Kind    Kind
	Entry   Entry  // the team entry (zero for Gone)
	Name    string // the local name (Create: the team name; Clash: the taken name)
	Fields  map[string]string
	Changes []Change // Update only, sorted by key
	Reason  string   // Invalid only
}

// Plan computes what an import does. ignored are tombstoned ids (skipped unless
// includeIgnored). It never decides a Clash or a Gone — the caller asks or reports.
func Plan(entries []Entry, locals []Local, ignored []string, mstudioUser string, includeIgnored bool) []Action {
	byID := map[string]Local{}
	names := map[string]bool{}
	for _, l := range locals {
		if l.ID != "" {
			byID[l.ID] = l
		}
		names[l.Name] = true
	}
	skip := map[string]bool{}
	for _, id := range ignored {
		skip[id] = true
	}
	inTeam := map[string]bool{}
	var out []Action
	for _, e := range entries {
		if p := e.Problem(); p != "" {
			out = append(out, Action{Kind: Invalid, Entry: e, Name: e.Name, Reason: p})
			continue
		}
		inTeam[e.ID] = true
		if skip[e.ID] && !includeIgnored {
			out = append(out, Action{Kind: Ignored, Entry: e, Name: e.Name})
			continue
		}
		if e.Mstudio != "" && mstudioUser == "" {
			out = append(out, Action{Kind: NeedMstudio, Entry: e, Name: e.Name})
			continue
		}
		f := e.Fields(mstudioUser)
		if l, ok := byID[e.ID]; ok {
			var ch []Change
			for k, v := range f {
				if l.Fields[k] != v {
					ch = append(ch, Change{k, l.Fields[k], v})
				}
			}
			sort.Slice(ch, func(i, j int) bool { return ch[i].Key < ch[j].Key })
			kind := Unchanged
			if len(ch) > 0 || l.Origin != "team" {
				kind = Update
			}
			out = append(out, Action{Kind: kind, Entry: e, Name: l.Name, Fields: f, Changes: ch})
			continue
		}
		if names[e.Name] {
			out = append(out, Action{Kind: Clash, Entry: e, Name: e.Name, Fields: f})
			continue
		}
		names[e.Name] = true // two team entries can't both claim it
		out = append(out, Action{Kind: Create, Entry: e, Name: e.Name, Fields: f})
	}
	for _, l := range locals {
		if l.Origin == "team" && l.ID != "" && !inTeam[l.ID] {
			out = append(out, Action{Kind: Gone, Name: l.Name, Entry: Entry{ID: l.ID}})
		}
	}
	return out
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
