// Package remote runs SSH to client servers with connection multiplexing, and
// installs the current user's SSH key on a server (onboarding).
//
// It shells out to the system `ssh`/`ssh-copy-id` rather than using a Go SSH library
// on purpose: that reuses the user's ~/.ssh/config, known_hosts, agent and any custom
// port, and mirrors wpsite's ControlMaster setup exactly.
package remote

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"mandos/access"
)

// controlDir holds the ControlMaster sockets. Kept under /tmp (not $TMPDIR) because
// the socket path has a hard 104-byte limit on macOS and $TMPDIR is too long once the
// %C hash (40 hex chars) is appended. One directory PER USER, stable across runs, so a
// master opened by one `mandos ssh`/`mandos wp` is reused by the next one (an agent runs
// every command as a new process) until ControlPersist expires. MANDOS_MUX_DIR
// overrides it (tests; keep it short).
func controlDir() string {
	if d := os.Getenv("MANDOS_MUX_DIR"); d != "" {
		return d
	}
	return fmt.Sprintf("/tmp/mandos-ssh-%d", os.Getuid())
}

// controlPersist is how long an idle master stays open after its last session.
const controlPersist = "120"

func muxArgs() []string {
	return []string{
		"-o", "ControlMaster=auto",
		"-o", "ControlPath=" + controlDir() + "/%C",
		"-o", "ControlPersist=" + controlPersist,
	}
}

// SetupMux ensures the control-socket directory exists, belongs to us and is 0700.
// /tmp is shared: a directory someone else created (or a symlink) at our path is
// refused rather than used — whoever owns it could hijack our sessions.
func SetupMux() error {
	d := controlDir()
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(d)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory — remove it (SSH connection sharing needs it)", d)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s belongs to another user — refusing to share SSH connections through it", d)
	}
	return os.Chmod(d, 0o700)
}

// CloseMux closes every open master connection of this user and removes the control dir.
func CloseMux() {
	d := controlDir()
	entries, err := os.ReadDir(d)
	if err != nil {
		return
	}
	for _, e := range entries {
		sock := filepath.Join(d, e.Name())
		_ = exec.Command("ssh", "-o", "ControlPath="+sock, "-O", "exit", "_").Run()
	}
	_ = os.RemoveAll(d)
}

// muxCtl sends a control command ("check", "exit") to the master for target/port.
func muxCtl(target, port, op string) error {
	a := []string{"-o", "ControlPath=" + controlDir() + "/%C", "-O", op}
	a = append(a, portOpts(port)...)
	a = append(a, target)
	c := exec.Command("ssh", a...)
	c.Stdin = nil
	return c.Run() // ssh's "Master running"/"Exit request sent" chatter is dropped
}

// MasterRunning reports whether a shared connection to target/port is open.
func MasterRunning(target, port string) bool { return muxCtl(target, port, "check") == nil }

// CloseMaster closes the shared connection to target/port, if one is open.
func CloseMaster(target, port string) error { return muxCtl(target, port, "exit") }

// ExecOpts tune Exec.
type ExecOpts struct {
	// Batch: never prompt (BatchMode=yes) and accept a first-seen host key (as the
	// onboarding probe does). For callers without a terminal — an agent, a script —
	// where a passphrase/password prompt would hang instead of failing.
	Batch bool
	// TTY: force a remote pseudo-terminal (-t), for interactive remote commands.
	TTY bool
}

// Exec runs `ssh <target> <args...>` over the shared connection, wired to this
// process's stdin/stdout/stderr, and returns ssh's exit code (the remote command's, or
// 255 for ssh's own failures) plus the tail of what went to stderr, so the caller can
// explain an auth failure. The master is NOT closed afterwards: the next call reuses it.
// err is non-nil only when ssh couldn't be started at all.
func Exec(target, port string, o ExecOpts, args ...string) (code int, stderrTail string, err error) {
	if err := SetupMux(); err != nil {
		return 0, "", err
	}
	a := append(muxArgs(), "-o", "ConnectTimeout=15")
	a = append(a, identityOpts("")...)
	if o.Batch {
		a = append(a, "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new")
	}
	if o.TTY {
		a = append(a, "-t")
	}
	a = append(a, portOpts(port)...)
	a = append(a, target)
	a = append(a, args...)
	cmd := exec.Command("ssh", a...)
	tail := &tailBuffer{max: 4096}
	cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, tail)
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, tail.String(), nil
	case errors.As(err, &ee):
		return ee.ExitCode(), tail.String(), nil
	}
	return 0, tail.String(), err
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.b) }

