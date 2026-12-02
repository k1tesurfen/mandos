package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Isolate from the real ~/.config/mandos + ambient MANDOS_* env.
func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "mandos-client-test")
	os.Setenv("MANDOS_CONFIG", filepath.Join(dir, "mandos.yml"))
	os.Setenv("MANDOS_CLIENTS", filepath.Join(dir, "clients.yml"))
	os.Unsetenv("MANDOS_TEAM_CONFIG")
	os.Unsetenv("MANDOS_CLOUD_BASE")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// teamFile writes a (local) registry file, points MANDOS_CLIENTS at it, and isolates
// the local config. Returns the registry file path. (The name predates 0.4.0, when the
// registry lived in the team file.)
func teamFile(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	f := filepath.Join(dir, "team.yml")
	if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANDOS_CONFIG", filepath.Join(dir, "local.yml"))
	t.Setenv("MANDOS_CLIENTS", f)
	return f
}

func TestValidName(t *testing.T) {
	for _, n := range []string{"acme", "acme-dev", "a1", "x", "buy-my-site", "site123"} {
		if !ValidName(n) {
			t.Errorf("ValidName(%q) = false, want true", n)
		}
	}
	for _, n := range []string{"", "-lead", "trail-", "Bad_Name", "UPPER", "a b", "under_score", "dot.name"} {
		if ValidName(n) {
			t.Errorf("ValidName(%q) = true, want false", n)
		}
	}
}

func TestSetGetRoundTrip(t *testing.T) {
	teamFile(t, "clients:\n  acme:\n    ssh: u@a\n    wp_root: /var/www/a\n")

	if err := Set("acme", "local_host", "acme.test"); err != nil {
		t.Fatal(err)
	}
	if v, err := GetField("acme", "local_host"); err != nil || v != "acme.test" {
		t.Errorf("GetField(local_host) = %q, %v", v, err)
	}
	if v, _ := GetField("acme", "ssh"); v != "u@a" {
		t.Errorf("GetField(ssh) = %q", v)
	}
	// Missing field → empty, no error.
	if v, err := GetField("acme", "nope"); err != nil || v != "" {
		t.Errorf("GetField(missing) = %q, %v", v, err)
	}
	// Missing client → error.
	if _, err := GetField("ghost", "ssh"); err == nil {
		t.Error("GetField on unknown client should error")
	}
}

func TestSetCreatesClientAndListPreservesOrder(t *testing.T) {
	teamFile(t, "clients:\n  acme:\n    ssh: u@a\n    wp_root: /v\n")

	if err := Set("newco", "ssh", "u@new"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Has("newco"); !ok {
		t.Error("Has(newco) = false after Set")
	}
	names, err := List()
	if err != nil {
		t.Fatal(err)
	}
	// Existing entries keep file order; a new client is appended.
	if len(names) != 2 || names[0] != "acme" || names[1] != "newco" {
		t.Errorf("List() = %v, want [acme newco]", names)
	}
}

func TestCommentPreservation(t *testing.T) {
	content := "# HANDS OFF — managed by mandos\n" +
		"clients:\n" +
		"  acme:\n" +
		"    ssh: u@a   # the prod box\n" +
		"    wp_root: /v\n"
	f := teamFile(t, content)

	if err := Set("acme", "wp_root", "/var/www/new"); err != nil { // edit existing field
		t.Fatal(err)
	}
	if err := Set("baker", "ssh", "u@b"); err != nil { // append a new client
		t.Fatal(err)
	}
	out, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"# HANDS OFF", "# the prod box", "/var/www/new", "u@b"} {
		if !strings.Contains(s, want) {
			t.Errorf("edited file missing %q:\n%s", want, s)
		}
	}
}

