package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func scanJSON(t *testing.T, r result) scanResult {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit %d\nstderr:\n%s", r.code, r.stderr)
	}
	var s scanResult
	if err := json.Unmarshal([]byte(r.stdout), &s); err != nil {
		t.Fatalf("stdout is not JSON (%v):\n%s", err, r.stdout)
	}
	return s
}

// Port 22 is closed, 2222 answers; the key isn't there yet and gets installed (the
// tools' chatter stays off stdout); one real site + a staging copy → the site is the
// pick, its domain comes from the URL, and the Drive folder of that name is found.
func TestServerScanFindsEverything(t *testing.T) {
	w := newWizWorld(t)
	w.openPort = "2222"
	t.Setenv("FAKE_WP_ONE", "1")
	s := scanJSON(t, w.wiz(t, "", "server", "scan", "ssh web1@srv.example.com", "--json"))
	if s.Target != "web1@srv.example.com" || s.Port != "2222" || s.Reach != "ok" || s.Login != "installed" {
		t.Errorf("target/port/reach/login = %q %q %q %q", s.Target, s.Port, s.Reach, s.Login)
	}
	if !s.Searched || len(s.WordPress) != 2 || s.Pick != 0 || !s.WordPress[1].Copy {
		t.Fatalf("wordpress = %+v pick %d", s.WordPress, s.Pick)
	}
	if s.Domain != "site-a.de" || s.WordPress[0].Domain != "site-a.de" {
		t.Errorf("domain = %q", s.Domain)
	}
	if s.Cloud == nil || !s.Cloud.Mounted || s.Cloud.Exact != "site-a.de" {
		t.Errorf("cloud = %+v", s.Cloud)
	}
	// A second scan: the key works now.
	if s := scanJSON(t, w.wiz(t, "", "server", "scan", "web1@srv.example.com:2222", "--json")); s.Login != "ok" {
		t.Errorf("second scan login = %q", s.Login)
	}
}

// Two real sites: no pick, no domain, no folder guess.
func TestServerScanSeveralSites(t *testing.T) {
	w := newWizWorld(t)
	s := scanJSON(t, w.wiz(t, "", "server", "scan", "web1@srv.example.com", "--json"))
	if s.Port != "" || len(s.WordPress) != 3 || s.Pick != -1 || s.Domain != "" || s.Cloud != nil {
		t.Errorf("port %q, %d installs, pick %d, domain %q, cloud %+v", s.Port, len(s.WordPress), s.Pick, s.Domain, s.Cloud)
	}
	if b := s.WordPress[1]; b.Root != "/html/site-b" || b.URL != "" || b.Domain != "" || !s.WordPress[2].Copy {
		t.Errorf("site-b without wp-cli URL second, the copy last: %+v", s.WordPress)
	}
}

func TestServerScanUnreachableAndNoKey(t *testing.T) {
	w := newWizWorld(t)
	w.openPort = "2200"
	s := scanJSON(t, w.wiz(t, "", "server", "scan", "web1@srv.example.com", "--json"))
	if s.Reach != "unreachable" || s.Login != "skipped" || s.Searched {
		t.Errorf("unreachable: %+v", s)
	}
	// An explicit port is the only one tried.
	w.openPort = "2222"
	if s := scanJSON(t, w.wiz(t, "", "server", "scan", "web1@srv.example.com", "--port", "22", "--json")); s.Reach != "unreachable" {
		t.Errorf("--port 22 tried other ports: %+v", s)
	}
	s = scanJSON(t, w.wiz(t, "", "server", "scan", "web1@srv.example.com", "--no-key", "--json"))
	if s.Reach != "ok" || s.Login != "missing" || s.Searched {
		t.Errorf("--no-key: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(w.state, "key_installed")); err == nil {
		t.Error("--no-key installed the key")
	}
	if r := w.wiz(t, "", "server", "scan", "srv.example.com", "--json"); r.code == 0 {
		t.Error("a login without user was accepted")
	}
}

func TestCloudFolders(t *testing.T) {
	w := newWizWorld(t)
	r := w.run(t, "cloud", "folders", "--match", "https://www.Site-A.de/", "--json")
	var s folderSuggest
	if err := json.Unmarshal([]byte(r.stdout), &s); err != nil || r.code != 0 {
		t.Fatalf("exit %d %v\n%s", r.code, err, r.stdout)
	}
	if s.Exact != "site-a.de" || s.Domain != "site-a.de" || len(s.Matches) != 1 {
		t.Errorf("match = %+v", s)
	}
	if r := w.run(t, "cloud", "folders"); r.stdout != "other-project\nsite-a.de\nsite-b.com\n" {
		t.Errorf("all folders = %q", r.stdout)
	}
	if r := w.run(t, "cloud", "folders", "--match", "nothing.de", "--json"); !strings.Contains(r.stdout, `"exact": ""`) {
		t.Errorf("no match = %s", r.stdout)
	}
	w.cloud = filepath.Join(w.dir, "gone")
	if r := w.run(t, "cloud", "folders", "--json"); r.code != 0 || !strings.Contains(r.stdout, `"mounted": false`) {
		t.Errorf("unmounted: exit %d %s", r.code, r.stdout)
	}
}

// A local client follows the folder locally; a team client in the team file (no admin
// switch needed), so the next import keeps it; a missing folder changes nothing.
func TestCloudFollow(t *testing.T) {
	w := newWizWorld(t)
	os.MkdirAll(filepath.Join(w.cloud, "acme-neu.de"), 0o755)
	if r := w.run(t, "cloud", "follow", "acme", "https://www.missing.de"); r.code == 0 || !strings.Contains(r.stderr, "nothing changed") {
		t.Errorf("missing folder: exit %d %s", r.code, r.stderr)
	}
	if w.get(t, "acme", "cloud_folder") != "acme.de" {
		t.Error("missing folder changed the client")
	}
	if r := w.run(t, "cloud", "follow", "acme", "www.acme-neu.de"); r.code != 0 || r.stdout != "" {
		t.Fatalf("local follow: exit %d %q %s", r.code, r.stdout, r.stderr)
	}
	if w.get(t, "acme", "cloud_folder") != "acme-neu.de" || w.get(t, "acme", "domain") != "acme-neu.de" {
		t.Error("local follow didn't set the fields")
	}

	w.writeTeam(t, teamBody)
	if r := w.run(t, "client", "import", "--auto", "--no-probe"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	if r := w.run(t, "cloud", "follow", "baker", "acme-neu.de"); r.code != 0 {
		t.Fatalf("team follow: %s", r.stderr)
	}
	b, _ := os.ReadFile(w.team)
	if !strings.Contains(string(b), "cloud_folder: acme-neu.de") || !strings.Contains(string(b), "domain: acme-neu.de") {
		t.Errorf("team file not changed:\n%s", b)
	}
	w.run(t, "client", "import", "--auto", "--no-probe")
	if w.get(t, "baker", "cloud_folder") != "acme-neu.de" || w.get(t, "baker", "origin") != "team" {
		t.Error("the import undid the follow")
	}
}
