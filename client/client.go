// Package client is the ACCESS registry: read/list/get + comment-preserving
// add/edit/remove on the local `clients:` map (config.ClientsPath). Writes edit the
// YAML via the node API — like `yq -i` — so human comments survive edits.
//
// Every client has an immutable `id` (UUID). Names are local and renamable; the id is
// what links a client to the team file (`origin: team`) and what tools key their own
// data by.
package client

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"mandos/config"
)

// Client is the typed view of one entry in the `clients:` map. mandos is the
// keyholder, so only ACCESS fields are typed: how to reach the server (ssh, plus port
// when it isn't 22), where the site lives on it (wp_root — absent for a client that
// isn't a WordPress site), and where the client lives on the Drive (cloud_folder,
// domain). Tool settings don't belong in this registry; any other key that is present
// anyway is preserved untouched in Extra, so a round-trip never drops data.
type Client struct {
	Name        string         `yaml:"-"`
	ID          string         `yaml:"id,omitempty"`
	Origin      string         `yaml:"origin,omitempty"`    // "team" = linked to the team file by id
	TeamName    string         `yaml:"team_name,omitempty"` // the last team name seen (differs from Name = renamed here)
	Customer    string         `yaml:"customer,omitempty"`  // the customer's id (see customers.go)
	SSH         string         `yaml:"ssh,omitempty"`
	Port        string         `yaml:"port,omitempty"`    // only when not 22
	WPRoot      string         `yaml:"wp_root,omitempty"` // empty = not a WordPress client
	CloudFolder string         `yaml:"cloud_folder,omitempty"`
	Domain      string         `yaml:"domain,omitempty"`
	Extra       map[string]any `yaml:",inline"`
}

// nameRe: a DNS label — lowercase letters, digits and hyphens, not starting or ending
// with a hyphen. Tools use the client name in hostnames and container names (wpsite's
// _valid_site_name applies the same rule), so it must be strict.
var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// ValidName reports whether name is a DNS-label-safe client name.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// List returns client names in the order they appear in the file.
func List() ([]string, error) {
	f, err := config.ClientFileRead()
	if err != nil {
		return nil, err
	}
	_, cn, err := clientsMapping(f, false)
	if err != nil {
		return nil, err
	}
	names := []string{}
	if cn == nil {
		return names, nil
	}
	for i := 0; i+1 < len(cn.Content); i += 2 {
		names = append(names, cn.Content[i].Value)
	}
	return names, nil
}

// Has reports whether a client with this name exists.
func Has(name string) (bool, error) {
	names, err := List()
	if err != nil {
		return false, err
	}
	for _, n := range names {
		if n == name {
			return true, nil
		}
	}
	return false, nil
}

// Get returns the typed client, or an error if it doesn't exist.
func Get(name string) (*Client, error) {
	f, err := config.ClientFileRead()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(f)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("client %q not found", name)
		}
		return nil, err
	}
	var reg struct {
		Clients map[string]Client `yaml:"clients"`
	}
	if err := yaml.Unmarshal(b, &reg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", f, err)
	}
	c, ok := reg.Clients[name]
	if !ok {
		return nil, fmt.Errorf("client %q not found", name)
	}
	c.Name = name
	return &c, nil
}

// All returns every client, typed, in the order they appear in the file.
func All() ([]Client, error) {
	names, err := List()
	if err != nil || len(names) == 0 {
		return []Client{}, err
	}
	f, err := config.ClientFileRead()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, err
	}
	var reg struct {
		Clients map[string]Client `yaml:"clients"`
	}
	if err := yaml.Unmarshal(b, &reg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", f, err)
	}
	out := make([]Client, 0, len(names))
	for _, n := range names {
		c := reg.Clients[n]
		c.Name = n
		out = append(out, c)
	}
	return out, nil
}

// Find returns the clients whose name, team name, customer, domain, cloud_folder or ssh
// target contains text — case-insensitive, and forgiving about how a domain is written
// ("https://www.Muster-GmbH.de/kontakt" looks for "muster-gmbh.de"). Exact hits (the
// name, or the domain / folder itself) come first, then registry order.
func Find(text string) ([]Client, error) {
	needle := normHost(text)
	if needle == "" {
		return nil, fmt.Errorf("nothing to search for")
	}
	all, err := All()
	if err != nil {
		return nil, err
	}
	customers, err := Customers()
	if err != nil {
		return nil, err
	}
	byID := map[string]Customer{}
	for _, c := range customers {
		byID[c.ID] = c
	}
	var exact, partial []Client
	for _, c := range all {
		cu := byID[c.Customer]
		fields := []string{strings.ToLower(c.SSH), strings.ToLower(c.Name), strings.ToLower(c.TeamName), normHost(c.Domain), normHost(c.CloudFolder),
			strings.ToLower(cu.TeamName), strings.ToLower(cu.Name)}
		hit, isExact := false, false
		for i, f := range fields {
			if f == "" || !strings.Contains(f, needle) {
				continue
			}
			hit = true
			if f == needle && i > 0 { // names/domain/folder; an ssh target is never "the" answer
				isExact = true
			}
		}
		switch {
		case isExact:
			exact = append(exact, c)
		case hit:
			partial = append(partial, c)
		}
	}
	return append(exact, partial...), nil
}

// normHost lower-cases s and strips what people paste around a domain: a scheme, a
// leading "www.", a path/query, surrounding space and a trailing dot.
func normHost(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimPrefix(s, "www.")
	return strings.TrimSuffix(s, ".")
}

