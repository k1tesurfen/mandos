package main

// CLI-level tests: the test binary re-executes itself as `mandos` (MANDOS_CLI_TEST=1 →
// TestMain runs main() with the arguments after "--"), so these exercise exactly what
// wpsite and the GUIs see — stdout, stderr and the exit code — against a throwaway
// config. They pin two things: every command answers -h/--help, and the parts of
// docs/CLI-CONTRACT.md that consumers rely on.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("MANDOS_CLI_TEST") == "1" {
		for i, a := range os.Args {
			if a == "--" {
				os.Args = append([]string{"mandos"}, os.Args[i+1:]...)
				break
			}
		}
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type result struct {
	stdout, stderr string
	code           int
}

// world is a throwaway config: a team registry with one client, a local config, and a
// cloud_base (empty unless set).
type world struct {
	dir, team, cloud string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	d := t.TempDir()
	w := &world{dir: d, team: filepath.Join(d, "team.yml")}
	if err := os.WriteFile(w.team, []byte("# team comment\nclients:\n  acme:\n    ssh: u@acme.example\n    wp_root: /var/www/acme\n    cloud_folder: acme.de\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) run(t *testing.T, args ...string) result {
	t.Helper()
	return w.runEnv(t, nil, args...)
}

// runEnv is run with extra environment (later entries win).
func (w *world) runEnv(t *testing.T, env []string, args ...string) result {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"--"}, args...)...)
	cmd.Env = append(os.Environ(),
		"MANDOS_CLI_TEST=1",
		"MANDOS_CONFIG="+filepath.Join(w.dir, "mandos.yml"),
		"MANDOS_TEAM_CONFIG="+w.team,
		"MANDOS_CLOUD_BASE="+w.cloud,
	)
	cmd.Env = append(cmd.Env, env...)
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

// Every command and subcommand answers -h / --help: help on STDOUT, exit 0, nothing on
// stderr. Before 0.2.0 most of these said "unknown subcommand", listed clients, or
// treated --help as a client name.
func TestHelpEverywhere(t *testing.T) {
	w := newWorld(t)
	cases := [][]string{
		{"--help"}, {"-h"}, {"help"},
		{"help", "client"}, {"help", "client", "add"}, {"help", "cloud", "path"},
		{"client", "--help"}, {"client", "-h"}, {"client", "help"},
		{"client", "list", "--help"}, {"client", "get", "--help"}, {"client", "set", "--help"},
		{"client", "unset", "--help"}, {"client", "add", "--help"}, {"client", "add", "acme2", "--help"},
		{"client", "remove", "--help"}, {"client", "rm", "--help"},
		{"client", "setup-key", "--help"}, {"client", "setup-key", "acme", "--help"},
		{"client", "has", "--help"}, {"client", "find", "--help"},
		{"ssh", "--help"}, {"wp", "--help"}, {"wp", "-h"}, {"help", "wp"}, {"help", "agents"},
		{"mux", "--help"}, {"mux", "status", "--help"}, {"mux", "close", "-h"},
		{"cloud", "--help"}, {"cloud", "base", "--help"}, {"cloud", "path", "--help"}, {"cloud", "available", "-h"},
		{"config", "--help"}, {"config", "path", "--help"}, {"config", "get", "--help"},
		{"config", "init", "--help"}, {"config", "init", "-h"},
	}
	for _, args := range cases {
		r := w.run(t, args...)
		if r.code != 0 || !strings.Contains(r.stdout, "Usage") || r.stderr != "" {
			t.Errorf("mandos %s: exit %d, stdout %q, stderr %q — want help on stdout, exit 0",
				strings.Join(args, " "), r.code, firstLine(r.stdout), r.stderr)
		}
	}
	// Help must not DO anything: no client was created by `client add acme2 --help`.
	if r := w.run(t, "client", "has", "acme2"); r.code == 0 {
		t.Error("`client add acme2 --help` created the client")
	}
}

