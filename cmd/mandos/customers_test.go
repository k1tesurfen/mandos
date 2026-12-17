package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	cuK    = "cccccccc-0000-4000-8000-000000000001"
	cuB    = "cccccccc-0000-4000-8000-000000000002"
	sid22  = "51111111-1111-4111-8111-111111111111"
	sid26  = "52222222-2222-4222-8222-222222222222"
	sidBak = "53333333-3333-4333-8333-333333333333"
)

const custTeam = `customers:
  ksk:
    id: ` + cuK + `
    cloud_folder: ksk.de
  bakery:
    id: ` + cuB + `
    cloud_folder: bakery.de
clients:
  ksk-2022:
    id: ` + sid22 + `
    customer: ` + cuK + `
    ssh: u@old.example
    wp_root: /html
    cloud_folder: ksk.de
  ksk-2026:
    id: ` + sid26 + `
    customer: ` + cuK + `
    ssh: u@new.example
    cloud_folder: ksk.de
  bakery-web:
    id: ` + sidBak + `
    customer: ` + cuB + `
    ssh: u@bakery.example
    cloud_folder: bakery.de
`

func newCustWorld(t *testing.T) *world {
	w := newWorld(t)
	w.writeRaw(t, custTeam)
	w.admin(t)
	return w
}

