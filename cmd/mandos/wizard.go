package main

// The client wizards: `mandos client add [<name>]` and `mandos client edit <name>` on a
// terminal. They replace the long flag command (easy to get wrong, and a pasted line
// with a stray carriage return used to break it) with a guided flow:
//
//	name → SSH user + host (a pasted user@host or ssh command is split) → connection
//	probe (asks for the port only if 22 doesn't answer) → key (a = automatic, 1-9 from
//	~/.ssh) → key install → "WordPress site?" → pick the install found on the server →
//	live domain (pre-filled from that install's URL) → Drive project folder (picker)
//	→ summary + confirm → write → connection test
//
// Nothing is written to the registry before the confirmation. The key is installed
// earlier on purpose — the WordPress search runs over SSH (user decision). Prompts go to
// STDERR (stdout stays for results); every answer is cleaned (CR/LF, bracketed-paste
// markers, surrounding spaces and quotes) and invalid answers are asked again.
//
// With every flag given (scripts, the GUI), `client add` never prompts. Tests drive the
// wizard through a pipe with MANDOS_WIZARD=force.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mandos/client"
	"mandos/config"
	"mandos/remote"
)

// interactive reports whether a wizard may prompt: a real terminal on stdin, unless
// MANDOS_WIZARD overrides it ("force" — tests drive the wizard through a pipe — or "off").
func interactive() bool {
	switch os.Getenv("MANDOS_WIZARD") {
	case "force":
		return true
	case "off":
		return false
	}
	return stdinIsTerminal()
}

// stdinIsTerminal: stdin is a character device that isn't /dev/null (which is one too —
// a script running `mandos client add … </dev/null` must never get a prompt).
func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, null) {
		return false
	}
	return true
}

// hasFlag reports whether args contain the flag --<name> / -<name> (with or without
// =value). Only arguments that START with a dash count — a client may be named "ssh".
func hasFlag(args []string, name string) bool {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			continue
		}
		a = strings.TrimLeft(a, "-")
		if a == name || strings.HasPrefix(a, name+"=") {
			return true
		}
	}
	return false
}

// validPort: empty (= default 22) or 1..65535.
func validPort(p string) bool {
	if p == "" {
		return true
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

var (
	userRe   = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]*$`)
	hostRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)
	domainRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*\.[A-Za-z]{2,}$`)
)

// errAborted: the user ended the input (Ctrl-D) or declined the summary.
var errAborted = errors.New("aborted — nothing was written")

// ---------------------------------------------------------------------------
// Input
// ---------------------------------------------------------------------------

type prompter struct {
	r *bufio.Reader
	w io.Writer
	// dropExtra discards what's left in the input buffer after each answer: a
	// multi-line paste must not silently answer the NEXT questions. Only on a real
	// terminal — a test pipe delivers all answers at once, on purpose.
	dropExtra bool
}

func newPrompter() *prompter {
	return &prompter{r: bufio.NewReader(os.Stdin), w: os.Stderr, dropExtra: stdinIsTerminal()}
}

func (p *prompter) say(format string, a ...any) { fmt.Fprintf(p.w, format+"\n", a...) }

// cleanInput removes what pasting drags along: CR/LF, bracketed-paste markers, tabs and
// non-breaking spaces, surrounding whitespace, and one pair of surrounding quotes.
func cleanInput(s string) string {
	s = strings.NewReplacer("\x1b[200~", "", "\x1b[201~", "", "\r", "", "\n", "", "\t", " ", " ", " ").Replace(s)
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// ask prints "question [default]: " and returns the cleaned answer (the default on an
// empty answer). End of input aborts the wizard.
func (p *prompter) ask(q, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(p.w, "%s [%s]: ", q, def)
	} else {
		fmt.Fprintf(p.w, "%s: ", q)
	}
	line, err := p.r.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(p.w)
		return "", errAborted
	}
	if p.dropExtra && p.r.Buffered() > 0 {
		extra, _ := p.r.Peek(p.r.Buffered())
		if strings.TrimSpace(string(extra)) != "" {
			p.say("  (ignored the extra pasted lines)")
		}
		_, _ = p.r.Discard(p.r.Buffered())
	}
	if a := cleanInput(line); a != "" {
		return a, nil
	}
	return def, nil
}