// Failure classifies why ssh itself failed (exit 255), from its stderr.
type Failure int

const (
	FailOther   Failure = iota // anything else (unreachable, timeout, …)
	FailAuth                   // the server refused our key / we had none to offer
	FailHostKey                // host key unknown or CHANGED — needs a human
)

// Classify looks at ssh's stderr after an exit 255.
func Classify(stderr string) Failure {
	switch {
	case strings.Contains(stderr, "Host key verification failed"),
		strings.Contains(stderr, "REMOTE HOST IDENTIFICATION HAS CHANGED"):
		return FailHostKey
	case strings.Contains(stderr, "Permission denied"),
		strings.Contains(stderr, "Too many authentication failures"),
		strings.Contains(stderr, "Connection closed by authenticating user"),
		strings.Contains(stderr, "Authentication failed"):
		return FailAuth
	}
	return FailOther
}

// Quote joins args into one remote command line, each argument single-quoted for the
// remote POSIX shell — so `wp search-replace 'old url' 'new url'` arrives as four words
// no matter what's in them. (ssh itself just joins its arguments with spaces.)
func Quote(args ...string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if safeWord.MatchString(a) {
			q[i] = a
		} else {
			q[i] = shQuote(a)
		}
	}
	return strings.Join(q, " ")
}

// safeWord: characters a POSIX shell takes literally, so no quotes are needed (keeps
// the remote command readable in --dry output).
var safeWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// StdinIsTerminal: stdin is a character device that isn't /dev/null (which is one too —
// a script running `mandos … </dev/null` must never get a prompt).
func StdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, null) {
		return false
	}
	return true
}

