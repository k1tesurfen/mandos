package main

// Background team sync for the command line: before a command reads clients (list,
// get, ssh, wp, …) mandos quietly applies what needs no decision — new team clients
// and changed team fields — exactly like `client import --auto` and the app. So
// colleagues, wpsite and AI agents always work with the current team data, even if
// nobody opens the app.
//
// It must never get in the way:
//   - silent: nothing on stdout, ever; one line on stderr only for a human at a
//     terminal; never asks; any failure (Drive not mounted, file broken) is ignored
//     and the command runs on the local registry as before;
//   - cheap: skipped when neither the team file nor the local files changed since the
//     last sync (a stamp of their size + mtime) — wpsite calls mandos many times;
//   - bounded: reading the Drive file gives up after syncReadTimeout (Drive may be
//     offline or still fetching), only then the local registry is written (atomic);
//   - one at a time: a lock; a second mandos started meanwhile just skips the sync.
// MANDOS_NO_SYNC=1 switches it off.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"mandos/client"
	"mandos/config"
	"mandos/team"
)

const syncReadTimeout = 3 * time.Second

func teamSync() {
	defer showNotices()
	if os.Getenv("MANDOS_NO_SYNC") != "" {
		return
	}
	teamPath, err := config.TeamPath()
	if err != nil || teamPath == "" {
		return
	}
	dir := filepath.Dir(config.ClientsPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".team-sync.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return // another mandos is syncing right now
	}

	// Read the team file with a deadline (the goroutine may outlive us harmlessly: it
	// only reads).
	type read struct {
		b   []byte
		fi  os.FileInfo
		err error
	}
	ch := make(chan read, 1)
	go func() {
		fi, err := os.Stat(teamPath)
		if err != nil {
			ch <- read{err: err}
			return
		}
		b, err := os.ReadFile(teamPath)
		ch <- read{b, fi, err}
	}()
	var r read
	select {
	case r = <-ch:
	case <-time.After(syncReadTimeout):
		return
	}
	if r.err != nil {
		return
	}

	stampPath := filepath.Join(dir, ".team-sync")
	sig := syncSignature(r.fi)
	if old, err := os.ReadFile(stampPath); err == nil && string(old) == sig {
		return // nothing changed since the last sync
	}
	file, err := team.ParseFile(r.b)
	if err != nil {
		return
	}
	applied, err := syncApply(file)
	if err != nil {
		return
	}
	if len(applied) > 0 && stderrIsTerminal() {
		fmt.Fprintf(os.Stderr, "mandos: from the team file: %s\n", strings.Join(applied, "; "))
	}
	// Signature AFTER our own writes, so the next call skips.
	_ = os.WriteFile(stampPath, []byte(syncSignature(r.fi)), 0o644)
}

// syncApply applies the Create/Update actions of the import plan; returns what it did.
func syncApply(file team.File) ([]string, error) {
	mstudioUser, err := config.MstudioUser()
	if err != nil {
		return nil, err
	}
	if err := client.EnsureIDs(); err != nil {
		return nil, err
	}
	locals, _, err := planLocals()
	if err != nil {
		return nil, err
	}
	ignored, err := client.Ignored()
	if err != nil {
		return nil, err
	}
	plan := team.Plan(file, locals, ignored, mstudioUser, false)
	if err := applyNames(file, plan); err != nil {
		return nil, err
	}
	var done, notices []string
	for _, a := range plan {
		if a.Notice != "" {
			notices = append(notices, a.Notice)
		}
	}
	keepNotices(notices)
	for _, a := range plan {
		switch a.Kind {
		case team.Create:
			if err := client.ApplyTeam(a.Name, a.Entry.ID, a.Fields, a.Entry.Name, a.Entry.Customer); err != nil {
				return done, err
			}
			done = append(done, a.Name+" (new)")
		case team.Update:
			if err := client.ApplyTeam(a.Name, a.Entry.ID, a.Fields, a.Entry.Name, a.Entry.Customer); err != nil {
				return done, err
			}
			var keys []string
			for _, c := range a.Changes {
				if c.Key == "name" {
					keys = append(keys, "was "+c.From)
					continue
				}
				keys = append(keys, c.Key)
			}
			sort.Strings(keys)
			done = append(done, a.Name+" ("+strings.Join(keys, ", ")+")")
		}
	}
	return done, nil
}

// syncSignature identifies the state a sync result depends on: the team file (as
// read), this Mac's registry and its settings (the mStudio login).
func syncSignature(teamFI os.FileInfo) string {
	part := func(fi os.FileInfo) string {
		if fi == nil {
			return "-"
		}
		return fmt.Sprintf("%d/%d", fi.Size(), fi.ModTime().UnixNano())
	}
	stat := func(p string) os.FileInfo {
		fi, err := os.Stat(p)
		if err != nil {
			return nil
		}
		return fi
	}
	return strings.Join([]string{part(teamFI), part(stat(config.ClientsPath())), part(stat(config.LocalPath()))}, " ")
}

func stderrIsTerminal() bool {
	fi, err := os.Stderr.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
