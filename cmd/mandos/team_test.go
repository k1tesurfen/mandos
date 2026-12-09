package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const legacyTeam = `# wpsite-era header comment
clients:
  master:
    ssh: p1@p1.mittwaldserver.info
    wp_root: /html/wordpress # inline comment
  eabb:
    ssh: e@e.example
`

func (w *world) admin(t *testing.T) {
	t.Helper()
	if r := w.run(t, "config", "init", "--admin", "yes"); r.code != 0 {
		t.Fatal(r.stderr)
	}
}

func TestTeamAdminGateAndAssignIDs(t *testing.T) {
	w := newWorld(t)
	os.WriteFile(w.team, []byte(legacyTeam), 0o644)
	if r := w.run(t, "team", "list"); r.code != 0 || r.stdout != "master\neabb\n" {
		t.Errorf("team list (anyone): exit %d %q", r.code, r.stdout)
	}
	if r := w.run(t, "team", "assign-ids"); r.code == 0 || !strings.Contains(r.stderr, "--admin yes") {
		t.Errorf("non-admin assign-ids: exit %d %q", r.code, r.stderr)
	}
	w.admin(t)
	r := w.run(t, "team", "assign-ids")
	if r.code != 0 || !strings.Contains(r.stdout, "2 client(s)") {
		t.Fatalf("assign-ids: %s %s", r.stdout, r.stderr)
	}
	b, _ := os.ReadFile(w.team)
	for _, want := range []string{"# wpsite-era header comment", "# inline comment", "id: "} {
		if !strings.Contains(string(b), want) {
			t.Errorf("after assign-ids, missing %q in:\n%s", want, b)
		}
	}
	if r := w.run(t, "team", "assign-ids"); !strings.Contains(r.stdout, "already has an id") {
		t.Errorf("second assign-ids: %q", r.stdout)
	}
	r = w.run(t, "team", "list", "--ids")
	if lines := strings.Split(strings.TrimSpace(r.stdout), "\n"); len(lines) != 2 || !strings.HasSuffix(lines[0], "\tmaster") {
		t.Errorf("list --ids = %q", r.stdout)
	}
	// Now the import works.
	w.run(t, "client", "remove", "acme")
	if r := w.run(t, "client", "import", "--no-probe"); !strings.Contains(r.stdout, "2 created") {
		t.Errorf("import after assign-ids:\n%s", r.stdout)
	}
}

func TestTeamAddSetRenameRemove(t *testing.T) {
	w := newWorld(t)
	os.WriteFile(w.team, []byte("clients: {}\n"), 0o644)
	w.admin(t)
	for _, args := range [][]string{
		{"team", "add", "x", "--ssh", "u@h"}, // wp-root or no-wordpress
		{"team", "add", "x", "--ssh", "u@h", "--mstudio", "a@ssh.c.project.host", "--no-wordpress"}, // both
		{"team", "add", "x", "--mstudio", "me@x.de@a@ssh.c.project.host", "--no-wordpress"},         // login included
		{"team", "add", "Bad", "--ssh", "u@h", "--no-wordpress"},
	} {
		if r := w.run(t, args...); r.code == 0 {
			t.Errorf("mandos %s should fail", strings.Join(args, " "))
		}
	}
	if r := w.run(t, "team", "add", "shop", "--mstudio", "a-1@ssh.lashorst.project.host", "--wp-root", "/html/shop", "--domain", "shop.de"); r.code != 0 {
		t.Fatalf("add mstudio: %s", r.stderr)
	}
	if r := w.run(t, "team", "add", "--ssh", "u@agentur", "--no-wordpress", "agentur"); r.code != 0 {
		t.Fatalf("add with flags first: %s", r.stderr)
	}
	if r := w.run(t, "team", "set", "shop", "port", "2222"); r.code == 0 || !strings.Contains(r.stderr, "unimportable") {
		t.Errorf("mstudio + port must be refused: %q", r.stderr)
	}
	if r := w.run(t, "team", "set", "shop", "hold_plugins", "x"); r.code == 0 {
		t.Error("non-access key must be refused")
	}
	if r := w.run(t, "team", "unset", "agentur", "ssh"); r.code == 0 {
		t.Error("unsetting the only target must be refused")
	}
	w.run(t, "team", "set", "shop", "domain", "shop.com")
	w.run(t, "team", "rename", "shop", "shop-live")
	r := w.run(t, "team", "list", "--json")
	var es []teamEntryJSON
	if err := json.Unmarshal([]byte(r.stdout), &es); err != nil || len(es) != 2 {
		t.Fatalf("list --json: %v %s", err, r.stdout)
	}
	if es[0].Name != "shop-live" || es[0].Domain != "shop.com" || es[0].Mstudio == "" || len(es[0].ID) != 36 {
		t.Errorf("entry = %+v", es[0])
	}
	if r := w.run(t, "team", "rm", "agentur"); r.code != 0 || w.run(t, "team", "list").stdout != "shop-live\n" {
		t.Errorf("rm: %s", r.stderr)
	}
}