// Output runs a remote command and returns its stdout (stderr passes through).
func Output(target, port string, args ...string) ([]byte, error) {
	if err := SetupMux(); err != nil {
		return nil, err
	}
	a := append(muxArgs(), identityOpts("")...)
	a = append(a, portOpts(port)...)
	a = append(a, target)
	a = append(a, args...)
	cmd := exec.Command("ssh", a...)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

// DefaultIdentity is the user's mandos key (config `identity`, set by main at start):
// when set, EVERY connection — ssh/wp/scripts, probes, key installs — authenticates
// with this one key only, and it is the key that gets installed. An explicit identity
// passed to a function still wins. "" = not chosen: ssh's usual default keys / agent.
var DefaultIdentity string

// effectiveIdentity is identity, or the user's mandos key when none was given.
func effectiveIdentity(identity string) string {
	if identity == "" {
		return DefaultIdentity
	}
	return identity
}

// identityOpts returns the ssh/ssh-copy-id options that pin authentication to one
// key — the given one, else the user's mandos key — or nothing when there is neither.
//
// IdentitiesOnly=yes matters as much as -i: without it ssh still offers every key in
// the agent alongside the requested one, and a server with a low MaxAuthTries (3 is
// common) disconnects with "Too many authentication failures" before the password
// prompt that ssh-copy-id needs. With no identity we must stay silent — ssh-copy-id
// takes the keys it installs from `ssh-add -L`, so pinning would leave it nothing.
//
// -F: ssh ADDS every IdentityFile from ~/.ssh/config (a "Host *" block is common) to the
// -i key and offers those too — even with IdentitiesOnly — so "only this key" would be
// a lie, a test of one key could succeed with another, and ssh-copy-id would skip an
// install because the config key already gets in. So a pinned connection reads a copy
// of the config without IdentityFile lines (pinnedConfig); without one, -F is left out.
func identityOpts(identity string) []string {
	identity = effectiveIdentity(identity)
	if identity == "" {
		return nil
	}
	a := []string{"-i", identity, "-o", "IdentitiesOnly=yes"}
	if cfg, err := pinnedConfig(); err == nil {
		a = append(a, "-F", cfg)
	}
	return a
}

var (
	pinnedOnce sync.Once
	pinnedPath string
	pinnedErr  error
)

// pinnedConfig writes (once per process) the user's ssh config — ~/.ssh/config, then
// the system's /etc/ssh/ssh_config, both with every Include expanded in place — minus
// all IdentityFile lines, and returns its path. Everything else (Host aliases, User,
// Port, ProxyJump, …) stays as the user wrote it. MANDOS_SSH_CONFIG / MANDOS_SSH_SYSCONFIG
// override the sources (tests).
func pinnedConfig() (string, error) {
	pinnedOnce.Do(func() {
		if err := SetupMux(); err != nil {
			pinnedErr = err
			return
		}
		home, _ := os.UserHomeDir()
		userCfg := os.Getenv("MANDOS_SSH_CONFIG")
		if userCfg == "" {
			userCfg = filepath.Join(home, ".ssh", "config")
		}
		sysCfg := os.Getenv("MANDOS_SSH_SYSCONFIG")
		if sysCfg == "" {
			sysCfg = "/etc/ssh/ssh_config"
		}
		var b strings.Builder
		b.WriteString("# written by mandos: your ssh config without IdentityFile lines, so a pinned\n# key (-i … IdentitiesOnly) is the ONLY key offered. Regenerated on every run.\n")
		expandConfig(&b, userCfg, filepath.Join(home, ".ssh"), home, 0)
		b.WriteString("\nMatch all\n")
		expandConfig(&b, sysCfg, "/etc/ssh", home, 0)
		p := filepath.Join(controlDir(), "pinned_ssh_config")
		tmp := fmt.Sprintf("%s.%d", p, os.Getpid())
		if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
			pinnedErr = err
			return
		}
		if err := os.Rename(tmp, p); err != nil {
			os.Remove(tmp)
			pinnedErr = err
			return
		}
		pinnedPath = p
	})
	return pinnedPath, pinnedErr
}

// expandConfig copies one ssh config file into b without IdentityFile lines, replacing
// each Include with the (equally filtered) files it names. Relative Include paths are
// resolved against base (~/.ssh for the user's files, /etc/ssh for the system's), as
// ssh does. An Include inside a Host/Match block is conditional in ssh; inline, the
// included Host lines would swallow the rest of the block — so the block's header is
// repeated after an include that changed it.
func expandConfig(b *strings.Builder, path, base, home string, depth int) {
	data, err := os.ReadFile(path)
	if err != nil || depth > 16 {
		return
	}
	header := "Match all" // the block we're in (top level = everything)
	for _, raw := range strings.Split(string(data), "\n") {
		key, rest := configKeyword(raw)
		switch key {
		case "identityfile":
			continue
		case "host", "match":
			header = strings.TrimSpace(raw)
		case "include":
			changed := false
			for _, pat := range strings.Fields(rest) {
				pat = strings.Trim(pat, `"`)
				if strings.HasPrefix(pat, "~/") {
					pat = filepath.Join(home, pat[2:])
				} else if !filepath.IsAbs(pat) {
					pat = filepath.Join(base, pat)
				}
				files, _ := filepath.Glob(pat)
				for _, f := range files {
					before := b.Len()
					b.WriteString("# include " + f + "\n")
					expandConfig(b, f, base, home, depth+1)
					if blockIn(b.String()[before:]) {
						changed = true
					}
				}
			}
			if changed {
				b.WriteString(header + "\n")
			}
			continue
		}
		b.WriteString(raw + "\n")
	}
}

// configKeyword returns a config line's keyword (lowercase) and the rest, for both
// "Keyword value" and "Keyword=value".
func configKeyword(line string) (string, string) {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") {
		return "", ""
	}
	i := strings.IndexAny(t, " \t=")
	if i < 0 {
		return strings.ToLower(t), ""
	}
	return strings.ToLower(t[:i]), strings.TrimLeft(t[i:], " \t=")
}

