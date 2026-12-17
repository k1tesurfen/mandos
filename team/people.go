package team

// People: who may reach which agenturserver account with which public key — the
// `people:` section of the team file, managed by admins (mandos team person …) and put
// onto the servers by `mandos team keys apply`. Keys get in ONLY by an admin pasting
// them; nothing here is read from colleagues' machines.
//
//	people:
//	  anna:
//	    keys:
//	      - ssh-ed25519 AAAA… anna@mac
//	    access: all            # or a list of client (server) ids
//	  carla:
//	    access:                # written only when a customer is selected
//	      customers: [7c1e…]   # every server of these customers, also future ones
//	      servers: [91bc…]
//
// Access refers to clients and customers by id (names are renamable). `all` includes
// clients added later. The mapping form is deliberate: mandos before 0.6 reports it as a
// problem and refuses `team keys apply` — a customer id in the plain list would look like
// an unknown server to it, and it would REMOVE that person's keys. Import never reads
// this section.

import (
	"fmt"
	"os"
	"sort"

	"gopkg.in/yaml.v3"

	"mandos/access"
)

// Person is one entry of the people section.
type Person struct {
	Name   string
	Keys   []string // public keys, one line each, as pasted (validated on write)
	All    bool     // access to every agenturserver client, including future ones
	Access []string // client (server) ids (when not All)
	// Customers: customer ids (when not All) — all their servers, including future ones.
	Customers []string
	// Problem: why this entry can't be trusted as written (bad name, duplicate, unknown
	// access value) — `team keys apply` refuses to run while any person has one.
	Problem string
}

// Allows reports whether p may reach this server.
func (p Person) Allows(e Entry) bool {
	return p.All || contains(p.Access, e.ID) || (e.Customer != "" && contains(p.Customers, e.Customer))
}

// LoadPeople reads the people section (empty when there is none).
func LoadPeople(path string) ([]Person, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("team file not found at %s — is your Google Drive mounted?", path)
		}
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	pn := mapGet(doc.Content[0], "people")
	if pn == nil || pn.Kind != yaml.MappingNode {
		return nil, nil
	}
	var out []Person
	seen := map[string]bool{}
	for i := 0; i+1 < len(pn.Content); i += 2 {
		p := personFrom(pn.Content[i].Value, pn.Content[i+1])
		switch {
		case !access.ValidPerson(p.Name):
			p.Problem = fmt.Sprintf("invalid name %q (lowercase letters, digits, hyphens)", p.Name)
		case seen[p.Name]:
			p.Problem = "listed twice"
		}
		seen[p.Name] = true
		out = append(out, p)
	}
	return out, nil
}

func personFrom(name string, m *yaml.Node) Person {
	p := Person{Name: name}
	if k := mapGet(m, "keys"); k != nil && k.Kind == yaml.SequenceNode {
		for _, n := range k.Content {
			if n.Kind == yaml.ScalarNode && n.Value != "" {
				p.Keys = append(p.Keys, n.Value)
			}
		}
	}
	switch a := mapGet(m, "access"); {
	case a == nil, a.Kind == yaml.ScalarNode && a.Value == "": // no access
	case a.Kind == yaml.ScalarNode && a.Value == "all":
		p.All = true
	case a.Kind == yaml.SequenceNode:
		p.Access = p.accessList(a)
	case a.Kind == yaml.MappingNode:
		eachPair(a, func(key string, v *yaml.Node) {
			switch {
			case key != "customers" && key != "servers":
				p.Problem = fmt.Sprintf("access has an unknown part %q (customers or servers)", key)
			case v.Kind == yaml.ScalarNode && v.Value == "": // nothing under it
			case v.Kind != yaml.SequenceNode:
				p.Problem = fmt.Sprintf("access: %s must be a list of ids", key)
			case key == "customers":
				p.Customers = p.accessList(v)
			default:
				p.Access = p.accessList(v)
			}
		})
	default:
		p.Problem = fmt.Sprintf("access must be all or a list of client ids, got %q", a.Value)
	}
	return p
}

func (p *Person) accessList(a *yaml.Node) []string {
	var out []string
	for _, n := range a.Content {
		if n.Kind != yaml.ScalarNode || n.Value == "" {
			continue
		}
		if n.Value == "all" || n.Value == "All" {
			p.Problem = `access lists "all" as an item — write access: all`
			continue
		}
		out = append(out, n.Value)
	}
	return out
}

// setAccess writes a person's access in its simplest form: all, the plain list of server
// ids, or — only when a customer is selected — the mapping.
func setAccess(m *yaml.Node, p Person) {
	switch {
	case p.All:
		mapSet(m, "access", scalar("all"))
	case len(p.Customers) == 0:
		mapSet(m, "access", seq(p.Access))
	default:
		a := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(a, "customers", seq(p.Customers))
		if len(p.Access) > 0 {
			mapSet(a, "servers", seq(p.Access))
		}
		mapSet(m, "access", a)
	}
}

