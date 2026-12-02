package main

import "testing"

func TestAppleQuote(t *testing.T) {
	cases := map[string]string{
		`hi`:        `"hi"`,
		`Passwort:`: `"Passwort:"`,
		`a"b`:       `"a\"b"`, // embedded double-quote is escaped
		`a\b`:       `"a\\b"`, // embedded backslash is escaped
		``:          `""`,
	}
	for in, want := range cases {
		if got := appleQuote(in); got != want {
			t.Errorf("appleQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

// The documented order is `setup-key <name> --identity <key>` — the order wpsite's
// _client_setup_ssh_key uses — so a plain flag.Parse over all args (which stops at the
// name) must not resurface: it dropped --identity and failed with the usage error.
func TestParseSetupKeyArgs(t *testing.T) {
	cases := []struct {
		name         string
		args         []string
		wantName     string
		wantIdentity string
	}{
		{"name only", []string{"ksk"}, "ksk", ""},
		{"name then flag", []string{"ksk", "--identity", "/k"}, "ksk", "/k"},
		{"name then single-dash flag", []string{"ksk", "-identity", "/k"}, "ksk", "/k"},
		{"name then flag with =", []string{"ksk", "--identity=/k"}, "ksk", "/k"},
		{"flag then name", []string{"--identity", "/k", "ksk"}, "ksk", "/k"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name, identity, _, err := parseSetupKeyArgs(c.args)
			if err != nil {
				t.Fatalf("parseSetupKeyArgs(%q) returned %v", c.args, err)
			}
			if name != c.wantName || identity != c.wantIdentity {
				t.Errorf("parseSetupKeyArgs(%q) = (%q, %q), want (%q, %q)",
					c.args, name, identity, c.wantName, c.wantIdentity)
			}
		})
	}
}

func TestParseSetupKeyArgsErrors(t *testing.T) {
	for _, args := range [][]string{
		{},                                  // no name
		{"--identity", "/k"},                // flag but no name
		{"one", "two"},                      // two clients at once
		{"ksk", "--identity", "/k", "eabb"}, // ditto, around a flag
		{"ksk", "--nosuchflag"},             // unknown flag
		{"ksk", "--all"},                    // --all takes no name
	} {
		if name, identity, _, err := parseSetupKeyArgs(args); err == nil {
			t.Errorf("parseSetupKeyArgs(%q) = (%q, %q), want an error", args, name, identity)
		}
	}
}

func TestParseSetupKeyArgsAll(t *testing.T) {
	name, identity, all, err := parseSetupKeyArgs([]string{"--all", "--identity", "/k"})
	if err != nil || !all || name != "" || identity != "/k" {
		t.Errorf("--all --identity /k = (%q, %q, %v, %v)", name, identity, all, err)
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.4.1", "0.4.0", true}, {"0.10.0", "0.9.9", true}, {"0.4.0", "0.4.0", false}, {"0.3.9", "0.4.0", false}, {"1.0", "0.99.99", true}} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