// yesNo asks a [Y/n] / [y/N] question; anything unrecognised is asked again.
func (p *prompter) yesNo(q string, def bool) (bool, error) {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	for {
		a, err := p.ask(q+" ["+hint+"]", "")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(a) {
		case "":
			return def, nil
		case "y", "yes", "j", "ja":
			return true, nil
		case "n", "no", "nein":
			return false, nil
		}
		p.say("  please answer y or n")
	}
}

// ---------------------------------------------------------------------------
// SSH login parsing
// ---------------------------------------------------------------------------

// sshSpec is what a pasted login yields. Any part may be empty.
type sshSpec struct{ user, host, port string }

// parseSSHSpec understands what people paste: "user", "user@host", "host",
// "user@host:2222", "ssh://user@host:2222", and whole commands such as
// "ssh -p 2222 user@host" / "ssh -l user host". Other ssh options are ignored.
func parseSSHSpec(s string) sshSpec {
	var sp sshSpec
	f := strings.Fields(cleanInput(s))
	if len(f) > 0 && f[0] == "ssh" {
		f = f[1:]
	}
	dest := ""
	for i := 0; i < len(f); i++ {
		a := f[i]
		switch {
		case a == "-p" && i+1 < len(f):
			sp.port = f[i+1]
			i++
		case strings.HasPrefix(a, "-p") && len(a) > 2:
			sp.port = a[2:]
		case a == "-l" && i+1 < len(f):
			sp.user = f[i+1]
			i++
		case strings.HasPrefix(a, "-") && len(a) == 2 && strings.ContainsRune("iJoFEbcDeLmOQRSWw", rune(a[1])) && i+1 < len(f):
			i++ // an option with an argument we don't use
		case strings.HasPrefix(a, "-"):
			// a flag without an argument (-v, -4, …)
		case dest == "":
			dest = a
		}
	}
	if strings.HasPrefix(dest, "ssh://") {
		if u, err := url.Parse(dest); err == nil {
			if u.User != nil {
				sp.user = u.User.Username()
			}
			sp.host = u.Hostname()
			if u.Port() != "" {
				sp.port = u.Port()
			}
		}
		return sp
	}
	if i := strings.LastIndex(dest, "@"); i >= 0 {
		sp.user, dest = dest[:i], dest[i+1:]
	}
	if i := strings.LastIndex(dest, ":"); i >= 0 && validPort(dest[i+1:]) && dest[i+1:] != "" {
		sp.port, dest = dest[i+1:], dest[:i]
	}
	if dest != "" {
		if sp.user == "" && !strings.Contains(s, "@") && !strings.Contains(dest, ".") && len(f) == 1 {
			sp.user = dest // a lone word without a dot: most likely the user name
		} else {
			sp.host = dest
		}
	}
	return sp
}

// ---------------------------------------------------------------------------
// The draft both wizards fill in
// ---------------------------------------------------------------------------

type draft struct {
	name, user, host, port, identity string
	wordpress                        bool
	wpRoot, wpURL, domain, folder    string
	keyOK                            bool
}

func (d *draft) target() string {
	if d.user == "" {
		return d.host
	}
	return d.user + "@" + d.host
}

// fields renders the registry entry the draft would write (access fields only).
func (d *draft) fields() map[string]string {
	m := map[string]string{"ssh": d.target()}
	if d.port != "" && d.port != "22" {
		m["port"] = d.port
	}
	if d.wordpress && d.wpRoot != "" {
		m["wp_root"] = d.wpRoot
	}
	if d.domain != "" {
		m["domain"] = d.domain
	}
	if d.folder != "" {
		m["cloud_folder"] = d.folder
	}
	return m
}

var fieldOrder = []string{"ssh", "port", "wp_root", "domain", "cloud_folder"}

// ---------------------------------------------------------------------------
// Steps
// ---------------------------------------------------------------------------

func stepName(p *prompter, d *draft) error {
	for {
		n, err := p.ask("Client name (lowercase letters, digits, hyphens)", "")
		if err != nil {
			return err
		}
		if !client.ValidName(n) {
			p.say("  %q is not a DNS label — use lowercase letters, digits and hyphens", n)
			continue
		}
		if ok, _ := client.Has(n); ok {
			p.say("  %q already exists — pick another name (or: mandos client edit %s)", n, n)
			continue
		}
		d.name = n
		return nil
	}
}

