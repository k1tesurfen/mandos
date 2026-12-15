package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Real public keys (generated for these tests; the private halves were thrown away).
const (
	annaPub  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKRy2+CQHekZk9PYy5N3wuaLh7FQXxs2fwYp/HCPTXzB anna@mac"
	bobPub   = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINXKGHIFSwqECHpzV1/XliF3BgdCN1XyEMEWn4WwvCMa bob@mac"
	adminPub = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDiHIpkBB3qG+kGcBn3qBRrNF3YEYOoWt2FDy2PCaQnF admin@mac"
	oldPub   = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCsQIsamxKiFApxbbNoKQUeCzk7KSSqiadZuJV9dLN/LG4E3WHR84bmrR7umJAKUggF57CCEW6vWZyjWle/NUGlhqidDAEAJfphsfeX+5i1/iOUFzLf9cvDjsxjnSCwFprdqasvAwrIGpEPog+M87Qik9X13Kn3ruV9uSyY3QeLBV24UaorqgGuoByxvB3QkYkv3s4cMW46k+F9GCSruucfHn4I3dJ/r5tGDWFu9zdoYQi1Bh0K9CQ7807RWEHPyX9Pd1wmT5aZ+zGeUiq09zXo+3+VFT1v341jo4o1QXUP9yb5C99QWheV/Xuj7PzEcE4vKHHSmG7c1JHD1CLn0nlN old-colleague@mac"
)

// fakeServers is an ssh that plays several servers: each target's home is a folder
// under $FAKE_SERVERS; `sh -s` runs the piped script there for real (so the read and
// write scripts are exercised), `true` is the login probe. A file "deny" in a home
// makes logins there fail (like a key that stopped working); "offline" refuses the
// connection.
const fakeServers = `#!/bin/bash
target=""; rest=()
while [ $# -gt 0 ]; do
  case "$1" in
    -o|-p|-i|-l|-S|-F) shift 2 ;;
    -*) shift ;;
    *) if [ -z "$target" ]; then target="$1"; else rest+=("$1"); fi; shift ;;
  esac
done
home="$FAKE_SERVERS/$target"
[ -d "$home" ] || { echo "ssh: Could not resolve hostname ${target#*@}" >&2; exit 255; }
[ -f "$home/offline" ] && { echo "ssh: connect to host ${target#*@} port 22: Connection refused" >&2; exit 255; }
[ -f "$home/deny" ] && { echo "$target: Permission denied (publickey)." >&2; exit 255; }
case "${rest[*]}" in
  true) exit 0 ;;
  "sh -s") HOME="$home" exec sh -s ;;
esac
echo "fake ssh: unexpected command ${rest[*]}" >&2; exit 1
`

type keysWorld struct {
	*world
	servers string
	env     []string
}

func newKeysWorld(t *testing.T) *keysWorld {
	w := &keysWorld{world: newWorld(t)}
	bin := filepath.Join(w.dir, "bin")
	home := filepath.Join(w.dir, "home")
	w.servers = filepath.Join(w.dir, "servers")
	for _, d := range []string{bin, filepath.Join(home, ".ssh"), w.servers} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(bin, "ssh"), []byte(fakeServers), 0o755)
	os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519.pub"), []byte(adminPub+"\n"), 0o644)
	w.env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + home, "FAKE_SERVERS=" + w.servers, "SSH_AUTH_SOCK=",
		"MANDOS_MUX_DIR=" + filepath.Join(w.dir, "mux")}
	w.writeTeam(t, `  acme:
    id: `+tidAcme+`
    ssh: u@acme.example
    wp_root: /html/acme
  acme-shop:
    id: 44444444-4444-4444-8444-444444444444
    ssh: u@acme.example
    no_wp: x
  baker:
    id: `+tidBaker+`
    ssh: b@baker.example
  cafe:
    id: `+tidCafe+`
    mstudio: a-yyw56w@ssh.lashorst.project.host
`)
	// acme already has the admin's key and a forgotten old one; baker has only the admin's.
	w.server(t, "u@acme.example", adminPub+"\n"+oldPub+"\n")
	w.server(t, "b@baker.example", adminPub+"\n")
	if r := w.run(t, "config", "init", "--admin", "yes"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	return w
}

