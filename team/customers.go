package team

// Customers: the `customers:` section of the team file. A customer groups the servers
// (the entries under `clients:`) that carry its id in their `customer:` field, and owns
// the Drive project folder:
//
//	customers:
//	  ksk:
//	    id: 7c1e…
//	    cloud_folder: ksk.de
//	clients:                       # = servers
//	  ksk-2022:
//	    id: 3f2a…
//	    customer: 7c1e…
//	    cloud_folder: ksk.de       # a copy, written by mandos (0.5.1 reads only this one)
//
// The folder is therefore written in ONE write to the customer and all its servers
// (shareFolder). A customer may share its name with one of its own servers, never with
// another customer's. Entries without a customer keep working: they are shown as a
// customer with one server.

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Customer is one entry of the customers section.
type Customer struct {
	Name        string // the team's name for it
	ID          string
	CloudFolder string
}

// File is everything an import needs from the team file.
type File struct {
	Entries   []Entry
	Customers []Customer
}

// LoadFile reads entries and customers.
func LoadFile(path string) (File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return File{}, fmt.Errorf("team file not found at %s — is your Google Drive mounted?", path)
		}
		return File{}, err
	}
	f, err := ParseFile(b)
	if err != nil {
		return File{}, fmt.Errorf("parsing %s: %w", path, err)
	}
	return f, nil
}

// ParseFile is LoadFile on content already in memory.
func ParseFile(b []byte) (File, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return File{}, err
	}
	if len(doc.Content) == 0 {
		return File{}, nil
	}
	top := doc.Content[0]
	var f File
	folder := map[string]string{}
	eachPair(mapGet(top, "customers"), func(name string, m *yaml.Node) {
		c := Customer{Name: name, ID: str(m, "id"), CloudFolder: str(m, "cloud_folder")}
		if c.ID == "" {
			return // can't be referred to
		}
		f.Customers = append(f.Customers, c)
		folder[c.ID] = c.CloudFolder
	})
	eachPair(mapGet(top, "clients"), func(name string, m *yaml.Node) {
		e := Entry{
			Name: name, ID: str(m, "id"), SSH: str(m, "ssh"), Mstudio: str(m, "mstudio"),
			Port: str(m, "port"), WPRoot: str(m, "wp_root"), Domain: str(m, "domain"), CloudFolder: str(m, "cloud_folder"),
			Customer: str(m, "customer"),
		}
		if e.CloudFolder == "" { // the copy on the server is missing: the customer's counts
			e.CloudFolder = folder[e.Customer]
		}
		f.Entries = append(f.Entries, e)
	})
	return f, nil
}

func eachPair(m *yaml.Node, fn func(key string, val *yaml.Node)) {
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		fn(m.Content[i].Value, m.Content[i+1])
	}
}

// CustomerByID returns the customer with this id (nil when the file has none).
func (f File) CustomerByID(id string) *Customer {
	for i := range f.Customers {
		if id != "" && f.Customers[i].ID == id {
			return &f.Customers[i]
		}
	}
	return nil
}

// CustomerByRef finds a customer by team name or id.
func (f File) CustomerByRef(ref string) *Customer {
	for i := range f.Customers {
		if f.Customers[i].Name == ref {
			return &f.Customers[i]
		}
	}
	return f.CustomerByID(strings.ToLower(ref))
}

