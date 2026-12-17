package client

// Customers and team names in the local registry. Every team client stores the last team
// name seen (`team_name`) and its customer's id (`customer`); the local `customers:`
// section, keyed by id, holds the team's name and Drive folder of each customer and —
// only when chosen — a personal display name:
//
//	clients:
//	  sparkasse-web:              # your name for it …
//	    id: 91bc…
//	    origin: team
//	    team_name: ksk-2026       # … and the team's: both work in every command
//	    customer: 7c1e…
//	customers:
//	  7c1e…:
//	    team_name: ksk
//	    cloud_folder: ksk.de
//	    name: Sparkasse           # display text, yours only

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"mandos/config"
)

// Customer is one entry of the local customers section.
type Customer struct {
	ID, TeamName, CloudFolder string
	Name                      string // personal display name ("" = the team's)
}

// Display is the name shown for a customer.
func (c Customer) Display() string {
	if c.Name != "" {
		return c.Name
	}
	return c.TeamName
}

// Customers returns the local customers section, in file order.
func Customers() ([]Customer, error) {
	f, err := config.ClientFileRead()
	if err != nil {
		return nil, err
	}
	doc, err := loadDoc(f)
	if err != nil {
		return nil, err
	}
	return customersOf(topMapping(doc, false)), nil
}

func customersOf(top *yaml.Node) []Customer {
	n := mapGet(top, "customers")
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	var out []Customer
	for i := 0; i+1 < len(n.Content); i += 2 {
		m := n.Content[i+1]
		out = append(out, Customer{ID: n.Content[i].Value, TeamName: scalarOf(m, "team_name"), CloudFolder: scalarOf(m, "cloud_folder"), Name: scalarOf(m, "name")})
	}
	return out
}

// Label sets the name part of a linked client (found by id).
type Label struct {
	ID, Name, TeamName, Customer string
}

// SyncTeam stores the team's customers and the names of linked clients in ONE write:
// clients may swap names, and a client is never left with a new name but the old
// team_name (it would look like a personal name from then on). Personal customer names
// stay. Writes nothing when nothing differs.
func SyncTeam(customers []Customer, labels []Label) error {
	f, err := config.ClientFileWrite()
	if err != nil {
		return err
	}
	doc, cn, err := clientsMapping(f, false)
	if err != nil {
		return err
	}
	changed := false
	byID := map[string]Label{}
	for _, l := range labels {
		if !ValidName(l.Name) {
			return fmt.Errorf("invalid client name %q", l.Name)
		}
		byID[l.ID] = l
	}
	seen := map[string]bool{}
	for i := 0; cn != nil && i+1 < len(cn.Content); i += 2 {
		m := cn.Content[i+1]
		if l, ok := byID[scalarOf(m, "id")]; ok && m.Kind == yaml.MappingNode {
			if cn.Content[i].Value != l.Name {
				cn.Content[i].Value = l.Name
				changed = true
			}
			changed = setOrDelete(m, "team_name", l.TeamName) || changed
			changed = setOrDelete(m, "customer", l.Customer) || changed
		}
		if seen[cn.Content[i].Value] {
			return fmt.Errorf("two clients would be called %q — nothing written", cn.Content[i].Value)
		}
		seen[cn.Content[i].Value] = true
	}
	top := topMapping(doc, len(customers) > 0)
	old := customersOf(top)
	personal := map[string]string{}
	isKnown := map[string]bool{}
	for _, c := range old {
		personal[c.ID] = c.Name
		isKnown[c.ID] = true
	}
	// A customer seen for the first time, named like one of its servers (the migration
	// makes these): your own name for that server was your name for the customer.
	for _, c := range customers {
		for i := 0; !isKnown[c.ID] && cn != nil && i+1 < len(cn.Content); i += 2 {
			m, name := cn.Content[i+1], cn.Content[i].Value
			if scalarOf(m, "customer") == c.ID && scalarOf(m, "team_name") == c.TeamName && name != c.TeamName &&
				!strings.HasPrefix(name, c.TeamName+"-team") { // (that one was given by the import)
				personal[c.ID] = name
			}
		}
	}
	want := make([]Customer, len(customers))
	for i, c := range customers {
		c.Name = personal[c.ID]
		if c.Name == c.TeamName {
			c.Name = ""
		}
		want[i] = c
	}
	if !sameCustomers(old, want) {
		changed = true
		if len(want) == 0 {
			mapDelete(top, "customers")
		} else {
			n := mapGet(top, "customers")
			if n == nil || n.Kind != yaml.MappingNode {
				n = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				mapSet(top, "customers", n)
			}
			n.Style &^= yaml.FlowStyle
			was := n.Content
			n.Content = nil
			for _, c := range want {
				m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				key := scalar(c.ID)
				for i := 0; i+1 < len(was); i += 2 {
					if was[i].Value == c.ID && was[i+1].Kind == yaml.MappingNode {
						key, m = was[i], was[i+1]
					}
				}
				setOrDelete(m, "team_name", c.TeamName)
				setOrDelete(m, "cloud_folder", c.CloudFolder)
				setOrDelete(m, "name", c.Name)
				n.Content = append(n.Content, key, m)
			}
		}
	}
	if !changed {
		return nil
	}
	return writeDoc(f, doc)
}