// stepLogin asks for the SSH user and host. A pasted user@host / ssh command fills in
// everything it contains, so the host question is skipped when it's already known.
func stepLogin(p *prompter, d *draft) error {
	for {
		def := d.user
		if d.host != "" && d.user != "" {
			def = d.target()
		}
		a, err := p.ask("SSH user (or paste user@host / an ssh command)", def)
		if err != nil {
			return err
		}
		sp := parseSSHSpec(a)
		if sp.user == "" && sp.host == "" {
			p.say("  please enter the SSH user")
			continue
		}
		if sp.user != "" && !userRe.MatchString(sp.user) {
			p.say("  %q doesn't look like a user name", sp.user)
			continue
		}
		if sp.port != "" && !validPort(sp.port) {
			p.say("  %q is not a port number", sp.port)
			continue
		}
		if sp.user != "" {
			d.user = sp.user
		}
		if sp.host != "" {
			d.host = sp.host
		}
		if sp.port != "" {
			d.port = sp.port
		}
		if sp.host != "" {
			p.say("  → user %s, host %s%s", d.user, d.host, portNote(d.port))
			if d.user == "" {
				continue // host pasted without a user: ask the user again
			}
			return nil
		}
		break
	}
	return stepHost(p, d)
}

func stepHost(p *prompter, d *draft) error {
	for {
		h, err := p.ask("SSH host", d.host)
		if err != nil {
			return err
		}
		sp := parseSSHSpec(h)
		if sp.host == "" && sp.user != "" && !strings.Contains(h, "@") {
			sp.host, sp.user = sp.user, "" // a single word here IS the host
		}
		if sp.host == "" || !hostRe.MatchString(sp.host) {
			p.say("  please enter a host name or IP address")
			continue
		}
		d.host = sp.host
		if sp.port != "" {
			d.port = sp.port
		}
		return nil
	}
}

func portNote(port string) string {
	if port == "" || port == "22" {
		return ""
	}
	return ", port " + port
}

// stepReach makes sure an SSH server answers. Only when 22 (or the given port) doesn't
// does it ask for a port — almost every host is on 22, and that's never stored.
func stepReach(p *prompter, d *draft) error {
	for {
		p.say("Checking %s%s …", d.target(), portNote(d.port))
		res, msg := remote.Probe(d.target(), d.port, d.identity)
		if res != remote.ProbeUnreachable {
			if res == remote.ProbeOK {
				p.say("  ✓ SSH answers — and your key already works")
				d.keyOK = true
			} else {
				p.say("  ✓ SSH answers")
			}
			return nil
		}
		shown := d.port
		if shown == "" {
			shown = "22"
		}
		p.say("  ✗ no SSH server answered on %s port %s: %s", d.host, shown, lastLine(msg))
		if strings.Contains(msg, "resolve") || strings.Contains(msg, "not known") || strings.Contains(msg, "servname") {
			if err := stepHost(p, d); err != nil {
				return err
			}
			continue
		}
		a, err := p.ask("SSH port (Enter = try again, h = change the host)", "")
		if err != nil {
			return err
		}
		switch {
		case a == "":
		case strings.EqualFold(a, "h"):
			if err := stepHost(p, d); err != nil {
				return err
			}
		case validPort(a):
			d.port = a
		default:
			p.say("  %q is not a port number", a)
		}
	}
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}

// stepKey: a = automatic (default key / agent), 1-9 = that key from ~/.ssh.
func stepKey(p *prompter, d *draft) error {
	keys, _ := remote.ListKeys()
	if len(keys) == 0 {
		p.say("No SSH key in ~/.ssh yet — mandos creates ~/.ssh/id_ed25519 for you.")
		d.identity = ""
		return nil
	}
	p.say("Which SSH key should go onto the server?")
	p.say("  a) automatic — your default key / agent (ssh decides, as usual)")
	for i, k := range keys {
		if i >= 9 {
			break
		}
		p.say("  %d) %-24s %s  %s", i+1, k.Name, strings.TrimPrefix(k.Type, "ssh-"), k.Comment)
	}
	for {
		a, err := p.ask("Key", "a")
		if err != nil {
			return err
		}
		if strings.EqualFold(a, "a") {
			d.identity = ""
			return nil
		}
		if n, err := strconv.Atoi(a); err == nil && n >= 1 && n <= len(keys) && n <= 9 {
			d.identity = keys[n-1].Private
			return nil
		}
		p.say("  answer a, or a number from the list")
	}
}

