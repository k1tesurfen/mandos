package main

// Your key for client servers (`mandos key …`, config `identity`). People often have
// several SSH keys (GitHub, deploy, private, an old RSA); exactly ONE of them belongs on
// client servers. Once chosen, mandos installs only that key and logs in only with it
// (remote.DefaultIdentity → -i <key> -o IdentitiesOnly=yes on every connection).
// `client keys` shows whether it works on a server and which of your OTHER keys still
// get in there; `client remove-key` takes one of those off (with the same safety as
// `team keys apply`: refuse if the file changed, backup, re-login, restore on failure).

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"mandos/access"
	"mandos/config"
	"mandos/remote"
	"mandos/team"
)

// initIdentity hands the chosen key to the remote layer (called once at start).
func initIdentity() { remote.DefaultIdentity = config.Identity() }

// keyInfo is one of the user's keys, as `key list` shows it.
type keyInfo struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Type        string `json:"type"`
	Comment     string `json:"comment,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Chosen      bool   `json:"chosen"`
	// Team: the person in the team file's people section that holds this public key
	// (an admin pasted it) — a strong hint that this is "the" key. "" = not there.
	Team string `json:"team,omitempty"`
	blob string
}

type keyList struct {
	Chosen     string    `json:"chosen"`      // private key path, "" = none chosen
	ChosenName string    `json:"chosen_name"` // its file name
	Missing    bool      `json:"missing"`     // chosen, but the file is gone
	Keys       []keyInfo `json:"keys"`
}

// teamKeyOwners maps public-key blobs from the team file's people section to their
// person. Best effort: no team file / Drive unmounted → empty.
func teamKeyOwners() map[string]string {
	owners := map[string]string{}
	path, err := config.TeamPath()
	if err != nil || path == "" {
		return owners
	}
	people, err := team.LoadPeople(path)
	if err != nil {
		return owners
	}
	for _, p := range people {
		for _, k := range p.Keys {
			if pk, err := access.ParseKey(k); err == nil {
				if _, seen := owners[pk.Blob]; !seen {
					owners[pk.Blob] = p.Name
				}
			}
		}
	}
	return owners
}

func listKeys(withTeam bool) keyList {
	l := keyList{Chosen: remote.DefaultIdentity}
	if l.Chosen != "" {
		l.ChosenName = filepath.Base(l.Chosen)
		if _, err := os.Stat(l.Chosen); err != nil {
			l.Missing = true
		}
	}
	owners := map[string]string{}
	if withTeam {
		owners = teamKeyOwners()
	}
	keys, _ := remote.ListKeys()
	for _, k := range keys {
		l.Keys = append(l.Keys, keyInfo{
			Name: k.Name, Path: k.Private, Type: k.Type, Comment: k.Comment, Fingerprint: k.Fingerprint,
			Chosen: l.Chosen != "" && sameFile(k.Private, l.Chosen), Team: owners[k.Blob], blob: k.Blob,
		})
	}
	if l.Keys == nil {
		l.Keys = []keyInfo{}
	}
	return l
}

func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

// tildePath shortens a path under $HOME to ~/… for messages and the config file.
func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+"/") {
		return "~/" + strings.TrimPrefix(p, home+"/")
	}
	return p
}

// ---------------------------------------------------------------------------
// mandos key …
// ---------------------------------------------------------------------------

func cmdKey(args []string) {
	if len(args) == 0 {
		args = []string{"list"}
	}
	helpIfFirst(args, "key")
	if len(args) > 1 {
		helpIfFirst(args[1:], "key "+args[0])
	}
	switch args[0] {
	case "list":
		keyListCmd(args[1:])
	case "show":
		if len(args) != 1 {
			die("usage: mandos key show")
		}
		fmt.Println(remote.DefaultIdentity) // empty + exit 0 when none is chosen
	case "use":
		if len(args) != 2 {
			die("usage: mandos key use <name|path>   (your keys: mandos key list)")
		}
		keyUse(args[1])
	case "unset":
		if len(args) != 1 {
			die("usage: mandos key unset")
		}
		saveIdentity("")
		fmt.Println("No key chosen any more — mandos lets ssh pick again (its default keys / agent).")
	default:
		die("unknown key subcommand %q (try: mandos key --help)", args[0])
	}
}

func keyListCmd(args []string) {
	args, asJSON := popBool(args, "--json")
	if len(args) != 0 {
		die("usage: mandos key list [--json]")
	}
	l := listKeys(true)
	if asJSON {
		printJSON(l)
		return
	}
	if len(l.Keys) == 0 {
		fmt.Println("No SSH keys in ~/.ssh (a key needs both halves: name and name.pub).")
		fmt.Println("mandos creates ~/.ssh/id_ed25519 the first time it installs a key.")
		return
	}
	for _, k := range l.Keys {
		mark := " "
		if k.Chosen {
			mark = "*"
		}
		extra := ""
		if k.Team != "" {
			extra = "  [team file: " + k.Team + "]"
		}
		fmt.Printf("%s %-24s %-8s %s  %s%s\n", mark, k.Name, strings.TrimPrefix(k.Type, "ssh-"), k.Fingerprint, k.Comment, extra)
	}
	switch {
	case l.Missing:
		fmt.Printf("\nYour key %s is GONE — choose another: mandos key use <name>\n", tildePath(l.Chosen))
	case l.Chosen == "":
		fmt.Println("\nNo key chosen yet — choose yours for client servers: mandos key use <name>")
	case !anyChosen(l.Keys):
		fmt.Printf("\n* your key: %s (outside ~/.ssh)\n", tildePath(l.Chosen))
	default:
		fmt.Println("\n* = your key: the only one mandos installs and logs in with")
	}
}

func anyChosen(ks []keyInfo) bool {
	for _, k := range ks {
		if k.Chosen {
			return true
		}
	}
	return false
}

func keyUse(spec string) {
	p, err := remote.ResolveKey(spec)
	if err != nil {
		die("%v (your keys: mandos key list)", err)
	}
	saveIdentity(p)
	fmt.Printf("Your key for client servers: %s\n", tildePath(p))
	fmt.Fprintln(os.Stderr, "mandos: from now on it installs and logs in with this key only — put it on every server that lacks it: mandos client setup-key --all")
}

func saveIdentity(p string) {
	l, err := config.LoadLocal()
	if err != nil {
		die("%v", err)
	}
	if p == "" {
		l.Identity = ""
	} else {
		l.Identity = tildePath(p)
	}
	if err := config.WriteLocal(l); err != nil {
		die("%v", err)
	}
	remote.DefaultIdentity = p
}

// requireIdentityFile stops a command that would use a chosen key that no longer exists
// (ssh would silently offer nothing and every login would fail as "Permission denied").
func requireIdentityFile() {
	if id := remote.DefaultIdentity; id != "" {
		if _, err := os.Stat(id); err != nil {
			die("your key for client servers %s is gone — choose another: mandos key use <name> (your keys: mandos key list)", tildePath(id))
		}
	}
}

// chooseKeyOnce makes sure the user has chosen their key before one is installed: with
// several keys and none chosen, it asks ONCE (on a terminal) and remembers the answer.
// Without a terminal it never asks — ssh's default key is used, with a hint on stderr.
// p may be nil (a prompter is made when needed).
func chooseKeyOnce(p *prompter) {
	if remote.DefaultIdentity != "" {
		requireIdentityFile()
		return
	}
	l := listKeys(true)
	if len(l.Keys) < 2 {
		return // nothing to choose: the one key (or a fresh one) is what ssh uses anyway
	}
	if !interactive() {
		fmt.Fprintf(os.Stderr, "mandos: you have %d SSH keys and haven't chosen yours for client servers — ssh picks one (usually id_ed25519). Choose: mandos key use <name> (list: mandos key list)\n", len(l.Keys))
		return
	}
	if p == nil {
		p = newPrompter()
	}
	p.say("You have %d SSH keys. Which one is yours for client servers?", len(l.Keys))
	p.say("mandos remembers it and from now on installs and logs in with this key only.")
	def := ""
	suggested := -1
	for i, k := range l.Keys {
		if k.Team != "" {
			if suggested == -1 {
				suggested = i
			} else {
				suggested = -2 // more than one: no suggestion
			}
		}
	}
	shown := l.Keys
	if len(shown) > 9 {
		shown = shown[:9]
	}
	for i, k := range shown {
		note := ""
		if k.Team != "" {
			note = "  ← in the team file (" + k.Team + ")"
		}
		p.say("  %d) %-24s %s  %s%s", i+1, k.Name, strings.TrimPrefix(k.Type, "ssh-"), k.Comment, note)
	}
	if suggested >= 0 && suggested < 9 {
		def = strconv.Itoa(suggested + 1)
	}
	for {
		a, err := p.ask("Your key", def)
		if err != nil {
			die("%v", err)
		}
		if n, err := strconv.Atoi(a); err == nil && n >= 1 && n <= len(shown) {
			saveIdentity(shown[n-1].Path)
			p.say("  ✓ your key: %s (change it any time: mandos key use <name>)", tildePath(shown[n-1].Path))
			return
		}
		p.say("  answer with a number from the list")
	}
}

// ---------------------------------------------------------------------------
// mandos client keys <name> / client remove-key <name> <key>
// ---------------------------------------------------------------------------

type otherKey struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Team        string `json:"team,omitempty"` // the team file holds it (for this person)
}

type keyCheck struct {
	Client  string `json:"client"`
	Target  string `json:"target"`
	Port    string `json:"port,omitempty"`
	Mstudio bool   `json:"mstudio"`
	Chosen  string `json:"chosen"` // your key's file name, "" = none chosen
	// Status of YOUR key there: ok | missing (the server answered but doesn't take it)
	// | unreachable | host-key | none (no key chosen) | gone (the key file is missing)
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	// Others: your OTHER keys that also log in there (each tried on its own). Only for
	// agenturserver accounts (mStudio keys live in your mStudio profile).
	Others []otherKey `json:"others"`
}

func clientKeys(args []string) {
	args, asJSON := popBool(args, "--json")
	if len(args) != 1 {
		die("usage: mandos client keys <name> [--json]")
	}
	c := sshClient(args[0])
	port := c.Port
	if port == "22" {
		port = ""
	}
	r := keyCheck{Client: c.Name, Target: c.SSH, Port: port, Mstudio: remote.IsMstudio(c.SSH), Others: []otherKey{}}
	l := listKeys(!r.Mstudio)
	r.Chosen = l.ChosenName
	switch {
	case l.Chosen == "":
		r.Status = "none"
	case l.Missing:
		r.Status = "gone"
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	if r.Status == "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, msg := remote.Probe(c.SSH, port, l.Chosen)
			mu.Lock()
			defer mu.Unlock()
			switch res {
			case remote.ProbeOK:
				r.Status = "ok"
			case remote.ProbeAuth:
				r.Status = "missing"
				if remote.Classify(msg) == remote.FailHostKey {
					r.Status = "host-key"
				}
				r.Detail = lastLine(msg)
			default:
				r.Status, r.Detail = "unreachable", lastLine(msg)
			}
		}()
	}
	if !r.Mstudio {
		for _, k := range l.Keys {
			if k.Chosen {
				continue
			}
			wg.Add(1)
			go func(k keyInfo) {
				defer wg.Done()
				if res, _ := remote.Probe(c.SSH, port, k.Path); res == remote.ProbeOK {
					mu.Lock()
					r.Others = append(r.Others, otherKey{Name: k.Name, Fingerprint: k.Fingerprint, Team: k.Team})
					mu.Unlock()
				}
			}(k)
		}
	}
	wg.Wait()
	sortOthers(r.Others, l.Keys)

	if asJSON {
		printJSON(r)
		return
	}
	switch r.Status {
	case "ok":
		fmt.Printf("✓ your key %s logs in to %s\n", r.Chosen, c.SSH)
	case "missing":
		fmt.Printf("✗ your key %s is not on %s yet → mandos client setup-key %s\n", r.Chosen, c.SSH, c.Name)
	case "none":
		fmt.Println("No key chosen yet → mandos key use <name> (list: mandos key list)")
	case "gone":
		fmt.Printf("Your key %s is gone → mandos key use <name>\n", tildePath(l.Chosen))
	case "host-key":
		fmt.Printf("✗ %s: the server's host key is unknown or CHANGED — check it first\n", c.SSH)
	default:
		fmt.Printf("✗ %s not reachable: %s\n", c.SSH, r.Detail)
	}
	for _, o := range r.Others {
		team := ""
		if o.Team != "" {
			team = " (placed by the team for " + o.Team + ")"
		}
		fmt.Printf("  also logs in: %s%s → mandos client remove-key %s %s\n", o.Name, team, c.Name, o.Name)
	}
}

// sortOthers keeps the order of `key list` (the goroutines finish in any order).
func sortOthers(o []otherKey, keys []keyInfo) {
	pos := map[string]int{}
	for i, k := range keys {
		pos[k.Name] = i
	}
	for i := 1; i < len(o); i++ {
		for j := i; j > 0 && pos[o[j].Name] < pos[o[j-1].Name]; j-- {
			o[j], o[j-1] = o[j-1], o[j]
		}
	}
}

func clientRemoveKey(args []string) {
	if len(args) != 2 {
		die("usage: mandos client remove-key <name> <key>   (removes one of YOUR other keys from that server)")
	}
	c := sshClient(args[0])
	if remote.IsMstudio(c.SSH) {
		die("%s is an mStudio site — its keys live in your mStudio profile, remove it there", c.Name)
	}
	port := c.Port
	if port == "22" {
		port = ""
	}
	if remote.DefaultIdentity == "" {
		die("choose your key for client servers first (mandos key use <name>) — mandos only removes your OTHER keys")
	}
	requireIdentityFile()
	path, err := remote.ResolveKey(args[1])
	if err != nil {
		die("%v (your keys: mandos key list)", err)
	}
	if sameFile(path, remote.DefaultIdentity) {
		die("%s is your key for client servers — mandos doesn't remove it (choose another first: mandos key use <name>)", filepath.Base(path))
	}
	pub, err := os.ReadFile(path + ".pub")
	if err != nil {
		die("%v", err)
	}
	k, err := access.ParseKey(string(pub))
	if err != nil {
		die("%s.pub: %v", path, err)
	}
	// Your own key must get in BEFORE anything is removed — otherwise this could be the
	// line you still log in with.
	if res, msg := remote.Probe(c.SSH, port, remote.DefaultIdentity); res != remote.ProbeOK {
		die("your key %s doesn't log in to %s (%s) — install it first (mandos client setup-key %s), then remove the other one", filepath.Base(remote.DefaultIdentity), c.SSH, lastLine(msg), c.Name)
	}
	current, checksum, err := readAuthorizedKeys(c.SSH, port)
	if err != nil {
		die("reading ~/.ssh/authorized_keys on %s: %v", c.SSH, err)
	}
	content, removed, person := access.RemoveOwn(current, k.Blob)
	if person != "" {
		die("%s is on %s because the TEAM put it there (people: %s) — an admin removes it in \"Personen & Schlüssel\" (otherwise team keys apply puts it back)", filepath.Base(path), c.SSH, person)
	}
	if removed == 0 {
		fmt.Printf("%s isn't in ~/.ssh/authorized_keys on %s — nothing to remove.\n", filepath.Base(path), c.SSH)
		return
	}
	a := &account{Target: c.SSH, Port: port, checksum: checksum}
	a.Content = content
	if err := writeAuthorizedKeys(a); err != nil {
		die("%v", err)
	}
	fmt.Printf("Removed %s from %s (%d line(s); backup: ~/.ssh/authorized_keys.mandos-backup). Your key %s still logs in.\n",
		filepath.Base(path), c.SSH, removed, filepath.Base(remote.DefaultIdentity))
}
