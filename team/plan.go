package team

import (
	"fmt"
	"sort"
)

// Local is what planning needs to know about one local client.
type Local struct {
	Name, ID, Origin string
	TeamName         string            // the last team name seen ("" = from before 0.6)
	Customer         string            // the customer's id
	Fields           map[string]string // current access fields
}

// Kind of an import action.
type Kind string

const (
	Create      Kind = "create"       // new local client from the team entry
	Update      Kind = "update"       // linked client; team-set fields or its name differ
	Unchanged   Kind = "unchanged"    // linked client, nothing to do (worth mentioning)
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
	Name    string // the local name after the import (Create: the team name; Clash: the taken name)
	Fields  map[string]string
	Changes []Change // Update only, sorted by key; a new local name is Key "name"
	Reason  string   // Invalid only
	Notice  string   // something about names the user should know (a name they chose changed)
	// Label: what to store about the names (nil = nothing). Every label of a plan is
	// applied in ONE write (client.SyncTeam), so two clients can swap names and an
	// interrupted sync can't turn a followed name into a personal one.
	Label *Label
}

// Label is the name part of a linked client.
type Label struct {
	ID, Name, TeamName, Customer string
}

// Plan computes what an import does. ignored are tombstoned ids (skipped unless
// includeIgnored). It never decides a Clash or a Gone — the caller asks or reports.
//
// Names: a client whose local name equals the last team name seen wasn't renamed — it
// follows the team's renames. A different name is personal and stays, unless the team now
// uses that name for another server or customer: the team's names work on every Mac, so
// the personal one goes back to its own team name. A private client keeps its name; the
// team's server is then called <name>-team.
func Plan(f File, locals []Local, ignored []string, mstudioUser string, includeIgnored bool) []Action {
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
	nm := planNames(f, locals, byID, skip, mstudioUser, includeIgnored)
	for _, l := range locals {
		if n := nm.final[l.ID]; l.ID != "" && n != "" && n != l.Name {
			delete(names, l.Name)
		}
	}
	for _, n := range nm.final {
		names[n] = true
	}
	inTeam := map[string]bool{}
	var out []Action
	for _, e := range f.Entries {
		if p := e.Problem(); p != "" {
			inTeam[e.ID] = e.ID != "" // broken, but not gone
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
		fields := e.Fields(mstudioUser)
		if l, ok := byID[e.ID]; ok {
			var ch []Change
			for k, v := range fields {
				if l.Fields[k] != v {
					ch = append(ch, Change{k, l.Fields[k], v})
				}
			}
			name := nm.final[e.ID]
			if name != l.Name {
				ch = append(ch, Change{"name", l.Name, name})
			}
			sort.Slice(ch, func(i, j int) bool { return ch[i].Key < ch[j].Key })
			kind := Unchanged
			if len(ch) > 0 || l.Origin != "team" {
				kind = Update
			}
			a := Action{Kind: kind, Entry: e, Name: name, Fields: fields, Changes: ch, Notice: nm.notice[e.ID]}
			if name != l.Name || l.TeamName != e.Name || l.Customer != e.Customer {
				a.Label = &Label{e.ID, name, e.Name, e.Customer}
			}
			out = append(out, a)
			continue
		}
		if names[e.Name] {
			out = append(out, Action{Kind: Clash, Entry: e, Name: e.Name, Fields: fields})
			continue
		}
		names[e.Name] = true // two team entries can't both claim it
		out = append(out, Action{Kind: Create, Entry: e, Name: e.Name, Fields: fields})
	}
	for _, l := range locals {
		if l.Origin == "team" && l.ID != "" && !inTeam[l.ID] {
			a := Action{Kind: Gone, Name: l.Name, Entry: Entry{ID: l.ID}, Notice: nm.notice[l.ID]}
			if n := nm.final[l.ID]; n != "" {
				a.Name = n
				a.Label = &Label{l.ID, n, "", l.Customer}
			}
			out = append(out, a)
		}
	}
	return out
}

type namePlan struct {
	final  map[string]string // id → local name (linked clients, and gone ones that make room)
	notice map[string]string
}

// planNames decides every linked client's local name at once, so swaps work.
func planNames(f File, locals []Local, byID map[string]Local, skip map[string]bool, mstudioUser string, includeIgnored bool) namePlan {
	np := namePlan{map[string]string{}, map[string]string{}}
	entry := map[string]Entry{} // usable entries
	inTeam := map[string]bool{}
	for _, e := range f.Entries {
		inTeam[e.ID] = true
		if e.Problem() == "" && !(skip[e.ID] && !includeIgnored) && !(e.Mstudio != "" && mstudioUser == "") {
			entry[e.ID] = e
		}
	}
	owner := map[string]string{}      // team name → server id
	customerOf := map[string]string{} // customer's team name → customer id
	for _, e := range entry {
		owner[e.Name] = e.ID
	}
	for _, c := range f.Customers {
		customerOf[c.Name] = c.ID
	}

	// Names nobody can take: private clients, and team ones this plan can't judge (broken
	// entry, no mStudio login). Clients the team dropped make room (below).
	fixed := map[string]bool{}
	for _, l := range locals {
		if _, ok := entry[l.ID]; ok {
			continue
		}
		if l.Origin == "team" && l.ID != "" && !inTeam[l.ID] {
			continue
		}
		fixed[l.Name] = true
	}

	want := map[string]string{}
	taken := map[string]bool{}
	for _, l := range locals {
		e, ok := entry[l.ID]
		if !ok {
			continue
		}
		follows := l.TeamName != "" && l.Name == l.TeamName
		w := l.Name
		switch {
		case !nameRe.MatchString(e.Name): // a hand-edited team name that can't be a local one
		case follows:
			w = e.Name
		case l.Name != e.Name:
			other := owner[l.Name] != "" && owner[l.Name] != l.ID
			foreign := customerOf[l.Name] != "" && customerOf[l.Name] != e.Customer
			if other || foreign {
				w = e.Name
				what := "server"
				if !other {
					what = "customer"
				}
				np.notice[l.ID] = fmt.Sprintf("the team now has another %s called %q — your client with that name is called %q again", what, l.Name, e.Name)
			}
		}
		want[l.ID] = w
		taken[w] = true
	}
	for n := range fixed {
		taken[n] = true
	}
	for n := range owner {
		taken[n] = true
	}
	for _, l := range locals {
		w, ok := want[l.ID]
		if !ok {
			continue
		}
		if fixed[w] {
			n := FreeName(w+"-team", func(s string) bool { return taken[s] })
			taken[n] = true
			np.notice[l.ID] = fmt.Sprintf("the team calls this client %q, but you have a private client with that name — it is called %q here", w, n)
			w = n
		}
		np.final[l.ID] = w
	}
	assigned := map[string]bool{}
	for _, n := range np.final {
		assigned[n] = true
	}
	for _, l := range locals { // a dropped client never keeps a name the team uses again
		if l.Origin != "team" || l.ID == "" || inTeam[l.ID] || !assigned[l.Name] {
			continue
		}
		n := FreeName(l.Name+"-old", func(s string) bool { return taken[s] })
		taken[n] = true
		np.final[l.ID] = n
		np.notice[l.ID] = fmt.Sprintf("the team removed this client and now uses the name %q for another one — yours is called %q now", l.Name, n)
	}
	return np
}