func TestUnsetAndRemove(t *testing.T) {
	teamFile(t, "clients:\n  acme:\n    ssh: u@a\n    wp_root: /v\n    domain: acme.com\n")

	if err := Unset("acme", "domain"); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetField("acme", "domain"); v != "" {
		t.Errorf("domain after Unset = %q, want empty", v)
	}
	// Unset of a missing key is a no-op (no error).
	if err := Unset("acme", "not-there"); err != nil {
		t.Errorf("Unset missing key: %v", err)
	}
	if err := Remove("acme"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Has("acme"); ok {
		t.Error("acme still present after Remove")
	}
	// Remove of a missing client errors (mirrors the CLI).
	if err := Remove("ghost"); err == nil {
		t.Error("Remove(ghost) should error")
	}
}

func TestGetTypedAndExtra(t *testing.T) {
	teamFile(t, "clients:\n"+
		"  acme:\n"+
		"    ssh: u@a\n"+
		"    wp_root: /v\n"+
		"    cloud_folder: acme.de\n"+
		"    deactivate_plugins:\n"+
		"      - some-plugin\n")

	c, err := Get("acme")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "acme" || c.SSH != "u@a" || c.WPRoot != "/v" || c.CloudFolder != "acme.de" {
		t.Errorf("Get() = %+v", c)
	}
	// Unknown (tool-specific) fields survive in Extra.
	if _, ok := c.Extra["deactivate_plugins"]; !ok {
		t.Errorf("deactivate_plugins missing from Extra: %+v", c.Extra)
	}
	if _, err := Get("ghost"); err == nil {
		t.Error("Get(ghost) should error")
	}
}

func TestGetMap(t *testing.T) {
	teamFile(t, "clients:\n  acme:\n    ssh: u@a\n    wp_root: /v\n")
	m, err := GetMap("acme")
	if err != nil {
		t.Fatal(err)
	}
	if m["ssh"] != "u@a" || m["wp_root"] != "/v" {
		t.Errorf("GetMap() = %v", m)
	}
}

// Since 0.4.0 the registry is local: a configured team file — even a missing one (Drive
// unmounted) — never affects reads or writes.
func TestRegistryIgnoresTheTeamFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MANDOS_CONFIG", filepath.Join(dir, "local.yml"))
	t.Setenv("MANDOS_CLIENTS", filepath.Join(dir, "sub", "clients.yml"))
	t.Setenv("MANDOS_TEAM_CONFIG", filepath.Join(dir, "gone.yml"))
	if names, err := List(); err != nil || len(names) != 0 {
		t.Fatalf("List() on a fresh machine = %v, %v; want empty, no error", names, err)
	}
	if err := Set("acme", "ssh", "u@a"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if v, _ := GetField("acme", "ssh"); v != "u@a" {
		t.Errorf("ssh = %q", v)
	}
}

// `clients: {}` (how a fresh file often starts) must not turn new entries into one-line
// flow YAML.
func TestSetOnEmptyFlowMapWritesBlockStyle(t *testing.T) {
	f := teamFile(t, "clients: {}\n")
	if err := Set("acme", "ssh", "u@a"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(f)
	if strings.Contains(string(b), "{") {
		t.Errorf("flow style leaked:\n%s", b)
	}
}

func TestFind(t *testing.T) {
	teamFile(t, `clients:
  muster-gmbh-shop:
    ssh: p1@ssh.mittwald.de
    domain: shop.muster-gmbh.de
  muster-gmbh:
    ssh: p2@ssh.mittwald.de
    domain: www.muster-gmbh.de
  acme:
    ssh: ubuntu@acme.example
    cloud_folder: Acme.com
`)
	cases := []struct {
		text string
		want string
	}{
		{"muster-gmbh.de", "muster-gmbh muster-gmbh-shop"}, // exact domain first
		{"https://www.Muster-GmbH.de/kontakt", "muster-gmbh muster-gmbh-shop"},
		{"muster-gmbh", "muster-gmbh muster-gmbh-shop"}, // exact name first
		{"acme.com", "acme"},                         // via cloud_folder
		{"ubuntu@acme", "acme"},                      // via ssh
		{"mittwald", "muster-gmbh-shop muster-gmbh"}, // partial only: registry order
		{"nothing-here", ""},
	}
	for _, c := range cases {
		found, err := Find(c.text)
		if err != nil {
			t.Fatalf("Find(%q): %v", c.text, err)
		}
		var names []string
		for _, f := range found {
			names = append(names, f.Name)
		}
		if got := strings.Join(names, " "); got != c.want {
			t.Errorf("Find(%q) = %q, want %q", c.text, got, c.want)
		}
	}
	if _, err := Find("  "); err == nil {
		t.Error("Find of blank text should be an error")
	}
}

func TestAllKeepsOrderAndFields(t *testing.T) {
	teamFile(t, "clients:\n  zed:\n    ssh: u@z\n    port: \"2222\"\n  alpha:\n    ssh: u@a\n    wp_root: /a\n")
	all, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Name != "zed" || all[0].Port != "2222" || all[1].WPRoot != "/a" {
		t.Errorf("All() = %+v", all)
	}
}

// `clients:` with nothing under it (null) must take new entries.
func TestSetOnNullClients(t *testing.T) {
	f := teamFile(t, "# c\nclients:\n")
	if err := Set("acme", "ssh", "u@a"); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetField("acme", "ssh"); v != "u@a" {
		b, _ := os.ReadFile(f)
		t.Errorf("ssh = %q, file:\n%s", v, b)
	}
}
