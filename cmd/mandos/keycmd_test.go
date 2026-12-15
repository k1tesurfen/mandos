package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeKeyServers is fakeServers with real key checking: a login works only when the
// offered key's public half is in that server's authorized_keys — with -i exactly that
// key (as IdentitiesOnly would), without -i any of the user's ~/.ssh/*.pub (ssh's
// defaults / the agent). Like real ssh, the IdentityFile keys of ~/.ssh/config are offered
// TOO — unless -F points elsewhere (mandos's pinned config). So "which key gets in" is
// decided by the file, like sshd does.
const fakeKeyServers = `#!/bin/bash
target=""; id=""; cfg=""; rest=()
while [ $# -gt 0 ]; do
  case "$1" in
    -i) id="$2"; shift 2 ;;
    -F) cfg="$2"; shift 2 ;;
    -o|-p|-l|-S) shift 2 ;;
    -*) shift ;;
    *) if [ -z "$target" ]; then target="$1"; else rest+=("$1"); fi; shift ;;
  esac
done
echo "ssh id=$(basename "${id:-none}") target=$target cmd=${rest[*]}" >> "$FAKE_SERVERS/log"
home="$FAKE_SERVERS/$target"
[ -d "$home" ] || { echo "ssh: Could not resolve hostname ${target#*@}" >&2; exit 255; }
ak="$home/.ssh/authorized_keys"
in_ak() { for p in "$@"; do b=$(awk '{print $2}' "$p" 2>/dev/null); [ -n "$b" ] && [ -f "$ak" ] && grep -qF -- "$b" "$ak" && return 0; done; return 1; }
extra=()
if [ -z "$cfg" ] && [ -f "$HOME/.ssh/config" ]; then
  for f in $(awk 'tolower($1)=="identityfile"{print $2}' "$HOME/.ssh/config"); do extra+=("${f/#\~/$HOME}.pub"); done
fi
if [ -n "$id" ]; then in_ak "$id.pub" "${extra[@]}"; else in_ak "$HOME"/.ssh/*.pub; fi || { echo "$target: Permission denied (publickey)." >&2; exit 255; }
case "${rest[*]}" in
  true) exit 0 ;;
  "sh -s") HOME="$home" exec sh -s ;;
esac
echo "fake ssh: unexpected command ${rest[*]}" >&2; exit 1
`

func newKeyCmdWorld(t *testing.T) (*keysWorld, string) {
	w := newKeysWorld(t)
	bin := filepath.Join(w.dir, "bin")
	home := filepath.Join(w.dir, "home")
	os.WriteFile(filepath.Join(bin, "ssh"), []byte(fakeKeyServers), 0o755)
	ssh := filepath.Join(home, ".ssh")
	os.Remove(filepath.Join(ssh, "id_ed25519.pub"))
	for name, pub := range map[string]string{"id_ed25519": bobPub, "agentur_ed25519": annaPub, "id_rsa": oldPub} {
		os.WriteFile(filepath.Join(ssh, name), []byte("PRIVATE"), 0o600)
		os.WriteFile(filepath.Join(ssh, name+".pub"), []byte(pub+"\n"), 0o644)
	}
	w.env = append(w.env, "MANDOS_WIZARD=off")
	return w, ssh
}

