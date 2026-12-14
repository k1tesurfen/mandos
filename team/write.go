package team

// Writes to the team file — only through the admin commands (mandos team …). The file
// lives on Google Drive, which has no locking: every write re-reads the file, applies
// one change to the YAML node tree (comments survive), checks the file didn't change
// meanwhile, and replaces it atomically (temp file + rename).

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Keys a team entry may hold. Access only — tool settings never go here.
var allowedKeys = map[string]bool{"ssh": true, "mstudio": true, "port": true, "wp_root": true, "domain": true, "cloud_folder": true}

// AllowedKey reports whether key may be set on a team entry (the id can't be).
func AllowedKey(key string) bool { return allowedKeys[key] }

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// NewID returns a random (version 4) UUID, lowercase.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// edit applies fn to the clients mapping of the team file and writes it back safely.
func edit(path string, fn func(cn *yaml.Node) error) error {
	return editTop(path, func(top *yaml.Node) error { return fn(clientsNode(top)) })
}

// clientsNode is the clients mapping of the top-level node (created when missing).
func clientsNode(top *yaml.Node) *yaml.Node {
	cn := mapGet(top, "clients")
	if cn == nil || cn.Kind != yaml.MappingNode { // absent, or `clients:` with nothing under it
		cn = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(top, "clients", cn)
	}
	cn.Style &^= yaml.FlowStyle
	return cn
}

// editTop applies fn to the team file's top-level mapping and writes it back safely.
func editTop(path string, fn func(top *yaml.Node) error) error {
	return editDoc(path, func(doc *yaml.Node) error { return fn(doc.Content[0]) })
}

// editDoc is editTop on the whole document (its head comment included).
func editDoc(path string, fn func(doc *yaml.Node) error) error {
	before, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("team file not found at %s — is your Google Drive mounted?", path)
		}
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("parsing %s: %w", path, err)
	}
	if len(doc.Content) == 0 {
		doc.Kind = yaml.DocumentNode
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if err := fn(&doc); err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	now, err := os.Stat(path)
	if err != nil || !now.ModTime().Equal(before.ModTime()) || now.Size() != before.Size() {
		return fmt.Errorf("the team file changed while mandos was editing it (a colleague? Drive sync?) — nothing was written, try again")
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mandos.team.*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(withManagedHeader(buf.Bytes())); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp.Name(), before.Mode().Perm())
	return os.Rename(tmp.Name(), path)
}

// ManagedMarker heads every team file mandos has written: the file is changed only
// through mandos (CLI `mandos team …` or the app), never by hand — hand edits bypass
// the validation, the dry-run preview and the concurrency check.
const ManagedMarker = "Managed by mandos"

const managedHeader = "# " + ManagedMarker + " — change it ONLY with `mandos team …` or the mandos app\n" +
	"# (admins: Team-Datei, a client's page, Zugänge). Never edit this file by hand.\n#\n"

// withManagedHeader puts the marker on top of out unless it's already there.
func withManagedHeader(out []byte) []byte {
	if bytes.Contains(out, []byte(ManagedMarker)) {
		return out
	}
	return append([]byte(managedHeader), out...)
}

// AssignIDs gives every entry without an id a fresh one. Returns the names it changed.
func AssignIDs(path string) ([]string, error) {
	var changed []string
	err := edit(path, func(cn *yaml.Node) error {
		for i := 0; i+1 < len(cn.Content); i += 2 {
			m := cn.Content[i+1]
			if m.Kind != yaml.MappingNode {
				if m.Kind == yaml.ScalarNode && m.Value == "" { // `name:` with nothing under it
					m.Kind, m.Tag, m.Value = yaml.MappingNode, "!!map", ""
				} else {
					continue
				}
			}
			if str(m, "id") != "" {
				continue
			}
			m.Content = append([]*yaml.Node{scalar("id"), scalar(NewID())}, m.Content...)
			changed = append(changed, cn.Content[i].Value)
		}
		return nil
	})
	return changed, err
}

