package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"mandos/client"
	"mandos/remote"
)

// keyTarget is one server account: the clients reached through it share one key install.
type keyTarget struct {
	target, port string
	names        []string
	state        string // ok, missing, unreachable, installed, failed
	detail       string
}

// setupKeyAll installs the key on every server account that doesn't accept it yet.
// Probes run in parallel; installs run one after another (each may ask a password).
func setupKeyAll(identity string) {
	all, err := client.All()
	if err != nil {
		die("%v", err)
	}
	var targets []*keyTarget
	byKey := map[string]*keyTarget{}
	var mstudio []string
	for _, c := range all {
		if c.SSH == "" {
			continue
		}
		if remote.IsMstudio(c.SSH) {
			mstudio = append(mstudio, c.Name)
			continue
		}
		port := c.Port
		if port == "22" {
			port = ""
		}
		k := c.SSH + "|" + port
		if t := byKey[k]; t != nil {
			t.names = append(t.names, c.Name)
			continue
		}
		t := &keyTarget{target: c.SSH, port: port, names: []string{c.Name}}
		byKey[k] = t
		targets = append(targets, t)
	}
	if len(targets) == 0 {
		fmt.Println("No servers to set up (mStudio sites use the key in your mStudio profile).")
		return
	}

	fmt.Printf("Testing %d server(s) …\n", len(targets))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, t := range targets {
		wg.Add(1)
		go func(t *keyTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res, msg := remote.Probe(t.target, t.port, identity)
			switch res {
			case remote.ProbeOK:
				t.state = "ok"
			case remote.ProbeAuth:
				t.state = "missing"
			default:
				t.state, t.detail = "unreachable", lastLine(msg)
			}
		}(t)
	}
	wg.Wait()

	var missing []*keyTarget
	for _, t := range targets {
		if t.state == "missing" {
			missing = append(missing, t)
		}
	}
	for i, t := range missing {
		fmt.Printf("\n[%d/%d] %s — %s%s\n", i+1, len(missing), strings.Join(t.names, ", "), t.target, portNote(t.port))
		fmt.Println("      Enter the password of THIS server account when asked.")
		err := remote.SetupKey(t.target, t.port, identity)
		switch {
		case err == nil:
			if r, msg := remote.Probe(t.target, t.port, identity); r == remote.ProbeOK {
				t.state = "installed"
			} else {
				t.state, t.detail = "failed", "key still refused: "+lastLine(msg)
			}
		case errors.Is(err, remote.ErrPromptTimeout):
			t.state, t.detail = "failed", fmt.Sprintf("no password entered within %s", remote.PromptTimeout)
		default:
			t.state, t.detail = "failed", err.Error()
		}
	}

	fmt.Println()
	bad := 0
	for _, t := range targets {
		mark := map[string]string{"ok": "✓ already set up", "installed": "✓ key installed", "failed": "✗ failed", "unreachable": "✗ unreachable"}[t.state]
		line := fmt.Sprintf("  %-18s %s", mark, strings.Join(t.names, ", "))
		if t.detail != "" {
			line += " — " + t.detail
		}
		fmt.Println(line)
		if t.state == "failed" || t.state == "unreachable" {
			bad++
		}
	}
	if len(mstudio) > 0 {
		fmt.Printf("  %-18s %s\n", "– mStudio (skipped)", strings.Join(mstudio, ", "))
	}
	if bad > 0 {
		fmt.Fprintf(os.Stderr, "mandos: %d server(s) still don't accept your key — retry one with: mandos client setup-key <name>\n", bad)
		os.Exit(1)
	}
}