// blockIn: does this config text open a Host or Match block?
func blockIn(text string) bool {
	for _, l := range strings.Split(text, "\n") {
		if k, _ := configKeyword(l); k == "host" || k == "match" {
			return true
		}
	}
	return false
}

// portOpts returns "-p <port>" for a non-default port, nothing for "" or "22". The
// registry stores a port only when it isn't 22, so almost every call passes "".
// (ssh and ssh-copy-id both take -p.)
func portOpts(port string) []string {
	if port == "" || port == "22" {
		return nil
	}
	return []string{"-p", port}
}

// SetupKey ensures key-based SSH auth to target works. It probes first (BatchMode,
// accept-new host key) and returns nil if the key already works; otherwise it installs
// the key via ssh-copy-id, or — on macOS, which ships no ssh-copy-id — appends the
// public key to the remote authorized_keys manually. identity is optional (a private
// key path); empty means "use the default key". port "" / "22" = the default port.
func SetupKey(target, port, identity string) error {
	_, err := InstallKey(target, port, identity)
	return err
}

// InstallKey is SetupKey that also reports whether key login already worked before
// (nothing was installed) — so callers can say "already fine" vs "installed".
func InstallKey(target, port, identity string) (already bool, err error) {
	return InstallKeyOut(target, port, identity, os.Stdout)
}

// InstallKeyOut is InstallKey with the tools' chatter (ssh-copy-id, ssh-keygen) sent to
// out instead of stdout — for commands whose stdout is a JSON answer.
func InstallKeyOut(target, port, identity string, out io.Writer) (already bool, err error) {
	identity = effectiveIdentity(identity) // the user's mandos key, when chosen
	// With no explicit identity, make sure the user actually has a default key to
	// install (a fresh Mac has none) — generate one before probing.
	if identity == "" {
		if err := ensureLocalKey(out); err != nil {
			return false, err
		}
	}

	probe := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "StrictHostKeyChecking=accept-new"}
	probe = append(probe, identityOpts(identity)...)
	probe = append(probe, portOpts(port)...)
	probe = append(probe, target, "true")
	if exec.Command("ssh", probe...).Run() == nil {
		return true, nil // key-based auth already works
	}

	// A server-password prompt may follow. Set up the askpass bridge so it can be
	// answered by a native dialog when there's no terminal (GUI); harmless on a terminal.
	apEnv, apCleanup := askpassSetup()
	defer apCleanup()

	if _, err := exec.LookPath("ssh-copy-id"); err == nil {
		a := []string{"-o", "StrictHostKeyChecking=accept-new"}
		a = append(a, identityOpts(identity)...)
		a = append(a, portOpts(port)...)
		a = append(a, target)
		c := exec.Command("ssh-copy-id", a...)
		c.Env = append(os.Environ(), apEnv...)
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, out, os.Stderr
		return false, installed(runPrompting(c), target, port, identity, out)
	}

	// macOS fallback: append the public key over a normal ssh session.
	pub, err := FindPubKey(identity)
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(pub)
	if err != nil {
		return false, err
	}
	fallback := append([]string{"-o", "StrictHostKeyChecking=accept-new"}, identityOpts(identity)...)
	fallback = append(fallback, portOpts(port)...)
	fallback = append(fallback, target,
		"umask 077; mkdir -p ~/.ssh && cat >> ~/.ssh/authorized_keys")
	c := exec.Command("ssh", fallback...)
	c.Env = append(os.Environ(), apEnv...)
	c.Stdin = strings.NewReader(string(data))
	c.Stdout, c.Stderr = out, os.Stderr
	return false, installed(runPrompting(c), target, port, identity, out)
}