// --from-local publishes a client under its own id (mStudio: without the login) and
// links it, so the publisher's next import changes nothing.
func TestTeamPublishFromLocal(t *testing.T) {
	w := newWorld(t)
	os.WriteFile(w.team, []byte("clients:\n"), 0o644)
	w.admin(t)
	w.run(t, "config", "init", "--mstudio-user", "me@x.de")
	w.run(t, "client", "add", "cafe", "--ssh", "me@x.de@a-9@ssh.lashorst.project.host", "--wp-root", "/html/cafe", "--no-key")
	id := w.get(t, "cafe", "id")
	if r := w.run(t, "team", "add", "--from-local", "cafe"); r.code != 0 {
		t.Fatalf("publish: %s", r.stderr)
	}
	r := w.run(t, "team", "list", "--json")
	if !strings.Contains(r.stdout, `"mstudio": "a-9@ssh.lashorst.project.host"`) || !strings.Contains(r.stdout, id) || strings.Contains(r.stdout, "me@x.de") {
		t.Errorf("published entry:\n%s", r.stdout)
	}
	if w.get(t, "cafe", "origin") != "team" {
		t.Error("publisher's client not linked")
	}
	if r := w.run(t, "client", "import", "--no-probe"); !strings.Contains(r.stdout, "unchanged") || strings.Contains(r.stdout, "created") {
		t.Errorf("import after publish:\n%s", r.stdout)
	}
	if r := w.run(t, "team", "add", "--from-local", "cafe"); r.code == 0 {
		t.Error("publishing twice must fail")
	}
}

// team edit: several fields in one write (all or nothing), switching agenturserver ↔
// mStudio keeps the id, and the port follows the team's target into colleagues' copies.
func TestTeamEditSwitchesTypeAndPortFollows(t *testing.T) {
	w := newWorld(t)
	w.run(t, "client", "remove", "acme")
	w.writeTeam(t, teamBody)
	w.run(t, "config", "init", "--mstudio-user", "me@agentur.de")
	w.admin(t)
	if r := w.run(t, "client", "import", "--no-probe"); r.code != 0 {
		t.Fatalf("import: %s", r.stderr)
	}
	if w.get(t, "baker", "port") != "2222" {
		t.Fatal("setup: baker should have port 2222")
	}
	before, _ := os.ReadFile(w.team)

	// Refused as a whole: mStudio with a port — the domain change must not be written either.
	if r := w.run(t, "team", "edit", "cafe", "--domain", "cafe.de", "--port", "2222"); r.code == 0 || !strings.Contains(r.stderr, "unimportable") {
		t.Errorf("mstudio + port: exit %d %q", r.code, r.stderr)
	}
	for _, args := range [][]string{
		{"team", "edit", "baker"}, // nothing to change
		{"team", "edit", "baker", "--ssh", "a@b", "--mstudio", "a@ssh.c.project.host"}, // both
		{"team", "edit", "baker", "--ssh", ""},                                         // no target
		{"team", "edit", "baker", "--mstudio", "me@x.de@a@ssh.c.project.host"},         // login included
		{"team", "edit", "baker", "--wp-root", "rel/path"},
		{"team", "edit", "nope", "--domain", "x.de"},
	} {
		if r := w.run(t, args...); r.code == 0 {
			t.Errorf("mandos %s should fail", strings.Join(args, " "))
		}
	}
	// Dry run: reports, writes nothing. The port goes away with the switch.
	r := w.run(t, "team", "edit", "baker", "--mstudio", "a-zz@ssh.lashorst.project.host", "--wp-root", "/html/baker", "--dry-run", "--json")
	var ch []struct{ Key, From, To string }
	if err := json.Unmarshal([]byte(r.stdout), &ch); err != nil || len(ch) != 4 {
		t.Fatalf("dry-run json: %v %q %s", err, r.stdout, r.stderr)
	}
	want := map[string][2]string{"mstudio": {"", "a-zz@ssh.lashorst.project.host"}, "port": {"2222", ""}, "ssh": {"u@baker.example", ""}, "wp_root": {"", "/html/baker"}}
	for _, c := range ch {
		if w, ok := want[c.Key]; !ok || w != [2]string{c.From, c.To} {
			t.Errorf("change %+v unexpected", c)
		}
	}
	if after, _ := os.ReadFile(w.team); string(after) != string(before) {
		t.Fatal("a refused edit or a dry run wrote the team file")
	}
	// The real switch: one write, id and comments kept.
	r = w.run(t, "team", "edit", "baker", "--mstudio", "a-zz@ssh.lashorst.project.host", "--wp-root", "/html/baker")
	if r.code != 0 || !strings.Contains(r.stdout, "port: 2222 → (none)") {
		t.Fatalf("edit: %d %s %s", r.code, r.stdout, r.stderr)
	}
	b, _ := os.ReadFile(w.team)
	if !strings.Contains(string(b), "# shared on Drive") || !strings.Contains(string(b), tidBaker) || strings.Contains(string(b), "u@baker.example") {
		t.Errorf("team file after switch:\n%s", b)
	}
	if r := w.run(t, "team", "edit", "baker", "--wp-root", "/html/baker"); r.stdout != "No changes.\n" {
		t.Errorf("no-op edit: %q", r.stdout)
	}
	// The colleague's next import: new target, and the old port is gone.
	if r := w.run(t, "client", "import", "--no-probe"); r.code != 0 {
		t.Fatalf("re-import: %s", r.stderr)
	}
	if got := w.get(t, "baker", "ssh"); got != "me@agentur.de@a-zz@ssh.lashorst.project.host" {
		t.Errorf("baker ssh after import = %q", got)
	}
	if got := w.get(t, "baker", "port"); got != "" {
		t.Errorf("baker port after switch to mStudio = %q, want none", got)
	}
	// And back to an agenturserver with a port.
	if r := w.run(t, "team", "edit", "baker", "--ssh", "u@new.example", "--port", "2200"); r.code != 0 {
		t.Fatalf("switch back: %s", r.stderr)
	}
	w.run(t, "client", "import", "--no-probe")
	if w.get(t, "baker", "ssh") != "u@new.example" || w.get(t, "baker", "port") != "2200" {
		t.Errorf("after switch back: ssh %q port %q", w.get(t, "baker", "ssh"), w.get(t, "baker", "port"))
	}
}