func sameCustomers(a, b []Customer) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func setOrDelete(m *yaml.Node, key, val string) bool {
	switch {
	case scalarOf(m, key) == val:
		return false
	case val == "":
		return mapDelete(m, key)
	}
	mapSet(m, key, scalar(val))
	return true
}

// ---------------------------------------------------------------------------
// Looking names up
// ---------------------------------------------------------------------------

// ErrAmbiguous marks a name that fits several clients (errors.Is).
var ErrAmbiguous = errors.New("ambiguous name")

// AmbiguousError lists the clients a name could mean.
type AmbiguousError struct {
	Ref     string
	Clients []Client
}

func (e *AmbiguousError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q has several servers — say which one:", e.Ref)
	for _, c := range e.Clients {
		fmt.Fprintf(&b, "\n  %-24s %s", c.Label(), c.SSH)
	}
	return b.String()
}

func (e *AmbiguousError) Is(target error) bool { return target == ErrAmbiguous }

// Label is "name" or "name (team name)" when the two differ.
func (c Client) Label() string {
	if c.TeamName != "" && c.TeamName != c.Name {
		return c.Name + " (" + c.TeamName + ")"
	}
	return c.Name
}

// Resolve turns what someone typed into the local client name: the local name, else the
// team's name, else a customer's name (the team's, or your own for it) when that
// customer has exactly one server here. Several → *AmbiguousError; nothing → "".
func Resolve(ref string) (string, error) {
	all, err := All()
	if err != nil || ref == "" {
		return "", err
	}
	for _, c := range all {
		if c.Name == ref {
			return ref, nil
		}
	}
	if hit, err := pick(ref, all, func(c Client) bool { return c.TeamName == ref }); hit != "" || err != nil {
		return hit, err
	}
	customers, err := Customers()
	if err != nil {
		return "", err
	}
	for _, match := range []func(Customer) bool{
		func(c Customer) bool { return c.TeamName == ref },
		func(c Customer) bool { return c.Name != "" && strings.EqualFold(c.Name, ref) },
	} {
		ids := map[string]bool{}
		for _, c := range customers {
			if match(c) {
				ids[c.ID] = true
			}
		}
		if hit, err := pick(ref, all, func(c Client) bool { return c.Customer != "" && ids[c.Customer] }); hit != "" || err != nil {
			return hit, err
		}
	}
	return "", nil
}

func pick(ref string, all []Client, match func(Client) bool) (string, error) {
	var hits []Client
	for _, c := range all {
		if match(c) {
			hits = append(hits, c)
		}
	}
	switch len(hits) {
	case 0:
		return "", nil
	case 1:
		return hits[0].Name, nil
	}
	return "", &AmbiguousError{ref, hits}
}

// NameConflict says why a local client (self: its current name, "" for a new one) can't
// be called name: the team uses that name for another server or customer, and the team's
// names must keep working here ("" = free).
func NameConflict(name, self string) (string, error) {
	all, err := All()
	if err != nil {
		return "", err
	}
	customer := ""
	for _, c := range all {
		if c.Name == self {
			customer = c.Customer
		}
	}
	for _, c := range all {
		if c.Name != self && c.Name != name && c.TeamName == name {
			return fmt.Sprintf("the team calls another client %q (here: %s)", name, c.Name), nil
		}
	}
	customers, err := Customers()
	if err != nil {
		return "", err
	}
	for _, c := range customers {
		if c.TeamName == name && (customer == "" || c.ID != customer) {
			return fmt.Sprintf("%q is the name of another customer in the team file", name), nil
		}
	}
	return "", nil
}