// installed judges an install by a real login with the key, not by the tool's exit
// code: some hosts (IONOS) end a command that ran completely with exit 255, so
// ssh-copy-id reports a failure although the key is there. If the key logs in now, it
// is installed; otherwise the tool's error stands.
func installed(err error, target, port, identity string, out io.Writer) error {
	if err == nil {
		return nil
	}
	if res, _ := Probe(target, port, identity); res == ProbeOK {
		fmt.Fprintf(out, "(the install reported %v, but key login works now — the key is installed)\n", err)
		return nil
	}
	return err
}

// askpassSetup writes a tiny wrapper script that execs `mandos askpass` and returns the
// environment additions (SSH_ASKPASS + a placeholder DISPLAY) that make OpenSSH use it.
//
// Effect: when a command runs WITHOUT a controlling terminal (e.g. launched from a GUI),
// ssh/ssh-copy-id read the password from that helper — which pops a native macOS dialog
// (`mandos askpass`) — instead of the unreachable /dev/tty. When run FROM a terminal, ssh
// still prompts on the terminal: SSH_ASKPASS is only consulted when no tty is present, and
// we deliberately do NOT set SSH_ASKPASS_REQUIRE=force. So plain CLI use is unchanged.
//
// Without a terminal on stdin (a GUI, or an agent like Claude Code — whose process may
// still have a controlling terminal that ssh would open and silently wait on) we DO set
// SSH_ASKPASS_REQUIRE=force (OpenSSH ≥ 8.4), so the prompt is always the dialog.
//
// The dialog logic lives in this same binary, so nothing extra ships — the wrapper is a
// 2-line temp file. cleanup removes it; call it after the ssh command finishes. On any
// failure it returns nil env + a no-op cleanup, so callers degrade to the old tty-only
// behaviour rather than breaking.
func askpassSetup() (env []string, cleanup func()) {
	cleanup = func() {}
	self, err := os.Executable()
	if err != nil {
		return nil, cleanup
	}
	f, err := os.CreateTemp("", "mandos-askpass-*.sh")
	if err != nil {
		return nil, cleanup
	}
	// ssh invokes the askpass program with the prompt string as its single argument.
	script := "#!/bin/sh\nexec " + shQuote(self) + " askpass \"$@\"\n"
	if _, err := f.WriteString(script); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, cleanup
	}
	f.Close()
	if err := os.Chmod(f.Name(), 0o700); err != nil {
		os.Remove(f.Name())
		return nil, cleanup
	}
	name := f.Name()
	cleanup = func() { os.Remove(name) }
	env = []string{"SSH_ASKPASS=" + name}
	// ssh only consults SSH_ASKPASS (when it has no tty) if DISPLAY is also set. The value
	// is irrelevant to our osascript helper — set a placeholder only if there is none.
	if os.Getenv("DISPLAY") == "" {
		env = append(env, "DISPLAY=:0")
	}
	if !StdinIsTerminal() {
		env = append(env, "SSH_ASKPASS_REQUIRE=force")
	}
	return env, cleanup
}

// PromptTimeout is how long a command that may wait for a password dialog runs
// without a terminal before mandos gives up (nobody is at the dialog).
// (A variable so tests can shorten it.)
var PromptTimeout = 120 * time.Second

// ErrPromptTimeout: nobody answered the password dialog within PromptTimeout.
var ErrPromptTimeout = errors.New("gave up waiting for the password (nobody answered the dialog)")

// runPrompting runs a command that may ask for a password. On a terminal it runs as
// is (the user is there). Without one the prompt is a dialog (see askpassSetup) that
// may go unanswered — the command and everything it started (ssh, the dialog) is
// killed after PromptTimeout instead of hanging forever.
func runPrompting(c *exec.Cmd) error {
	if StdinIsTerminal() {
		return c.Run()
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(PromptTimeout):
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		<-done
		return ErrPromptTimeout
	}
}