// Only the FIRST position asks for help; later arguments are literal values, and
// everything after `ssh <name>` belongs to the server.
func TestHelpTokenLaterIsALiteral(t *testing.T) {
	w := newWorld(t)
	if r := w.run(t, "client", "set", "acme", "note", "--help"); r.code != 0 {
		t.Fatalf("client set …  --help: exit %d, %s", r.code, r.stderr)
	}
	if r := w.run(t, "client", "get", "acme", "note"); strings.TrimSpace(r.stdout) != "--help" {
		t.Errorf("value = %q, want the literal --help", r.stdout)
	}
}

func TestUnknownIsAnErrorOnStderr(t *testing.T) {
	w := newWorld(t)
	for _, args := range [][]string{{"nope"}, {"client", "nope"}, {"cloud", "nope", "acme"}, {"config", "nope"}, {"help", "nope"}} {
		r := w.run(t, args...)
		if r.code == 0 || r.stdout != "" || r.stderr == "" {
			t.Errorf("mandos %s: exit %d, stdout %q, stderr %q — want an error on stderr",
				strings.Join(args, " "), r.code, r.stdout, r.stderr)
		}
	}
}

// --- the contract consumers rely on (docs/CLI-CONTRACT.md) ------------------------------

func TestContractClientReads(t *testing.T) {
	w := newWorld(t)
	if r := w.run(t, "client", "list"); r.code != 0 || r.stdout != "acme\n" {
		t.Errorf("client list = %q (exit %d)", r.stdout, r.code)
	}
	if r := w.run(t, "client", "has", "acme"); r.code != 0 || r.stdout != "" {
		t.Errorf("client has acme: exit %d, stdout %q", r.code, r.stdout)
	}
	if r := w.run(t, "client", "has", "ghost"); r.code != 1 || r.stdout != "" {
		t.Errorf("client has ghost: exit %d, stdout %q", r.code, r.stdout)
	}
	if r := w.run(t, "client", "get", "acme", "ssh"); r.code != 0 || r.stdout != "u@acme.example\n" {
		t.Errorf("client get acme ssh = %q (exit %d)", r.stdout, r.code)
	}
	// Load-bearing: a missing field of an existing client → EMPTY + exit 0.
	if r := w.run(t, "client", "get", "acme", "not_set"); r.code != 0 || strings.TrimSpace(r.stdout) != "" || r.stderr != "" {
		t.Errorf("missing field: exit %d, stdout %q, stderr %q — want empty + exit 0", r.code, r.stdout, r.stderr)
	}
	// Unknown client → exit 1, error on stderr, nothing on stdout.
	if r := w.run(t, "client", "get", "ghost", "ssh"); r.code != 1 || r.stdout != "" || r.stderr == "" {
		t.Errorf("unknown client: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}

func TestContractWritesKeepComments(t *testing.T) {
	w := newWorld(t)
	w.run(t, "client", "set", "acme", "domain", "acme.com")
	w.run(t, "client", "unset", "acme", "domain")
	b, _ := os.ReadFile(w.team)
	if !strings.Contains(string(b), "# team comment") {
		t.Errorf("comment lost:\n%s", b)
	}
	if r := w.run(t, "client", "get", "acme", "domain"); strings.TrimSpace(r.stdout) != "" {
		t.Errorf("domain after unset = %q", r.stdout)
	}
}

func TestContractEmptyWhenUnset(t *testing.T) {
	w := newWorld(t)
	for _, args := range [][]string{{"cloud", "base"}, {"config", "get", "cloud-base"}} {
		if r := w.run(t, args...); r.code != 0 || strings.TrimSpace(r.stdout) != "" {
			t.Errorf("mandos %s with cloud_base unset: exit %d, stdout %q — want empty + exit 0",
				strings.Join(args, " "), r.code, r.stdout)
		}
	}
	if r := w.run(t, "config", "get", "team-config"); r.code != 0 || strings.TrimSpace(r.stdout) != w.team {
		t.Errorf("config get team-config = %q", r.stdout)
	}
}

// cloud path/available are about the PROJECT folder — no tool concepts (0.1.0 returned
// wpsite's <folder>/100_Backup).
func TestCloudIsTheProjectFolder(t *testing.T) {
	w := newWorld(t)
	w.cloud = filepath.Join(w.dir, "drive")
	if r := w.run(t, "cloud", "path", "acme"); r.code != 0 || strings.TrimSpace(r.stdout) != filepath.Join(w.cloud, "acme.de") {
		t.Errorf("cloud path = %q (exit %d)", r.stdout, r.code)
	}
	if r := w.run(t, "cloud", "available", "acme"); r.code != 1 || strings.TrimSpace(r.stdout) != "unavailable" {
		t.Errorf("available before the folder exists: exit %d, %q", r.code, r.stdout)
	}
	os.MkdirAll(filepath.Join(w.cloud, "acme.de"), 0o755)
	if r := w.run(t, "cloud", "available", "acme"); r.code != 0 || strings.TrimSpace(r.stdout) != "available" {
		t.Errorf("available once the folder exists: exit %d, %q", r.code, r.stdout)
	}
}

// mandos is the keyholder: `client add` takes access fields only.
func TestClientAddAcceptsAccessFieldsOnly(t *testing.T) {
	w := newWorld(t)
	for _, flag := range []string{"--remote-tmp", "--local-host", "--cloud-dir"} {
		r := w.run(t, "client", "add", "newco", "--ssh", "u@n", "--wp-root", "/v", flag, "x", "--no-key")
		if r.code == 0 {
			t.Errorf("client add accepted the tool setting %s", flag)
		}
	}
	r := w.run(t, "client", "add", "newco", "--ssh", "u@n", "--wp-root", "/var/www/n", "--domain", "n.de", "--no-key")
	if r.code != 0 {
		t.Fatalf("client add: exit %d, %s", r.code, r.stderr)
	}
	if g := w.run(t, "client", "get", "newco"); !strings.Contains(g.stdout, "domain: n.de") || !strings.Contains(g.stdout, "ssh: u@n") {
		t.Errorf("client get newco = %q", g.stdout)
	}
}

// --- agent-facing commands (docs/TASKS-agent-readiness.md) -----------------------------

func TestClientFind(t *testing.T) {
	w := newWorld(t)
	w.run(t, "client", "set", "acme", "domain", "www.acme.de")
	for _, q := range []string{"acme.de", "https://www.ACME.de/kontakt", "acme", "u@acme"} {
		if r := w.run(t, "client", "find", q); r.code != 0 || r.stdout != "acme\n" {
			t.Errorf("client find %q = %q (exit %d, %s)", q, r.stdout, r.code, r.stderr)
		}
	}
	if r := w.run(t, "client", "find", "ghost.de"); r.code != 1 || r.stdout != "" || r.stderr == "" {
		t.Errorf("no match: exit %d, stdout %q, stderr %q — want exit 1, empty stdout", r.code, r.stdout, r.stderr)
	}
	if r := w.run(t, "client", "find", "acme.de", "--json"); r.code != 0 || !strings.Contains(r.stdout, `"wp_root": "/var/www/acme"`) {
		t.Errorf("client find --json = %q", r.stdout)
	}
}

// list without --json is the contract (names, one per line); --json carries the access
// fields an agent needs to pick a client.
func TestClientListJSONHasAccessFields(t *testing.T) {
	w := newWorld(t)
	if r := w.run(t, "client", "list"); r.stdout != "acme\n" {
		t.Errorf("client list = %q", r.stdout)
	}
	r := w.run(t, "client", "list", "--json")
	for _, want := range []string{`"name": "acme"`, `"ssh": "u@acme.example"`, `"wp_root": "/var/www/acme"`} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("client list --json lacks %s:\n%s", want, r.stdout)
		}
	}
}

// fakeRemoteSSH logs each argument on its own line (between "--- call" markers) and
// plays the server: FAKE_SSH=denied refuses the key; otherwise it prints "remote-out"
// and exits FAKE_EXIT.
const fakeRemoteSSH = `#!/bin/sh
{ echo "--- call"; for a in "$@"; do echo "$a"; done; } >> "$FAKE_LOG"
case "$*" in *" -O "*) exit 0 ;; esac
if [ "$FAKE_SSH" = denied ]; then echo "u@acme.example: Permission denied (publickey)." >&2; exit 255; fi
echo remote-out
exit "${FAKE_EXIT:-0}"
`

func (w *world) fakeSSH(t *testing.T) (env []string, log string) {
	t.Helper()
	bin := filepath.Join(w.dir, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "ssh"), []byte(fakeRemoteSSH), 0o755)
	log = filepath.Join(w.dir, "ssh.log")
	mux := filepath.Join("/tmp", "mandos-clitest-"+filepath.Base(w.dir))
	t.Cleanup(func() { os.RemoveAll(mux) })
	return []string{
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"FAKE_LOG=" + log, "MANDOS_MUX_DIR=" + mux,
	}, log
}

