package team

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	cuK = "cccccccc-0000-4000-8000-000000000001"
	cuB = "cccccccc-0000-4000-8000-000000000002"
)

const custFile = `# note
customers:
  ksk:
    id: ` + cuK + `
    cloud_folder: ksk.de
  bakery:
    id: ` + cuB + `
clients:
  ksk-2022:
    id: ` + idA + `
    customer: ` + cuK + `
    ssh: a@old
    cloud_folder: ksk.de
  ksk-2026:
    id: ` + idB + `
    customer: ` + cuK + `
    ssh: b@new # the new one
    cloud_folder: ksk.de
  bakery:
    id: ` + idC + `
    customer: ` + cuB + `
    ssh: c@bakery
people:
  anna:
    keys: []
    access: all
  bob:
    keys: []
    access: [` + idA + `]
  carla:
    keys: []
    access:
      customers: [` + cuB + `]
      servers: [` + idB + `]
`

func teamFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "team.yml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustFile(t *testing.T, p string) File {
	t.Helper()
	f, err := LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func person(t *testing.T, p, name string) Person {
	t.Helper()
	ps, err := LoadPeople(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range ps {
		if x.Name == name {
			return x
		}
	}
	t.Fatalf("no person %s", name)
	return Person{}
}

func refused(t *testing.T, p, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: error %v, want %q", what, err, want)
	}
}

func TestCustomerNamesAndServers(t *testing.T) {
	p := teamFile(t, custFile)
	before, _ := os.ReadFile(p)
	_, err := CustomerAdd(p, "ksk", "")
	refused(t, p, "duplicate customer", err, "already has a customer")
	_, err = CustomerAdd(p, "ksk-2022", "")
	refused(t, p, "name of a foreign server", err, "another customer's server")
	_, err = CustomerAdd(p, "KSK", "")
	refused(t, p, "invalid name", err, "invalid customer name")
	refused(t, p, "rename onto a foreign server", CustomerRename(p, "ksk", "bakery"), "already has a customer")
	refused(t, p, "server named like another customer", Rename(p, "bakery", "ksk"), "is the name of a customer")
	refused(t, p, "remove with servers", CustomerRemove(p, "ksk"), "still has servers")
	_, err = AddServer(p, "ksk", "", map[string]string{"ssh": "x@y"}, "", "")
	refused(t, p, "server without --customer named like a customer", err, "--customer ksk")
	_, err = AddServer(p, "x", "", map[string]string{"ssh": "x@y"}, "nobody", "")
	refused(t, p, "unknown customer", err, "no customer")
	_, err = AddServer(p, "x", "", map[string]string{"ssh": "x@y", "cloud_folder": "other.de"}, "ksk", "")
	refused(t, p, "another folder", err, "one folder")
	if now, _ := os.ReadFile(p); string(now) != string(before) {
		t.Error("a refused change was written")
	}

	// Its own server may have the customer's name; the folder comes from the customer.
	if _, err := AddServer(p, "ksk", "", map[string]string{"ssh": "x@y"}, "ksk", ""); err != nil {
		t.Fatal(err)
	}
	// New customer with its first server, and the default once the file has customers.
	if _, err := AddServer(p, "fish-2026", "", map[string]string{"ssh": "f@y", "cloud_folder": "fish.de"}, "", "fish"); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(p, "golf", "", map[string]string{"ssh": "g@y"}); err != nil {
		t.Fatal(err)
	}
	f := mustFile(t, p)
	if n := len(f.ServersOf(cuK)); n != 3 {
		t.Errorf("ksk has %d servers", n)
	}
	for _, e := range f.Entries {
		cu := f.CustomerByID(e.Customer)
		if cu == nil || cu.CloudFolder != e.CloudFolder {
			t.Errorf("%s: customer %+v, folder %q", e.Name, cu, e.CloudFolder)
		}
	}
	if f.CustomerByRef("fish") == nil || f.CustomerByRef("golf") == nil {
		t.Error("customers weren't created")
	}
	if err := CustomerRename(p, "ksk", "sparkasse"); err != nil {
		t.Fatal(err)
	}
	if c := mustFile(t, p).CustomerByRef("sparkasse"); c == nil || c.ID != cuK {
		t.Errorf("rename: %+v", c)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "# the new one") {
		t.Error("comment lost")
	}
}

