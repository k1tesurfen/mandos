// Package drive resolves each client's PROJECT folder on a mounted Google Drive and
// reports whether it is reachable. That is all mandos knows about the Drive: where a
// client lives. What a tool puts inside the folder — backups, reports, assets — is that
// tool's business (wpsite, for one, keeps its backups in a subfolder it resolves itself).
//
// Mandos never creates a project folder: it is the site's shared working folder,
// created by humans. A missing folder (or an unmounted Drive) means "unavailable".
package drive

import (
	"fmt"
	"os"
	"path/filepath"

	"mandos/client"
	"mandos/config"
)

// ProjectDir resolves the client's project folder: <cloud_base>/<cloud_folder>. The
// folder is always set by hand, never worked out from the domain: domains move between
// servers, and a relaunch server runs on a staging one. It errors when no folder is set,
// or when cloud_base is unset.
func ProjectDir(c *client.Client) (string, error) {
	folder := c.CloudFolder
	if folder == "" {
		return "", fmt.Errorf("client %q has no Drive folder set (cloud_folder)", c.Name)
	}
	base, err := config.CloudBase()
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", fmt.Errorf("cloud_base is not set in the local config")
	}
	return filepath.Join(base, folder), nil
}

// Available reports whether the client's project folder resolves AND already exists.
// Never an error: a missing folder or an unmounted Drive is simply "not available".
func Available(c *client.Client) bool {
	dir, err := ProjectDir(c)
	if err != nil {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}
