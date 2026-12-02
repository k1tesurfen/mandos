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
