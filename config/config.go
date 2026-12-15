// Package config resolves Mandos's configuration:
//
//   - LOCAL settings (~/.config/mandos/mandos.yml, per-user): where the team file is
//     (team_config — the IMPORT SOURCE), this machine's cloud_base (the Google Drive
//     root), the user's mStudio login (mstudio_user) and the admin switch.
//   - CLIENTS (~/.config/mandos/clients.yml, per-user): the client registry. Since 0.4.0
//     it is LOCAL and authoritative — every colleague manages their own connections
//     (mStudio SSH targets are per user). Reads and writes always use this file.
//   - TEAM (a YAML file on the shared Drive): a read-only import source for
//     `mandos client import`; only the admin `mandos team …` commands write it.
//
// Every path can be overridden by an env var (used by other tools and by tests):
//
//	MANDOS_CONFIG        local settings file path
//	MANDOS_CLIENTS       local client registry path
//	MANDOS_TEAM_CONFIG   team (import source) file path
//	MANDOS_CLOUD_BASE    Google Drive projects root
//	MANDOS_IDENTITY      the user's key for client servers (private key path)
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Local is the per-user config file.
type Local struct {
	TeamConfig  string `yaml:"team_config,omitempty"`
	CloudBase   string `yaml:"cloud_base,omitempty"`
	MstudioUser string `yaml:"mstudio_user,omitempty"` // mStudio login: the per-user SSH prefix
	Admin       bool   `yaml:"admin,omitempty"`        // may write the team file (soft gate)
	// Identity is the user's ONE key for client servers (a private key path, usually
	// ~/.ssh/<name>): the only one mandos installs and the only one it logs in with.
	// Empty = not chosen yet (ssh's usual default keys / agent).
	Identity string `yaml:"identity,omitempty"`
}

// LocalPath returns the per-user local config path (MANDOS_CONFIG override, else
// ~/.config/mandos/mandos.yml).
func LocalPath() string {
	if p := os.Getenv("MANDOS_CONFIG"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "mandos", "mandos.yml")
}

// LoadLocal reads the local config. A missing file yields an empty (zero) config
// rather than an error, so a fresh machine still works.
func LoadLocal() (*Local, error) {
	var l Local
	b, err := os.ReadFile(LocalPath())
	if err != nil {
		if os.IsNotExist(err) {
			return &l, nil
		}
		return nil, err
	}
	if err := yaml.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", LocalPath(), err)
	}
	return &l, nil
}

// WriteLocal writes the local config, creating its directory.
func WriteLocal(l *Local) error {
	p := LocalPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := yaml.Marshal(l)
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

// ExpandTilde expands a leading ~ / ~/ to the user's home directory. No shell/eval.
func ExpandTilde(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		if p == "~" {
			return home
		}
		return filepath.Join(home, p[2:])
	}
	return p
}

// TeamPath resolves the shared team config path (MANDOS_TEAM_CONFIG override, else
// local team_config). Returns "" when no team file is configured.
func TeamPath() (string, error) {
	if p := os.Getenv("MANDOS_TEAM_CONFIG"); p != "" {
		return ExpandTilde(p), nil
	}
	l, err := LoadLocal()
	if err != nil {
		return "", err
	}
	if l.TeamConfig == "" {
		return "", nil
	}
	return ExpandTilde(l.TeamConfig), nil
}

// ClientsPath returns the local client registry (MANDOS_CLIENTS override, else
// clients.yml next to the local settings file).
func ClientsPath() string {
	if p := os.Getenv("MANDOS_CLIENTS"); p != "" {
		return ExpandTilde(p)
	}
	return filepath.Join(filepath.Dir(LocalPath()), "clients.yml")
}

// ClientFileRead returns the file that holds the `clients:` map for reads. A missing
// file reads as an empty registry.
func ClientFileRead() (string, error) { return ClientsPath(), nil }

// ClientFileWrite returns the file client changes are written to, creating its
// directory. Writes never depend on the Drive.
func ClientFileWrite() (string, error) {
	p := ClientsPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return p, nil
}

// MstudioUser returns this user's mStudio login ("" when unset).
func MstudioUser() (string, error) {
	l, err := LoadLocal()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(l.MstudioUser), nil
}

// Identity returns the user's mandos key — the private key path, tilde-expanded
// (MANDOS_IDENTITY override, else the local `identity`). "" when none is chosen.
func Identity() string {
	if p := os.Getenv("MANDOS_IDENTITY"); p != "" {
		return ExpandTilde(p)
	}
	l, err := LoadLocal()
	if err != nil {
		return ""
	}
	return ExpandTilde(strings.TrimSpace(l.Identity))
}

// IsAdmin reports whether the local settings allow writing the team file.
func IsAdmin() bool {
	l, err := LoadLocal()
	return err == nil && l.Admin
}

// CloudBase returns the Google Drive projects root (MANDOS_CLOUD_BASE override, else
// local cloud_base), tilde-expanded. May be "" when cloud sync isn't set up.
func CloudBase() (string, error) {
	if p := os.Getenv("MANDOS_CLOUD_BASE"); p != "" {
		return ExpandTilde(p), nil
	}
	l, err := LoadLocal()
	if err != nil {
		return "", err
	}
	return ExpandTilde(l.CloudBase), nil
}

// Configured reports whether this machine has been set up: local settings or a client
// registry exist, or a team file is pointed at by env.
func Configured() bool {
	if os.Getenv("MANDOS_TEAM_CONFIG") != "" {
		return true
	}
	for _, p := range []string{LocalPath(), ClientsPath()} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// NeedsImport reports whether a team file is configured but this machine has no local
// client registry yet (the state right after upgrading from the shared-registry era).
func NeedsImport() bool {
	if t, err := TeamPath(); err != nil || t == "" {
		return false
	}
	_, err := os.Stat(ClientsPath())
	return os.IsNotExist(err)
}

// SetupHint is the one line that tells a user (or an agent) what to do on a machine
// that isn't set up yet.
const SetupHint = "not set up on this machine — run: mandos config init --team-config <…/01_Global/mandos/mandos.team.yml> --cloud-base <Drive projects root>, then: mandos client import"

// ImportHint is shown while a team file is configured but nothing was imported yet.
const ImportHint = "no local clients yet — import the team's clients with: mandos client import"
