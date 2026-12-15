package main

// The client wizards, end to end: the test binary runs as `mandos` (see cli_test.go)
// with MANDOS_WIZARD=force, answers piped in, and a FAKE server — `ssh` and `ssh-copy-id`
// scripts first on PATH — that listens on a configurable port, refuses key login until
// a key was "installed", and reports three WordPress installs (two sites + a staging
// copy). HOME is a throwaway with keys in ~/.ssh; cloud_base holds a few project folders.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fakeSSH = `#!/bin/bash
# fake ssh: parses the options wpsite/mandos use, logs, and plays a tiny server.
port=22; batch=0; target=""; rest=()
while [ $# -gt 0 ]; do
  case "$1" in
    -p) port="$2"; shift 2 ;;
    -o) [ "$2" = BatchMode=yes ] && batch=1; shift 2 ;;
    -i|-l|-J|-F) shift 2 ;;
    -*) shift ;;
    *) if [ -z "$target" ]; then target="$1"; else rest+=("$1"); fi; shift ;;
  esac
done
echo "ssh port=$port batch=$batch target=$target cmd=${rest[*]}" >> "$FAKE_STATE/log"
if [ "$port" != "${FAKE_OPEN_PORT:-22}" ]; then
  echo "ssh: connect to host ${target#*@} port $port: Connection refused" >&2; exit 255
fi
if [ ! -f "$FAKE_STATE/key_installed" ]; then
  if [ "$batch" = 1 ]; then echo "$target: Permission denied (publickey)." >&2; exit 255; fi
  cat > "$FAKE_STATE/key_installed"; exit 0          # the manual authorized_keys append
fi
case "${rest[*]}" in
  true) exit 0 ;;
  "sh -s") cat > /dev/null
    printf 'WPI\t/html/site-a\t7.1.2\thttps://www.site-a.de\n'
    printf 'WPI\t/html/site-a/staging\t7.1.2\thttps://staging.site-a.de\n'
    [ -n "$FAKE_WP_ONE" ] || printf 'WPI\t/html/site-b\t6.9\t\n' ;;
