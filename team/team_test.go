package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	idA = "11111111-1111-4111-8111-111111111111"
	idB = "22222222-2222-4222-8222-222222222222"
	idC = "33333333-3333-4333-8333-333333333333"
	idD = "44444444-4444-4444-8444-444444444444"
)

func TestLoadKeepsOrderAndFields(t *testing.T) {
	f := filepath.Join(t.TempDir(), "team.yml")
	os.WriteFile(f, []byte(`# comment
clients:
  zeta:
    id: `+idA+`
    ssh: u@zeta
    port: "2222"
    wp_root: /z
  alpha:
    id: `+idB+`
    mstudio: a-yyw56w@ssh.lashorst.project.host
    domain: alpha.de
`), 0o644)
	es, err := Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 || es[0].Name != "zeta" || es[1].Name != "alpha" {
		t.Fatalf("order: %+v", es)
	}
	if es[0].Port != "2222" || es[0].WPRoot != "/z" || es[1].Mstudio == "" || es[1].Domain != "alpha.de" {
		t.Errorf("fields: %+v", es)
	}
	if got := es[1].Target("me@agentur.de"); got != "me@agentur.de@a-yyw56w@ssh.lashorst.project.host" {
		t.Errorf("mStudio target = %q", got)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "gone.yml")); err == nil {
		t.Error("missing team file must error (Drive unmounted)")
	}
}

func TestProblems(t *testing.T) {
	for _, c := range []struct {
		e  Entry
		ok bool
	}{
		{Entry{ID: idA, SSH: "u@h"}, true},
		{Entry{ID: idA, Mstudio: "a@h"}, true},
		{Entry{SSH: "u@h"}, false},
		{Entry{ID: idA}, false},
		{Entry{ID: idA, SSH: "u@h", Mstudio: "a@h"}, false},
		{Entry{ID: idA, Mstudio: "a@h", Port: "2222"}, false},
	} {
		if (c.e.Problem() == "") != c.ok {
			t.Errorf("%+v: problem %q", c.e, c.e.Problem())
		}
	}
}

func kinds(as []Action) map[string]Kind {
	m := map[string]Kind{}
	for _, a := range as {
		m[a.Name] = a.Kind
	}
	return m
}

func TestPlan(t *testing.T) {
	entries := []Entry{
		{Name: "acme", ID: idA, SSH: "new@acme", WPRoot: "/a"},     // linked, renamed locally, ssh changed
		{Name: "baker", ID: idB, SSH: "u@baker"},                   // new, but the name is taken
		{Name: "cafe", ID: idC, Mstudio: "a-1@ssh.x.project.host"}, // mStudio
		{Name: "dropped", ID: idD, SSH: "u@d"},                     // tombstoned
		{Name: "broken", SSH: "u@x"},                               // no id
	}
	locals := []Local{
		{Name: "acme-shop", ID: idA, Origin: "team", Fields: map[string]string{"ssh": "old@acme", "wp_root": "/a", "domain": "mine.de"}},
		{Name: "baker", ID: "99999999-9999-4999-8999-999999999999", Fields: map[string]string{"ssh": "me@other"}},
		{Name: "old", ID: "88888888-8888-4888-8888-888888888888", Origin: "team"},
	}
	p := Plan(File{Entries: entries}, locals, []string{idD}, "", false)
	got := kinds(p)
	want := map[string]Kind{"acme-shop": Update, "baker": Clash, "cafe": NeedMstudio, "dropped": Ignored, "broken": Invalid, "old": Gone}
	for n, k := range want {
		if got[n] != k {
			t.Errorf("%s: %q, want %q (all: %v)", n, got[n], k, got)
		}
	}
	for _, a := range p {
		if a.Name == "acme-shop" {
			if len(a.Changes) != 1 || a.Changes[0] != (Change{"ssh", "old@acme", "new@acme"}) {
				t.Errorf("changes = %+v (domain is local-only and must stay)", a.Changes)
			}
		}
	}
	// With a login the mStudio site is created; with --include-ignored the tombstone too.
	got = kinds(Plan(File{Entries: entries}, locals, []string{idD}, "me@x.de", true))
	if got["cafe"] != Create || got["dropped"] != Create {
		t.Errorf("with login + include-ignored: %v", got)
	}
	// Same values but a local origin → Update (it gets linked); all equal → Unchanged.
	// The port goes with the team's target: a local port the team doesn't have is removed.
	withPort := []Local{{Name: "acme", ID: idA, Origin: "team", Fields: map[string]string{"ssh": "new@acme", "wp_root": "/a", "port": "2222"}}}
	if a := Plan(File{Entries: entries[:1]}, withPort, nil, "", false)[0]; a.Kind != Update || len(a.Changes) != 1 || a.Changes[0] != (Change{"port", "2222", ""}) {
		t.Errorf("stale local port: %+v", a)
	}
	same := []Local{{Name: "acme", ID: idA, Origin: "team", Fields: map[string]string{"ssh": "new@acme", "wp_root": "/a"}}}
	if k := kinds(Plan(File{Entries: entries[:1]}, same, nil, "", false))["acme"]; k != Unchanged {
		t.Errorf("identical: %q", k)
	}
}