func readCalls(t *testing.T, log string) [][]string {
	t.Helper()
	b, _ := os.ReadFile(log)
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if line == "--- call" {
			calls = append(calls, nil)
		} else if len(calls) > 0 {
			calls[len(calls)-1] = append(calls[len(calls)-1], line)
		}
	}
	return calls
}

func TestWPRunsWPCLIInWPRoot(t *testing.T) {
	w := newWorld(t)
	env, log := w.fakeSSH(t)
	r := w.runEnv(t, env, "wp", "acme", "--", "search-replace", "old url", "it's", "--format=json")
	if r.code != 0 || r.stdout != "remote-out\n" {
		t.Fatalf("mandos wp: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	calls := readCalls(t, log)
	if len(calls) != 1 {
		t.Fatalf("want exactly one ssh call (no -O exit afterwards: the connection stays for the next call), got %q", calls)
	}
	c := calls[0]
	want := `wp --path=/var/www/acme search-replace 'old url' 'it'\''s' --format=json`
	if c[len(c)-1] != want || c[len(c)-2] != "u@acme.example" {
		t.Errorf("ssh args end %q, want target + %q", c[len(c)-2:], want)
	}
	joined := strings.Join(c, " ")
	for _, o := range []string{"ControlMaster=auto", "ControlPersist=", "BatchMode=yes"} {
		if !strings.Contains(joined, o) {
			t.Errorf("ssh call lacks %s (stdin isn't a terminal): %q", o, c)
		}
	}

	// The remote exit code comes back unchanged.
	if r := w.runEnv(t, append(env, "FAKE_EXIT=3"), "wp", "acme", "option", "get", "home"); r.code != 3 {
		t.Errorf("exit code = %d, want 3 (wp's)", r.code)
	}
	// MANDOS_BATCH=0 turns the no-prompt mode off.
	os.Remove(log)
	w.runEnv(t, append(env, "MANDOS_BATCH=0"), "wp", "acme", "option", "get", "home")
	if c := readCalls(t, log); len(c) != 1 || strings.Contains(strings.Join(c[0], " "), "BatchMode") {
		t.Errorf("MANDOS_BATCH=0 still batch: %q", c)
	}
}

func TestWPRefusesAndDry(t *testing.T) {
	w := newWorld(t)
	env, log := w.fakeSSH(t)
	w.run(t, "client", "set", "plain", "ssh", "u@plain")
	if r := w.runEnv(t, env, "wp", "plain", "--", "option", "get", "home"); r.code != 1 || !strings.Contains(r.stderr, `client "plain" has no wp_root (not a WordPress site?)`) {
		t.Errorf("no wp_root: exit %d, stderr %q", r.code, r.stderr)
	}
	if r := w.runEnv(t, env, "wp", "ghost", "--", "option", "get", "home"); r.code != 1 || r.stdout != "" {
		t.Errorf("unknown client: exit %d, stdout %q", r.code, r.stdout)
	}
	for _, args := range [][]string{
		{"wp", "--dry", "acme", "--", "option", "get", "a b"},
		{"wp", "acme", "--dry", "--", "option", "get", "a b"},
	} {
		r := w.runEnv(t, env, args...)
		if r.code != 0 || r.stdout != "" || !strings.Contains(r.stderr, `wp --path=/var/www/acme option get 'a b'`) {
			t.Errorf("mandos %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), r.code, r.stdout, r.stderr)
		}
	}
	if _, err := os.Stat(log); err == nil {
		t.Errorf("refused / --dry calls ran ssh: %q", readCalls(t, log))
	}
	if r := w.runEnv(t, env, "wp", "acme", "--bogus", "--", "x"); r.code != 1 {
		t.Errorf("unknown mandos option before --: exit %d", r.code)
	}
}

func TestSSHAuthFailureHint(t *testing.T) {
	w := newWorld(t)
	env, _ := w.fakeSSH(t)
	for _, cmd := range [][]string{{"ssh", "acme", "--", "true"}, {"wp", "acme", "--", "option", "get", "home"}} {
		r := w.runEnv(t, append(env, "FAKE_SSH=denied"), cmd...)
		if r.code != 255 || !strings.Contains(r.stderr, "→ mandos client setup-key acme") || !strings.Contains(r.stderr, "ssh-add --apple-use-keychain") {
			t.Errorf("mandos %s: exit %d, stderr %q — want 255 + setup-key and ssh-add hints", strings.Join(cmd, " "), r.code, r.stderr)
		}
		if r.stdout != "" {
			t.Errorf("hint leaked to stdout: %q", r.stdout)
		}
	}
}

func TestMuxCommands(t *testing.T) {
	w := newWorld(t)
	env, log := w.fakeSSH(t)
	if r := w.runEnv(t, env, "mux", "status", "acme"); r.code != 0 || r.stdout != "open\n" {
		t.Errorf("mux status (fake master answers): exit %d, %q", r.code, r.stdout)
	}
	if r := w.runEnv(t, env, "mux", "close", "acme"); r.code != 0 {
		t.Errorf("mux close acme: exit %d, %s", r.code, r.stderr)
	}
	calls := readCalls(t, log)
	if len(calls) != 2 || !strings.Contains(strings.Join(calls[1], " "), "-O exit") {
		t.Errorf("calls = %q", calls)
	}
	if r := w.runEnv(t, env, "mux", "close"); r.code != 0 {
		t.Errorf("mux close (all): exit %d, %s", r.code, r.stderr)
	}
}

// An unconfigured machine says what to do — on stderr only, and never for the
// "is it configured?" probes whose empty answer is the contract.
func TestSetupHintWhenUnconfigured(t *testing.T) {
	w := newWorld(t)
	env := []string{"MANDOS_TEAM_CONFIG=", "MANDOS_CONFIG=" + filepath.Join(w.dir, "absent.yml")}
	r := w.runEnv(t, env, "client", "get", "acme", "ssh")
	if r.code != 1 || r.stdout != "" || !strings.Contains(r.stderr, "run: mandos config init --team-config") {
		t.Errorf("unconfigured client get: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	for _, args := range [][]string{{"cloud", "base"}, {"config", "get", "team-config"}} {
		if r := w.runEnv(t, env, args...); r.code != 0 || strings.TrimSpace(r.stdout) != "" || r.stderr != "" {
			t.Errorf("mandos %s unconfigured: exit %d, stdout %q, stderr %q — want silent empty + 0",
				strings.Join(args, " "), r.code, r.stdout, r.stderr)
		}
	}
	// Configured → no hint.
	if r := w.run(t, "client", "list"); r.stderr != "" {
		t.Errorf("configured machine got stderr %q", r.stderr)
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
