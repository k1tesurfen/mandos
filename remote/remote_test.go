package remote

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// NOTE: Run/Output/SetupKey shell out to `ssh`/`ssh-copy-id` and need a real server,
// so they aren't unit-tested here (cmd/mandos tests drive them against a fake ssh).
// FindPubKey, quoting, failure classification and the control-socket dir are.

func TestFindPubKeyIdentity(t *testing.T) {
	// An identity without a .pub suffix → append .pub.
	if p, err := FindPubKey("/keys/id"); err != nil || p != "/keys/id.pub" {
		t.Errorf("FindPubKey(/keys/id) = %q, %v", p, err)
	}
	// Already a .pub path → verbatim.
	if p, err := FindPubKey("/keys/id.pub"); err != nil || p != "/keys/id.pub" {
		t.Errorf("FindPubKey(/keys/id.pub) = %q, %v", p, err)
	}
}

func TestFindPubKeyDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// No key present → error.
	if _, err := FindPubKey(""); err == nil {
		t.Error("FindPubKey with no key should error")
	}
	// Create the default ed25519 pubkey → found.
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	pub := filepath.Join(home, ".ssh", "id_ed25519.pub")
	os.WriteFile(pub, []byte("ssh-ed25519 AAAA test"), 0o644)
	if p, err := FindPubKey(""); err != nil || p != pub {
		t.Errorf("FindPubKey(default) = %q, %v", p, err)
	}
}

func TestShQuote(t *testing.T) {
	cases := map[string]string{
		"/usr/local/bin/mandos": `'/usr/local/bin/mandos'`,
		"a b":                   `'a b'`,
		"a'b":                   `'a'\''b'`,
		"":                      `''`,
	}
	for in, want := range cases {
		if got := shQuote(in); got != want {
			t.Errorf("shQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAskpassSetup(t *testing.T) {
	// With no DISPLAY, the helper should add a placeholder one.
	t.Setenv("DISPLAY", "")

	env, cleanup := askpassSetup()
	if env == nil {
		t.Fatal("askpassSetup returned nil env")
	}

	// Extract SSH_ASKPASS and assert DISPLAY was added.
	var askpath, display string
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "SSH_ASKPASS="); ok {
			askpath = v
		}
		if v, ok := strings.CutPrefix(e, "DISPLAY="); ok {
			display = v
		}
	}
	if askpath == "" {
		t.Fatalf("SSH_ASKPASS not set in env %v", env)
	}
	if display == "" {
		t.Errorf("DISPLAY placeholder not added (env %v)", env)
	}

	// The wrapper must exist, be executable, and exec `mandos askpass`.
	fi, err := os.Stat(askpath)
	if err != nil {
		t.Fatalf("wrapper not written: %v", err)
	}
	if fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("wrapper not executable: %o", fi.Mode().Perm())
	}
	body, err := os.ReadFile(askpath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "askpass \"$@\"") {
		t.Errorf("wrapper does not exec askpass:\n%s", body)
	}

	// cleanup removes the wrapper.
	cleanup()
	if _, err := os.Stat(askpath); !os.IsNotExist(err) {
		t.Errorf("cleanup did not remove wrapper (err=%v)", err)
	}
}

// The control dir is per USER and stable across runs (not per process), so the next
// mandos ssh|wp finds the master the previous one left open.
func TestControlDirIsStablePerUser(t *testing.T) {
	t.Setenv("MANDOS_MUX_DIR", "")
	want := fmt.Sprintf("/tmp/mandos-ssh-%d", os.Getuid())
	if got := controlDir(); got != want {
		t.Errorf("controlDir() = %q, want %q", got, want)
	}
	// macOS caps a socket path at 104 bytes: dir + "/" + %C (40 hex chars).
	if n := len(want) + 1 + 40; n >= 104 {
		t.Errorf("socket path would be %d bytes", n)
	}
}