func (w *keysWorld) server(t *testing.T, target, authorizedKeys string) {
	t.Helper()
	d := filepath.Join(w.servers, target, ".ssh")
	os.MkdirAll(d, 0o700)
	if err := os.WriteFile(filepath.Join(d, "authorized_keys"), []byte(authorizedKeys), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (w *keysWorld) keysOn(t *testing.T, target string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(w.servers, target, ".ssh", "authorized_keys"))
	return string(b)
}

func (w *keysWorld) m(t *testing.T, args ...string) result {
	t.Helper()
	return w.runEnv(t, w.env, args...)
}

func marked(pub, person string) string {
	f := strings.Fields(pub)
	return f[0] + " " + f[1] + " mandos:" + person
}

func TestTeamKeysEndToEnd(t *testing.T) {
	w := newKeysWorld(t)

	// People: refused inputs first.
	for _, args := range [][]string{
		{"team", "person", "add", "Anna", annaPub},
		{"team", "person", "add", "anna", "-----BEGIN OPENSSH PRIVATE KEY----- abc"},
		{"team", "person", "add", "anna", annaPub[:50]},
	} {
		if r := w.m(t, args...); r.code == 0 {
			t.Errorf("mandos %s should fail", strings.Join(args, " "))
		}
	}
	// The key pasted unquoted (several words) works; the fingerprint is printed.
	r := w.m(t, append([]string{"team", "person", "add", "anna"}, strings.Fields(annaPub)...)...)
	if r.code != 0 || !strings.Contains(r.stdout, "SHA256:etCIT1Yaq4QT3uRlWLYNqUzCGwEfFinh+qKXZGgERMA") {
		t.Fatalf("add anna: %s %s", r.stdout, r.stderr)
	}
	w.m(t, "team", "person", "add", "bob", bobPub)
	if r := w.m(t, "team", "person", "add", "bobby", bobPub); r.code == 0 || !strings.Contains(r.stderr, "already belongs to bob") {
		t.Errorf("same key twice: %q", r.stderr)
	}
	if r := w.m(t, "team", "person", "access", "anna", "cafe"); r.code == 0 || !strings.Contains(r.stderr, "mStudio") {
		t.Errorf("mStudio access must be refused: %q", r.stderr)
	}
	w.m(t, "team", "person", "access", "anna", "--all")
	w.m(t, "team", "person", "access", "bob", "acme")
	b, _ := os.ReadFile(w.team)
	if !strings.Contains(string(b), "people:") || !strings.Contains(string(b), "access: all") || !strings.Contains(string(b), "# shared on Drive") {
		t.Errorf("team file:\n%s", b)
	}
	// Import still works with a people section (it only reads clients).
	if r := w.m(t, "client", "import", "--dry-run", "--no-probe"); r.code != 0 {
		t.Errorf("import with people section: %s", r.stderr)
	}

	// Plan: acme (one account for acme + acme-shop) gets anna + bob, baker gets anna.
	r = w.m(t, "team", "keys", "plan", "--json")
	var p struct {
		Accounts []struct {
			Target, Status string
			Clients        []string
			Add, Unknown   []struct{ Person, Fingerprint string }
		}
		Mstudio []string
	}
	if err := json.Unmarshal([]byte(r.stdout), &p); err != nil {
		t.Fatalf("plan json: %v\n%s\n%s", err, r.stdout, r.stderr)
	}
	if len(p.Accounts) != 2 || len(p.Mstudio) != 1 || p.Mstudio[0] != "cafe" {
		t.Fatalf("plan = %+v", p)
	}
	if a := p.Accounts[0]; a.Target != "u@acme.example" || len(a.Clients) != 2 || len(a.Add) != 2 || len(a.Unknown) != 2 {
		t.Errorf("acme plan = %+v (admin + old key are 'unknown', left alone)", a)
	}
	if a := p.Accounts[1]; len(a.Add) != 1 || a.Add[0].Person != "anna" {
		t.Errorf("baker plan = %+v", a)
	}
	if w.keysOn(t, "u@acme.example") != adminPub+"\n"+oldPub+"\n" {
		t.Fatal("plan wrote something")
	}

	// Apply needs --yes without a terminal.
	if r := w.m(t, "team", "keys", "apply"); r.code == 0 || !strings.Contains(r.stderr, "--yes") {
		t.Errorf("apply without --yes: %d %q", r.code, r.stderr)
	}
	if r := w.m(t, "team", "keys", "apply", "--yes"); r.code != 0 {
		t.Fatalf("apply: %s\n%s", r.stdout, r.stderr)
	}
	acme := w.keysOn(t, "u@acme.example")
	if acme != adminPub+"\n"+oldPub+"\n"+marked(annaPub, "anna")+"\n"+marked(bobPub, "bob")+"\n" {
		t.Errorf("acme after apply:\n%s", acme)
	}
	if bk, _ := os.ReadFile(filepath.Join(w.servers, "u@acme.example", ".ssh", "authorized_keys.mandos-backup")); string(bk) != adminPub+"\n"+oldPub+"\n" {
		t.Errorf("backup = %q", bk)
	}
	if fi, _ := os.Stat(filepath.Join(w.servers, "u@acme.example", ".ssh", "authorized_keys")); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if r := w.m(t, "team", "keys", "plan"); !strings.Contains(r.stdout, "0 server account(s) to change, 2 up to date") {
		t.Errorf("second plan:\n%s", r.stdout)
	}

	// Revoke: bob loses acme; only his marked line goes — admin + old key stay.
	// (through --json, as the GUI does it: one outcome per account)
	w.m(t, "team", "person", "access", "bob", "--none")
	if r := w.m(t, "team", "keys", "apply", "--json"); r.code == 0 || !strings.Contains(r.stderr, "--yes") {
		t.Errorf("apply --json without --yes: %d %q", r.code, r.stderr)
	}
	r = w.m(t, "team", "keys", "apply", "--yes", "--json")
	if r.code != 0 {
		t.Fatalf("apply revoke: %s %s", r.stdout, r.stderr)
	}
	var applied struct {
		Accounts []struct {
			Target, Outcome string
			Remove          []struct{ Person string }
		}
	}
	if err := json.Unmarshal([]byte(r.stdout), &applied); err != nil {
		t.Fatalf("apply json: %v\n%s", err, r.stdout)
	}
	for _, a := range applied.Accounts {
		want := "unchanged"
		if a.Target == "u@acme.example" {
			want = "written"
			if len(a.Remove) != 1 || a.Remove[0].Person != "bob" {
				t.Errorf("acme remove = %+v", a.Remove)
			}
		}
		if a.Outcome != want {
			t.Errorf("%s outcome = %q, want %q", a.Target, a.Outcome, want)
		}
	}
	if got := w.keysOn(t, "u@acme.example"); got != adminPub+"\n"+oldPub+"\n"+marked(annaPub, "anna")+"\n" {
		t.Errorf("acme after revoke:\n%s", got)
	}

	// The admin listed as a person and then removed: their own key is never taken away.
	w.m(t, "team", "person", "add", "me", adminPub)
	w.m(t, "team", "person", "access", "me", "--all")
	w.m(t, "team", "keys", "apply", "--yes") // adopts the admin's plain line (marker added)
	if !strings.Contains(w.keysOn(t, "b@baker.example"), marked(adminPub, "me")) {
		t.Fatalf("admin line not adopted:\n%s", w.keysOn(t, "b@baker.example"))
	}
	w.m(t, "team", "person", "remove", "me")
	r = w.m(t, "team", "keys", "plan")
	if !strings.Contains(r.stdout, "your own key — kept") || strings.Contains(r.stdout, "− me") {
		t.Errorf("own key plan:\n%s", r.stdout)
	}

	// Lockout guard: if the admin can't log in after writing, the old file comes back.
	before := w.keysOn(t, "b@baker.example")
	w.m(t, "team", "person", "access", "anna", "acme") // anna leaves baker
	denyAfterWrite := filepath.Join(w.dir, "bin", "ssh")
	os.WriteFile(denyAfterWrite, []byte(strings.Replace(fakeServers, `case "${rest[*]}" in
  true) exit 0 ;;`, `case "${rest[*]}" in
  true) if [ "$target" = b@baker.example ]; then echo "$target: Permission denied (publickey)." >&2; exit 255; fi; exit 0 ;;`, 1)), 0o755)
	r = w.m(t, "team", "keys", "apply", "--yes")
	if r.code == 0 || !strings.Contains(r.stdout, "previous file was restored") {
		t.Errorf("lockout guard: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if got := w.keysOn(t, "b@baker.example"); got != before {
		t.Errorf("baker not restored:\n%s\nwant\n%s", got, before)
	}
	if !strings.Contains(w.keysOn(t, "u@acme.example"), "mandos:anna") {
		t.Error("acme (unaffected) lost anna")
	}

	// An unreachable server is reported, never fatal for the others.
	os.WriteFile(filepath.Join(w.dir, "bin", "ssh"), []byte(fakeServers), 0o755)
	os.WriteFile(filepath.Join(w.servers, "b@baker.example", "offline"), nil, 0o644)
	if r := w.m(t, "team", "keys", "plan"); r.code != 0 || !strings.Contains(r.stdout, "unreachable") {
		t.Errorf("offline server: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := w.m(t, "team", "keys", "apply", "--yes", "--json"); r.code != 0 || !strings.Contains(r.stdout, `"outcome": "skipped"`) {
		t.Errorf("offline server, apply --json: %d\n%s%s", r.code, r.stdout, r.stderr)
	}

	// people --json
	r = w.m(t, "team", "people", "--json")
	var ppl []personJSON
	if err := json.Unmarshal([]byte(r.stdout), &ppl); err != nil || len(ppl) != 2 || ppl[0].Name != "anna" || len(ppl[0].Access) != 1 || ppl[0].Access[0].Name != "acme" {
		t.Errorf("people json: %v %s", err, r.stdout)
	}
}

func TestTeamKeysNeedAdmin(t *testing.T) {
	w := newKeysWorld(t)
	w.m(t, "config", "init", "--admin", "no")
	for _, args := range [][]string{{"team", "people"}, {"team", "person", "add", "anna", annaPub}, {"team", "keys", "plan"}} {
		if r := w.m(t, args...); r.code == 0 || !strings.Contains(r.stderr, "admin") {
			t.Errorf("mandos %s without admin: %d %q", strings.Join(args, " "), r.code, r.stderr)
		}
	}
}

// The read is byte-exact: with and without a final newline, empty, missing.
func TestReadAuthorizedKeysExact(t *testing.T) {
	w := newKeysWorld(t)
	for _, c := range []string{adminPub + "\n", adminPub, "", adminPub + "\n\n# x"} {
		w.server(t, "u@acme.example", c)
		var got, sum string
		var err error
		func() {
			for _, kv := range w.env {
				k, v, _ := strings.Cut(kv, "=")
				t.Setenv(k, v)
			}
			got, sum, err = readAuthorizedKeys("u@acme.example", "")
		}()
		if err != nil || got != c || sum == "NONE" {
			t.Errorf("read %q → %q (%s) %v", c, got, sum, err)
		}
	}
	os.Remove(filepath.Join(w.servers, "u@acme.example", ".ssh", "authorized_keys"))
	for _, kv := range w.env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	if got, sum, err := readAuthorizedKeys("u@acme.example", ""); err != nil || got != "" || sum != "NONE" {
		t.Errorf("missing file: %q %q %v", got, sum, err)
	}
}

// Some hosts answer completely but report exit 255 (IONOS, first command over a new
// shared connection): the end marker decides, so plan and apply still work.
func TestTeamKeysToleratesExit255WithFullOutput(t *testing.T) {
	w := newKeysWorld(t)
	os.WriteFile(filepath.Join(w.dir, "bin", "ssh"), []byte(strings.Replace(fakeServers,
		`"sh -s") HOME="$home" exec sh -s ;;`, `"sh -s") HOME="$home" sh -s; exit 255 ;;`, 1)), 0o755)
	w.m(t, "team", "person", "add", "anna", annaPub)
	w.m(t, "team", "person", "access", "anna", "baker")
	if r := w.m(t, "team", "keys", "apply", "--yes"); r.code != 0 {
		t.Fatalf("apply: %s\n%s", r.stdout, r.stderr)
	}
	if got := w.keysOn(t, "b@baker.example"); got != adminPub+"\n"+marked(annaPub, "anna")+"\n" {
		t.Errorf("baker:\n%s", got)
	}
}

// Review findings: a broken people list never turns into "remove their key everywhere",
// and one account written two ways ("" vs "22", case) is ONE account.
func TestTeamKeysRefuseBrokenPeopleAndMergeAccounts(t *testing.T) {
	w := newKeysWorld(t)
	w.m(t, "team", "person", "add", "anna", annaPub)
	w.m(t, "team", "person", "access", "anna", "acme")
	w.m(t, "team", "person", "add", "bob", bobPub)
	w.m(t, "team", "person", "access", "bob", "acme-shop")
	// acme-shop: same account, written with port 22 and another case.
	b, _ := os.ReadFile(w.team)
	body := strings.Replace(string(b), "id: 44444444-4444-4444-8444-444444444444\n    ssh: u@acme.example", "id: 44444444-4444-4444-8444-444444444444\n    ssh: u@ACME.example\n    port: \"22\"", 1)
	os.WriteFile(w.team, []byte(body), 0o644)
	// the fake server answers for the canonical spelling only
	os.Symlink(filepath.Join(w.servers, "u@acme.example"), filepath.Join(w.servers, "u@ACME.example"))
	if r := w.m(t, "team", "keys", "apply", "--yes"); r.code != 0 {
		t.Fatalf("apply: %s\n%s", r.stdout, r.stderr)
	}
	got := w.keysOn(t, "u@acme.example")
	if !strings.Contains(got, "mandos:anna") || !strings.Contains(got, "mandos:bob") {
		t.Fatalf("one account must get both:\n%s", got)
	}
	if r := w.m(t, "team", "keys", "plan"); !strings.Contains(r.stdout, "0 server account(s) to change") {
		t.Errorf("flip-flop: second plan wants changes:\n%s", r.stdout)
	}

	// Break bob's stored key by hand: apply refuses instead of removing him.
	b, _ = os.ReadFile(w.team)
	os.WriteFile(w.team, []byte(strings.Replace(string(b), strings.Fields(bobPub)[1], strings.Fields(bobPub)[1][:30], 1)), 0o644)
	if r := w.m(t, "team", "keys", "apply", "--yes"); r.code == 0 || !strings.Contains(r.stderr, "problems") {
		t.Errorf("apply with a broken key: %d %s", r.code, r.stderr)
	}
	if !strings.Contains(w.keysOn(t, "u@acme.example"), "mandos:bob") {
		t.Error("bob was removed although only his stored key was damaged")
	}
	// Same for an access value that isn't understood.
	os.WriteFile(w.team, []byte(strings.Replace(body, "access: all", "access: All", 1)), 0o644)
	b, _ = os.ReadFile(w.team)
	os.WriteFile(w.team, []byte(strings.Replace(string(b), "people:\n", "people:\n  carl:\n    keys: []\n    access: everything\n", 1)), 0o644)
	if r := w.m(t, "team", "keys", "apply", "--yes"); r.code == 0 || !strings.Contains(r.stdout, "access must be all") {
		t.Errorf("apply with a bad access value: %d\n%s", r.code, r.stdout)
	}
}