// editAccess applies fn to everyone's access lists (access: all and entries mandos can't
// read stay as they are) and returns the names of the people fn changed.
func editAccess(top *yaml.Node, fn func(p *Person) bool) []string {
	var who []string
	eachPair(mapGet(top, "people"), func(name string, m *yaml.Node) {
		p := personFrom(name, m)
		if p.All || p.Problem != "" || !fn(&p) {
			return
		}
		setAccess(m, p)
		who = append(who, name)
	})
	return who
}

// editPeople applies fn to the people mapping (created when missing).
func editPeople(path string, fn func(pn *yaml.Node) error) error {
	return editTop(path, func(top *yaml.Node) error {
		pn := mapGet(top, "people")
		if pn == nil || pn.Kind != yaml.MappingNode {
			pn = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mapSet(top, "people", pn)
		}
		pn.Style &^= yaml.FlowStyle
		return fn(pn)
	})
}

func personNode(pn *yaml.Node, name string) (*yaml.Node, error) {
	m := mapGet(pn, name)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("the team file has no person %q", name)
	}
	return m, nil
}

func seq(vals []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, v := range vals {
		n.Content = append(n.Content, scalar(v))
	}
	return n
}

// PersonAdd adds a person with one public key and no access yet.
func PersonAdd(path, name, key string) (access.Key, error) {
	if !access.ValidPerson(name) {
		return access.Key{}, fmt.Errorf("invalid name %q (lowercase letters, digits, hyphens — e.g. anna or anna-m)", name)
	}
	k, err := access.ParseKey(key)
	if err != nil {
		return k, err
	}
	err = editPeople(path, func(pn *yaml.Node) error {
		if mapGet(pn, name) != nil {
			return fmt.Errorf("the team file already has a person %q", name)
		}
		if owner := keyOwner(pn, k.Blob); owner != "" {
			return fmt.Errorf("this key already belongs to %s", owner)
		}
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(m, "keys", seq([]string{k.String()}))
		mapSet(m, "access", seq(nil))
		mapSet(pn, name, m)
		return nil
	})
	return k, err
}

// PersonAddKey adds another public key to a person (a second Mac).
func PersonAddKey(path, name, key string) (access.Key, error) {
	k, err := access.ParseKey(key)
	if err != nil {
		return k, err
	}
	err = editPeople(path, func(pn *yaml.Node) error {
		m, err := personNode(pn, name)
		if err != nil {
			return err
		}
		if owner := keyOwner(pn, k.Blob); owner != "" {
			return fmt.Errorf("this key already belongs to %s", owner)
		}
		p := personFrom(name, m)
		mapSet(m, "keys", seq(append(p.Keys, k.String())))
		return nil
	})
	return k, err
}

// PersonRemoveKey removes a person's key by its fingerprint (SHA256:…).
func PersonRemoveKey(path, name, fingerprint string) error {
	return editPeople(path, func(pn *yaml.Node) error {
		m, err := personNode(pn, name)
		if err != nil {
			return err
		}
		p := personFrom(name, m)
		var keep []string
		for _, s := range p.Keys {
			if k, err := access.ParseKey(s); err == nil && k.Fingerprint() == fingerprint {
				continue
			}
			keep = append(keep, s)
		}
		if len(keep) == len(p.Keys) {
			return fmt.Errorf("%s has no key %s", name, fingerprint)
		}
		mapSet(m, "keys", seq(keep))
		return nil
	})
}

// PersonAccess replaces a person's access: all, or exactly these servers and customers
// (ids).
func PersonAccess(path, name string, all bool, ids, customers []string) error {
	return editPeople(path, func(pn *yaml.Node) error {
		m, err := personNode(pn, name)
		if err != nil {
			return err
		}
		p := Person{All: all, Access: append([]string(nil), ids...), Customers: append([]string(nil), customers...)}
		sort.Strings(p.Access)
		sort.Strings(p.Customers)
		setAccess(m, p)
		return nil
	})
}

// PersonRemove deletes a person. The next `team keys apply` removes their keys.
func PersonRemove(path, name string) error {
	return editPeople(path, func(pn *yaml.Node) error {
		if !mapDelete(pn, name) {
			return fmt.Errorf("the team file has no person %q", name)
		}
		return nil
	})
}

// keyOwner returns who already has this key blob ("" if nobody).
func keyOwner(pn *yaml.Node, blob string) string {
	for i := 0; i+1 < len(pn.Content); i += 2 {
		for _, s := range personFrom(pn.Content[i].Value, pn.Content[i+1]).Keys {
			if k, err := access.ParseKey(s); err == nil && k.Blob == blob {
				return pn.Content[i].Value
			}
		}
	}
	return ""
}