func TestKeyChooseCheckAndRemove(t *testing.T) {
	w, ssh := newKeyCmdWorld(t)
	// The team file knows anna's key — that's agentur_ed25519 here.
	if r := w.m(t, "team", "person", "add", "anna", annaPub); r.code != 0 {
		t.Fatal(r.stderr)
	}
	w.server(t, "me@shop.example", "# hoster's line\n"+oldPub+"\n"+bobPub+"\n")
	// A common ~/.ssh/config: a key for every host. ssh adds it to any -i key, so without
	// mandos's pinned config every key would seem to log in (and agentur_ed25519 too).
	os.WriteFile(filepath.Join(ssh, "config"), []byte("Host *\n  ServerAliveInterval 30\n  IdentityFile ~/.ssh/id_ed25519\n"), 0o600)
	if r := w.m(t, "client", "add", "shop", "--ssh", "me@shop.example", "--no-wordpress", "--no-key"); r.code != 0 {
		t.Fatal(r.stderr)
	}

	// Nothing chosen: show is empty (exit 0), list says so, and marks the team's key.
	if r := w.m(t, "key", "show"); r.code != 0 || strings.TrimSpace(r.stdout) != "" {
		t.Fatalf("key show without a choice: %d %q", r.code, r.stdout)
	}
	var l keyList
	r := w.m(t, "key", "list", "--json")
	if err := json.Unmarshal([]byte(r.stdout), &l); err != nil || len(l.Keys) != 3 || l.Chosen != "" {
		t.Fatalf("key list --json: %v %+v", err, r.stdout)
	}
	for _, k := range l.Keys {
		if (k.Team == "anna") != (k.Name == "agentur_ed25519") || k.Fingerprint == "" {
			t.Errorf("key %+v", k)
		}
	}
	// No terminal + several keys + none chosen: setup-key never asks, it hints.
	if r := w.m(t, "client", "setup-key", "shop"); !strings.Contains(r.stderr, "mandos key use") {
		t.Errorf("no hint without a terminal: %q", r.stderr)
	}

	// Choose. A missing key or a lone half is refused.
	if r := w.m(t, "key", "use", "nope"); r.code == 0 {
		t.Error("key use of a missing key succeeded")
	}
	os.WriteFile(filepath.Join(ssh, "lonely"), []byte("PRIVATE"), 0o600)
	if r := w.m(t, "key", "use", "lonely"); r.code == 0 || !strings.Contains(r.stderr, "public half") {
		t.Errorf("key without .pub: %d %q", r.code, r.stderr)
	}
	if r := w.m(t, "key", "use", "agentur_ed25519.pub"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	want := filepath.Join(ssh, "agentur_ed25519")
	for _, args := range [][]string{{"key", "show"}, {"config", "get", "identity"}} {
		if r := w.m(t, args...); strings.TrimSpace(r.stdout) != want {
			t.Errorf("%v = %q, want %q", args, r.stdout, want)
		}
	}

	// shop: my key isn't there, but two of my other keys get in.
	var kc keyCheck
	r = w.m(t, "client", "keys", "shop", "--json")
	if err := json.Unmarshal([]byte(r.stdout), &kc); err != nil {
		t.Fatalf("%v: %s %s", err, r.stdout, r.stderr)
	}
	if kc.Status != "missing" || kc.Chosen != "agentur_ed25519" || len(kc.Others) != 2 ||
		kc.Others[0].Name != "id_ed25519" || kc.Others[1].Name != "id_rsa" {
		t.Fatalf("client keys: %+v", kc)
	}
	// Every connection now uses ONLY my key: ssh is refused although id_ed25519 would work.
	if r := w.m(t, "ssh", "shop", "--", "true"); r.code == 0 || !strings.Contains(r.stderr, "agentur_ed25519") {
		t.Errorf("ssh with the chosen key: exit %d %q", r.code, r.stderr)
	}
	// Removing another key while mine doesn't log in yet: refused (could be my way in).
	if r := w.m(t, "client", "remove-key", "shop", "id_rsa"); r.code == 0 || !strings.Contains(r.stderr, "install it first") {
		t.Errorf("remove-key without my key on the server: %d %q", r.code, r.stderr)
	}

	// Install mine (as setup-key would), then take the others off.
	w.server(t, "me@shop.example", w.keysOn(t, "me@shop.example")+annaPub+"\n")
	r = w.m(t, "client", "keys", "shop", "--json")
	json.Unmarshal([]byte(r.stdout), &kc)
	if kc.Status != "ok" || len(kc.Others) != 2 {
		t.Fatalf("after install: %+v", kc)
	}
	if r := w.m(t, "client", "remove-key", "shop", "agentur_ed25519"); r.code == 0 {
		t.Error("removed my own chosen key")
	}
	if r := w.m(t, "client", "remove-key", "shop", "id_rsa"); r.code != 0 {
		t.Fatalf("remove-key: %s", r.stderr)
	}
	if got, want := w.keysOn(t, "me@shop.example"), "# hoster's line\n"+bobPub+"\n"+annaPub+"\n"; got != want {
		t.Errorf("authorized_keys after remove:\n%s\nwant:\n%s", got, want)
	}
	if _, err := os.Stat(filepath.Join(w.servers, "me@shop.example", ".ssh", "authorized_keys.mandos-backup")); err != nil {
		t.Error("no backup kept")
	}
	// A line the team placed (marked) is never removed here.
	w.server(t, "me@shop.example", annaPub+"\n"+marked(bobPub, "bob")+"\n")
	if r := w.m(t, "client", "remove-key", "shop", "id_ed25519"); r.code == 0 || !strings.Contains(r.stderr, "TEAM") {
		t.Errorf("team-placed key: %d %q", r.code, r.stderr)
	}
	// Not there: nothing to do, exit 0.
	if r := w.m(t, "client", "remove-key", "shop", "id_rsa"); r.code != 0 || !strings.Contains(r.stdout, "nothing to remove") {
		t.Errorf("absent key: %d %q %q", r.code, r.stdout, r.stderr)
	}

	// The chosen key file disappears: commands that install say so instead of failing
	// with a mysterious "Permission denied".
	os.Remove(want)
	if r := w.m(t, "client", "setup-key", "shop"); r.code == 0 || !strings.Contains(r.stderr, "is gone") {
		t.Errorf("gone key: %d %q", r.code, r.stderr)
	}
	if r := w.m(t, "key", "unset"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	if r := w.m(t, "key", "show"); strings.TrimSpace(r.stdout) != "" {
		t.Errorf("key unset left %q", r.stdout)
	}
}

// Some hosts (IONOS) end a completed command with exit 255: ssh-copy-id then "fails"
// although the key is there. setup-key judges by a login with the key instead.
func TestSetupKeyTrustsTheLoginNotTheExitCode(t *testing.T) {
	w := newWizWorld(t)
	w.run(t, "client", "unset", "acme", "port") // the fake server listens on 22
	os.WriteFile(filepath.Join(w.state, "copyid_exit255"), nil, 0o644)
	r := w.wiz(t, "1\n", "client", "setup-key", "acme")
	if r.code != 0 || !strings.Contains(r.stdout, "installed") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.stderr)
	}
	// …but a real failure (nothing installed) still fails.
	w2 := newWizWorld(t)
	w2.run(t, "client", "unset", "acme", "port")
	w2.openPort = "2200" // ssh-copy-id can't connect
	if r := w2.wiz(t, "1\n", "client", "setup-key", "acme"); r.code == 0 {
		t.Errorf("a failed install exited 0:\n%s\n%s", r.stdout, r.stderr)
	}
}