// shQuote single-quotes s for safe interpolation into a /bin/sh script.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ensureLocalKey makes sure a default SSH key exists, generating an ed25519 keypair at
// ~/.ssh/id_ed25519 if the user has none (a fresh Mac). ssh-keygen runs interactively
// (prompts for a passphrase — Enter twice for none). No-op when a key already exists.
func ensureLocalKey(out io.Writer) error {
	if _, err := FindPubKey(""); err == nil {
		return nil
	}
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		return fmt.Errorf("no SSH key found and ssh-keygen is unavailable — create one with: ssh-keygen -t ed25519")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return err
	}
	comment := "mandos"
	if u, err := user.Current(); err == nil {
		comment = "mandos-" + u.Username
	}
	if h, err := os.Hostname(); err == nil {
		comment += "@" + h
	}
	fmt.Fprintln(os.Stderr, "No SSH key found — creating one at ~/.ssh/id_ed25519 (press Enter / leave empty for no passphrase).")
	apEnv, apCleanup := askpassSetup()
	defer apCleanup()
	c := exec.Command("ssh-keygen", "-t", "ed25519", "-f", filepath.Join(sshDir, "id_ed25519"), "-C", comment)
	c.Env = append(os.Environ(), apEnv...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, out, os.Stderr
	return runPrompting(c)
}

// FindPubKey locates a public key: identity (+ ".pub" if needed) when given, else the
// first of the usual keys in ~/.ssh.
func FindPubKey(identity string) (string, error) {
	if identity != "" {
		if strings.HasSuffix(identity, ".pub") {
			return identity, nil
		}
		return identity + ".pub", nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	for _, n := range []string{"id_ed25519.pub", "id_rsa.pub", "id_ecdsa.pub"} {
		p := filepath.Join(home, ".ssh", n)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no SSH public key found in ~/.ssh (id_ed25519/id_rsa/id_ecdsa) — generate one with ssh-keygen")
}

// ---------------------------------------------------------------------------
// Connection probe, key list, WordPress search (used by the client wizards)
// ---------------------------------------------------------------------------

// ProbeResult classifies a non-interactive connection attempt.
type ProbeResult int

const (
	// ProbeOK: connected and key authentication works.
	ProbeOK ProbeResult = iota
	// ProbeAuth: the server answered, but key auth isn't set up yet (or was refused).
	// The host and port are right — installing a key is the next step.
	ProbeAuth
	// ProbeUnreachable: no SSH server answered (refused, timeout, unknown host, …) —
	// the host or the port is wrong.
	ProbeUnreachable
)

// Probe tries `ssh <target> true` without any prompt (BatchMode) and classifies the
// outcome. The second value is ssh's own message, for the user.
func Probe(target, port, identity string) (ProbeResult, string) {
	// ControlMaster=no + ControlPath=none: a REAL login every time — never ride on an
	// open shared connection (the user's own ~/.ssh/config may set one up), or a key
	// that stopped working would look fine.
	a := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=8", "-o", "StrictHostKeyChecking=accept-new",
		"-o", "ControlMaster=no", "-o", "ControlPath=none"}
	a = append(a, identityOpts(identity)...)
	a = append(a, portOpts(port)...)
	a = append(a, target, "true")
	var errb strings.Builder
	c := exec.Command("ssh", a...)
	c.Stdin = strings.NewReader("")
	c.Stderr = &errb
	err := c.Run()
	if err == nil {
		return ProbeOK, ""
	}
	msg := strings.TrimSpace(errb.String())
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		// ssh itself couldn't run (missing, broken): nothing was reached at all.
		return ProbeUnreachable, "cannot run ssh: " + err.Error()
	}
	if ee.ExitCode() != 255 {
		// ssh reports its OWN failures as 255; anything else is the remote command's
		// status — we got in (and `true` shouldn't fail, but the connection is fine).
		return ProbeOK, ""
	}
	for _, m := range authMarkers {
		if strings.Contains(msg, m) {
			return ProbeAuth, msg
		}
	}
	// Refused, timeout, unknown host, or any other connection-level failure: the
	// host/port is what needs attention.
	return ProbeUnreachable, msg
}

// authMarkers are ssh's messages for "the server answered, but didn't let us in (yet)".
var authMarkers = []string{
	"Permission denied", "Too many authentication failures", "Authentication failed",
	"Host key verification failed", "no matching host key type", "Connection closed by authenticating user",
}