// stepInstallKey installs the chosen key (may ask the SERVER password once), then checks
// that key login really works — the WordPress search depends on it.
func stepInstallKey(p *prompter, d *draft) {
	if res, _ := remote.Probe(d.target(), d.port, d.identity); res == remote.ProbeOK {
		p.say("  ✓ key login already works")
		d.keyOK = true
		return
	}
	p.say("Installing your key on %s (the server may ask for its password once) …", d.target())
	if err := remote.SetupKey(d.target(), d.port, d.identity); err != nil {
		p.say("  ✗ key install failed: %v", err)
	}
	if res, msg := remote.Probe(d.target(), d.port, d.identity); res == remote.ProbeOK {
		p.say("  ✓ key login works")
		d.keyOK = true
	} else {
		d.keyOK = false
		p.say("  ✗ key login still fails: %s", lastLine(msg))
		p.say("    (you can still add the client; fix it later with: mandos client setup-key %s)", d.name)
	}
}

// stepWordPress: "is it a WordPress site?" → pick one of the installs found on the
// server (several can share a host), or type a path.
func stepWordPress(p *prompter, d *draft, current string) error {
	yes, err := p.yesNo("Is this a WordPress site?", d.wordpress)
	if err != nil {
		return err
	}
	d.wordpress = yes
	if !yes {
		d.wpRoot, d.wpURL = "", ""
		p.say("  → not a WordPress client (wpsite will leave it alone)")
		return nil
	}
	if current != "" {
		a, err := p.ask("WordPress path (Enter = keep, s = search the server)", current)
		if err != nil {
			return err
		}
		if !strings.EqualFold(a, "s") {
			return setWPPath(p, d, a)
		}
	}
	var found []remote.WPInstall
	if d.keyOK {
		p.say("Searching %s for WordPress installs …", d.host)
		found, err = remote.FindWordPress(d.target(), d.port)
		if err != nil {
			p.say("  ✗ search failed: %s", lastLine(err.Error()))
		}
	} else {
		p.say("  (key login doesn't work, so the server can't be searched)")
	}
	if len(found) == 0 {
		if d.keyOK && err == nil {
			p.say("  no WordPress install found in the usual places")
		}
		return askWPPath(p, d)
	}
	def := ""
	real := 0
	for i, w := range found {
		mark := ""
		if w.Copy {
			mark = "   (copy?)"
		} else {
			real++
			if def == "" {
				def = strconv.Itoa(i + 1)
			}
		}
		url := w.URL
		if url == "" {
			url = "(URL unknown)"
		}
		p.say("  %d) %-40s WP %-8s %s%s", i+1, w.Root, w.Version, url, mark)
	}
	p.say("  m) enter a path by hand")
	if real != 1 {
		def = "" // several real sites: no guessing
	}
	for {
		a, err := p.ask("Which one", def)
		if err != nil {
			return err
		}
		if strings.EqualFold(a, "m") {
			return askWPPath(p, d)
		}
		if n, err := strconv.Atoi(a); err == nil && n >= 1 && n <= len(found) {
			d.wpRoot, d.wpURL = found[n-1].Root, found[n-1].URL
			return nil
		}
		p.say("  answer a number from the list, or m")
	}
}

func askWPPath(p *prompter, d *draft) error {
	for {
		a, err := p.ask("Absolute path of the WordPress install on the server", d.wpRoot)
		if err != nil {
			return err
		}
		if err := setWPPath(p, d, a); err == nil {
			return nil
		}
	}
}

func setWPPath(p *prompter, d *draft, path string) error {
	if !filepath.IsAbs(path) {
		p.say("  the path must be absolute (start with /)")
		return errors.New("not absolute")
	}
	d.wpRoot = strings.TrimRight(path, "/")
	if d.wpRoot == "" {
		d.wpRoot = "/"
	}
	return nil
}

// stepDomain: pre-filled from the chosen install's URL (without www.).
func stepDomain(p *prompter, d *draft) error {
	def := d.domain
	if u, err := url.Parse(d.wpURL); err == nil && u.Hostname() != "" && def == "" {
		def = strings.TrimPrefix(u.Hostname(), "www.")
	}
	for {
		a, err := p.ask("Live domain (Enter = accept, - = none)", def)
		if err != nil {
			return err
		}
		if a == "-" || a == "" {
			d.domain = ""
			return nil
		}
		a = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(a, "https://"), "http://"), "www.")
		a = strings.TrimRight(a, "/")
		if !domainRe.MatchString(a) {
			p.say("  %q doesn't look like a domain (e.g. example.de)", a)
			continue
		}
		d.domain = strings.ToLower(a)
		return nil
	}
}

