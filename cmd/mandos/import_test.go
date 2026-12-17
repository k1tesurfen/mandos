package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const (
	tidAcme  = "11111111-1111-4111-8111-111111111111"
	tidBaker = "22222222-2222-4222-8222-222222222222"
	tidCafe  = "33333333-3333-4333-8333-333333333333"
)

// writeTeam writes the team file (the import source).
func (w *world) writeTeam(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(w.team, []byte("# shared on Drive\nclients:\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *world) get(t *testing.T, name, key string) string {
	t.Helper()
	return strings.TrimSpace(w.run(t, "client", "get", name, key).stdout)
}

const teamBody = `  acme:
    id: ` + tidAcme + `
    ssh: web@acme.example
    wp_root: /var/www/acme
  baker:
    id: ` + tidBaker + `
    ssh: u@baker.example
    port: "2222"
  cafe:
    id: ` + tidCafe + `
    mstudio: a-yyw56w@ssh.lashorst.project.host
    wp_root: /html/cafe
`

// Without a terminal: new entries are created, a name clash becomes <name>-team, the
// mStudio site waits for a login, nothing is asked and the team file is never written.
func TestImportNonInteractive(t *testing.T) {
	w := newWorld(t) // local: a pre-0.4.0 "acme" (different site, no id)
	w.writeTeam(t, teamBody)
	before, _ := os.ReadFile(w.team)
	r := w.run(t, "client", "import", "--no-probe")
	if r.code != 0 {
		t.Fatalf("import: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := w.run(t, "client", "list").stdout; got != "acme\nacme-team\nbaker\n" {
		t.Errorf("clients after import = %q", got)
	}
	if w.get(t, "acme", "ssh") != "u@acme.example" || w.get(t, "acme", "origin") == "team" {
		t.Error("the unrelated local acme was touched")
	}
	if w.get(t, "acme-team", "id") != tidAcme || w.get(t, "acme-team", "origin") != "team" || w.get(t, "acme-team", "ssh") != "web@acme.example" {
		t.Error("acme-team not imported with the team's id/fields")
	}
	if w.get(t, "baker", "port") != "2222" {
		t.Error("baker's port missing")
	}
	if !strings.Contains(r.stdout, "skipped") || !strings.Contains(r.stdout, "mstudio-user") {
		t.Errorf("mStudio site without login should be skipped with a hint:\n%s", r.stdout)
	}
	if after, _ := os.ReadFile(w.team); string(after) != string(before) {
		t.Error("import wrote the team file")
	}
	// Re-running changes nothing.
	r = w.run(t, "client", "import", "--no-probe")
	if !strings.Contains(r.stdout, "2 unchanged") || strings.Contains(r.stdout, "created") {
		t.Errorf("second import:\n%s", r.stdout)
	}
}

// Matching is by id: a renamed client stays linked; the team's fields win, the fields
// the team leaves unset stay local; removed clients stay removed until --include-ignored.
func TestImportUpdatesByIDAndRespectsTombstones(t *testing.T) {
	w := newWorld(t)
	w.run(t, "client", "remove", "acme")
	w.writeTeam(t, teamBody)
	w.run(t, "config", "init", "--mstudio-user", "me@agentur.de")
	if r := w.run(t, "client", "import", "--no-probe"); r.code != 0 {
		t.Fatalf("import: %s", r.stderr)
	}
	if got := w.get(t, "cafe", "ssh"); got != "me@agentur.de@a-yyw56w@ssh.lashorst.project.host" {
		t.Errorf("mStudio ssh = %q", got)
	}
	w.run(t, "client", "rename", "acme", "acme-shop")
	w.run(t, "client", "set", "acme-shop", "domain", "acme.de") // local-only field
	w.writeTeam(t, strings.Replace(teamBody, "web@acme.example", "web2@acme.example", 1))
	r := w.run(t, "client", "import", "--no-probe")
	if !strings.Contains(r.stdout, "web@acme.example → web2@acme.example") {
		t.Errorf("update not reported:\n%s", r.stdout)
	}
	if w.get(t, "acme-shop", "ssh") != "web2@acme.example" || w.get(t, "acme-shop", "domain") != "acme.de" {
		t.Error("team field not updated or local field lost")
	}
	// (has answers for the team's name too, so look at the list.)
	if l := w.run(t, "client", "list").stdout; l != "acme-shop\nbaker\ncafe\n" {
		t.Errorf("import re-created the renamed client under its team name: %q", l)
	}
	// The admin renames it in the team file: the colleague's own name stays.
	w.writeTeam(t, strings.Replace(strings.Replace(teamBody, "web@acme.example", "web2@acme.example", 1), "  acme:", "  acme-gmbh:", 1))
	if r := w.run(t, "client", "import", "--no-probe"); r.code != 0 ||
		w.run(t, "client", "list").stdout != "acme-shop\nbaker\ncafe\n" {
		t.Errorf("team rename changed the local name:\n%s%s", r.stdout, r.stderr)
	}
	// Removed locally → skipped, until --include-ignored.
	w.run(t, "client", "remove", "baker")
	if r := w.run(t, "client", "import", "--no-probe"); !strings.Contains(r.stdout, "ignored") || w.run(t, "client", "has", "baker").code == 0 {
		t.Errorf("tombstoned baker came back:\n%s", r.stdout)
	}
	w.run(t, "client", "import", "--no-probe", "--include-ignored")
	if w.run(t, "client", "has", "baker").code != 0 {
		t.Error("--include-ignored didn't bring baker back")
	}
	if b, _ := os.ReadFile(w.reg); strings.Contains(string(b), "- "+tidBaker) {
		t.Error("tombstone kept after --include-ignored")
	}
}

// A site the team dropped is kept (reported) without a terminal; --drop removes it.
func TestImportGone(t *testing.T) {
	w := newWorld(t)
	w.run(t, "client", "remove", "acme")
	w.writeTeam(t, teamBody)
	w.run(t, "client", "import", "--no-probe")
	w.writeTeam(t, strings.SplitAfter(teamBody, "port: \"2222\"\n")[1]) // only cafe left
	r := w.run(t, "client", "import", "--no-probe")
	if !strings.Contains(r.stdout, "kept") || w.run(t, "client", "has", "baker").code != 0 {
		t.Errorf("dropped baker should be kept + reported:\n%s", r.stdout)
	}
	w.run(t, "client", "import", "--no-probe", "--drop", "baker")
	if w.run(t, "client", "has", "baker").code == 0 {
		t.Error("--drop baker didn't remove it")
	}
}

// --dry-run --json is the plan the GUI shows; --link / --as carry its decisions.
func TestImportDryRunJSONAndGUIDecisions(t *testing.T) {
	w := newWorld(t)
	w.writeTeam(t, teamBody)
	before, _ := os.ReadFile(w.reg)
	r := w.run(t, "client", "import", "--dry-run", "--json")
	var plan []importResult
	if err := json.Unmarshal([]byte(r.stdout), &plan); err != nil || r.code != 0 {
		t.Fatalf("dry-run json: %v\n%s", err, r.stdout)
	}
	kinds := map[string]string{}
	for _, p := range plan {
		kinds[p.Team] = p.Action
	}
	if kinds["acme"] != "clash" || kinds["baker"] != "create" || kinds["cafe"] != "need-mstudio" {
		t.Errorf("plan = %v", kinds)
	}
	if after, _ := os.ReadFile(w.reg); string(after) != string(before) {
		t.Error("--dry-run wrote the registry")
	}
	r = w.run(t, "client", "import", "--no-probe", "--as", tidAcme+"=acme-live")
	if r.code != 0 || w.get(t, "acme-live", "id") != tidAcme {
		t.Errorf("--as: %s %s", r.stdout, r.stderr)
	}
	// --link: the local client takes the team's id.
	w2 := newWorld(t)
	w2.writeTeam(t, teamBody)
	w2.run(t, "client", "import", "--no-probe", "--link", tidAcme)
	if w2.get(t, "acme", "id") != tidAcme || w2.get(t, "acme", "ssh") != "web@acme.example" || w2.get(t, "acme", "cloud_folder") != "acme.de" {
		t.Error("--link didn't link the local acme (or lost its own fields)")
	}
}

func TestImportNeedsATeamFile(t *testing.T) {
	w := newWorld(t)
	if r := w.run(t, "client", "import"); r.code == 0 || !strings.Contains(r.stderr, "Drive mounted") {
		t.Errorf("missing team file: exit %d %q", r.code, r.stderr)
	}
	if r := w.runEnv(t, []string{"MANDOS_TEAM_CONFIG="}, "client", "import"); r.code == 0 || !strings.Contains(r.stderr, "config init") {
		t.Errorf("no team file configured: exit %d %q", r.code, r.stderr)
	}
}

// On a terminal: the clash and the mStudio login are asked; afterwards every server is
// probed and a missing key is pointed at setup-key --all.
func TestImportInteractiveAndProbe(t *testing.T) {
	w := newWizWorld(t)
	w.writeTeam(t, teamBody)
	// clash: not the same site → name "acme-prod"; mStudio login given.
	r := w.wiz(t, "me@agentur.de\nn\nacme-prod\n", "client", "import")
	if r.code != 0 {
		t.Fatalf("import: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if w.get(t, "acme-prod", "id") != tidAcme {
		t.Errorf("clash answer ignored:\n%s", r.stderr)
	}
	if w.get(t, "cafe", "ssh") != "me@agentur.de@a-yyw56w@ssh.lashorst.project.host" {
		t.Error("mStudio login not used")
	}
	if !strings.Contains(r.stdout, "key not installed") || !strings.Contains(r.stdout, "mStudio refused") ||
		!strings.Contains(r.stderr, "setup-key --all") {
		t.Errorf("probe results missing:\n%s\n%s", r.stdout, r.stderr)
	}
}

// setup-key --all: probes every server, installs only where the key is missing (one
// account shared by two clients is done once), and never touches mStudio sites.
func TestSetupKeyAll(t *testing.T) {
	w := newWizWorld(t)
	w.run(t, "client", "unset", "acme", "port") // the fake server listens on 22
	w.run(t, "client", "add", "acme2", "--ssh", "u@acme.example", "--no-wordpress", "--no-key")
	w.run(t, "client", "add", "cafe", "--ssh", "me@x.de@a-1@ssh.lashorst.project.host", "--no-wordpress", "--no-key")
	r := w.wiz(t, "2\n", "client", "setup-key", "--all") // two keys, none chosen: asked once
	if r.code != 0 {
		t.Fatalf("setup-key --all: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "Which one is yours") {
		t.Errorf("didn't ask for the key:\n%s", r.stderr)
	}
	if !strings.Contains(r.stdout, "[1/1] acme, acme2") || !strings.Contains(r.stdout, "key installed") || !strings.Contains(r.stdout, "mStudio (skipped)") {
		t.Errorf("output:\n%s", r.stdout)
	}
	log, _ := os.ReadFile(w.state + "/log")
	if strings.Count(string(log), "ssh-copy-id") != 1 || strings.Contains(string(log), "lashorst") && strings.Contains(string(log), "ssh-copy-id -o StrictHostKeyChecking=accept-new me@") {
		t.Errorf("want exactly one install, none on mStudio:\n%s", log)
	}
	// Second run: everything already works, nothing installed.
	r = w.wiz(t, "", "client", "setup-key", "--all")
	if r.code != 0 || !strings.Contains(r.stdout, "already set up") || strings.Contains(r.stdout, "[1/") {
		t.Errorf("second run:\n%s", r.stdout)
	}
	if r := w.run(t, "client", "setup-key", "cafe"); r.code == 0 || !strings.Contains(r.stderr, "mStudio profile") {
		t.Errorf("setup-key on an mStudio site: exit %d %q", r.code, r.stderr)
	}
}

// --auto (the GUI's background sync): new clients and team changes arrive, every
// decision (clash, dropped client, mStudio login) stays untouched and pending.
func TestImportAutoAppliesOnlyWhatNeedsNoDecision(t *testing.T) {
	w := newWorld(t) // local "acme" clashes with the team's acme
	w.writeTeam(t, teamBody)
	r := w.run(t, "client", "import", "--auto", "--no-probe", "--json")
	var res []importResult
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || r.code != 0 {
		t.Fatalf("auto: %v\n%s%s", err, r.stdout, r.stderr)
	}
	got := map[string]string{}
	for _, x := range res {
		got[x.Team] = x.Action
	}
	if got["baker"] != "created" || got["acme"] != "clash" || got["cafe"] != "need-mstudio" {
		t.Errorf("auto result = %v", got)
	}
	if w.run(t, "client", "list").stdout != "acme\nbaker\n" || w.get(t, "acme", "ssh") != "u@acme.example" {
		t.Error("auto touched the clashing local acme or created acme-team")
	}
	// The team changes baker and drops… nothing else: the change arrives.
	w.writeTeam(t, strings.Replace(teamBody, "u@baker.example", "u2@baker.example", 1))
	w.run(t, "client", "import", "--auto", "--no-probe")
	if w.get(t, "baker", "ssh") != "u2@baker.example" {
		t.Error("auto didn't apply the team change")
	}
	// A dropped client is kept and reported, never removed by --auto.
	w.writeTeam(t, strings.SplitAfter(teamBody, "port: \"2222\"\n")[0][:strings.Index(teamBody, "  baker:")])
	if r := w.run(t, "client", "import", "--auto", "--no-probe"); !strings.Contains(r.stdout, "gone") || w.run(t, "client", "has", "baker").code != 0 {
		t.Errorf("auto removed or hid the dropped client:\n%s", r.stdout)
	}
	if r := w.run(t, "client", "import", "--auto", "--drop", "baker"); r.code == 0 {
		t.Error("--auto with a decision flag must be refused")
	}
}