// Key is one of the user's SSH keys: a private key with its .pub next to it.
type Key struct {
	Private     string // path of the private key (what -i takes)
	Name        string // file name, e.g. "id_ed25519"
	Type        string // e.g. "ssh-ed25519"
	Comment     string // the key's comment, usually user@host
	Blob        string // the base64 part of the public key (its identity)
	Fingerprint string // SHA256:… as ssh-keygen -l shows it ("" if the .pub is damaged)
}

// ListKeys returns the keys in ~/.ssh that have BOTH halves (a lone .pub can't be used
// to log in), the usual defaults first (id_ed25519, id_rsa, id_ecdsa), then by name.
func ListKeys() ([]Key, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	pubs, _ := filepath.Glob(filepath.Join(home, ".ssh", "*.pub"))
	rank := map[string]int{"id_ed25519": 0, "id_rsa": 1, "id_ecdsa": 2}
	var keys []Key
	for _, pub := range pubs {
		priv := strings.TrimSuffix(pub, ".pub")
		if _, err := os.Stat(priv); err != nil {
			continue
		}
		k := Key{Private: priv, Name: filepath.Base(priv)}
		if b, err := os.ReadFile(pub); err == nil {
			f := strings.Fields(string(b))
			if len(f) > 0 {
				k.Type = f[0]
			}
			if len(f) > 1 {
				k.Blob = f[1]
			}
			if len(f) > 2 {
				k.Comment = strings.Join(f[2:], " ")
			}
			if pk, err := access.ParseKey(string(b)); err == nil {
				k.Fingerprint = pk.Fingerprint()
			}
		}
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		ri, iok := rank[keys[i].Name]
		rj, jok := rank[keys[j].Name]
		switch {
		case iok && jok:
			return ri < rj
		case iok != jok:
			return iok
		}
		return keys[i].Name < keys[j].Name
	})
	return keys, nil
}

// ResolveKey turns what a user types for "my key" — a file name in ~/.ssh
// ("agentur_ed25519"), "~/.ssh/x", an absolute path, or the .pub of any of those — into
// the private key's path, and checks that BOTH halves exist (a lone .pub can't log in,
// a lone private key can't be installed).
func ResolveKey(spec string) (string, error) {
	spec = strings.TrimSuffix(strings.TrimSpace(spec), ".pub")
	if spec == "" {
		return "", fmt.Errorf("no key given")
	}
	p := spec
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
	case !strings.Contains(p, "/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, ".ssh", p)
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("no private key at %s", p)
	}
	if _, err := os.Stat(p + ".pub"); err != nil {
		return "", fmt.Errorf("%s has no public half (%s.pub) — mandos needs both to install it", p, p)
	}
	return p, nil
}

// WPInstall is one WordPress install found on a server.
type WPInstall struct {
	Root    string // absolute path of the install (the dir holding wp-settings.php)
	Version string // from wp-includes/version.php
	URL     string // home URL via wp-cli; empty when wp-cli can't tell
	Copy    bool   // looks like a staging/backup copy (path or URL heuristics)
}

// findWPScript runs on the SERVER (piped to `sh -s`). It looks for
// wp-includes/version.php below the usual web roots — pruning wp-content, node_modules
// and VCS dirs, so uploads are never walked — resolves symlinks so an install reached
// twice is listed once, and prints "WPI<TAB>root<TAB>version<TAB>url" per install.
const findWPScript = `
for b in "$HOME" /var/www /srv /html /home/www; do
  [ -d "$b" ] && (cd "$b" 2>/dev/null && pwd -P)
done | sort -u | while IFS= read -r b; do
  find "$b" -maxdepth 7 \( -name wp-content -o -name node_modules -o -name .git -o -name .cache -o -name .Trash \) -prune \
    -o -path '*/wp-includes/version.php' -print 2>/dev/null
done | sed 's#/wp-includes/version.php$##' | while IFS= read -r r; do
  [ -f "$r/wp-settings.php" ] || continue
  (cd "$r" 2>/dev/null && pwd -P)
done | sort -u | while IFS= read -r r; do
  v=$(sed -n "s/^\$wp_version = '\([^']*\)'.*/\1/p" "$r/wp-includes/version.php" 2>/dev/null | head -1)
  u=""
  if command -v wp >/dev/null 2>&1; then
    u=$(cd "$r" && wp option get home --skip-plugins --skip-themes 2>/dev/null </dev/null | tr -d '\r' | grep -E '^https?://' | head -1)
  fi
  printf 'WPI\t%s\t%s\t%s\n' "$r" "$v" "$u"
done
`