esac
exit 0
`

const fakeCopyID = `#!/bin/bash
echo "ssh-copy-id $*" >> "$FAKE_STATE/log"
port=22; while [ $# -gt 0 ]; do [ "$1" = -p ] && port="$2"; shift; done
[ "$port" = "${FAKE_OPEN_PORT:-22}" ] || { echo "connection refused" >&2; exit 1; }
touch "$FAKE_STATE/key_installed"; echo "Number of key(s) added: 1"
[ -f "$FAKE_STATE/copyid_exit255" ] && exit 255   # like IONOS: done, but exit 255
exit 0
`

type wizWorld struct {
	*world
	bin, home, state string
	openPort         string
}

func newWizWorld(t *testing.T) *wizWorld {
	t.Helper()
	w := &wizWorld{world: newWorld(t), openPort: "22"}
	w.bin = filepath.Join(w.dir, "bin")
	w.home = filepath.Join(w.dir, "home")
	w.state = filepath.Join(w.dir, "state")
	for _, d := range []string{w.bin, filepath.Join(w.home, ".ssh"), w.state} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(w.bin, "ssh"), []byte(fakeSSH), 0o755)
	os.WriteFile(filepath.Join(w.bin, "ssh-copy-id"), []byte(fakeCopyID), 0o755)
	for _, k := range []string{"id_ed25519", "nargothrond"} {
		os.WriteFile(filepath.Join(w.home, ".ssh", k), []byte("PRIVATE"), 0o600)
		os.WriteFile(filepath.Join(w.home, ".ssh", k+".pub"), []byte("ssh-ed25519 AAAA "+k+"@mac"), 0o644)
	}
	os.WriteFile(filepath.Join(w.home, ".ssh", "lonely.pub"), []byte("ssh-rsa BBBB lonely"), 0o644)
	t.Cleanup(func() { os.RemoveAll(filepath.Join("/tmp", "mandos-wiztest-"+filepath.Base(w.dir))) })
	w.cloud = filepath.Join(w.dir, "drive")
	for _, f := range []string{"site-a.de", "site-b.com", "other-project"} {
		os.MkdirAll(filepath.Join(w.cloud, f), 0o755)
	}
	return w
}

// wiz runs mandos with the fake server + home, feeding stdin.
func (w *wizWorld) wiz(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"--"}, args...)...)
	cmd.Env = append(os.Environ(),
		"MANDOS_CLI_TEST=1", "MANDOS_NO_UPDATE_CHECK=1", "MANDOS_WIZARD=force",
		"MANDOS_CONFIG="+filepath.Join(w.dir, "mandos.yml"),
		"MANDOS_CLIENTS="+w.reg,
		"MANDOS_TEAM_CONFIG="+w.team,
		"MANDOS_CLOUD_BASE="+w.cloud,
		"HOME="+w.home,
		"PATH="+w.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_STATE="+w.state, "FAKE_OPEN_PORT="+w.openPort,
		"MANDOS_MUX_DIR="+filepath.Join("/tmp", "mandos-wiztest-"+filepath.Base(w.dir)),
	)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running mandos %v: %v", args, err)
	}
	return result{out.String(), errb.String(), code}
}

func (w *wizWorld) field(t *testing.T, name, key string) string {
	t.Helper()
	return strings.TrimSpace(w.run(t, "client", "get", name, key).stdout)
}

// The whole add flow with a pasted `ssh -p …` command (CRLF and all): the port is
// taken from the paste, the key is chosen, the server is searched, the install picked,
// the domain comes from its URL, the folder from the Drive — and nothing is asked twice.
func TestWizardAddFullFlow(t *testing.T) {
	w := newWizWorld(t)
	w.openPort = "2222"
	in := strings.Join([]string{
		"  ssh -p 2222 web1@srv.example.com\r", // pasted with a stray CR + spaces
		"2",                                    // key: nargothrond (asked once, remembered)
		"",                                     // WordPress? [Y/n] → yes
		"1",                                    // pick /html/site-a (two real sites → no default)
		"",                                     // domain [site-a.de]
		"",                                     // folder [1] = site-a.de (exact match)
		"",                                     // write? [Y/n]
	}, "\n") + "\n"
	r := w.wiz(t, in, "client", "add", "newco")
	if r.code != 0 {
		t.Fatalf("exit %d\nstderr:\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stdout, `Added client "newco"`) {
		t.Errorf("stdout = %q", r.stdout)
	}
	want := map[string]string{"ssh": "web1@srv.example.com", "port": "2222", "wp_root": "/html/site-a",
		"domain": "site-a.de", "cloud_folder": "site-a.de"}
	for k, v := range want {
		if got := w.field(t, "newco", k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if r := w.wiz(t, "", "key", "show"); !strings.HasSuffix(strings.TrimSpace(r.stdout), "/.ssh/nargothrond") {
		t.Errorf("the chosen key wasn't remembered: %q", r.stdout)
	}
	if log, _ := os.ReadFile(filepath.Join(w.state, "log")); !strings.Contains(string(log), "-i "+filepath.Join(w.home, ".ssh", "nargothrond")) {
		t.Errorf("the chosen key wasn't the one installed:\n%s", log)
	}
	for _, s := range []string{"→ user web1, host srv.example.com, port 2222", "(copy?)", "nargothrond",
		"✓ key login works", "Connection test: key login"} {
		if !strings.Contains(r.stderr, s) {
			t.Errorf("wizard output lacks %q:\n%s", s, r.stderr)
		}
	}
	if strings.Contains(r.stderr, "lonely") {
		t.Error("a .pub without its private key must not be offered")
	}
}

// Port 22 doesn't answer → the wizard asks for the port (and only then). A non-WordPress
// client gets no wp_root; the summary says so.
func TestWizardAddAsksPortOnlyWhen22Fails(t *testing.T) {
	w := newWizWorld(t)
	w.openPort = "2200"
	in := strings.Join([]string{
		"web1", "srv.example.com", // user, then host — the two-question path
		"2200", // port (22 was refused)
		"1",    // key: id_ed25519
		"n", // not a WordPress site
		"-", // no domain
		"",  // folder: skip
		"y",
	}, "\n") + "\n"
	r := w.wiz(t, in, "client", "add", "shop")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stderr, "no SSH server answered on srv.example.com port 22") {
		t.Errorf("no port-22 diagnosis:\n%s", r.stderr)
	}
	if got := w.field(t, "shop", "port"); got != "2200" {
		t.Errorf("port = %q", got)
	}
	if got := w.field(t, "shop", "wp_root"); got != "" {
		t.Errorf("wp_root = %q, want none (not a WordPress client)", got)
	}
	if !strings.Contains(r.stderr, "(not a WordPress client)") {
		t.Errorf("summary doesn't say it's not WordPress:\n%s", r.stderr)
	}
}

// Declining the summary writes NOTHING (the key stays on the server — said out loud).
func TestWizardAddDeclineWritesNothing(t *testing.T) {
	w := newWizWorld(t)
	in := "web1@srv.example.com\n1\nn\n-\n\nn\n"
	r := w.wiz(t, in, "client", "add", "nope")
	if r.code == 0 {
		t.Fatal("declined summary must not exit 0")
	}
	if !strings.Contains(r.stderr, "nothing was written") || !strings.Contains(r.stderr, "stays installed") {
		t.Errorf("stderr = %s", r.stderr)
	}
	if res := w.run(t, "client", "has", "nope"); res.code == 0 {
		t.Error("declined client was written")
	}
}

// Invalid answers are asked again instead of being written.
func TestWizardReasksInvalidAnswers(t *testing.T) {
	w := newWizWorld(t)
	in := strings.Join([]string{
		"web1@srv.example.com",
		"7",     // no key 7
		"1",     // id_ed25519
		"maybe", // not y/n
		"y",     //
		"9",     // no install 9
		"2",     // /html/site-b
		"not a domain", "site-b.com",
		"", // folder → exact site-b.com
		"y",
	}, "\n") + "\n"
	r := w.wiz(t, in, "client", "add", "retry")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	for _, s := range []string{"answer with a number from the list", "please answer y or n", "answer a number from the list", "doesn't look like a domain"} {
		if !strings.Contains(r.stderr, s) {
			t.Errorf("missing re-ask %q", s)
		}
	}
	if got := w.field(t, "retry", "wp_root"); got != "/html/site-b" {
		t.Errorf("wp_root = %q", got)
	}
	if got := w.field(t, "retry", "cloud_folder"); got != "site-b.com" {
		t.Errorf("cloud_folder = %q", got)
	}
}

// No name on the command line → the wizard asks for it; taken/invalid names re-ask.
func TestWizardAsksForTheName(t *testing.T) {
	w := newWizWorld(t)
	in := "acme\nBad_Name\nfresh\nweb1@srv.example.com\n1\nn\n-\n\ny\n"
	r := w.wiz(t, in, "client", "add")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stderr, `"acme" already exists`) || !strings.Contains(r.stderr, "not a DNS label") {
		t.Errorf("stderr = %s", r.stderr)
	}
	if res := w.run(t, "client", "has", "fresh"); res.code != 0 {
		t.Error("client fresh was not added")
	}
}

// edit: Enter keeps everything → "No changes"; a new search replaces wp_root; keys the
// wizard doesn't manage are left untouched.
func TestWizardEdit(t *testing.T) {
	w := newWizWorld(t)
	os.WriteFile(filepath.Join(w.state, "key_installed"), nil, 0o644) // key works already
	w.run(t, "client", "set", "acme", "note", "keep me")

	r := w.wiz(t, "\n\n\n\n\n", "client", "edit", "acme")
	if r.code != 0 || !strings.Contains(r.stdout, "No changes") {
		t.Fatalf("keep-everything edit: exit %d, stdout %q\n%s", r.code, r.stdout, r.stderr)
	}

	in := strings.Join([]string{
		"",  // login [u@acme.example]
		"",  // WordPress? [Y/n]
		"s", // search again
		"2", // /html/site-b
		"site-b.com",
		"1",
		"y",
	}, "\n") + "\n"
	r = w.wiz(t, in, "client", "edit", "acme")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	if got := w.field(t, "acme", "wp_root"); got != "/html/site-b" {
		t.Errorf("wp_root = %q", got)
	}
	if !strings.Contains(r.stderr, "wp_root       /var/www/acme → /html/site-b") {
		t.Errorf("summary lacks the diff:\n%s", r.stderr)
	}
	if got := w.field(t, "acme", "note"); got != "keep me" {
		t.Errorf("unmanaged key changed: %q", got)
	}
}

func TestEditNeedsATerminal(t *testing.T) {
	w := newWorld(t)
	if r := w.run(t, "client", "edit", "acme"); r.code == 0 || !strings.Contains(r.stderr, "interactive") {
		t.Errorf("exit %d, stderr %q", r.code, r.stderr)
	}
}

// Flag mode (scripts, the GUI): never prompts; --wp-root or --no-wordpress is required
// so a forgotten flag can't silently make a WordPress site "not WordPress".
func TestAddFlagModeRules(t *testing.T) {
	w := newWorld(t)
	if r := w.run(t, "client", "add", "x1", "--ssh", "u@h", "--no-key"); r.code == 0 || !strings.Contains(r.stderr, "--no-wordpress") {
		t.Errorf("missing wp_root choice: exit %d, %q", r.code, r.stderr)
	}
	if r := w.run(t, "client", "add", "x2", "--ssh", "u@h", "--wp-root", "/v", "--no-wordpress", "--no-key"); r.code == 0 {
		t.Error("contradicting flags accepted")
	}
	if r := w.run(t, "client", "add", "x3", "--ssh", "u@h", "--no-wordpress", "--port", "22", "--no-key"); r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	if got := strings.TrimSpace(w.run(t, "client", "get", "x3", "port").stdout); got != "" {
		t.Errorf("port 22 was stored: %q", got)
	}
	w.run(t, "client", "add", "x4", "--ssh", "u@h", "--wp-root", "/v", "--port", "2222", "--no-key")
	if got := strings.TrimSpace(w.run(t, "client", "get", "x4", "port").stdout); got != "2222" {
		t.Errorf("port = %q", got)
	}
	if r := w.run(t, "client", "add", "x5", "--ssh", "u@h", "--no-wordpress", "--port", "99999", "--no-key"); r.code == 0 {
		t.Error("invalid port accepted")
	}
}

// --- pure helpers -----------------------------------------------------------------------

func TestCleanInput(t *testing.T) {
	cases := map[string]string{
		"  user@host \r\n":            "user@host",
		"\x1b[200~user@host\x1b[201~": "user@host",
		`"quoted path"`:               "quoted path",
		"'single'":                    "single",
		"a\u00a0b\t":                  "a b",
		"":                            "",
	}
	for in, want := range cases {
		if got := cleanInput(in); got != want {
			t.Errorf("cleanInput(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseSSHSpec(t *testing.T) {
	cases := []struct{ in, user, host, port string }{
		{"web1", "web1", "", ""},
		{"web1@srv.example.com", "web1", "srv.example.com", ""},
		{"srv.example.com", "", "srv.example.com", ""},
		{"web1@srv.example.com:2222", "web1", "srv.example.com", "2222"},
		{"ssh://web1@srv.example.com:2222", "web1", "srv.example.com", "2222"},
		{"ssh -p 2222 web1@srv.example.com", "web1", "srv.example.com", "2222"},
		{"ssh -p2222 -i ~/.ssh/k -o StrictHostKeyChecking=no web1@srv.example.com", "web1", "srv.example.com", "2222"},
		{"ssh -l web1 srv.example.com", "web1", "srv.example.com", ""},
		{"p682466@p682466.mittwaldserver.info\r\n", "p682466", "p682466.mittwaldserver.info", ""},
		// mStudio: the user part itself contains "@" — ssh splits on the LAST one.
		{"me@agentur.de@a-yyw56w@ssh.lashorst.project.host", "me@agentur.de@a-yyw56w", "ssh.lashorst.project.host", ""},
	}
	for _, c := range cases {
		sp := parseSSHSpec(c.in)
		if sp.user != c.user || sp.host != c.host || sp.port != c.port {
			t.Errorf("parseSSHSpec(%q) = %+v, want user=%q host=%q port=%q", c.in, sp, c.user, c.host, c.port)
		}
	}
}

func TestFolderMatching(t *testing.T) {
	all := []string{"buy-my-site.de", "buy-my-site-old", "other", "www.buy-my-site.de"}
	got := filterFolders(all, domainStem("buy-my-site.de"), "buy-my-site.de")
	if len(got) < 2 || got[0] != "buy-my-site.de" {
		t.Errorf("filterFolders = %v (exact domain must come first)", got)
	}
	for _, g := range got {
		if g == "other" {
			t.Error("unrelated folder matched")
		}
	}
}

// The client name has no hyphens, the curated folder does — still a match.
func TestFolderMatchingIgnoresSeparators(t *testing.T) {
	got := filterFolders([]string{"buy-my-site.de", "unrelated"}, "buymysite", "")
	if len(got) != 1 || got[0] != "buy-my-site.de" {
		t.Errorf("filterFolders = %v", got)
	}
}

func TestHasFlagOnlyCountsDashes(t *testing.T) {
	if hasFlag([]string{"ssh"}, "ssh") {
		t.Error(`a client named "ssh" was taken for the --ssh flag`)
	}
	if !hasFlag([]string{"x", "--ssh=u@h"}, "ssh") || !hasFlag([]string{"-ssh", "u@h"}, "ssh") {
		t.Error("real --ssh flags not detected")
	}
}
