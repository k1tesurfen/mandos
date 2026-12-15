// Package access is the pure core of key management (`mandos team keys …`): it parses
// public keys and computes a server's new authorized_keys from what is there now and
// what the team file says should be there. No I/O — the command reads and writes the
// file over SSH.
//
// Rules (the whole safety story lives here, and in its tests):
//   - mandos owns ONLY lines it wrote: a plain key line whose comment is
//     "mandos:<person>". Only such lines are ever removed.
//   - Every other line is kept byte for byte. A plain line holding a key mandos is
//     supposed to place is adopted (its comment becomes the marker), so the key can be
//     revoked later; a line with options (from=, command=, …) is never rewritten.
//   - Protected keys (the admin's own) are never removed, even if marked.
package access

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"regexp"
	"strings"
)

// Marker is the comment prefix of lines mandos manages: "mandos:<person>".
const Marker = "mandos:"

var keyTypes = map[string]bool{
	"ssh-ed25519": true, "ssh-rsa": true,
	"ecdsa-sha2-nistp256": true, "ecdsa-sha2-nistp384": true, "ecdsa-sha2-nistp521": true,
	"sk-ssh-ed25519@openssh.com": true, "sk-ecdsa-sha2-nistp256@openssh.com": true,
}

// Key is one public key.
type Key struct {
	Type    string
	Blob    string // the base64 part — the key's identity
	Comment string
}