func TestMuxDirLifecycle(t *testing.T) {
	dir := fmt.Sprintf("/tmp/mandos-mux-test-%d", os.Getpid())
	t.Setenv("MANDOS_MUX_DIR", dir)
	os.RemoveAll(dir)
	defer os.RemoveAll(dir)

	if err := SetupMux(); err != nil {
		t.Fatalf("SetupMux: %v", err)
	}
	// A second run reuses the same dir (and re-tightens loosened perms).
	os.Chmod(dir, 0o755)
	if err := SetupMux(); err != nil {
		t.Fatalf("SetupMux again: %v", err)
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		t.Fatalf("control dir not created at %s: %v", dir, err)
	}
	if perm := fi.Mode().Perm(); perm != 0o700 {
		t.Errorf("control dir perms = %o, want 700", perm)
	}

	// No sockets present, so CloseMux just removes the (empty) dir — no ssh calls.
	CloseMux()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("control dir not removed by CloseMux (err=%v)", err)
	}
}

// Something that isn't our directory at the path (here: a symlink) is refused.
func TestMuxDirRefusesSymlink(t *testing.T) {
	dir := fmt.Sprintf("/tmp/mandos-mux-test-%d-link", os.Getpid())
	t.Setenv("MANDOS_MUX_DIR", dir)
	os.RemoveAll(dir)
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(dir)
	if err := SetupMux(); err == nil {
		t.Error("SetupMux accepted a symlink as the control dir")
	}
}

func TestQuote(t *testing.T) {
	got := Quote("wp", "--path=/html/my site", "search-replace", "old url", "it's", "$HOME", "--format=json", "")
	want := `wp '--path=/html/my site' search-replace 'old url' 'it'\''s' '$HOME' --format=json ''`
	if got != want {
		t.Errorf("Quote = %s\nwant    %s", got, want)
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]Failure{
		"u@h: Permission denied (publickey).":                            FailAuth,
		"Received disconnect: Too many authentication failures":          FailAuth,
		"Host key verification failed.":                                  FailHostKey,
		"@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @":           FailHostKey,
		"ssh: connect to host h port 22: Connection refused":             FailOther,
		"ssh: Could not resolve hostname h: nodename nor servname known": FailOther,
	}
	for msg, want := range cases {
		if got := Classify(msg); got != want {
			t.Errorf("Classify(%q) = %v, want %v", msg, got, want)
		}
	}
}

// withPipeStdin makes stdin a pipe — "no terminal", as under an agent or a GUI.
func withPipeStdin(t *testing.T) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close(); w.Close() })
}

// Without a terminal the password prompt must be the dialog (forced: the process may
// still have a controlling tty that ssh would open and wait on) …
func TestAskpassForcedWithoutTerminal(t *testing.T) {
	withPipeStdin(t)
	env, cleanup := askpassSetup()
	defer cleanup()
	if !strings.Contains(strings.Join(env, " "), "SSH_ASKPASS_REQUIRE=force") {
		t.Errorf("env %v lacks SSH_ASKPASS_REQUIRE=force", env)
	}
}