// stepFolder picks the Drive project folder from the folders that actually exist under
// cloud_base, filtered by the domain — so it can't be mistyped. Typing text filters,
// a number picks, m = type a name by hand, Enter = skip (or keep).
func stepFolder(p *prompter, d *draft) error {
	base, _ := config.CloudBase()
	if base == "" {
		p.say("Drive project folder: skipped (cloud_base isn't configured — mandos config init --cloud-base …)")
		return nil
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		p.say("Drive project folder: skipped (%s isn't reachable — is Google Drive mounted?)", base)
		return nil
	}
	var all []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			all = append(all, e.Name())
		}
	}
	sort.Strings(all)
	filter := domainStem(d.domain)
	if filter == "" {
		filter = d.name
	}
	for {
		matches := filterFolders(all, filter, d.domain)
		def := d.folder
		if def == "" && len(matches) > 0 && (matches[0] == d.domain || matches[0] == "www."+d.domain) {
			def = "1"
		}
		if len(matches) == 0 {
			p.say("Drive project folder: nothing under %s matches %q", base, filter)
		} else {
			p.say("Drive project folder (under %s):", base)
			for i, m := range matches {
				p.say("  %d) %s", i+1, m)
			}
		}
		a, err := p.ask("Folder (number, text = search, m = type a name, Enter = skip/keep)", def)
		if err != nil {
			return err
		}
		switch {
		case a == "" || a == "-":
			if a == "-" {
				d.folder = ""
			}
			return nil
		case a == d.folder:
			return nil
		case strings.EqualFold(a, "m"):
			n, err := p.ask("Folder name (exactly as on the Drive)", d.folder)
			if err != nil {
				return err
			}
			if n != "" && !strings.Contains(n, "/") {
				if _, err := os.Stat(filepath.Join(base, n)); err != nil {
					p.say("  note: %s doesn't exist (yet) under %s", n, base)
				}
				d.folder = n
			}
			return nil
		}
		if n, err := strconv.Atoi(a); err == nil && n >= 1 && n <= len(matches) {
			d.folder = matches[n-1]
			return nil
		}
		filter = a
	}
}

// domainStem: "buy-my-site.de" → "buy-my-site" (what curated folder names share).
func domainStem(domain string) string {
	domain = strings.TrimPrefix(domain, "www.")
	if i := strings.IndexByte(domain, '.'); i > 0 {
		return domain[:i]
	}
	return domain
}

// foldKey lowercases and drops separators, so "buymysite", "buy-my-site" and
// "Buy_My_Site" all compare equal (curated Drive folders use hyphens and dots freely).
func foldKey(s string) string {
	return strings.NewReplacer("-", "", "_", "", ".", "", " ", "").Replace(strings.ToLower(s))
}

// filterFolders: separator-insensitive substring matches, the exact domain first, max 9.
func filterFolders(all []string, filter, domain string) []string {
	f := foldKey(filter)
	var exact, rest []string
	for _, n := range all {
		l := strings.ToLower(n)
		switch {
		case domain != "" && (l == strings.ToLower(domain) || l == "www."+strings.ToLower(domain)):
			exact = append(exact, n)
		case f != "" && strings.Contains(foldKey(n), f):
			rest = append(rest, n)
		}
	}
	out := append(exact, rest...)
	if len(out) > 9 {
		out = out[:9]
	}
	return out
}

// stepConfirm shows exactly what will be written (and, for edit, what changes).
func stepConfirm(p *prompter, d *draft, old map[string]string) error {
	p.say("")
	if old == nil {
		p.say("New client %q:", d.name)
	} else {
		p.say("Changes for %q:", d.name)
	}
	n := d.fields()
	changes := 0
	for _, k := range fieldOrder {
		nv, ov := n[k], old[k]
		switch {
		case old == nil && nv != "":
			p.say("  %-13s %s", k, nv)
			changes++
		case old != nil && nv != ov:
			p.say("  %-13s %s → %s", k, orNone(ov), orNone(nv))
			changes++
		}
	}
	if old == nil && n["wp_root"] == "" {
		p.say("  %-13s (not a WordPress client)", "wp_root")
	}
	if old != nil && changes == 0 {
		p.say("  (nothing changed)")
		return errNoChanges
	}
	ok, err := p.yesNo("Write this to the registry?", true)
	if err != nil {
		return err
	}
	if !ok {
		return errAborted
	}
	return nil
}