// GetMap returns one client as a generic map (for JSON output / arbitrary fields).
func GetMap(name string) (map[string]any, error) {
	f, err := config.ClientFileRead()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(f)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("client %q not found", name)
		}
		return nil, err
	}
	var reg struct {
		Clients map[string]map[string]any `yaml:"clients"`
	}
	if err := yaml.Unmarshal(b, &reg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", f, err)
	}
	c, ok := reg.Clients[name]
	if !ok {
		return nil, fmt.Errorf("client %q not found", name)
	}
	return c, nil
}

// GetField reads one scalar field of a client ("" if the field is absent). Asking for
// the id of a client from before 0.4.0 mints it first.
func GetField(name, key string) (string, error) {
	if key == "id" {
		if err := EnsureIDs(); err != nil {
			return "", err
		}
	}
	f, err := config.ClientFileRead()
	if err != nil {
		return "", err
	}
	_, cn, err := clientsMapping(f, false)
	if err != nil {
		return "", err
	}
	cm := mapGet(cn, name)
	if cm == nil {
		return "", fmt.Errorf("client %q not found", name)
	}
	v := mapGet(cm, key)
	if v == nil {
		return "", nil
	}
	if v.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("field %q of %q is not a scalar", key, name)
	}
	return v.Value, nil
}

// Set writes one scalar field, creating the client (with a fresh id) if needed.
// Comment-preserving. The id is immutable and `origin` only takes team|local.
func Set(name, key, value string) error {
	switch {
	case key == "id":
		return fmt.Errorf("the id of a client never changes (rename it instead: mandos client rename)")
	case key == "origin" && value != OriginTeam && value != OriginLocal:
		return fmt.Errorf("origin is %q or %q", OriginTeam, OriginLocal)
	}
	return set(name, key, value)
}

// set is Set without the guards (import writes ids and origins).
func set(name, key, value string) error {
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
		// A fresh file often says `clients: {}` (flow style); the new entry would inherit
		// that and land on one line. Registries are block style — switch it back.
		cn.Style &^= yaml.FlowStyle
		cm = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(cn, name, cm)
	}
	mapSet(cm, key, scalar(value))
	fillIDs(cn)
	return writeDoc(f, doc)
}

// Unset removes one field from a client (no-op if absent). Comment-preserving.
func Unset(name, key string) error {
	if key == "id" {
		return fmt.Errorf("the id of a client never changes")
	}
	f, err := config.ClientFileWrite()
	if err != nil {
		return err
	}
	doc, cn, err := clientsMapping(f, false)
	if err != nil {
		return err
	}
	cm := mapGet(cn, name)
	if cm == nil {
		return nil
	}
	mapDelete(cm, key)
	fillIDs(cn)
	return writeDoc(f, doc)
}

// Remove deletes a client entirely. Comment-preserving. A team-linked client leaves a
// tombstone (its id in `ignored_team_ids:`) so the next import doesn't bring it back.
func Remove(name string) error {
	f, err := config.ClientFileWrite()
	if err != nil {
		return err
	}
	doc, cn, err := clientsMapping(f, false)
	if err != nil {
		return err
	}
	cm := mapGet(cn, name)
	if cm == nil {
		return fmt.Errorf("client %q not found", name)
	}
	if scalarOf(cm, "origin") == OriginTeam && scalarOf(cm, "id") != "" {
		addIgnored(topMapping(doc, true), scalarOf(cm, "id"))
	}
	mapDelete(cn, name)
	return writeDoc(f, doc)
}

// ---------------------------------------------------------------------------
// YAML node helpers — surgical edits that preserve surrounding comments.
// ---------------------------------------------------------------------------

// clientsMapping loads a file and returns its document node plus the `clients:`
// mapping node. With create=true it materialises an empty document / clients map as
// needed; with create=false a missing file or missing clients key yields a nil node.
func clientsMapping(path string, create bool) (*yaml.Node, *yaml.Node, error) {
	doc, err := loadDoc(path)
	if err != nil {
		return nil, nil, err
	}
	top := topMapping(doc, create)
	if top == nil {
		return doc, nil, nil
	}
	cn := mapGet(top, "clients")
	if cn != nil && cn.Kind != yaml.MappingNode { // `clients:` with nothing under it
		if !create {
			return doc, nil, nil
		}
		cn = nil
	}
	if cn == nil {
		if !create {
			return doc, nil, nil
		}
		cn = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(top, "clients", cn)
	}
	return doc, cn, nil
}

func loadDoc(path string) (*yaml.Node, error) {
	var doc yaml.Node
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &doc, nil // empty document
		}
		return nil, err
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &doc, nil
}

// topMapping returns the document's root mapping node, creating an empty one when the
// document is empty and create is set.
func topMapping(doc *yaml.Node, create bool) *yaml.Node {
	if len(doc.Content) == 0 {
		if !create {
			return nil
		}
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		doc.Kind = yaml.DocumentNode
		doc.Content = []*yaml.Node{m}
		return m
	}
	return doc.Content[0]
}

// mapGet returns the value node for key in a mapping node, or nil.
func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// mapSet sets key=val in a mapping, replacing an existing value or appending a new
// key/value pair (which keeps existing entries and their comments intact).
func mapSet(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content, scalar(key), val)
}

// mapDelete removes key (and its value) from a mapping. Returns whether it existed.
func mapDelete(m *yaml.Node, key string) bool {
	if m == nil {
		return false
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return true
		}
	}
	return false
}

func scalar(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func writeDoc(path string, doc *yaml.Node) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	// Atomic (temp file + rename): mandos now also writes in the background (team
	// sync before reads), and tools like wpsite read in parallel — a reader must
	// never see a half-written registry.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".clients.*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