// ResetName gives a team client the team's name again. Returns that name.
func ResetName(name string) (string, error) {
	c, err := Get(name)
	if err != nil {
		return "", err
	}
	if c.TeamName == "" {
		return "", fmt.Errorf("%s has no team name (a private client, or not imported since the last update: mandos client import)", name)
	}
	if c.TeamName == name {
		return name, nil
	}
	return c.TeamName, Rename(name, c.TeamName)
}

// ---------------------------------------------------------------------------
// Customers with their servers
// ---------------------------------------------------------------------------

// Group is a customer with its servers here. A client without a customer is a group of
// its own (empty Customer.ID, named like the client).
type Group struct {
	Customer Customer
	Servers  []Client
}

// Groups returns every client grouped by customer, in registry order.
func Groups() ([]Group, error) {
	all, err := All()
	if err != nil {
		return nil, err
	}
	customers, err := Customers()
	if err != nil {
		return nil, err
	}
	known := map[string]Customer{}
	for _, c := range customers {
		known[c.ID] = c
	}
	at := map[string]int{}
	var out []Group
	for _, c := range all {
		cu, ok := known[c.Customer]
		if !ok {
			out = append(out, Group{Customer{TeamName: c.Name, CloudFolder: c.CloudFolder}, []Client{c}})
			continue
		}
		i, ok := at[cu.ID]
		if !ok {
			i = len(out)
			at[cu.ID] = i
			out = append(out, Group{Customer: cu})
		}
		out[i].Servers = append(out[i].Servers, c)
	}
	for _, g := range out {
		sort.SliceStable(g.Servers, func(i, j int) bool { return g.Servers[i].Name < g.Servers[j].Name })
	}
	return out, nil
}

// FindCustomer finds a customer by the team's name, your own name for it, or its id.
func FindCustomer(ref string) (*Customer, error) {
	all, err := Customers()
	if err != nil {
		return nil, err
	}
	for _, match := range []func(Customer) bool{
		func(c Customer) bool { return c.TeamName == ref || c.ID == strings.ToLower(ref) },
		func(c Customer) bool { return c.Name != "" && strings.EqualFold(c.Name, ref) },
	} {
		for _, c := range all {
			if match(c) {
				return &c, nil
			}
		}
	}
	return nil, fmt.Errorf("no customer %q (all: mandos customer list)", ref)
}

// RenameCustomer sets your own display name for a customer ("" = the team's again).
func RenameCustomer(id, display string) error {
	display = strings.Join(strings.Fields(display), " ")
	if len([]rune(display)) > 80 || strings.IndexFunc(display, unicode.IsControl) >= 0 {
		return fmt.Errorf("a customer's name is one line of at most 80 characters")
	}
	if display != "" {
		groups, err := Groups()
		if err != nil {
			return err
		}
		customers, err := Customers()
		if err != nil {
			return err
		}
		for _, c := range customers {
			if c.ID != id && (strings.EqualFold(c.TeamName, display) || strings.EqualFold(c.Name, display)) {
				return fmt.Errorf("%q is already the name of another customer", display)
			}
		}
		for _, g := range groups {
			for _, s := range g.Servers {
				if g.Customer.ID != id && (strings.EqualFold(s.Name, display) || strings.EqualFold(s.TeamName, display)) {
					return fmt.Errorf("%q is already the name of another client", display)
				}
			}
		}
	}
	f, err := config.ClientFileWrite()
	if err != nil {
		return err
	}
	doc, err := loadDoc(f)
	if err != nil {
		return err
	}
	m := mapGet(mapGet(topMapping(doc, false), "customers"), id)
	if m == nil {
		return fmt.Errorf("no customer with id %s", id)
	}
	if display == scalarOf(m, "team_name") {
		display = ""
	}
	if !setOrDelete(m, "name", display) {
		return nil
	}
	return writeDoc(f, doc)
}