// copyRe matches path segments / hosts that usually mean "a copy of a site".
var copyRe = regexp.MustCompile(`(?i)(^|[-_./])(staging|stage|stg|wpstg|backups?|bak|old|alt|tmp|temp|test|dev|copy|clone|kopie|sicherung)([-_.0-9/]|$)`)

// FindWordPress lists the WordPress installs on the server — real sites first, likely
// copies (staging clones, backup/old/tmp folders) after, each group by path.
func FindWordPress(target, port string) ([]WPInstall, error) {
	out, err := Script(target, port, findWPScript)
	if err != nil {
		return nil, err
	}
	var found []WPInstall
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) < 4 || f[0] != "WPI" || !filepath.IsAbs(f[1]) {
			continue
		}
		w := WPInstall{Root: f[1], Version: f[2], URL: f[3]}
		host := w.URL
		if i := strings.Index(host, "://"); i >= 0 {
			host = host[i+3:]
		}
		w.Copy = copyRe.MatchString(w.Root) || copyRe.MatchString(host)
		found = append(found, w)
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].Copy != found[j].Copy {
			return !found[i].Copy
		}
		return found[i].Root < found[j].Root
	})
	return found, nil
}

// Script runs a shell script on the server (piped to `sh -s`, so its quoting is never
// re-parsed by a remote shell) and returns its stdout. Non-interactive (BatchMode).
func Script(target, port, script string) ([]byte, error) {
	if err := SetupMux(); err != nil {
		return nil, err
	}
	a := append(muxArgs(), "-o", "BatchMode=yes")
	a = append(a, identityOpts("")...)
	a = append(a, portOpts(port)...)
	a = append(a, target, "sh -s")
	cmd := exec.Command("ssh", a...)
	cmd.Stdin = strings.NewReader(script)
	var errb strings.Builder
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%v: %s", err, strings.TrimSpace(errb.String()))
	}
	return out, nil
}

// IsMstudio reports whether target is a mittwald mStudio SSH target
// (<login>@<app>@ssh.<cluster>.project.host). Its keys live in the user's mStudio
// profile — never in an authorized_keys mandos could write.
func IsMstudio(target string) bool {
	host := target
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	return strings.HasSuffix(strings.ToLower(host), ".project.host")
}

// Login returns the canonical login ssh really uses for target/port —
// "user@hostname:port", lowercased host, as `ssh -G` resolves it (Host aliases, User/
// Port from ~/.ssh/config) — so one server account is never counted twice just because
// it is written two ways ("22" vs "", u@HOST vs u@host, an alias). Falls back to the
// normalised strings when ssh -G gives nothing usable.
func Login(target, port string) string {
	user, host := "", target
	if i := strings.LastIndex(target, "@"); i >= 0 {
		user, host = target[:i], target[i+1:]
	}
	p := port
	if p == "" {
		p = "22"
	}
	a := append([]string{"-G"}, portOpts(port)...)
	if out, err := exec.Command("ssh", append(a, target)...).Output(); err == nil {
		var gu, gh, gp string
		for _, l := range strings.Split(string(out), "\n") {
			k, v, _ := strings.Cut(strings.TrimSpace(l), " ")
			switch k {
			case "user":
				gu = v
			case "hostname":
				gh = v
			case "port":
				gp = v
			}
		}
		if gu != "" && gh != "" && gp != "" {
			user, host, p = gu, gh, gp
		}
	}
	return user + "@" + strings.ToLower(host) + ":" + p
}