var errNoChanges = errors.New("no changes")

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// stepTest: a final non-interactive `ssh … true` with the chosen key.
func stepTest(p *prompter, d *draft) {
	if res, msg := remote.Probe(d.target(), d.port, d.identity); res == remote.ProbeOK {
		p.say("✓ Connection test: key login to %s%s works.", d.target(), portNote(d.port))
	} else {
		p.say("✗ Connection test failed: %s", lastLine(msg))
		p.say("  fix access, then: mandos client setup-key %s", d.name)
	}
}

// ---------------------------------------------------------------------------
// add / edit
// ---------------------------------------------------------------------------

func wizardAdd(name string) {
	p := newPrompter()
	d := &draft{wordpress: true}
	p.say("mandos — add a client (Ctrl-C or Ctrl-D aborts; nothing is written before the summary)")
	if name == "" {
		if err := stepName(p, d); err != nil {
			die("%v", err)
		}
	} else {
		if !client.ValidName(name) {
			die("invalid client name %q (lowercase letters, digits, hyphens; not starting/ending with '-')", name)
		}
		if ok, err := client.Has(name); err != nil {
			die("%v", err)
		} else if ok {
			die("client %q already exists — change it with: mandos client edit %s", name, name)
		}
		d.name = name
	}
	steps := []func() error{
		func() error { return stepLogin(p, d) },
		func() error { return stepReach(p, d) },
		func() error { return stepKey(p, d) },
		func() error { stepInstallKey(p, d); return nil },
		func() error { return stepWordPress(p, d, "") },
		func() error { return stepDomain(p, d) },
		func() error { return stepFolder(p, d) },
		func() error { return stepConfirm(p, d, nil) },
	}
	for _, s := range steps {
		if err := s(); err != nil {
			if errors.Is(err, errAborted) && d.keyOK {
				die("%v (your SSH key stays installed on the server — harmless)", err)
			}
			die("%v", err)
		}
	}
	writeFields(d.name, d.fields(), nil)
	fmt.Printf("Added client %q.\n", d.name)
	stepTest(p, d)
}

func clientEdit(args []string) {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		die("usage: mandos client edit <name>")
	}
	if !interactive() {
		die("client edit is interactive — without a terminal use: mandos client set|unset <name> <key> …")
	}
	name := args[0]
	cur, err := client.GetMap(name)
	if err != nil {
		die("%v", err)
	}
	old := map[string]string{}
	for _, k := range fieldOrder {
		if v, ok := cur[k]; ok && v != nil {
			old[k] = fmt.Sprint(v)
		}
	}
	p := newPrompter()
	d := &draft{name: name, port: old["port"], domain: old["domain"], folder: old["cloud_folder"],
		wordpress: old["wp_root"] != "", wpRoot: old["wp_root"]}
	sp := parseSSHSpec(old["ssh"])
	d.user, d.host = sp.user, sp.host
	p.say("mandos — edit %q (Enter keeps a value; nothing is written before the summary)", name)

	steps := []func() error{
		func() error { return stepLogin(p, d) },
		func() error { return stepReach(p, d) },
		func() error {
			if d.keyOK {
				return nil
			}
			yes, err := p.yesNo("Install or refresh your SSH key on the server?", false)
			if err != nil || !yes {
				return err
			}
			if err := stepKey(p, d); err != nil {
				return err
			}
			stepInstallKey(p, d)
			return nil
		},
		func() error { return stepWordPress(p, d, old["wp_root"]) },
		func() error { return stepDomain(p, d) },
		func() error { return stepFolder(p, d) },
		func() error { return stepConfirm(p, d, old) },
	}
	for _, s := range steps {
		if err := s(); err != nil {
			if errors.Is(err, errNoChanges) {
				fmt.Printf("No changes for %q.\n", name)
				return
			}
			die("%v", err)
		}
	}
	writeFields(name, d.fields(), old)
	fmt.Printf("Updated client %q.\n", name)
	stepTest(p, d)
}

// writeFields sets every field of the new entry and unsets access fields that were
// cleared (edit). Other keys in the entry are never touched.
func writeFields(name string, n, old map[string]string) {
	for _, k := range fieldOrder {
		switch {
		case n[k] != "" && n[k] != old[k]:
			must(client.Set(name, k, n[k]))
		case n[k] == "" && old[k] != "":
			must(client.Unset(name, k))
		}
	}
}
