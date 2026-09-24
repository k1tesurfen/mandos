package drive

import (
	"os"
	"path/filepath"
	"testing"

	"mandos/client"
)

func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "mandos-drive-test")
	os.Setenv("MANDOS_CONFIG", filepath.Join(dir, "mandos.yml"))
	os.Unsetenv("MANDOS_TEAM_CONFIG")
	os.Unsetenv("MANDOS_CLOUD_BASE")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestProjectDirPrecedence(t *testing.T) {
	t.Setenv("MANDOS_CLOUD_BASE", "/drive/root")

	// cloud_folder wins over the domain.
	if d, err := ProjectDir(&client.Client{Name: "a", CloudFolder: "acme.de", Domain: "ignored.com"}); err != nil || d != "/drive/root/acme.de" {
		t.Errorf("cloud_folder precedence: %q, %v", d, err)
	}
	// domain fallback.
	if d, err := ProjectDir(&client.Client{Name: "a", Domain: "acme.com"}); err != nil || d != "/drive/root/acme.com" {
		t.Errorf("domain fallback: %q, %v", d, err)
	}
	// Neither set → error.
	if _, err := ProjectDir(&client.Client{Name: "a"}); err == nil {
		t.Error("no cloud_folder/domain should error")
	}
	// cloud_base unset → error.
	t.Setenv("MANDOS_CLOUD_BASE", "")
	if _, err := ProjectDir(&client.Client{Name: "a", CloudFolder: "x"}); err == nil {
		t.Error("missing cloud_base should error")
	}
}

// mandos knows WHERE a client lives, not what tools keep there: no backup subfolder,
// no tool-specific path override.
func TestProjectDirHasNoToolConcepts(t *testing.T) {
	t.Setenv("MANDOS_CLOUD_BASE", "/drive/root")
	c := &client.Client{Name: "a", CloudFolder: "acme.de",
		Extra: map[string]any{"cloud_dir": "/abs/wpsite/backups"}}
	if d, _ := ProjectDir(c); d != "/drive/root/acme.de" {
		t.Errorf("ProjectDir = %q, want the plain project folder (cloud_dir is a wpsite setting)", d)
	}
}

func TestAvailable(t *testing.T) {
	base := t.TempDir()
	t.Setenv("MANDOS_CLOUD_BASE", base)
	c := &client.Client{Name: "a", CloudFolder: "acme.de"}

	// The project folder must pre-exist — mandos never creates it.
	if Available(c) {
		t.Error("Available should be false before the project folder exists")
	}
	if err := os.MkdirAll(filepath.Join(base, "acme.de"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !Available(c) {
		t.Error("Available should be true once the project folder exists")
	}
	if _, err := os.Stat(filepath.Join(base, "acme.de", "100_Backup")); err == nil {
		t.Error("Available must never create anything")
	}

	// cloud_base unset → unavailable (never errors).
	t.Setenv("MANDOS_CLOUD_BASE", "")
	if Available(&client.Client{Name: "a", CloudFolder: "x"}) {
		t.Error("Available should be false when cloud_base is unset")
	}
}