// Add creates an entry. id "" mints one. Returns the id.
func Add(path, name, id string, fields map[string]string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", fmt.Errorf("invalid client name %q (lowercase letters, digits, hyphens; not starting/ending with '-')", name)
	}
	if id == "" {
		id = NewID()
	}
	e := entryFrom(name, id, fields)
	if p := e.Problem(); p != "" {
		return "", fmt.Errorf("%s: %s", name, p)
	}
	err := edit(path, func(cn *yaml.Node) error {
		if mapGet(cn, name) != nil {
			return fmt.Errorf("the team file already has a client %q", name)
		}
		for i := 0; i+1 < len(cn.Content); i += 2 {
			if str(cn.Content[i+1], "id") == id {
				return fmt.Errorf("the team file already has this id (as %q)", cn.Content[i].Value)
			}
		}
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(m, "id", scalar(id))
		for _, k := range []string{"ssh", "mstudio", "port", "wp_root", "domain", "cloud_folder"} {
			if v := fields[k]; v != "" {
				mapSet(m, k, scalar(v))
			}
		}
		mapSet(cn, name, m)
		return nil
	})
	return id, err
}

// Set writes one field of an entry; the entry must stay importable.
func Set(path, name, key, value string) error {
	if !allowedKeys[key] {
		return fmt.Errorf("the team file holds access fields only (ssh, mstudio, port, wp_root, domain, cloud_folder), not %q", key)
	}
	return edit(path, func(cn *yaml.Node) error {
		m := mapGet(cn, name)
		if m == nil {
			return fmt.Errorf("the team file has no client %q", name)
		}
		mapSet(m, key, scalar(value))
		return check(name, m)
	})
}

// Modify changes several fields of an entry in ONE write, checked once at the end:
// either every change is saved or none. A value of "" removes the field. Setting one
// target switches the access type: --mstudio drops ssh and port, --ssh drops mstudio
// (and its port, unless a port is given too) — the id stays. dryRun computes the
// changes without writing. Returns the changes, sorted by key.
//
// Switching to mStudio also takes the client's id out of every person's access list in
// the same write (keys never go to mStudio — access there comes from each person's
// mStudio profile): that change comes last, as Change{Key: AccessDropped, From: the
// people's names, comma-separated}.
func Modify(path, name string, set map[string]string, dryRun bool) ([]Change, error) {
	for k := range set {
		if !allowedKeys[k] {
			return nil, fmt.Errorf("the team file holds access fields only (ssh, mstudio, port, wp_root, domain, cloud_folder), not %q", k)
		}
	}
	if set["ssh"] != "" && set["mstudio"] != "" {
		return nil, fmt.Errorf("give either an ssh or an mstudio target, not both")
	}
	want := map[string]string{}
	for k, v := range set {
		want[k] = v
	}
	var changes []Change
	err := editTop(path, func(top *yaml.Node) error {
		cn := clientsNode(top)
		m := mapGet(cn, name)
		if m == nil {
			return fmt.Errorf("the team file has no client %q", name)
		}
		oldKey := "" // switching the access type: the target key it replaces
		switch {
		case want["mstudio"] != "" && str(m, "ssh") != "":
			oldKey, want["ssh"] = "ssh", ""
			if _, given := set["port"]; !given {
				want["port"] = ""
			}
		case want["ssh"] != "" && str(m, "mstudio") != "":
			oldKey, want["mstudio"] = "mstudio", ""
		}
		keys := make([]string, 0, len(want))
		for k := range want {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if from := str(m, k); from != want[k] {
				changes = append(changes, Change{k, from, want[k]})
			}
		}
		if oldKey != "" { // the new target takes the old one's place (and drops its comment)
			for i := 0; i+1 < len(m.Content); i += 2 {
				if m.Content[i].Value == oldKey {
					newKey := map[string]string{"ssh": "mstudio", "mstudio": "ssh"}[oldKey]
					m.Content[i] = scalar(newKey)
					m.Content[i+1] = scalar(want[newKey])
					break
				}
			}
		}
		for _, c := range changes {
			if c.To == "" {
				mapDelete(m, c.Key)
			} else {
				mapSet(m, c.Key, scalar(c.To))
			}
		}
		if err := check(name, m); err != nil {
			return err
		}
		if oldKey == "ssh" {
			if who := dropAccess(top, str(m, "id")); len(who) > 0 {
				changes = append(changes, Change{AccessDropped, strings.Join(who, ", "), ""})
			}
		}
		if dryRun || len(changes) == 0 {
			return errNoWrite
		}
		return nil
	})
	if errors.Is(err, errNoWrite) {
		err = nil
	}
	return changes, err
}

