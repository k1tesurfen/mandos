package remote

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// NOTE: Run/Output/SetupKey shell out to `ssh`/`ssh-copy-id` and need a real server,
// so they aren't unit-tested here. FindPubKey and the control-socket dir lifecycle are.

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

func TestMuxDirLifecycle(t *testing.T) {
	// Mirrors remote.controlDir()'s path formula (it's unexported).
	dir := fmt.Sprintf("/tmp/mandos-ssh.%d", os.Getpid())
	os.RemoveAll(dir)

	if err := SetupMux(); err != nil {
		t.Fatalf("SetupMux: %v", err)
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

// An explicit identity must also pin IdentitiesOnly: -i alone still lets ssh offer
// every agent key, which trips a server's MaxAuthTries before the password prompt.
func TestIdentityOpts(t *testing.T) {
	if got := identityOpts(""); got != nil {
		t.Errorf("identityOpts(\"\") = %q, want nil (ssh-copy-id needs the agent)", got)
	}
	got := identityOpts("/k")
	want := []string{"-i", "/k", "-o", "IdentitiesOnly=yes"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("identityOpts(%q) = %q, want %q", "/k", got, want)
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