// ServersOf returns the entries of a customer, in file order.
func (f File) ServersOf(id string) []Entry {
	var out []Entry
	for _, e := range f.Entries {
		if id != "" && e.Customer == id {
			out = append(out, e)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Writes (admin commands)
// ---------------------------------------------------------------------------

// customersNode is the customers mapping (created when missing).
func customersNode(top *yaml.Node) *yaml.Node {
	n := mapGet(top, "customers")
	if n == nil || n.Kind != yaml.MappingNode {
		n = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(top, "customers", n)
	}
	n.Style &^= yaml.FlowStyle
	return n
}

// customerNode finds a customer by name ("" + nil when the file has none).
func customerByID(top *yaml.Node, id string) (string, *yaml.Node) {
	var name string
	var node *yaml.Node
	eachPair(mapGet(top, "customers"), func(n string, m *yaml.Node) {
		if node == nil && id != "" && str(m, "id") == id {
			name, node = n, m
		}
	})
	return name, node
}

// serverNameFree checks a (new) server name against the customers: only its OWN
// customer may have the same name.
func serverNameFree(top *yaml.Node, name, customerID string) error {
	c := mapGet(mapGet(top, "customers"), name)
	if c != nil && (customerID == "" || str(c, "id") != customerID) {
		return fmt.Errorf("%q is the name of a customer — only one of its own servers may be called that (mandos team add … --customer %s)", name, name)
	}
	return nil
}

// customerNameFree checks a (new) customer name against customers and servers.
func customerNameFree(top *yaml.Node, name, customerID string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("invalid customer name %q (lowercase letters, digits, hyphens; not starting/ending with '-')", name)
	}
	if c := mapGet(mapGet(top, "customers"), name); c != nil && str(c, "id") != customerID {
		return fmt.Errorf("the team file already has a customer %q", name)
	}
	s := mapGet(mapGet(top, "clients"), name)
	if s == nil || (customerID != "" && str(s, "customer") == customerID) {
		return nil
	}
	if str(s, "customer") == "" {
		return fmt.Errorf("%q is a server without a customer — make it one: mandos team migrate-customers", name)
	}
	return fmt.Errorf("%q is the name of another customer's server", name)
}

func newCustomer(top *yaml.Node, name, folder string) (string, error) {
	if err := customerNameFree(top, name, ""); err != nil {
		return "", err
	}
	return putCustomer(top, name, folder), nil
}

func putCustomer(top *yaml.Node, name, folder string) string {
	id := NewID()
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	mapSet(m, "id", scalar(id))
	if folder != "" {
		mapSet(m, "cloud_folder", scalar(folder))
	}
	mapSet(customersNode(top), name, m)
	return id
}

// CustomerAdd creates a customer without servers. Returns its id.
func CustomerAdd(path, name, folder string) (id string, err error) {
	err = editTop(path, func(top *yaml.Node) error {
		id, err = newCustomer(top, name, folder)
		return err
	})
	return id, err
}

// CustomerRename changes a customer's team name; its id (and every server) stays.
func CustomerRename(path, old, new string) error {
	return editTop(path, func(top *yaml.Node) error {
		cn := mapGet(top, "customers")
		m := mapGet(cn, old)
		if m == nil {
			return fmt.Errorf("the team file has no customer %q", old)
		}
		if err := customerNameFree(top, new, str(m, "id")); err != nil {
			return err
		}
		for i := 0; i+1 < len(cn.Content); i += 2 {
			if cn.Content[i].Value == old {
				cn.Content[i].Value = new
			}
		}
		return nil
	})
}

// CustomerRemove deletes a customer that has no servers (and drops it from everyone's
// access).
func CustomerRemove(path, name string) error {
	return editTop(path, func(top *yaml.Node) error {
		cn := mapGet(top, "customers")
		m := mapGet(cn, name)
		if m == nil {
			return fmt.Errorf("the team file has no customer %q", name)
		}
		id := str(m, "id")
		var has []string
		eachPair(mapGet(top, "clients"), func(n string, s *yaml.Node) {
			if id != "" && str(s, "customer") == id {
				has = append(has, n)
			}
		})
		if len(has) > 0 {
			return fmt.Errorf("%q still has servers (%s) — remove them first: mandos team remove <server>", name, strings.Join(has, ", "))
		}
		mapDelete(cn, name)
		editAccess(top, func(p *Person) bool { return drop(&p.Customers, id) })
		return nil
	})
}

// CustomerMove puts a server into another customer: it takes over that customer's Drive
// folder. People who reached it through the old customer keep their access to it (as a
// single server). An old customer left without servers is removed. Returns the changes.
func CustomerMove(path, server, customer string) ([]Change, error) {
	var changes []Change
	err := editTop(path, func(top *yaml.Node) error {
		s := mapGet(clientsNode(top), server)
		if s == nil {
			return fmt.Errorf("the team file has no client %q", server)
		}
		if str(s, "id") == "" {
			return fmt.Errorf("%s has no id yet — run: mandos team assign-ids", server)
		}
		to := mapGet(mapGet(top, "customers"), customer)
		if to == nil || str(to, "id") == "" {
			return fmt.Errorf("the team file has no customer %q", customer)
		}
		toID, fromID := str(to, "id"), str(s, "customer")
		if toID == fromID {
			return errNoWrite
		}
		fromName, _ := customerByID(top, fromID)
		changes = append(changes, Change{"customer", fromName, customer})
		mapSet(s, "customer", scalar(toID))

		left := 0
		eachPair(mapGet(top, "clients"), func(_ string, o *yaml.Node) {
			if fromID != "" && str(o, "customer") == fromID {
				left++
			}
		})
		if fromName != "" {
			id := str(s, "id")
			who := editAccess(top, func(p *Person) bool {
				if !contains(p.Customers, fromID) {
					return false
				}
				if left == 0 {
					drop(&p.Customers, fromID)
				}
				if !contains(p.Access, id) && !contains(p.Customers, toID) {
					p.Access = append(p.Access, id)
				}
				return true
			})
			if len(who) > 0 {
				changes = append(changes, Change{"access_kept", strings.Join(who, ", "), ""})
			}
			if left == 0 {
				mapDelete(mapGet(top, "customers"), fromName)
				changes = append(changes, Change{"customer_removed", fromName, ""})
			}
		}
		if err := serverNameFree(top, server, toID); err != nil {
			return err
		}

		// One Drive folder per customer: the server takes the customer's; a customer that
		// has none yet takes the server's.
		folder := str(to, "cloud_folder")
		if old := str(s, "cloud_folder"); folder == "" && old != "" {
			shareFolder(top, toID, old, server)
		} else if folder != "" && old != folder {
			mapSet(s, "cloud_folder", scalar(folder))
			changes = append(changes, Change{"cloud_folder", old, folder})
		}
		return nil
	})
	if errors.Is(err, errNoWrite) {
		err = nil
	}
	return changes, err
}

// FolderShared is the Change key of Modify for the customer's OTHER servers that got the
// same Drive folder (From: their names).
const FolderShared = "cloud_folder_shared"

// shareFolder writes a Drive folder to a customer and all its servers. Returns the
// other servers that changed, and whether anything changed at all.
func shareFolder(top *yaml.Node, customerID, folder, self string) (others []string, changed bool) {
	set := func(m *yaml.Node) bool {
		if str(m, "cloud_folder") == folder {
			return false
		}
		if folder == "" {
			mapDelete(m, "cloud_folder")
		} else {
			mapSet(m, "cloud_folder", scalar(folder))
		}
		return true
	}
	_, c := customerByID(top, customerID)
	if c == nil {
		return nil, false
	}
	changed = set(c)
	eachPair(mapGet(top, "clients"), func(n string, m *yaml.Node) {
		if str(m, "customer") == customerID && set(m) {
			changed = true
			if n != self {
				others = append(others, n)
			}
		}
	})
	return others, changed
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func drop(l *[]string, s string) bool {
	kept := (*l)[:0:0]
	for _, x := range *l {
		if x != s {
			kept = append(kept, x)
		}
	}
	was := len(*l)
	*l = kept
	return len(kept) != was
}

// ---------------------------------------------------------------------------
// Migration: one customer per existing entry
// ---------------------------------------------------------------------------

// Migration is what MigrateCustomers does (or would do) with one entry.
type Migration struct {
	Server      string `json:"server"`
	Customer    string `json:"customer"`
	CloudFolder string `json:"cloud_folder,omitempty"`
	Joins       bool   `json:"joins,omitempty"`   // the customer exists already
	Skipped     string `json:"skipped,omitempty"` // why this entry was left alone
	Note        string `json:"note,omitempty"`
}

// MigrateCustomers gives every entry without a customer one of the same name, with its
// Drive folder (the domain when no folder is set — that is the folder it uses today).
// It only ADDS to the file: nothing is renamed or removed. Before writing, a copy of the
// file is kept next to it; its path is returned. dryRun only reports.
func MigrateCustomers(path string, dryRun bool) (items []Migration, backup string, err error) {
	before, err := LoadFile(path)
	if err != nil {
		return nil, "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	usedBy := map[string][]string{}
	for _, e := range before.Entries {
		if f := e.folder(); f != "" {
			k := strings.ToLower(f)
			usedBy[k] = append(usedBy[k], e.Name)
		}
	}
	todo := 0
	err = editTop(path, func(top *yaml.Node) error {
		items, todo = nil, 0
		eachPair(clientsNode(top), func(name string, m *yaml.Node) {
			if str(m, "customer") != "" {
				return
			}
			it := Migration{Server: name, Customer: name}
			folder := str(m, "cloud_folder")
			if folder == "" {
				folder = str(m, "domain")
			}
			it.CloudFolder = folder
			existing := mapGet(mapGet(top, "customers"), name)
			var id string
			switch {
			case str(m, "id") == "":
				it.Skipped = "no id yet — run: mandos team assign-ids"
			case !nameRe.MatchString(name):
				it.Skipped = "its name can't be a customer name (lowercase letters, digits, hyphens) — rename it first: mandos team rename"
			case existing != nil:
				cf := str(existing, "cloud_folder")
				if str(existing, "id") == "" || (cf != "" && folder != "" && cf != folder) {
					it.Skipped = fmt.Sprintf("there is already a customer %q with another Drive folder (%s) — decide yourself: mandos team customer move %s <customer>", name, cf, name)
					break
				}
				it.Joins, id = true, str(existing, "id")
				if folder == "" {
					folder = cf
					it.CloudFolder = cf
				}
			default:
				id = putCustomer(top, name, folder)
			}
			if it.Skipped == "" {
				todo++
				mapSet(m, "customer", scalar(id))
				if folder != "" {
					shareFolder(top, id, folder, name)
				}
				for _, o := range usedBy[strings.ToLower(folder)] {
					if o != name && folder != "" {
						it.Note = fmt.Sprintf("uses the same Drive folder as %s — if both belong to one customer: mandos team customer move %s <customer>", o, name)
						break
					}
				}
			}
			items = append(items, it)
		})
		if dryRun || todo == 0 {
			return errNoWrite
		}
		if err := onlyAdded(raw, top); err != nil {
			return err
		}
		backup = path + ".pre-customers-" + time.Now().Format("2006-01-02_150405")
		return os.WriteFile(backup, raw, 0o644)
	})
	if errors.Is(err, errNoWrite) {
		err = nil
	}
	if err != nil && backup != "" { // nothing was written: the copy says nothing new
		_ = os.Remove(backup)
		backup = ""
	}
	return items, backup, err
}

func (e Entry) folder() string {
	if e.CloudFolder != "" {
		return e.CloudFolder
	}
	return e.Domain
}

// onlyAdded makes sure the migration kept everything the file had: without the fields it
// adds, the result must hold exactly the old values.
func onlyAdded(raw []byte, top *yaml.Node) error {
	var was, now map[string]any
	if err := yaml.Unmarshal(raw, &was); err != nil {
		return err
	}
	out, err := yaml.Marshal(top)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &now); err != nil {
		return err
	}
	if c, ok := was["customers"].(map[string]any); ok {
		n, _ := now["customers"].(map[string]any)
		for name := range c {
			if n[name] == nil {
				return fmt.Errorf("the migration would lose the customer %s — refusing (this is a bug, nothing was written)", name)
			}
		}
	}
	delete(was, "customers")
	delete(now, "customers")
	wc, _ := was["clients"].(map[string]any)
	nc, _ := now["clients"].(map[string]any)
	for name, v := range nc {
		m, _ := v.(map[string]any)
		o, _ := wc[name].(map[string]any)
		for _, k := range []string{"customer", "cloud_folder"} {
			if _, had := o[k]; !had {
				delete(m, k)
			}
		}
	}
	if !reflect.DeepEqual(was, now) {
		return fmt.Errorf("the migration would change existing data — refusing (this is a bug, nothing was written)")
	}
	return nil
}
