package client

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"

	"gopkg.in/yaml.v3"

	"mandos/config"
)

// Origins of a client entry.
const (
	OriginTeam  = "team"  // imported from (and linked by id to) the team file
	OriginLocal = "local" // created on this machine (the default when absent)
)

var idRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidID reports whether s is a lowercase UUID.
func ValidID(s string) bool { return idRe.MatchString(s) }

// NewID returns a random (version 4) UUID, lowercase.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand never fails on macOS
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// fillIDs gives every client in the mapping that lacks one a fresh id, placed first in
// its entry. Reports whether anything changed.
func fillIDs(cn *yaml.Node) bool {
	changed := false
	for i := 0; cn != nil && i+1 < len(cn.Content); i += 2 {
		cm := cn.Content[i+1]
		if cm.Kind != yaml.MappingNode || scalarOf(cm, "id") != "" {
			continue
		}
		cm.Content = append([]*yaml.Node{scalar("id"), scalar(NewID())}, cm.Content...)
		changed = true
	}
	return changed
}

// EnsureIDs mints ids for clients that have none (registries from before 0.4.0) and
// writes the file when it did. A missing registry is left alone.
func EnsureIDs() error {
	f, err := config.ClientFileRead()
	if err != nil {
		return err
	}
	doc, cn, err := clientsMapping(f, false)
	if err != nil || cn == nil || !fillIDs(cn) {
		return err
	}
	return writeDoc(f, doc)
}

// IDName is one id/name pair.
type IDName struct{ ID, Name string }

// ListIDs returns every client's id and name, in registry order (minting missing ids).
func ListIDs() ([]IDName, error) {
	if err := EnsureIDs(); err != nil {
		return nil, err
	}
	all, err := All()
	if err != nil {
		return nil, err
	}
	out := make([]IDName, 0, len(all))
	for _, c := range all {
		out = append(out, IDName{c.ID, c.Name})
	}
	return out, nil
}

// NameOf returns the local name of the client with this id ("" when none has it).
func NameOf(id string) (string, error) {
	all, err := ListIDs()
	if err != nil {
		return "", err
	}
	for _, p := range all {
		if p.ID == id {
			return p.Name, nil
		}
	}
	return "", nil
}

// Rename gives a client a new local name; its id (and every field and comment) stays.
func Rename(old, new string) error {
	if !ValidName(new) {
		return fmt.Errorf("invalid client name %q (lowercase letters, digits, hyphens; not starting/ending with '-')", new)
	}
	if why, err := NameConflict(new, old); err != nil {
		return err
	} else if why != "" {
		return errors.New(why + " — choose another name")
	}
	f, err := config.ClientFileWrite()
	if err != nil {
		return err
	}
	doc, cn, err := clientsMapping(f, false)
	if err != nil {
		return err
	}
	if mapGet(cn, new) != nil {
		return fmt.Errorf("client %q already exists", new)
	}
	for i := 0; cn != nil && i+1 < len(cn.Content); i += 2 {
		if cn.Content[i].Value == old {
			cn.Content[i].Value = new
			fillIDs(cn)
			return writeDoc(f, doc)
		}
	}
	return fmt.Errorf("client %q not found", old)
}

// Ignored returns the team ids this user removed locally (tombstones).
func Ignored() ([]string, error) {
	f, err := config.ClientFileRead()
	if err != nil {
		return nil, err
	}
	doc, err := loadDoc(f)
	if err != nil {
		return nil, err
	}
	top := topMapping(doc, false)
	var out []string
	if seq := mapGet(top, "ignored_team_ids"); seq != nil {
		for _, n := range seq.Content {
			out = append(out, n.Value)
		}
	}
	return out, nil
}

// Unignore removes ids from the tombstone list.
func Unignore(ids ...string) error {
	f, err := config.ClientFileWrite()
	if err != nil {
		return err
	}
	doc, err := loadDoc(f)
	if err != nil {
		return err
	}
	seq := mapGet(topMapping(doc, false), "ignored_team_ids")
	if seq == nil {
		return nil
	}
	drop := map[string]bool{}
	for _, id := range ids {
		drop[id] = true
	}
	kept := seq.Content[:0]
	for _, n := range seq.Content {
		if !drop[n.Value] {
			kept = append(kept, n)
		}
	}
	seq.Content = kept
	return writeDoc(f, doc)
}

// addIgnored appends id to the top-level `ignored_team_ids:` list (once).
func addIgnored(top *yaml.Node, id string) {
	seq := mapGet(top, "ignored_team_ids")
	if seq == nil {
		seq = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		mapSet(top, "ignored_team_ids", seq)
	}
	for _, n := range seq.Content {
		if n.Value == id {
			return
		}
	}
	seq.Style &^= yaml.FlowStyle
	seq.Content = append(seq.Content, scalar(id))
}

// scalarOf returns the scalar value of key in a mapping ("" if absent/not scalar).
func scalarOf(m *yaml.Node, key string) string {
	v := mapGet(m, key)
	if v == nil || v.Kind != yaml.ScalarNode {
		return ""
	}
	return v.Value
}

// teamFields are the access fields a team entry can set (and an import overwrites).
var teamFields = map[string]bool{"ssh": true, "port": true, "wp_root": true, "domain": true, "cloud_folder": true}

// IsTeamField reports whether key is an access field the team file can set.
func IsTeamField(key string) bool { return teamFields[key] }

// ApplyTeam links client name to team id: creates it if needed, sets id (replacing a
// local one — used when the user links an existing client), origin: team and the given
// access fields, in one comment-preserving write. Fields not given stay untouched;
// port "" removes the local port (it goes with the team's target). teamName and customer
// are stored along with it (see customers.go).
func ApplyTeam(name, id string, fields map[string]string, teamName, customer string) error {
	if !ValidName(name) {
		return fmt.Errorf("invalid client name %q", name)
	}
	if !ValidID(id) {
		return fmt.Errorf("invalid id %q", id)
	}
	f, err := config.ClientFileWrite()
	if err != nil {
		return err
	}
	doc, cn, err := clientsMapping(f, true)
	if err != nil {
		return err
	}
	cm := mapGet(cn, name)
	if cm == nil {
		cn.Style &^= yaml.FlowStyle
		cm = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(cn, name, cm)
	}
	if mapGet(cm, "id") == nil {
		cm.Content = append([]*yaml.Node{scalar("id"), scalar(id)}, cm.Content...)
	} else {
		mapSet(cm, "id", scalar(id))
	}
	mapSet(cm, "origin", scalar(OriginTeam))
	setOrDelete(cm, "team_name", teamName)
	setOrDelete(cm, "customer", customer)
	for _, k := range []string{"ssh", "port", "wp_root", "domain", "cloud_folder"} {
		v, ok := fields[k]
		switch {
		case ok && v != "":
			mapSet(cm, k, scalar(v))
		case ok && k == "port": // port: "" = the team's target has no port → drop a local one
			mapDelete(cm, k)
		}
	}
	fillIDs(cn)
	return writeDoc(f, doc)
}

// Delete removes a client without leaving a tombstone (for clients the team dropped).
func Delete(name string) error {
	f, err := config.ClientFileWrite()
	if err != nil {
		return err
	}
	doc, cn, err := clientsMapping(f, false)
	if err != nil {
		return err
	}
	if !mapDelete(cn, name) {
		return fmt.Errorf("client %q not found", name)
	}
	return writeDoc(f, doc)
}
