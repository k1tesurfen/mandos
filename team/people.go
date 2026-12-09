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
//	    access: all            # or a list of client ids
//
// Access refers to clients by id (names are renamable). `all` includes clients added
// later. Import never reads this section.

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
	Access []string // client ids (when not All)
	// Problem: why this entry can't be trusted as written (bad name, duplicate, unknown
	// access value) — `team keys apply` refuses to run while any person has one.
	Problem string
}

// Allows reports whether p may reach the client with this id.
func (p Person) Allows(id string) bool {
	if p.All {
		return true
	}
	for _, a := range p.Access {
		if a == id {
			return true
		}
	}
	return false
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
		for _, n := range a.Content {
			if n.Kind != yaml.ScalarNode || n.Value == "" {
				continue
			}
			if n.Value == "all" || n.Value == "All" {
				p.Problem = `access lists "all" as an item — write access: all`
				continue
			}
			p.Access = append(p.Access, n.Value)
		}
	default:
		p.Problem = fmt.Sprintf("access must be all or a list of client ids, got %q", a.Value)
	}
	return p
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

// PersonAccess replaces a person's access: all, or exactly these client ids.
func PersonAccess(path, name string, all bool, ids []string) error {
	return editPeople(path, func(pn *yaml.Node) error {
		m, err := personNode(pn, name)
		if err != nil {
			return err
		}
		if all {
			mapSet(m, "access", scalar("all"))
			return nil
		}
		ids = append([]string(nil), ids...)
		sort.Strings(ids)
		mapSet(m, "access", seq(ids))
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
