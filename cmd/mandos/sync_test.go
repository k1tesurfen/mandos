package main

import (
	"os"
	"strings"
	"testing"
)

// Reading commands sync the team file first: new clients and team changes arrive
// without `client import`; stdout stays exactly the command's own output and stderr
// stays empty (not a terminal) — wpsite parses both.
func TestReadCommandsSyncTheTeamFile(t *testing.T) {
	w := newWorld(t) // local "acme" (no id) clashes with the team's acme
	w.writeTeam(t, teamBody)
	r := w.run(t, "client", "list")
	if r.code != 0 || r.stdout != "acme\nbaker\n" || r.stderr != "" {
		t.Fatalf("list: %d %q %q", r.code, r.stdout, r.stderr)
	}
	if w.get(t, "acme", "ssh") != "u@acme.example" {
		t.Error("the clashing local acme was touched — clashes are a decision")
	}
	// The admin changes baker: the next read already has it.
	w.writeTeam(t, strings.Replace(teamBody, "u@baker.example", "u2@baker.example", 1))
	if got := w.get(t, "baker", "ssh"); got != "u2@baker.example" {
		t.Errorf("get after team change = %q", got)
	}
	// A local edit of a team field is corrected by the next read (the team wins)…
	w.run(t, "client", "set", "baker", "ssh", "mine@baker.example")
	if got := w.get(t, "baker", "ssh"); got != "u2@baker.example" {
		t.Errorf("team field not restored: %q", got)
	}
	// …a client the team dropped stays (removing is a decision).
	w.writeTeam(t, teamBody[:strings.Index(teamBody, "  baker:")])
	if w.run(t, "client", "has", "baker").code != 0 {
		t.Error("sync removed a client the team dropped")
	}
}

func TestSyncNeverBreaksACommand(t *testing.T) {
	w := newWorld(t)
	// Team file missing (Drive not mounted): the command runs on the local registry.
	if r := w.run(t, "client", "list"); r.code != 0 || r.stdout != "acme\n" {
		t.Errorf("no team file: %d %q %q", r.code, r.stdout, r.stderr)
	}
	// Broken team file: same.
	os.WriteFile(w.team, []byte("clients: [this is: not: valid"), 0o644)
	if r := w.run(t, "client", "list"); r.code != 0 || r.stdout != "acme\n" || r.stderr != "" {
		t.Errorf("broken team file: %d %q %q", r.code, r.stdout, r.stderr)
	}
	// MANDOS_NO_SYNC switches it off.
	w.writeTeam(t, teamBody)
	if r := w.runEnv(t, []string{"MANDOS_NO_SYNC=1"}, "client", "list"); r.stdout != "acme\n" {
		t.Errorf("MANDOS_NO_SYNC still synced: %q", r.stdout)
	}
}
