package access

import (
	"strings"
	"testing"
)

// Real public keys (generated for these tests; the private halves were thrown away).
const (
	annaPub  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKRy2+CQHekZk9PYy5N3wuaLh7FQXxs2fwYp/HCPTXzB anna@mac"
	bobPub   = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINXKGHIFSwqECHpzV1/XliF3BgdCN1XyEMEWn4WwvCMa bob@mac"
	adminPub = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDiHIpkBB3qG+kGcBn3qBRrNF3YEYOoWt2FDy2PCaQnF admin@mac"
	rsaPub   = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCsQIsamxKiFApxbbNoKQUeCzk7KSSqiadZuJV9dLN/LG4E3WHR84bmrR7umJAKUggF57CCEW6vWZyjWle/NUGlhqidDAEAJfphsfeX+5i1/iOUFzLf9cvDjsxjnSCwFprdqasvAwrIGpEPog+M87Qik9X13Kn3ruV9uSyY3QeLBV24UaorqgGuoByxvB3QkYkv3s4cMW46k+F9GCSruucfHn4I3dJ/r5tGDWFu9zdoYQi1Bh0K9CQ7807RWEHPyX9Pd1wmT5aZ+zGeUiq09zXo+3+VFT1v341jo4o1QXUP9yb5C99QWheV/Xuj7PzEcE4vKHHSmG7c1JHD1CLn0nlN rsa@mac"
)