// Fingerprint is the key's SHA256 fingerprint, as `ssh-keygen -l` prints it.
func (k Key) Fingerprint() string {
	raw, _ := base64.StdEncoding.DecodeString(k.Blob)
	sum := sha256.Sum256(raw)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// String is the key as one authorized_keys line (no options).
func (k Key) String() string {
	if k.Comment == "" {
		return k.Type + " " + k.Blob
	}
	return k.Type + " " + k.Blob + " " + k.Comment
}

// ParseKey reads one public key as people paste it (`ssh-ed25519 AAAA… name@mac`).
// It rejects private keys, options and anything whose base64 doesn't hold a key of the
// type it claims — a typo or a truncated paste can't reach a server.
func ParseKey(s string) (Key, error) {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", " "))
	if strings.Contains(s, "PRIVATE KEY") {
		return Key{}, fmt.Errorf("that is a PRIVATE key — never send or paste it; the public key is the .pub file")
	}
	f := strings.Fields(s)
	if len(f) < 2 {
		return Key{}, fmt.Errorf("not a public key (expected: ssh-ed25519 AAAA… comment)")
	}
	if !keyTypes[f[0]] {
		return Key{}, fmt.Errorf("unknown key type %q (expected e.g. ssh-ed25519 or ssh-rsa)", f[0])
	}
	raw, err := base64.StdEncoding.DecodeString(f[1])
	if err != nil {
		return Key{}, fmt.Errorf("the key data is damaged (incomplete copy?)")
	}
	if t, ok := blobType(raw); !ok || t != f[0] {
		return Key{}, fmt.Errorf("the key data doesn't match its type %s (incomplete copy?)", f[0])
	}
	return Key{Type: f[0], Blob: f[1], Comment: strings.Join(f[2:], " ")}, nil
}

// wireFields: how many length-prefixed strings a complete key blob of each type holds.
var wireFields = map[string]int{
	"ssh-ed25519": 2, "ssh-rsa": 3,
	"ecdsa-sha2-nistp256": 3, "ecdsa-sha2-nistp384": 3, "ecdsa-sha2-nistp521": 3,
	"sk-ssh-ed25519@openssh.com": 3, "sk-ecdsa-sha2-nistp256@openssh.com": 4,
}

// blobType reads a key blob (SSH wire format: length-prefixed strings) and returns its
// type — only if the blob is complete: exactly the strings its type needs, nothing
// missing or left over (a truncated paste fails here).
func blobType(raw []byte) (string, bool) {
	var parts [][]byte
	for len(raw) > 0 {
		if len(raw) < 4 {
			return "", false
		}
		n := binary.BigEndian.Uint32(raw[:4])
		if int64(n) > int64(len(raw)-4) {
			return "", false
		}
		parts = append(parts, raw[4:4+n])
		raw = raw[4+n:]
	}
	if len(parts) == 0 {
		return "", false
	}
	t := string(parts[0])
	if want, ok := wireFields[t]; !ok || len(parts) != want {
		return "", false
	}
	if t == "ssh-ed25519" && len(parts[1]) != 32 {
		return "", false
	}
	return t, true
}

var personRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// ValidPerson: person names are lowercase like client names (they end up in the marker).
func ValidPerson(name string) bool { return personRe.MatchString(name) }

// Want is one key that belongs on a server, for a person.
type Want struct {
	Person string
	Key    Key
}

// Item is one key in a sync report.
type Item struct {
	Person      string `json:"person,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	Comment     string `json:"comment,omitempty"`
	Options     bool   `json:"options,omitempty"` // the line carries options (never rewritten)
}

// Result is what Sync decided for one authorized_keys file.
type Result struct {
	Content   string `json:"-"`
	Add       []Item `json:"add,omitempty"`       // missing — appended, marked
	Adopt     []Item `json:"adopt,omitempty"`     // already there unmarked — marker added
	Remove    []Item `json:"remove,omitempty"`    // marked, but no longer allowed
	Keep      []Item `json:"keep,omitempty"`      // marked and allowed
	Protected []Item `json:"protected,omitempty"` // would be removed, but it's the admin's own key
	Unknown   []Item `json:"unknown,omitempty"`   // not mandos's — shown, never touched
}

// Changed reports whether the file content changes.
func (r Result) Changed() bool { return len(r.Add)+len(r.Adopt)+len(r.Remove) > 0 }

// line is one parsed authorized_keys line.
type line struct {
	raw     string
	key     Key
	isKey   bool
	options bool
}

// parseLine follows sshd's authorized_keys grammar: either "<type> <base64> [comment]",
// or "<options> <type> <base64> [comment]" where options run up to the first space
// that is NOT inside double quotes (command="a b" is one option). A key type word inside
// an option's quotes is never mistaken for the key.
func parseLine(raw string) line {
	t := strings.TrimSpace(raw)
	if t == "" || strings.HasPrefix(t, "#") {
		return line{raw: raw}
	}
	rest, options := t, false
	if first := strings.Fields(t)[0]; !keyTypes[first] {
		end, inQuote := -1, false
		for i := 0; i < len(t); i++ {
			switch c := t[i]; {
			case c == '\\' && inQuote && i+1 < len(t):
				i++ // escaped character inside quotes
			case c == '"':
				inQuote = !inQuote
			case (c == ' ' || c == '\t') && !inQuote:
				end = i
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			return line{raw: raw} // only options, no key: unparseable, kept verbatim
		}
		rest, options = strings.TrimSpace(t[end:]), true
	}
	f := strings.Fields(rest)
	if len(f) < 2 || !keyTypes[f[0]] {
		return line{raw: raw}
	}
	if _, err := base64.StdEncoding.DecodeString(f[1]); err != nil {
		return line{raw: raw}
	}
	return line{raw: raw, isKey: true, options: options, key: Key{Type: f[0], Blob: f[1], Comment: strings.Join(f[2:], " ")}}
}

// managedBy returns the person of a line mandos wrote: no options and a comment that is
// EXACTLY "mandos:<valid name>" — anything else ("" here) is never removed by mandos.
func (l line) managedBy() string {
	if !l.isKey || l.options || !strings.HasPrefix(l.key.Comment, Marker) {
		return ""
	}
	if p := strings.TrimPrefix(l.key.Comment, Marker); ValidPerson(p) {
		return p
	}
	return ""
}

func item(person string, l line) Item {
	return Item{Person: person, Fingerprint: l.key.Fingerprint(), Type: l.key.Type, Comment: l.key.Comment, Options: l.options}
}

// Sync computes the new authorized_keys. current is the file as it is ("" if missing);
// want the keys that belong there (one entry per person and key); protected the blobs
// that must never be removed (the admin's own keys).
func Sync(current string, want []Want, protected map[string]bool) Result {
	var r Result
	wantBy := map[string]Want{} // blob → first person who wants it
	wanted := map[string]bool{} // person + "\x00" + blob
	for _, w := range want {
		if _, ok := wantBy[w.Key.Blob]; !ok {
			wantBy[w.Key.Blob] = w
		}
		wanted[w.Person+"\x00"+w.Key.Blob] = true
	}
	present := map[string]bool{} // blobs on the server after this sync
	var out []string
	lines := strings.Split(strings.TrimSuffix(current, "\n"), "\n")
	if current == "" {
		lines = nil
	}
	for _, raw := range lines {
		l := parseLine(raw)
		if !l.isKey {
			// Unparseable, but it may hold a wanted key (some option form we don't
			// know): then the key counts as present — never add an unrestricted copy.
			for _, tok := range strings.Fields(raw) {
				if _, ok := wantBy[tok]; ok {
					present[tok] = true
				}
			}
			out = append(out, raw)
			continue
		}
		blob := l.key.Blob
		if p := l.managedBy(); p != "" {
			switch {
			case wanted[p+"\x00"+blob] && !present[blob]:
				r.Keep = append(r.Keep, item(p, l))
				out = append(out, raw)
				present[blob] = true
			case wanted[p+"\x00"+blob]: // a duplicate line of a kept key
				r.Remove = append(r.Remove, item(p, l))
			case protected[blob]:
				r.Protected = append(r.Protected, item(p, l))
				out = append(out, raw)
				present[blob] = true
			default:
				r.Remove = append(r.Remove, item(p, l))
			}
			continue
		}
		if w, ok := wantBy[blob]; ok && !present[blob] {
			if l.options { // never rewrite a line with options — but it counts as there
				r.Keep = append(r.Keep, item(w.Person, l))
				out = append(out, raw)
			} else {
				r.Adopt = append(r.Adopt, item(w.Person, l))
				out = append(out, Key{Type: l.key.Type, Blob: blob, Comment: Marker + w.Person}.String())
			}
			present[blob] = true
			continue
		}
		r.Unknown = append(r.Unknown, item("", l))
		out = append(out, raw)
		present[blob] = true
	}
	for _, w := range want {
		if present[w.Key.Blob] {
			continue
		}
		k := Key{Type: w.Key.Type, Blob: w.Key.Blob, Comment: Marker + w.Person}
		r.Add = append(r.Add, Item{Person: w.Person, Fingerprint: k.Fingerprint(), Type: k.Type, Comment: k.Comment})
		out = append(out, k.String())
		present[w.Key.Blob] = true
	}
	if len(out) > 0 {
		r.Content = strings.Join(out, "\n") + "\n"
	}
	if !r.Changed() {
		r.Content = current
	}
	return r
}

// RemoveOwn computes authorized_keys without the user's OWN key blob (`mandos client
// remove-key`: one of your other keys, so only your mandos key stays). Every line that
// holds the blob goes — with or without options, it is your key and you asked —, every
// other line stays byte for byte. A line the TEAM placed (marked mandos:<person>) is
// never touched: then nothing is removed and team names the person (an admin removes
// it in the people section, or `team keys apply` would put it back). removed = lines
// dropped (0 → content is current, unchanged).
func RemoveOwn(current, blob string) (content string, removed int, team string) {
	if current == "" {
		return current, 0, ""
	}
	lines := strings.Split(strings.TrimSuffix(current, "\n"), "\n")
	var out []string
	for _, raw := range lines {
		l := parseLine(raw)
		if l.isKey && l.key.Blob == blob {
			if p := l.managedBy(); p != "" {
				return current, 0, p
			}
			removed++
			continue
		}
		out = append(out, raw)
	}
	if removed == 0 {
		return current, 0, ""
	}
	if len(out) == 0 {
		return "", removed, ""
	}
	return strings.Join(out, "\n") + "\n", removed, ""
}