// AccessDropped is the Change key of Modify for people who lost a client from their
// access list because it moved to mStudio.
const AccessDropped = "access_dropped"

// dropAccess removes id from every person's access LIST (access: all stays as it is)
// and returns the names of the people it was removed from.
func dropAccess(top *yaml.Node, id string) []string {
	pn := mapGet(top, "people")
	if id == "" || pn == nil || pn.Kind != yaml.MappingNode {
		return nil
	}
	var who []string
	for i := 0; i+1 < len(pn.Content); i += 2 {
		a := mapGet(pn.Content[i+1], "access")
		if a == nil || a.Kind != yaml.SequenceNode {
			continue
		}
		kept := a.Content[:0:0]
		for _, n := range a.Content {
			if n.Kind == yaml.ScalarNode && n.Value == id {
				continue
			}
			kept = append(kept, n)
		}
		if len(kept) != len(a.Content) {
			a.Content = kept
			who = append(who, pn.Content[i].Value)
		}
	}
	return who
}

// errNoWrite makes edit stop before writing (dry run, or nothing changed).
var errNoWrite = errors.New("no write")

// Unset removes one field of an entry; the entry must stay importable.
func Unset(path, name, key string) error {
	if key == "id" {
		return fmt.Errorf("the id of a client never changes")
	}
	return edit(path, func(cn *yaml.Node) error {
		m := mapGet(cn, name)
		if m == nil {
			return fmt.Errorf("the team file has no client %q", name)
		}
		mapDelete(m, key)
		return check(name, m)
	})
}

// Rename changes an entry's team name (the id — and every colleague's link — stays).
func Rename(path, old, new string) error {
	if !nameRe.MatchString(new) {
		return fmt.Errorf("invalid client name %q", new)
	}
	return edit(path, func(cn *yaml.Node) error {
		if mapGet(cn, new) != nil {
			return fmt.Errorf("the team file already has a client %q", new)
		}
		for i := 0; i+1 < len(cn.Content); i += 2 {
			if cn.Content[i].Value == old {
				cn.Content[i].Value = new
				return nil
			}
		}
		return fmt.Errorf("the team file has no client %q", old)
	})
}

// Remove deletes an entry. Colleagues' next import asks them whether to remove it too.
func Remove(path, name string) error {
	return edit(path, func(cn *yaml.Node) error {
		if !mapDelete(cn, name) {
			return fmt.Errorf("the team file has no client %q", name)
		}
		return nil
	})
}

func check(name string, m *yaml.Node) error {
	e := Entry{Name: name, ID: str(m, "id"), SSH: str(m, "ssh"), Mstudio: str(m, "mstudio"), Port: str(m, "port")}
	if p := e.Problem(); p != "" {
		return fmt.Errorf("%s would become unimportable: %s — nothing was written", name, p)
	}
	return nil
}

func entryFrom(name, id string, f map[string]string) Entry {
	return Entry{Name: name, ID: id, SSH: f["ssh"], Mstudio: f["mstudio"], Port: f["port"], WPRoot: f["wp_root"], Domain: f["domain"], CloudFolder: f["cloud_folder"]}
}

func mapSet(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content, scalar(key), val)
}

func mapDelete(m *yaml.Node, key string) bool {
	for i := 0; m != nil && i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return true
		}
	}
	return false
}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