func mustKey(t *testing.T, s string) Key {
	t.Helper()
	k, err := ParseKey(s)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestParseKey(t *testing.T) {
	k := mustKey(t, "  "+annaPub+"\r\n")
	if k.Type != "ssh-ed25519" || k.Comment != "anna@mac" {
		t.Errorf("parsed %+v", k)
	}
	if fp := k.Fingerprint(); fp != "SHA256:etCIT1Yaq4QT3uRlWLYNqUzCGwEfFinh+qKXZGgERMA" { // = ssh-keygen -lf
		t.Errorf("fingerprint %s", fp)
	}
	if _, err := ParseKey(rsaPub); err != nil {
		t.Errorf("rsa: %v", err)
	}
	// A paste broken over two lines still works (mail clients wrap).
	if _, err := ParseKey(strings.Replace(annaPub, " anna@mac", "\nanna@mac", 1)); err != nil {
		t.Errorf("wrapped paste: %v", err)
	}
	bad := map[string]string{
		"private": "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----",
		"empty":   "",
		"type":    "ssh-dss AAAAB3NzaC1kc3MAAACBAP",
		"cut":     annaPub[:40],
		"base64":  "ssh-ed25519 !!!notbase64 x",
		"mixed":   "ssh-rsa " + strings.Fields(annaPub)[1], // ed25519 data claiming to be rsa
		"options": `from="1.2.3.4" ` + annaPub,
	}
	for name, s := range bad {
		if _, err := ParseKey(s); err == nil {
			t.Errorf("%s: accepted %q", name, s)
		}
	}
	if _, err := ParseKey(bad["private"]); err == nil || !strings.Contains(err.Error(), "PRIVATE") {
		t.Errorf("private key error should say so: %v", err)
	}
}

func want(t *testing.T, person, pub string) Want { return Want{Person: person, Key: mustKey(t, pub)} }

func TestSyncAddsAndCreatesFile(t *testing.T) {
	r := Sync("", []Want{want(t, "anna", annaPub)}, nil)
	k := mustKey(t, annaPub)
	if r.Content != k.Type+" "+k.Blob+" mandos:anna\n" || len(r.Add) != 1 || !r.Changed() {
		t.Errorf("new file: %q %+v", r.Content, r)
	}
	// Applying again changes nothing.
	again := Sync(r.Content, []Want{want(t, "anna", annaPub)}, nil)
	if again.Changed() || again.Content != r.Content || len(again.Keep) != 1 {
		t.Errorf("not idempotent: %+v", again)
	}
}

func TestSyncNeverTouchesForeignLines(t *testing.T) {
	cur := "# managed by hand\n" +
		adminPub + "\n" +
		`command="/bin/backup",no-pty ` + rsaPub + "\n" +
		"\n" +
		"garbage that is not a key\n"
	r := Sync(cur, nil, nil) // nobody is wanted: still nothing may go
	if r.Changed() || r.Content != cur {
		t.Fatalf("foreign lines changed:\n%q\n→\n%q", cur, r.Content)
	}
	if len(r.Unknown) != 2 {
		t.Errorf("unknown = %+v (admin key + rsa with options)", r.Unknown)
	}
}

func TestSyncRevokesOnlyMarkedLines(t *testing.T) {
	a, b := mustKey(t, annaPub), mustKey(t, bobPub)
	cur := adminPub + "\n" +
		a.Type + " " + a.Blob + " mandos:anna\n" +
		b.Type + " " + b.Blob + " mandos:bob\n" +
		bobPub + "\n" // bob's key once more, unmarked (installed by password long ago)
	r := Sync(cur, []Want{want(t, "anna", annaPub)}, nil)
	if len(r.Remove) != 1 || r.Remove[0].Person != "bob" {
		t.Errorf("remove = %+v", r.Remove)
	}
	if strings.Contains(r.Content, "mandos:bob") || !strings.Contains(r.Content, "mandos:anna") ||
		!strings.Contains(r.Content, adminPub) || !strings.Contains(r.Content, bobPub) {
		t.Errorf("content:\n%s", r.Content)
	}
	if len(r.Unknown) != 2 { // admin's line and bob's unmarked line are reported, not touched
		t.Errorf("unknown = %+v", r.Unknown)
	}
}

func TestSyncAdoptsPlainLinesButNotOptions(t *testing.T) {
	cur := "# head\n" + annaPub + "\n" + `from="10.0.0.0/8" ` + bobPub + "\n"
	r := Sync(cur, []Want{want(t, "anna", annaPub), want(t, "bob", bobPub)}, nil)
	if len(r.Adopt) != 1 || r.Adopt[0].Person != "anna" || len(r.Add) != 0 {
		t.Errorf("adopt/add = %+v / %+v", r.Adopt, r.Add)
	}
	a := mustKey(t, annaPub)
	wantContent := "# head\n" + a.Type + " " + a.Blob + " mandos:anna\n" + `from="10.0.0.0/8" ` + bobPub + "\n"
	if r.Content != wantContent {
		t.Errorf("content:\n%q\nwant\n%q", r.Content, wantContent)
	}
}

func TestSyncProtectsTheAdminsOwnKey(t *testing.T) {
	ad := mustKey(t, adminPub)
	cur := ad.Type + " " + ad.Blob + " mandos:me\n"
	r := Sync(cur, nil, map[string]bool{ad.Blob: true}) // "me" was removed from the team file
	if r.Changed() || len(r.Protected) != 1 || r.Content != cur {
		t.Errorf("own key not protected: %+v", r)
	}
}

func TestSyncMovesAKeyBetweenPeopleAndDropsDuplicates(t *testing.T) {
	a := mustKey(t, annaPub)
	marked := a.Type + " " + a.Blob + " mandos:anna\n"
	// Same key now belongs to "anna-laptop" (renamed person): old marker goes, new comes.
	r := Sync(marked, []Want{want(t, "anna-laptop", annaPub)}, nil)
	if len(r.Remove) != 1 || len(r.Add) != 1 || r.Content != a.Type+" "+a.Blob+" mandos:anna-laptop\n" {
		t.Errorf("move: %+v %q", r, r.Content)
	}
	// A duplicated marked line is cleaned up.
	r = Sync(marked+marked, []Want{want(t, "anna", annaPub)}, nil)
	if len(r.Keep) != 1 || len(r.Remove) != 1 || r.Content != marked {
		t.Errorf("duplicate: %+v %q", r, r.Content)
	}
}

func TestSyncKeepsFileWithoutTrailingNewline(t *testing.T) {
	cur := adminPub // no final newline
	r := Sync(cur, []Want{want(t, "anna", annaPub)}, nil)
	a := mustKey(t, annaPub)
	if r.Content != adminPub+"\n"+a.Type+" "+a.Blob+" mandos:anna\n" {
		t.Errorf("content %q", r.Content)
	}
}

func TestValidPerson(t *testing.T) {
	for n, ok := range map[string]bool{"anna": true, "anna-m": true, "Anna": false, "-a": false, "a b": false, "": false} {
		if ValidPerson(n) != ok {
			t.Errorf("%q: %v", n, !ok)
		}
	}
}

// Review findings: restricted lines are recognised, so no unrestricted copy is added.
func TestSyncRecognisesAllOptionForms(t *testing.T) {
	a := mustKey(t, annaPub)
	for _, opt := range []string{
		"restrict",
		"no-pty,no-port-forwarding",
		`command="x ssh-rsa AAAA y"`,
		`command="echo \"hi there\"",no-pty`,
		"restrict,command=\"/bin/x\"",
	} {
		cur := opt + " " + a.Type + " " + a.Blob + " anna@mac\n"
		r := Sync(cur, []Want{want(t, "anna", annaPub)}, nil)
		if r.Changed() || r.Content != cur {
			t.Errorf("%s: changed to\n%s", opt, r.Content)
		}
	}
	// A line we can't parse at all but that holds the key: present, nothing added.
	cur := "weird-prefix-thing " + a.Blob + "\n"
	if r := Sync(cur, []Want{want(t, "anna", annaPub)}, nil); r.Changed() {
		t.Errorf("unparseable line with the key: %q", r.Content)
	}
}

// Only EXACT "mandos:<valid name>" comments are mandos's; anything else stays.
func TestSyncOnlyRemovesExactMarkers(t *testing.T) {
	b := mustKey(t, bobPub)
	for _, c := range []string{"mandos:deploy bot", "mandos:Bob", "mandos:", "mandos:bob # laptop"} {
		cur := b.Type + " " + b.Blob + " " + c + "\n"
		if r := Sync(cur, nil, nil); r.Changed() {
			t.Errorf("%q was removed", c)
		}
	}
}

func TestRemoveOwn(t *testing.T) {
	mine := "AAAAC3NzaC1lZDI1NTE5AAAAIGq1"
	other := "AAAAC3NzaC1lZDI1NTE5AAAAIGq2"
	cur := "# comment\nssh-ed25519 " + other + " colleague\n" +
		"ssh-ed25519 " + mine + " me@mac\n" +
		`from="10.0.0.1" ssh-ed25519 ` + mine + " me@mac restricted\n"
	got, n, team := RemoveOwn(cur, mine)
	if n != 2 || team != "" || got != "# comment\nssh-ed25519 "+other+" colleague\n" {
		t.Fatalf("got %q n=%d team=%q", got, n, team)
	}
	// not there: unchanged
	if got, n, _ := RemoveOwn(cur, "AAAAnothere"); n != 0 || got != cur {
		t.Fatalf("absent key changed the file: %q", got)
	}
	// a team-placed line: refused, nothing removed
	team1 := "ssh-ed25519 " + mine + " mandos:anna\nssh-ed25519 " + mine + " me@mac\n"
	if got, n, p := RemoveOwn(team1, mine); n != 0 || p != "anna" || got != team1 {
		t.Fatalf("team line: got %q n=%d p=%q", got, n, p)
	}
	// the only line: empty file
	if got, n, _ := RemoveOwn("ssh-ed25519 "+mine+" me\n", mine); n != 1 || got != "" {
		t.Fatalf("only line: %q n=%d", got, n)
	}
}