func (w *world) writeRaw(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(w.team, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *world) ok(t *testing.T, args ...string) string {
	t.Helper()
	r := w.run(t, args...)
	if r.code != 0 {
		t.Fatalf("mandos %v: exit %d\n%s", args, r.code, r.stderr)
	}
	return r.stdout
}

func (w *world) fails(t *testing.T, want string, args ...string) result {
	t.Helper()
	r := w.run(t, args...)
	if r.code != 1 || r.stdout != "" || !strings.Contains(r.stderr, want) {
		t.Errorf("mandos %v: exit %d, stdout %q, stderr %q (want %q)", args, r.code, r.stdout, r.stderr, want)
	}
	return r
}

// Contract: client list stays one name per line; --servers is the line wpsite parses.
func TestClientListServers(t *testing.T) {
	w := newCustWorld(t)
	if got := w.ok(t, "client", "list"); got != "acme\nksk-2022\nksk-2026\nbakery-web\n" {
		t.Errorf("client list = %q", got)
	}
	w.ok(t, "client", "rename", "ksk-2026", "sparkasse-web")
	w.ok(t, "customer", "rename", "ksk", "Sparkasse  Köln")
	lines := strings.Split(strings.TrimSuffix(w.ok(t, "client", "list", "--servers"), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("%q", lines)
	}
	if f := strings.Split(lines[0], "\t"); len(f) != 6 || f[0] == "" || f[1] != "acme" || strings.Join(f[2:], "") != "" {
		t.Errorf("private client: %q", lines[0])
	}
	if want := sid26 + "\tsparkasse-web\tksk-2026\t" + cuK + "\tSparkasse Köln\tksk"; lines[2] != want {
		t.Errorf("%q, want %q", lines[2], want)
	}
	if got := w.get(t, "sparkasse-web", "team_name"); got != "ksk-2026" {
		t.Errorf("team_name = %q", got)
	}
}

func TestNamesWorkEverywhere(t *testing.T) {
	w := newCustWorld(t)
	env, log := w.fakeSSH(t)
	w.ok(t, "client", "rename", "ksk-2022", "alt")
	for _, n := range []string{"alt", "ksk-2022"} {
		if got := w.get(t, n, "ssh"); got != "u@old.example" {
			t.Errorf("%s: %q", n, got)
		}
		w.ok(t, "client", "has", n)
		if r := w.runEnv(t, env, "ssh", n, "--", "ls"); r.code != 0 {
			t.Errorf("ssh %s: %s", n, r.stderr)
		}
		if r := w.runEnv(t, env, "wp", n, "--", "option", "get", "home"); r.code != 0 {
			t.Errorf("wp %s: %s", n, r.stderr)
		}
	}
	if n := len(readCalls(t, log)); n < 4 {
		t.Errorf("%d ssh calls", n)
	}
	// A customer with one server stands for it; with several: the list, exit 1.
	if got := w.get(t, "bakery", "ssh"); got != "u@bakery.example" {
		t.Errorf("bakery: %q", got)
	}
	for _, args := range [][]string{{"client", "get", "ksk", "ssh"}, {"client", "has", "ksk"}, {"ssh", "ksk", "--", "ls"}, {"wp", "ksk", "--", "x"},
		{"client", "set", "ksk", "domain", "x.de"}, {"client", "remove", "ksk"}, {"cloud", "path", "ksk"}, {"mux", "status", "ksk"}, {"client", "setup-key", "ksk"}} {
		r := w.fails(t, "several servers", args...)
		if !strings.Contains(r.stderr, "alt (ksk-2022)") || !strings.Contains(r.stderr, "ksk-2026") {
			t.Errorf("%v doesn't list the servers: %s", args, r.stderr)
		}
	}
	// Writes through the team's name hit the same client, never a new one.
	w.ok(t, "client", "set", "ksk-2022", "domain", "ksk.de")
	if w.get(t, "alt", "domain") != "ksk.de" || strings.Count(w.ok(t, "client", "list"), "\n") != 4 {
		t.Error("client set by team name")
	}
	if got := w.ok(t, "client", "find", "ksk"); got != "alt\nksk-2026\n" {
		t.Errorf("find by customer: %q", got)
	}
	// Names the team uses can't be taken for something else.
	w.fails(t, "the team calls another client", "client", "rename", "bakery-web", "ksk-2022")
	w.fails(t, "another customer", "client", "rename", "bakery-web", "ksk")
	w.fails(t, "another customer", "client", "rename", "acme", "ksk")
	w.fails(t, "the team calls another client", "client", "add", "ksk-2022", "--ssh", "a@b", "--no-wordpress", "--no-key")
	w.fails(t, "another customer", "client", "add", "ksk", "--ssh", "a@b", "--no-wordpress", "--no-key")
	w.ok(t, "client", "rename", "bakery-web", "bakery") // its own customer's name is fine
	// --reset follows the team again.
	w.ok(t, "client", "rename", "alt", "--reset")
	w.writeRaw(t, strings.Replace(custTeam, "  ksk-2022:", "  ksk-alt:", 1))
	if got := w.ok(t, "client", "list"); got != "acme\nksk-alt\nksk-2026\nbakery\n" {
		t.Errorf("after --reset and a team rename: %q", got)
	}
	w.fails(t, "no team name", "client", "rename", "acme", "--reset")
}

// Two servers swap their team names; an admin takes over a personal name. All by the
// silent sync, with a notice for the next one who can see it.
func TestSyncFollowsRenames(t *testing.T) {
	w := newCustWorld(t)
	w.ok(t, "client", "rename", "bakery-web", "brot")
	swapped := strings.NewReplacer("  ksk-2022:", "  ksk-2026:", "  ksk-2026:", "  ksk-2022:", "  bakery-web:", "  baeckerei:").Replace(custTeam)
	w.writeRaw(t, swapped)
	if got := w.ok(t, "client", "list", "--ids"); !strings.Contains(got, sid22+"\tksk-2026\n"+sid26+"\tksk-2022\n"+sidBak+"\tbrot\n") {
		t.Errorf("swap: %q", got)
	}
	if w.get(t, "ksk-2026", "ssh") != "u@old.example" {
		t.Error("swap mixed up the fields")
	}
	w.writeRaw(t, strings.Replace(swapped, "  ksk-2026:", "  brot:", 1))
	r := w.run(t, "client", "list", "--ids")
	if !strings.Contains(r.stdout, sid22+"\tbrot\n") || !strings.Contains(r.stdout, sidBak+"\tbaeckerei\n") || r.stderr != "" {
		t.Errorf("team takes a personal name: %q %q", r.stdout, r.stderr)
	}
	var res []importResult
	if err := json.Unmarshal([]byte(w.ok(t, "client", "import", "--auto", "--no-probe", "--json")), &res); err != nil {
		t.Fatal(err)
	}
	if l := res[len(res)-1]; l.Action != "notice" || !strings.Contains(l.Note, `"brot"`) {
		t.Errorf("no notice: %+v", l)
	}
	if strings.Contains(w.ok(t, "client", "import", "--auto", "--no-probe", "--json"), "notice") {
		t.Error("the notice came twice")
	}
	// Nothing of this ever writes the team file, and a second sync changes nothing.
	a, _ := os.ReadFile(w.reg)
	os.Remove(filepath.Join(w.dir, ".team-sync"))
	w.ok(t, "client", "list")
	b, _ := os.ReadFile(w.reg)
	if string(a) != string(b) {
		t.Errorf("sync isn't stable:\n%s\n---\n%s", a, b)
	}
}

// A team file without customers behaves as before; only team_name is added locally.
func TestOldTeamFileStaysAsItIs(t *testing.T) {
	w := newWorld(t)
	w.writeTeam(t, teamBody)
	w.ok(t, "client", "list")
	b, _ := os.ReadFile(w.reg)
	if strings.Contains(string(b), "customer") {
		t.Errorf("customers out of nowhere:\n%s", b)
	}
	var cs []customerJSON
	if err := json.Unmarshal([]byte(w.ok(t, "customer", "list", "--json")), &cs); err != nil || len(cs) != 2 || cs[1].Name != "baker" || cs[1].ID != "" || len(cs[1].Servers) != 1 {
		t.Errorf("%v %+v", err, cs)
	}
}

func TestCustomerRename(t *testing.T) {
	w := newCustWorld(t)
	w.ok(t, "customer", "rename", "ksk", "Sparkasse")
	if got := w.ok(t, "customer", "list"); !strings.Contains(got, "Sparkasse (ksk)") || !strings.Contains(got, "ksk-2022, ksk-2026") {
		t.Errorf("%q", got)
	}
	w.fails(t, "several servers", "client", "get", "sparkasse", "ssh")
	w.fails(t, "another customer", "customer", "rename", "bakery", "sparkasse")
	w.fails(t, "another client", "customer", "rename", "bakery", "ACME")
	w.fails(t, "no customer", "customer", "rename", "acme", "X")
	w.fails(t, "one line", "customer", "rename", "bakery", strings.Repeat("x", 81))
	// An admin rename keeps it; the team's new name works.
	w.writeRaw(t, strings.Replace(custTeam, "  ksk:", "  kreissparkasse:", 1))
	if got := w.ok(t, "customer", "list"); !strings.Contains(got, "Sparkasse (kreissparkasse)") {
		t.Errorf("%q", got)
	}
	w.ok(t, "customer", "rename", "Sparkasse", "--reset")
	if got := w.ok(t, "customer", "list"); !strings.Contains(got, "kreissparkasse  ") {
		t.Errorf("%q", got)
	}
}

// After the migration the app lists customers: somebody's own name for a client becomes
// their name for its new customer, once.
func TestMigrationKeepsPersonalNames(t *testing.T) {
	w := newWorld(t)
	w.writeTeam(t, teamBody)
	w.admin(t)
	w.ok(t, "client", "list")
	w.ok(t, "client", "rename", "baker", "unser-baecker")
	w.ok(t, "team", "migrate-customers", "--apply")
	if got := w.ok(t, "customer", "list"); !strings.Contains(got, "unser-baecker (baker)") {
		t.Errorf("%q", got)
	}
	w.ok(t, "customer", "rename", "baker", "--reset")
	w.ok(t, "client", "list")
	if got := w.ok(t, "customer", "list"); !strings.HasPrefix(strings.Split(got, "\n")[1], "baker ") {
		t.Errorf("came back after --reset: %q", got)
	}
}

func TestTeamCustomerCommands(t *testing.T) {
	w := newCustWorld(t)
	w.ok(t, "team", "customer", "add", "fish", "--cloud-folder", "fish.de")
	w.ok(t, "team", "add", "fish-2026", "--ssh", "u@fish", "--no-wordpress", "--customer", "fish")
	w.ok(t, "team", "add", "golf-2026", "--ssh", "u@golf", "--no-wordpress", "--new-customer", "golf")
	w.ok(t, "team", "add", "tennis", "--ssh", "u@tennis", "--no-wordpress")
	list := w.ok(t, "team", "customer", "list")
	for _, want := range []string{"fish.de", "fish-2026", "golf-2026", "tennis"} {
		if !strings.Contains(list, want) {
			t.Errorf("%s missing in\n%s", want, list)
		}
	}
	if w.get(t, "fish", "cloud_folder") != "fish.de" {
		t.Error("the server didn't get the customer's folder")
	}
	w.fails(t, "still has servers", "team", "customer", "remove", "fish")
	if out := w.ok(t, "team", "remove", "fish-2026"); !strings.Contains(out, "no servers left") {
		t.Errorf("%q", out)
	}
	w.ok(t, "team", "customer", "remove", "fish")
	w.ok(t, "team", "customer", "rename", "golf", "golfclub")
	w.ok(t, "team", "customer", "move", "tennis", "golfclub")
	if out := w.ok(t, "team", "customer", "list"); strings.Contains(out, "fish") || !strings.Contains(out, "golf-2026, tennis") {
		t.Errorf("%s", out)
	}
	// Publishing one of your clients into a customer.
	w.ok(t, "team", "add", "--from-local", "acme", "--new-customer", "acme")
	w.ok(t, "client", "list")
	if w.get(t, "acme", "customer") == "" {
		t.Error("published client has no customer")
	}
	// Listing is for everyone, changing for admins.
	w.ok(t, "config", "init", "--admin", "no")
	w.ok(t, "team", "customer", "list", "--json")
	w.fails(t, "for admins", "team", "customer", "add", "x")
	w.fails(t, "for admins", "team", "migrate-customers")
}

func TestCloudFollowLeavesSharedFoldersAlone(t *testing.T) {
	w := newCustWorld(t)
	w.cloud = filepath.Join(w.dir, "cloud")
	os.MkdirAll(filepath.Join(w.cloud, "neu.de"), 0o755)
	before, _ := os.ReadFile(w.team)
	w.fails(t, "nothing changed", "cloud", "follow", "ksk-2026", "neu.de")
	if now, _ := os.ReadFile(w.team); string(now) != string(before) || w.get(t, "ksk-2026", "cloud_folder") != "ksk.de" {
		t.Error("a shared Drive folder was switched")
	}
	// Also when this Mac knows only one of the servers.
	w.ok(t, "client", "remove", "ksk-2022")
	w.fails(t, "nothing changed", "cloud", "follow", "ksk-2026", "neu.de")
	// One server: follows, customer included.
	w.ok(t, "cloud", "follow", "bakery", "neu.de")
	if out := w.ok(t, "team", "customer", "list"); !strings.Contains(out, "neu.de") || strings.Contains(out, "✗") {
		t.Errorf("%s", out)
	}
}

// Access per customer, against servers whose authorized_keys are really written.
func TestAccessPerCustomer(t *testing.T) {
	w := newKeysWorld(t)
	b, _ := os.ReadFile(w.team)
	w.m(t, "team", "migrate-customers", "--apply")
	if now, _ := os.ReadFile(w.team); string(now) == string(b) {
		t.Fatal("not migrated")
	}
	w.server(t, "n@new.example", adminPub+"\n")
	w.m(t, "team", "person", "add", "anna", annaPub)
	if r := w.m(t, "team", "person", "access", "anna", "--customer", "baker"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	if r := w.m(t, "team", "keys", "apply", "--yes"); r.code != 0 {
		t.Fatalf("%s%s", r.stdout, r.stderr)
	}
	if !strings.Contains(w.keysOn(t, "b@baker.example"), "mandos:anna") || strings.Contains(w.keysOn(t, "u@acme.example"), "mandos:anna") {
		t.Error("access per customer applied wrong")
	}
	// A server added later is covered; a single server on top works too.
	w.m(t, "team", "add", "baker-2026", "--ssh", "n@new.example", "--no-wordpress", "--customer", "baker")
	w.m(t, "team", "keys", "apply", "--yes")
	if !strings.Contains(w.keysOn(t, "n@new.example"), "mandos:anna") {
		t.Error("the customer's new server wasn't covered")
	}
	w.m(t, "team", "person", "access", "anna", "--customer", "baker", "acme")
	if out := w.m(t, "team", "people").stdout; !strings.Contains(out, "customer baker") || !strings.Contains(out, "→ acme") {
		t.Errorf("%s", out)
	}
	if r := w.m(t, "team", "person", "access", "anna", "--customer"); r.code != 1 {
		t.Error("--customer without a name")
	}
	// Back to single servers: the plain list, and the keys leave the rest.
	w.m(t, "team", "person", "access", "anna", "baker-2026")
	w.m(t, "team", "keys", "apply", "--yes")
	if strings.Contains(w.keysOn(t, "b@baker.example"), "mandos:anna") || !strings.Contains(w.keysOn(t, "n@new.example"), "mandos:anna") {
		t.Error("switching back to single servers")
	}
}

// The migrated team file with the RELEASED 0.5.1 (docs/PLAN-customers-servers.md, phase
// 4): colleagues don't have to update. Needs the old binary:
//
//	MANDOS_OLD_BIN=/path/to/mandos-0.5.1 go test ./cmd/mandos -run Released051
func TestMigratedFileWithReleased051(t *testing.T) {
	bin := os.Getenv("MANDOS_OLD_BIN")
	if bin == "" {
		t.Skip("MANDOS_OLD_BIN not set")
	}
	w := newKeysWorld(t)
	w.cloud = filepath.Join(w.dir, "cloud")
	os.MkdirAll(filepath.Join(w.cloud, "baker.de"), 0o755)
	old := func(args ...string) result {
		cmd := exec.Command(bin, args...)
		cmd.Env = append(append(os.Environ(), "MANDOS_NO_UPDATE_CHECK=1", "MANDOS_CONFIG="+filepath.Join(w.dir, "mandos.yml"), "MANDOS_CLIENTS="+w.reg+".old",
			"MANDOS_TEAM_CONFIG="+w.team, "MANDOS_CLOUD_BASE="+w.cloud), w.env...)
		var o, e strings.Builder
		cmd.Stdout, cmd.Stderr = &o, &e
		_ = cmd.Run()
		return result{o.String(), e.String(), cmd.ProcessState.ExitCode()}
	}
	if v := old("version"); !strings.Contains(v.stdout, "0.5.1") {
		t.Fatalf("not 0.5.1: %q", v.stdout)
	}
	w.m(t, "team", "edit", "baker", "--cloud-folder", "baker.de")
	if got := old("client", "list").stdout; got != "acme\nacme-shop\nbaker\n" {
		t.Fatalf("before: %q", got)
	}
	w.m(t, "team", "migrate-customers", "--apply")
	w.server(t, "n@new.example", adminPub+"\n")
	w.m(t, "team", "add", "baker-2026", "--ssh", "n@new.example", "--no-wordpress", "--customer", "baker")
	if got := old("client", "list"); got.stdout != "acme\nacme-shop\nbaker\nbaker-2026\n" || got.stderr != "" {
		t.Errorf("after: %+v", got)
	}
	for _, n := range []string{"baker", "baker-2026"} {
		if got := old("cloud", "path", n).stdout; got != filepath.Join(w.cloud, "baker.de")+"\n" {
			t.Errorf("cloud path %s = %q", n, got)
		}
		if got := old("client", "get", n, "cloud_folder").stdout; got != "baker.de\n" {
			t.Errorf("get %s = %q", n, got)
		}
	}
	if r := old("team", "edit", "baker", "--domain", "baker.de"); r.code != 0 {
		t.Errorf("team edit: %s", r.stderr)
	}
	if out := w.m(t, "team", "customer", "list").stdout; !strings.Contains(out, "baker, baker-2026") {
		t.Errorf("0.5.1's team edit lost the customers:\n%s", out)
	}
	// Access per server: applies as before. Per customer: refused, nothing changed.
	w.m(t, "team", "person", "add", "anna", annaPub)
	w.m(t, "team", "person", "access", "anna", "baker")
	if r := old("team", "keys", "apply", "--yes"); r.code != 0 || !strings.Contains(w.keysOn(t, "b@baker.example"), "mandos:anna") {
		t.Errorf("keys per server: %s%s", r.stdout, r.stderr)
	}
	w.m(t, "team", "person", "access", "anna", "--customer", "baker")
	was := w.keysOn(t, "b@baker.example")
	if r := old("team", "keys", "apply", "--yes"); r.code == 0 || w.keysOn(t, "b@baker.example") != was {
		t.Errorf("0.5.1 applied an access form it can't read: %d %s", r.code, r.stdout)
	}
	// This Mac updates: the old registry becomes the new one, nothing is renamed.
	b, _ := os.ReadFile(w.reg + ".old")
	os.WriteFile(w.reg, b, 0o644)
	if got := w.m(t, "client", "list").stdout; got != "acme\nacme-shop\nbaker\nbaker-2026\n" {
		t.Errorf("after the update: %q", got)
	}
}