func TestFreeName(t *testing.T) {
	taken := map[string]bool{"a-team": true, "a-team-2": true}
	if n := FreeName("a-team", func(s string) bool { return taken[s] }); n != "a-team-3" {
		t.Errorf("FreeName = %q", n)
	}
}

// Every write marks the file as mandos-managed, once, keeping the existing comments.
func TestWriteAddsManagedHeaderOnce(t *testing.T) {
	f := filepath.Join(t.TempDir(), "team.yml")
	os.WriteFile(f, []byte("# old header\nclients:\n  zeta:\n    id: "+idA+"\n    ssh: u@zeta\n"), 0o644)
	if _, err := Modify(f, "zeta", map[string]string{"domain": "zeta.de"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Modify(f, "zeta", map[string]string{"domain": "zeta.com"}, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(f)
	s := string(b)
	if strings.Count(s, ManagedMarker) != 1 || !strings.HasPrefix(s, "# "+ManagedMarker) || !strings.Contains(s, "# old header") {
		t.Errorf("header:\n%s", s)
	}
	if es, err := Load(f); err != nil || len(es) != 1 || es[0].Domain != "zeta.com" {
		t.Errorf("reload: %v %+v", err, es)
	}
}

// tidy: standard header, no stray comments, data untouched; idempotent; dry run writes nothing.
func TestTidy(t *testing.T) {
	f := filepath.Join(t.TempDir(), "team.yml")
	src := "# wpsite TEAM config — old header\n\nclients:\n  eabb:\n    id: " + idA +
		"\n    ssh: p1@p1.example # ssh target\n    wp_root: /html/wordpress # path\n    # Optional per-client overrides:\n    # local_host: acme.test\n    #\n  zeta:\n    id: " + idB +
		"\n    mstudio: a-x@ssh.c.project.host\npeople:\n  anna:\n    keys: []\n    access: all\n"
	os.WriteFile(f, []byte(src), 0o644)
	before, after, err := Tidy(f, true)
	if err != nil || before != src {
		t.Fatalf("dry: %v", err)
	}
	if b, _ := os.ReadFile(f); string(b) != src {
		t.Error("dry run wrote")
	}
	if strings.Contains(after, "wpsite") || strings.Contains(after, "local_host") || strings.Contains(after, "# ssh target") ||
		!strings.HasPrefix(after, "# "+ManagedMarker) || !strings.Contains(after, "p1@p1.example") {
		t.Errorf("after:\n%s", after)
	}
	if _, _, err := Tidy(f, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(f)
	if string(b) != after {
		t.Errorf("written != preview:\n%s", b)
	}
	if es, _ := Load(f); len(es) != 2 || es[0].SSH != "p1@p1.example" || es[1].Mstudio == "" {
		t.Errorf("entries: %+v", es)
	}
	if ps, _ := LoadPeople(f); len(ps) != 1 || !ps[0].All {
		t.Errorf("people: %+v", ps)
	}
	if b2, a2, _ := Tidy(f, true); b2 != a2 {
		t.Error("tidy is not idempotent")
	}
}

// Moving a client to mStudio takes it out of every person's access list in the same
// write (keys never go there); access: all and other ids stay.
func TestModifyToMstudioDropsAccess(t *testing.T) {
	f := filepath.Join(t.TempDir(), "team.yml")
	os.WriteFile(f, []byte("clients:\n  zeta:\n    id: "+idA+"\n    ssh: u@zeta\n    port: \"2222\"\n  eta:\n    id: "+idB+"\n    ssh: u@eta\n"+
		"people:\n  anna:\n    keys: []\n    access: ["+idA+", "+idB+"]\n  bob:\n    keys: []\n    access: ["+idA+"]\n  cleo:\n    keys: []\n    access: all\n"), 0o644)
	before, _ := os.ReadFile(f)
	changes, err := Modify(f, "zeta", map[string]string{"mstudio": "a-x@ssh.c.project.host"}, true)
	if err != nil {
		t.Fatal(err)
	}
	last := changes[len(changes)-1]
	if last.Key != AccessDropped || last.From != "anna, bob" {
		t.Errorf("dry-run changes: %+v", changes)
	}
	if after, _ := os.ReadFile(f); string(after) != string(before) {
		t.Error("dry run wrote")
	}
	if _, err := Modify(f, "zeta", map[string]string{"mstudio": "a-x@ssh.c.project.host"}, false); err != nil {
		t.Fatal(err)
	}
	ps, err := LoadPeople(f)
	if err != nil || len(ps) != 3 {
		t.Fatalf("people: %v %+v", err, ps)
	}
	if len(ps[0].Access) != 1 || ps[0].Access[0] != idB || len(ps[1].Access) != 0 || ps[1].Problem != "" || !ps[2].All {
		t.Errorf("people after: %+v", ps)
	}
	// Back to ssh: nothing about people changes.
	changes, err = Modify(f, "zeta", map[string]string{"ssh": "u@zeta"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Key == AccessDropped {
			t.Errorf("ssh switch touched people: %+v", changes)
		}
	}
}