// … and an unanswered dialog must not hang forever: the command and its children are
// killed after PromptTimeout.
func TestRunPromptingTimesOut(t *testing.T) {
	withPipeStdin(t)
	old := PromptTimeout
	PromptTimeout = 300 * time.Millisecond
	defer func() { PromptTimeout = old }()

	start := time.Now()
	// The child sleeps in a grandchild, like ssh-copy-id → ssh → askpass.
	err := runPrompting(exec.Command("sh", "-c", "sleep 30 & wait"))
	if !errors.Is(err, ErrPromptTimeout) {
		t.Fatalf("err = %v, want ErrPromptTimeout", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	if err := runPrompting(exec.Command("true")); err != nil {
		t.Errorf("a quick command failed: %v", err)
	}
}

// An explicit identity must also pin IdentitiesOnly: -i alone still lets ssh offer
// every agent key, which trips a server's MaxAuthTries before the password prompt.
func TestIdentityOpts(t *testing.T) {
	if got := identityOpts(""); got != nil {
		t.Errorf("identityOpts(\"\") = %q, want nil (ssh-copy-id needs the agent)", got)
	}
	dir := t.TempDir()
	t.Setenv("MANDOS_MUX_DIR", filepath.Join(dir, "mux"))
	t.Setenv("MANDOS_SSH_CONFIG", filepath.Join(dir, "config"))
	os.WriteFile(filepath.Join(dir, "config"), []byte("Host *\n  IdentityFile ~/.ssh/other\n  User u\n"), 0o600)
	got := identityOpts("/k")
	want := []string{"-i", "/k", "-o", "IdentitiesOnly=yes", "-F"}
	if len(got) != 6 || strings.Join(got[:5], " ") != strings.Join(want, " ") {
		t.Fatalf("identityOpts(%q) = %q, want %q + the pinned config", "/k", got, want)
	}
	// -F: the user's config, but no key of its own may join the pinned one.
	cfg, err := os.ReadFile(got[5])
	if err != nil || !strings.Contains(string(cfg), "User u") || strings.Contains(string(cfg), "~/.ssh/other") {
		t.Errorf("pinned config %s (%v):\n%s", got[5], err, cfg)
	}
}

// The connection probe must never claim "SSH answers" when nothing answered — the
// wizard asks for a port (or the host) exactly on ProbeUnreachable.
func TestProbeClassification(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) {
		os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	}
	t.Setenv("PATH", dir)
	cases := []struct {
		body string
		want ProbeResult
	}{
		{"exit 0", ProbeOK},
		{"exit 1", ProbeOK}, // remote command status: we got in
		{`echo "u@h: Permission denied (publickey)." >&2; exit 255`, ProbeAuth},
		{`echo "ssh: connect to host h port 22: Connection refused" >&2; exit 255`, ProbeUnreachable},
		{`echo "ssh: Could not resolve hostname h: nodename nor servname provided" >&2; exit 255`, ProbeUnreachable},
		{`echo "something odd" >&2; exit 255`, ProbeUnreachable},
	}
	for _, c := range cases {
		write(c.body)
		if got, msg := Probe("u@h", "", ""); got != c.want {
			t.Errorf("ssh doing %q → %v (%q), want %v", c.body, got, msg, c.want)
		}
	}
	// ssh can't run at all → unreachable, never "answers".
	os.WriteFile(filepath.Join(dir, "ssh"), []byte("not a script"), 0o755)
	if got, _ := Probe("u@h", "", ""); got != ProbeUnreachable {
		t.Errorf("unrunnable ssh → %v, want ProbeUnreachable", got)
	}
}

func TestPortOpts(t *testing.T) {
	if portOpts("") != nil || portOpts("22") != nil {
		t.Error("the default port must add nothing")
	}
	if got := portOpts("2222"); len(got) != 2 || got[0] != "-p" || got[1] != "2222" {
		t.Errorf("portOpts(2222) = %v", got)
	}
}

// The pinned config keeps everything but IdentityFile, expands Includes in place
// (relative to ~/.ssh), and repeats the enclosing block header after an include that
// opened blocks of its own.
func TestExpandConfigDropsIdentityFiles(t *testing.T) {
	dir := t.TempDir()
	sshDir := filepath.Join(dir, ".ssh")
	os.MkdirAll(filepath.Join(sshDir, "conf.d"), 0o700)
	os.WriteFile(filepath.Join(sshDir, "conf.d", "work"), []byte("Host work\n  HostName w.example\n  IdentityFile ~/.ssh/work\n"), 0o600)
	os.WriteFile(filepath.Join(sshDir, "config"), []byte(
		"Include conf.d/*\nHost a\n  User u\n  IdentityFile=~/.ssh/a\nHost *\n  Include conf.d/work\n  ServerAliveInterval 30\n  identityfile ~/.ssh/id_ed25519\n"), 0o600)
	var b strings.Builder
	expandConfig(&b, filepath.Join(sshDir, "config"), sshDir, dir, 0)
	got := b.String()
	for _, l := range strings.Split(got, "\n") {
		if k, _ := configKeyword(l); k == "identityfile" {
			t.Errorf("IdentityFile survived: %q", l)
		}
	}
	for _, want := range []string{"HostName w.example", "Host a\n  User u", "Host work"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	// ServerAliveInterval belongs to "Host *" again after the included "Host work".
	if !strings.Contains(got, "Host *\n  ServerAliveInterval 30") {
		t.Errorf("enclosing block not restored after the include:\n%s", got)
	}
}