func TestFolderIsSharedByTheCustomer(t *testing.T) {
	p := teamFile(t, custFile)
	ch, err := Modify(p, "ksk-2026", map[string]string{"cloud_folder": "sparkasse.de"}, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []Change{{"cloud_folder", "ksk.de", "sparkasse.de"}, {FolderShared, "ksk-2022", "sparkasse.de"}}
	if !reflect.DeepEqual(ch, want) {
		t.Errorf("changes %+v", ch)
	}
	f := mustFile(t, p)
	if f.Customers[0].CloudFolder != "sparkasse.de" || f.Entries[0].CloudFolder != "sparkasse.de" || f.Entries[1].CloudFolder != "sparkasse.de" || f.Entries[2].CloudFolder != "" {
		t.Errorf("%+v", f)
	}
	for _, fn := range []func() error{
		func() error { return Set(p, "ksk-2022", "cloud_folder", "a.de") },
		func() error { return Unset(p, "ksk-2022", "cloud_folder") },
	} {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
		f = mustFile(t, p)
		if c := f.Customers[0].CloudFolder; f.Entries[0].CloudFolder != c || f.Entries[1].CloudFolder != c || c == "sparkasse.de" {
			t.Errorf("%+v", f)
		}
	}
	// Dry run writes nothing; a server whose copy already fits still repairs the customer.
	before, _ := os.ReadFile(p)
	if _, err := Modify(p, "ksk-2022", map[string]string{"cloud_folder": "b.de"}, true); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(p); string(now) != string(before) {
		t.Error("dry run wrote")
	}
}

func TestMoveServerKeepsAccess(t *testing.T) {
	p := teamFile(t, custFile)
	if _, err := CustomerMove(p, "bakery", "ksk"); err != nil {
		t.Fatal(err)
	}
	f := mustFile(t, p)
	if f.CustomerByRef("bakery") != nil || len(f.ServersOf(cuK)) != 3 || f.Entries[2].CloudFolder != "ksk.de" {
		t.Errorf("%+v", f)
	}
	c := person(t, p, "carla")
	if len(c.Customers) != 0 || !c.Allows(f.Entries[2]) || !c.Allows(f.Entries[1]) || c.Allows(f.Entries[0]) {
		t.Errorf("carla: %+v", c)
	}
	// One of two servers leaves: the customer stays.
	if _, err := CustomerAdd(p, "new", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := CustomerMove(p, "ksk-2026", "new"); err != nil {
		t.Fatal(err)
	}
	f = mustFile(t, p)
	if len(f.ServersOf(cuK)) != 2 || f.CustomerByRef("new").CloudFolder != "ksk.de" {
		t.Errorf("%+v", f)
	}
}

func TestAccessForms(t *testing.T) {
	p := teamFile(t, custFile)
	f := mustFile(t, p)
	a := func(who string, i int) bool { return person(t, p, who).Allows(f.Entries[i]) }
	if !a("anna", 0) || !a("bob", 0) || a("bob", 1) || a("carla", 0) || !a("carla", 1) || !a("carla", 2) {
		t.Error("access read wrong")
	}
	// Without a customer the old list form stays.
	if err := PersonAccess(p, "carla", false, []string{idA}, nil); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "customers: [") || strings.Contains(string(b), "servers:") {
		t.Errorf("mapping form without a customer:\n%s", b)
	}
	if err := PersonAccess(p, "bob", false, nil, []string{cuK}); err != nil {
		t.Fatal(err)
	}
	if !a("bob", 0) || !a("bob", 1) || a("bob", 2) {
		t.Error("customer access")
	}
	for _, bad := range []string{"{servers: x}", "{clients: [a]}", "{customers: [all]}", "some"} {
		q := teamFile(t, "people:\n  x:\n    access: "+bad+"\n")
		if person(t, q, "x").Problem == "" {
			t.Errorf("%s: no problem reported", bad)
		}
	}
	// Moving to mStudio drops the server from the mapping form too.
	q := teamFile(t, custFile)
	ch, err := Modify(q, "ksk-2026", map[string]string{"mstudio": "a@ssh.x.project.host"}, false)
	if err != nil || ch[len(ch)-1] != (Change{AccessDropped, "carla", ""}) {
		t.Errorf("%v %+v", err, ch)
	}
	if c := person(t, q, "carla"); len(c.Access) != 0 || len(c.Customers) != 1 {
		t.Errorf("carla: %+v", c)
	}
}

func TestMigrateCustomers(t *testing.T) {
	old := `# keep me
clients:
  acme:
    id: ` + idA + ` # why
    ssh: a@x
    cloud_folder: Acme GmbH
    domain: acme.de
  baker:
    id: ` + idB + `
    ssh: b@x
    domain: baker.de
  cloud:
    id: ` + idC + `
    ssh: c@x
  noid:
    ssh: d@x
  twin:
    id: ` + idD + `
    ssh: e@x
    cloud_folder: Acme GmbH
people:
  bob:
    keys: []
    access: [` + idA + `]
`
	p := teamFile(t, old)
	items, backup, err := MigrateCustomers(p, true)
	if err != nil || backup != "" || len(items) != 5 {
		t.Fatalf("%v %q %+v", err, backup, items)
	}
	if b, _ := os.ReadFile(p); string(b) != old {
		t.Error("dry run wrote")
	}
	if items[3].Skipped == "" || items[0].Note == "" || items[4].Note == "" {
		t.Errorf("%+v", items)
	}
	items, backup, err = MigrateCustomers(p, false)
	if err != nil || len(items) != 5 {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(backup); string(b) != old {
		t.Errorf("backup %q", backup)
	}
	f := mustFile(t, p)
	folders := map[string]string{"acme": "Acme GmbH", "baker": "baker.de", "cloud": "", "twin": "Acme GmbH"}
	if len(f.Customers) != 4 || len(f.Entries) != 5 {
		t.Fatalf("%+v", f)
	}
	for _, e := range f.Entries {
		if e.Name == "noid" {
			continue
		}
		cu := f.CustomerByID(e.Customer)
		if cu == nil || cu.Name != e.Name || cu.CloudFolder != folders[e.Name] || e.CloudFolder != folders[e.Name] {
			t.Errorf("%s: %+v / %+v", e.Name, e, cu)
		}
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "# keep me") || !strings.Contains(string(b), "# why") {
		t.Error("comments lost")
	}
	// Again: only the skipped one is left, nothing is written, no second copy.
	items, backup, err = MigrateCustomers(p, false)
	if now, _ := os.ReadFile(p); err != nil || backup != "" || len(items) != 1 || string(now) != string(b) {
		t.Errorf("second run: %v %q %+v", err, backup, items)
	}
	// An entry an outdated mandos added later joins a same-named customer only when the
	// folder fits.
	q := teamFile(t, "customers:\n  ksk:\n    id: "+cuK+"\n    cloud_folder: ksk.de\n  other:\n    id: "+cuB+"\n    cloud_folder: o.de\nclients:\n  ksk:\n    id: "+idA+"\n    ssh: a@b\n  other:\n    id: "+idB+"\n    ssh: c@d\n    cloud_folder: else.de\n")
	items, _, err = MigrateCustomers(q, false)
	if err != nil || !items[0].Joins || items[1].Skipped == "" {
		t.Errorf("%v %+v", err, items)
	}
	if f := mustFile(t, q); f.Entries[0].Customer != cuK || f.Entries[0].CloudFolder != "ksk.de" || f.Entries[1].Customer != "" {
		t.Errorf("%+v", f)
	}
}

// ---------------------------------------------------------------------------
// Names
// ---------------------------------------------------------------------------

func byEntry(as []Action) map[string]Action {
	m := map[string]Action{}
	for _, a := range as {
		m[a.Entry.ID] = a
	}
	return m
}

func TestPlanNames(t *testing.T) {
	const other = "99999999-9999-4999-8999-999999999999"
	ent := func(name, id string) Entry { return Entry{Name: name, ID: id, SSH: "u@" + id[:1]} }
	loc := func(name, team, id string) Local {
		return Local{Name: name, ID: id, Origin: "team", TeamName: team, Fields: map[string]string{"ssh": "u@" + id[:1]}}
	}
	priv := Local{Name: "ksk", ID: other, Origin: "", Fields: map[string]string{}}
	cases := []struct {
		what   string
		file   File
		locals []Local
		want   map[string]string // id → local name
		notice []string          // ids with a notice
	}{
		{"not renamed follows", File{Entries: []Entry{ent("new", idA)}}, []Local{loc("old", "old", idA)}, map[string]string{idA: "new"}, nil},
		{"personal stays", File{Entries: []Entry{ent("new", idA)}}, []Local{loc("mine", "old", idA)}, map[string]string{idA: "mine"}, nil},
		{"first sync: a different name is personal", File{Entries: []Entry{ent("new", idA)}}, []Local{loc("old", "", idA)}, map[string]string{idA: "old"}, nil},
		{"swap", File{Entries: []Entry{ent("b", idA), ent("a", idB)}}, []Local{loc("a", "a", idA), loc("b", "b", idB)}, map[string]string{idA: "b", idB: "a"}, nil},
		{"rename onto a personal name", File{Entries: []Entry{ent("a", idA), ent("ksk", idB)}}, []Local{loc("ksk", "a", idA), loc("b", "b", idB)},
			map[string]string{idA: "a", idB: "ksk"}, []string{idA}},
		{"new server with my personal name", File{Entries: []Entry{ent("a", idA), ent("ksk", idB)}}, []Local{loc("ksk", "a", idA)},
			map[string]string{idA: "a", idB: "ksk"}, []string{idA}},
		{"new customer with my personal name", File{Entries: []Entry{ent("a", idA)}, Customers: []Customer{{Name: "ksk", ID: cuK}}}, []Local{loc("ksk", "a", idA)},
			map[string]string{idA: "a"}, []string{idA}},
		{"rename onto a private client", File{Entries: []Entry{ent("ksk", idA)}}, []Local{loc("a", "a", idA), priv},
			map[string]string{idA: "ksk-team"}, []string{idA}},
		{"… stays so", File{Entries: []Entry{ent("ksk", idA)}}, []Local{loc("ksk-team", "ksk", idA), priv}, map[string]string{idA: "ksk-team"}, nil},
		{"dropped client makes room", File{Entries: []Entry{ent("ksk", idA)}}, []Local{loc("a", "a", idA), loc("ksk", "ksk", idB)},
			map[string]string{idA: "ksk", idB: "ksk-old"}, []string{idB}},
		{"dropped client keeps its name", File{Entries: []Entry{ent("a", idA)}}, []Local{loc("a", "a", idA), loc("ksk", "ksk", idB)},
			map[string]string{idA: "a", idB: "ksk"}, nil},
		{"unusable team name isn't followed", File{Entries: []Entry{ent("KSK AG", idA)}}, []Local{loc("a", "a", idA)}, map[string]string{idA: "a"}, nil},
	}
	for _, c := range cases {
		got := byEntry(Plan(c.file, c.locals, nil, "", false))
		for id, n := range c.want {
			if got[id].Name != n {
				t.Errorf("%s: %s is called %q, want %q", c.what, id[:4], got[id].Name, n)
			}
		}
		var notices []string
		for _, id := range []string{idA, idB} {
			if got[id].Notice != "" {
				notices = append(notices, id)
			}
		}
		if !reflect.DeepEqual(notices, c.notice) {
			t.Errorf("%s: notices %v, want %v (%+v)", c.what, notices, c.notice, got)
		}
	}
	// A private client with a new team server's name stays a decision.
	if a := Plan(File{Entries: []Entry{ent("ksk", idA)}}, []Local{priv}, nil, "", false)[0]; a.Kind != Clash {
		t.Errorf("clash: %+v", a)
	}
	// Nothing to store → no label.
	if a := Plan(File{Entries: []Entry{ent("a", idA)}}, []Local{loc("a", "a", idA)}, nil, "", false)[0]; a.Label != nil || a.Kind != Unchanged {
		t.Errorf("%+v", a)
	}
}
