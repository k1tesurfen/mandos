package main

// `mandos team people|person|keys …` (admin): who may reach which agenturserver
// account. The list lives in the team file's people section (team/people.go); keys get
// in only by an admin pasting them. `team keys plan` reads every account's
// authorized_keys with the admin's own key, access.Sync decides, `team keys apply`
// writes — one account at a time, guarded:
//
//   - refuses when the file changed since it was read, or is a symlink;
//   - keeps the previous file as ~/.ssh/authorized_keys.mandos-backup;
//   - after writing, logs in AGAIN (fresh connection, the admin's key) and restores the
//     backup through the still-open connection if that fails;
//   - removes only lines mandos marked ("mandos:<person>"), never the admin's own keys.
//
// mStudio sites are listed but never touched: their keys live in mStudio profiles.

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"mandos/access"
	"mandos/remote"
	"mandos/team"
)

// ---------------------------------------------------------------------------
// team people / team person …
// ---------------------------------------------------------------------------

type personKeyJSON struct {
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
	Error       string `json:"error,omitempty"` // a stored key that doesn't parse
}

type personJSON struct {
	Name      string          `json:"name"`
	Keys      []personKeyJSON `json:"keys"`
	All       bool            `json:"all"`
	Access    []clientRefJSON `json:"access"`    // single servers
	Customers []clientRefJSON `json:"customers"` // whole customers, future servers included
	Problem   string          `json:"problem,omitempty"`
}

type clientRefJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"` // team name ("" when the id is no longer in the team file)
}

func teamPeople(path string, args []string) {
	args, asJSON := popBool(args, "--json")
	if len(args) != 0 {
		die("usage: mandos team people [--json]")
	}
	people, err := team.LoadPeople(path)
	if err != nil {
		die("%v", err)
	}
	file, err := team.LoadFile(path)
	if err != nil {
		die("%v", err)
	}
	names, customers := map[string]string{}, map[string]string{}
	for _, e := range file.Entries {
		names[e.ID] = e.Name
	}
	for _, c := range file.Customers {
		customers[c.ID] = c.Name
	}
	out := []personJSON{}
	for _, p := range people {
		pj := personJSON{Name: p.Name, Keys: []personKeyJSON{}, All: p.All, Access: []clientRefJSON{}, Customers: []clientRefJSON{}, Problem: p.Problem}
		for _, s := range p.Keys {
			if k, err := access.ParseKey(s); err == nil {
				pj.Keys = append(pj.Keys, personKeyJSON{Type: k.Type, Fingerprint: k.Fingerprint(), Comment: k.Comment})
			} else {
				pj.Keys = append(pj.Keys, personKeyJSON{Error: err.Error(), Comment: s})
			}
		}
		for _, id := range p.Access {
			pj.Access = append(pj.Access, clientRefJSON{ID: id, Name: names[id]})
		}
		for _, id := range p.Customers {
			pj.Customers = append(pj.Customers, clientRefJSON{ID: id, Name: customers[id]})
		}
		out = append(out, pj)
	}
	if asJSON {
		printJSON(out)
		return
	}
	if len(out) == 0 {
		fmt.Println("Nobody in the team file yet — add someone: mandos team person add <name> <public key>")
		return
	}
	for _, p := range out {
		acc := fmt.Sprintf("%d client(s)", len(p.Access))
		if n := len(p.Customers); n > 0 {
			acc = fmt.Sprintf("%d customer(s) and %s", n, acc)
		}
		if p.All {
			acc = "all clients"
		}
		fmt.Printf("%s — %s\n", p.Name, acc)
		for _, k := range p.Keys {
			if k.Error != "" {
				fmt.Printf("    ✗ broken key: %s\n", k.Error)
				continue
			}
			fmt.Printf("    %s %s %s\n", k.Type, k.Fingerprint, k.Comment)
		}
		if p.Problem != "" {
			fmt.Printf("    ✗ %s\n", p.Problem)
		}
		if !p.All {
			for _, c := range p.Customers {
				fmt.Printf("    → customer %s (all its servers)\n", orNone(c.Name))
			}
			for _, c := range p.Access {
				fmt.Printf("    → %s\n", orNone(c.Name))
			}
		}
	}
}

func teamPerson(path string, args []string) {
	if len(args) == 0 {
		die("usage: mandos team person <add|add-key|remove-key|access|remove> … (try: mandos team person --help)")
	}
	sub, rest := args[0], args[1:]
	helpIfFirst(rest, "team person "+sub)
	switch sub {
	case "add", "add-key":
		if len(rest) < 2 {
			die("usage: mandos team person %s <name> <public key>   (or - to read the key from stdin)", sub)
		}
		key := strings.Join(rest[1:], " ")
		if key == "-" {
			b, err := readAllStdin()
			if err != nil {
				die("%v", err)
			}
			key = b
		}
		var k access.Key
		var err error
		if sub == "add" {
			k, err = team.PersonAdd(path, rest[0], key)
		} else {
			k, err = team.PersonAddKey(path, rest[0], key)
		}
		if err != nil {
			die("%v", err)
		}
		fmt.Printf("Saved %s's key %s %s (%s).\n", rest[0], k.Type, k.Fingerprint(), orNone(k.Comment))
		fmt.Println("Compare the fingerprint with the sender (ssh-keygen -lf ~/.ssh/id_ed25519.pub), then put it on the servers: mandos team keys apply")
	case "remove-key":
		if len(rest) != 2 {
			die("usage: mandos team person remove-key <name> <SHA256:fingerprint>")
		}
		must(team.PersonRemoveKey(path, rest[0], rest[1]))
		fmt.Printf("Removed the key from %s. It leaves the servers with: mandos team keys apply\n", rest[0])
	case "access":
		teamPersonAccess(path, rest)
	case "remove", "rm":
		if len(rest) != 1 {
			die("usage: mandos team person remove <name>")
		}
		must(team.PersonRemove(path, rest[0]))
		fmt.Printf("Removed %s from the team file. Their keys leave the servers with: mandos team keys apply\n", rest[0])
	default:
		die("unknown team person subcommand %q (try: mandos team person --help)", sub)
	}
}

func teamPersonAccess(path string, args []string) {
	args, all := popBool(args, "--all")
	args, none := popBool(args, "--none")
	const use = "usage: mandos team person access <name> (--all | --none | [--customer <customer>]… [<client>…])"
	var refs []string
	args, refs = popValues(args, "--customer", use)
	if len(args) < 1 || strings.HasPrefix(args[0], "-") || (all && none) || ((all || none) && len(args)+len(refs) != 1) || (!all && !none && len(args)+len(refs) < 2) {
		die(use)
	}
	name := args[0]
	file, err := team.LoadFile(path)
	if err != nil {
		die("%v", err)
	}
	entries := file.Entries
	var customers, shown []string
	for _, ref := range refs {
		c := file.CustomerByRef(ref)
		if c == nil {
			die("the team file has no customer %q (mandos team customer list)", ref)
		}
		customers = append(customers, c.ID)
		shown = append(shown, "all servers of "+c.Name)
	}
	var ids []string
	for _, ref := range args[1:] {
		var found *team.Entry
		for i := range entries {
			if entries[i].Name == ref || (entries[i].ID != "" && entries[i].ID == strings.ToLower(ref)) {
				found = &entries[i]
				break
			}
		}
		switch {
		case found == nil && file.CustomerByRef(ref) != nil:
			die("%q is a customer — for all its servers: --customer %s", ref, ref)
		case found == nil:
			die("the team file has no client %q", ref)
		case found.ID == "":
			die("%s has no id yet — run: mandos team assign-ids", ref)
		case found.Mstudio != "" || remote.IsMstudio(found.SSH):
			die("%s is an mStudio site — access there comes from the person's mStudio profile, not from mandos", ref)
		}
		ids = append(ids, found.ID)
	}
	must(team.PersonAccess(path, name, all, ids, customers))
	switch {
	case all:
		fmt.Printf("%s may reach every agenturserver client (also ones added later).\n", name)
	case none:
		fmt.Printf("%s may reach no client.\n", name)
	default:
		fmt.Printf("%s may reach: %s\n", name, strings.Join(append(shown, args[1:]...), ", "))
	}
	fmt.Println("Nothing changed on the servers yet — check and apply: mandos team keys apply")
}

func readAllStdin() (string, error) {
	var b strings.Builder
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		b.WriteString(sc.Text())
		b.WriteString("\n")
	}
	return b.String(), sc.Err()
}

// ---------------------------------------------------------------------------
// team keys plan / apply
// ---------------------------------------------------------------------------

// account is one server login (user@host:port) and the team clients on it.
type account struct {
	Target  string   `json:"target"`
	Port    string   `json:"port,omitempty"`
	Clients []string `json:"clients"`
	Status  string   `json:"status"` // ok | no-access | unreachable | host-key | error
	Error   string   `json:"error,omitempty"`
	// Only in `team keys apply --json`: written | failed (Error says why) | unchanged |
	// skipped (Status ≠ ok — not checked, so not written).
	Outcome string `json:"outcome,omitempty"`
	access.Result
	want     []access.Want
	current  string
	checksum string
}

type keysPlan struct {
	Accounts []*account `json:"accounts"`
	Mstudio  []string   `json:"mstudio"`  // never touched by mandos
	Skipped  []string   `json:"skipped"`  // team entries that can't be imported (no id, …)
	Problems []string   `json:"problems"` // stored keys that don't parse, unknown people in access
}

func teamKeys(path string, args []string) {
	if len(args) == 0 {
		die("usage: mandos team keys <plan|apply> … (try: mandos team keys --help)")
	}
	sub, rest := args[0], args[1:]
	helpIfFirst(rest, "team keys "+sub)
	switch sub {
	case "plan":
		rest, asJSON := popBool(rest, "--json")
		if len(rest) != 0 {
			die("usage: mandos team keys plan [--json]")
		}
		p := buildKeysPlan(path)
		if asJSON {
			printJSON(p)
			return
		}
		printKeysPlan(p)
	case "apply":
		rest, yes := popBool(rest, "--yes")
		rest, asJSON := popBool(rest, "--json")
		if len(rest) != 0 {
			die("usage: mandos team keys apply [--yes] [--json]")
		}
		if asJSON {
			if !yes {
				die("--json needs --yes (there is no question to answer)")
			}
			applyKeysJSON(path)
			return
		}
		applyKeys(path, yes)
	default:
		die("unknown team keys subcommand %q (try: mandos team keys --help)", sub)
	}
}

func buildKeysPlan(path string) *keysPlan {
	entries, err := team.Load(path)
	if err != nil {
		die("%v", err)
	}
	people, err := team.LoadPeople(path)
	if err != nil {
		die("%v", err)
	}
	p := &keysPlan{Accounts: []*account{}, Mstudio: []string{}, Skipped: []string{}, Problems: []string{}}

	keysOf := map[string][]access.Key{}
	for _, pe := range people {
		if pe.Problem != "" {
			p.Problems = append(p.Problems, fmt.Sprintf("person %q: %s", pe.Name, pe.Problem))
		}
		for _, s := range pe.Keys {
			k, err := access.ParseKey(s)
			if err != nil {
				p.Problems = append(p.Problems, fmt.Sprintf("%s: a stored key is broken (%v)", pe.Name, err))
				continue
			}
			keysOf[pe.Name] = append(keysOf[pe.Name], k)
		}
	}

	byTarget := map[string]*account{}
	for _, e := range entries {
		switch {
		case e.Problem() != "":
			p.Skipped = append(p.Skipped, e.Name)
			continue
		case e.Mstudio != "" || remote.IsMstudio(e.SSH): // (an mStudio target typed into ssh: too)
			p.Mstudio = append(p.Mstudio, e.Name)
			continue
		}
		key := remote.Login(e.SSH, e.Port) // one account, however it is written
		a := byTarget[key]
		if a == nil {
			a = &account{Target: e.SSH, Port: e.Port}
			byTarget[key] = a
			p.Accounts = append(p.Accounts, a)
		}
		a.Clients = append(a.Clients, e.Name)
		for _, pe := range people {
			if pe.Problem != "" || !pe.Allows(e) {
				continue
			}
			for _, k := range keysOf[pe.Name] {
				a.want = append(a.want, access.Want{Person: pe.Name, Key: k})
			}
		}
	}
	for _, a := range p.Accounts {
		a.want = dedupeWants(a.want)
	}

	protected := ownKeyBlobs()
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, a := range p.Accounts {
		wg.Add(1)
		go func(a *account) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cur, sum, err := readAuthorizedKeys(a.Target, a.Port)
			if err != nil {
				a.Status, a.Error = classifyRemote(err)
				return
			}
			a.Status, a.current, a.checksum = "ok", cur, sum
			a.Result = access.Sync(cur, a.want, protected)
		}(a)
	}
	wg.Wait()
	return p
}

func dedupeWants(ws []access.Want) []access.Want {
	seen := map[string]bool{}
	var out []access.Want
	for _, w := range ws {
		k := w.Person + "\x00" + w.Key.Blob
		if !seen[k] {
			seen[k] = true
			out = append(out, w)
		}
	}
	return out
}

// ownKeyBlobs: the admin's own public keys (~/.ssh/*.pub and the agent's) — never removed.
func ownKeyBlobs() map[string]bool {
	own := map[string]bool{}
	add := func(s string) {
		for _, line := range strings.Split(s, "\n") {
			if k, err := access.ParseKey(line); err == nil {
				own[k.Blob] = true
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		files, _ := filepath.Glob(filepath.Join(home, ".ssh", "*.pub"))
		for _, f := range files {
			if b, err := os.ReadFile(f); err == nil {
				add(string(b))
			}
		}
	}
	if out, err := exec.Command("ssh-add", "-L").Output(); err == nil {
		add(string(out))
	}
	return own
}

// The scripts end their output with endMarker: success is judged by it, not by ssh's
// exit code — some hosts (seen on IONOS) answer the FIRST command over a new shared
// connection completely but with exit 255.
const endMarker = "MANDOS_END"

const readScript = `f="$HOME/.ssh/authorized_keys"
if [ -L "$f" ]; then echo "SYMLINK"
elif [ -f "$f" ]; then echo "CK $(cksum < "$f")"; cat "$f"; printf '\n'
else echo "NONE"; fi
echo ` + endMarker + `
`

// scriptDone strips the end marker; ok is false when the output is incomplete.
func scriptDone(out []byte) (string, bool) {
	s := string(out)
	if !strings.HasSuffix(s, "\n"+endMarker+"\n") {
		return s, false
	}
	return strings.TrimSuffix(s, "\n"+endMarker+"\n"), true
}

// readAuthorizedKeys returns the file's content and a checksum token ("NONE" when the
// file doesn't exist) that apply compares right before writing.
func readAuthorizedKeys(target, port string) (string, string, error) {
	out, err := remote.Script(target, port, readScript)
	s, ok := scriptDone(out)
	if !ok {
		if err == nil {
			err = fmt.Errorf("incomplete answer from the server")
		}
		return "", "", err
	}
	head, body, _ := strings.Cut(s, "\n") // scriptDone took the newline printf added
	switch {
	case head == "NONE":
		return "", "NONE", nil
	case head == "SYMLINK":
		return "", "", fmt.Errorf("~/.ssh/authorized_keys is a symlink there — mandos leaves it alone")
	case strings.HasPrefix(head, "CK "):
		return body, strings.TrimPrefix(head, "CK "), nil
	}
	return "", "", fmt.Errorf("unexpected answer from the server: %q", head)
}

func classifyRemote(err error) (string, string) {
	msg := err.Error()
	switch remote.Classify(msg) {
	case remote.FailAuth:
		return "no-access", "your key isn't accepted there — log in once yourself (mandos client setup-key <client>)"
	case remote.FailHostKey:
		return "host-key", "the server's host key is unknown or CHANGED — check it before anything else"
	}
	if strings.Contains(msg, "symlink") {
		return "error", msg
	}
	if strings.Contains(msg, "Connection refused") || strings.Contains(msg, "timed out") || strings.Contains(msg, "Could not resolve") {
		return "unreachable", msg
	}
	return "error", msg
}

func printKeysPlan(p *keysPlan) {
	toChange, upToDate, failed := 0, 0, 0
	for _, a := range p.Accounts {
		label := a.Target
		if a.Port != "" {
			label += " -p " + a.Port
		}
		fmt.Printf("%s  (%s)\n", label, strings.Join(a.Clients, ", "))
		if a.Status != "ok" {
			failed++
			fmt.Printf("    ✗ %s: %s\n", a.Status, a.Error)
			continue
		}
		for _, it := range a.Add {
			fmt.Printf("    + %-14s %s\n", it.Person, it.Fingerprint)
		}
		for _, it := range a.Adopt {
			fmt.Printf("    ~ %-14s %s  (already there — gets the mandos marker)\n", it.Person, it.Fingerprint)
		}
		for _, it := range a.Remove {
			fmt.Printf("    − %-14s %s\n", it.Person, it.Fingerprint)
		}
		for _, it := range a.Protected {
			fmt.Printf("    ! %-14s %s  (your own key — kept)\n", it.Person, it.Fingerprint)
		}
		if n := len(a.Unknown); n > 0 {
			fmt.Printf("    ? %d other key(s), not from mandos — left alone:\n", n)
			for _, it := range a.Unknown {
				fmt.Printf("        %s %s %s\n", it.Type, it.Fingerprint, it.Comment)
			}
		}
		if a.Changed() {
			toChange++
		} else {
			upToDate++
			fmt.Println("    ✓ up to date")
		}
	}
	if len(p.Mstudio) > 0 {
		fmt.Printf("\nmStudio (keys live in each person's mStudio profile — not touched): %s\n", strings.Join(p.Mstudio, ", "))
	}
	if len(p.Skipped) > 0 {
		fmt.Printf("Skipped (not importable — see mandos team list --json): %s\n", strings.Join(p.Skipped, ", "))
	}
	for _, pr := range p.Problems {
		fmt.Printf("Problem: %s\n", pr)
	}
	fmt.Printf("\n%d server account(s) to change, %d up to date, %d not checked.\n", toChange, upToDate, failed)
}

func applyKeys(path string, yes bool) {
	p := buildKeysPlan(path)
	printKeysPlan(p)
	if len(p.Problems) > 0 {
		// A broken entry would otherwise look like "nobody wants this key" and remove
		// someone's access everywhere. Fix the team file first.
		die("the people list has problems (see above) — nothing was changed; fix them first (mandos team people)")
	}
	var todo []*account
	for _, a := range p.Accounts {
		if a.Status == "ok" && a.Changed() {
			todo = append(todo, a)
		}
	}
	if len(todo) == 0 {
		fmt.Println("Nothing to do.")
		return
	}
	if !yes {
		if !remote.StdinIsTerminal() {
			die("pass --yes to apply without a terminal (after checking: mandos team keys plan)")
		}
		fmt.Fprintf(os.Stderr, "\nApply these changes on %d server account(s)? [y/N] ", len(todo))
		ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" && a != "j" && a != "ja" {
			fmt.Println("Nothing changed.")
			return
		}
	}
	fmt.Println()
	failed := 0
	for _, a := range todo {
		if err := writeAuthorizedKeys(a); err != nil {
			failed++
			fmt.Printf("✗ %s: %v\n", a.Target, err)
			continue
		}
		fmt.Printf("✓ %s: +%d −%d ~%d\n", a.Target, len(a.Add), len(a.Remove), len(a.Adopt))
	}
	if failed > 0 {
		die("%d server account(s) not changed — see above", failed)
	}
	fmt.Println("Done. Backups of the previous files: ~/.ssh/authorized_keys.mandos-backup on each server.")
}

// applyKeysJSON is `team keys apply --yes --json` (the GUI writes right after every
// change to people/access): the plan, each account with its outcome. Exit 0 whenever
// the servers were looked at — failed and skipped accounts are in the JSON; exit 1
// only when nothing was attempted (people-list problems, no team file).
func applyKeysJSON(path string) {
	p := buildKeysPlan(path)
	if len(p.Problems) > 0 {
		die("the people list has problems — nothing was changed; fix them first (mandos team people): %s", strings.Join(p.Problems, "; "))
	}
	for _, a := range p.Accounts {
		switch {
		case a.Status != "ok":
			a.Outcome = "skipped"
		case !a.Changed():
			a.Outcome = "unchanged"
		default:
			if err := writeAuthorizedKeys(a); err != nil {
				a.Outcome, a.Error = "failed", err.Error()
			} else {
				a.Outcome = "written"
			}
		}
	}
	printJSON(p)
}

// writeAuthorizedKeys replaces the file (if unchanged since the plan read it), then
// checks that the admin can still log in on a FRESH connection; if not, it restores
// the previous file through the shared connection that is still open.
func writeAuthorizedKeys(a *account) error {
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	eof := "MANDOS_EOF_" + hex.EncodeToString(rnd[:])
	if strings.Contains(a.Content, eof) {
		return fmt.Errorf("internal: delimiter clash, try again")
	}
	script := fmt.Sprintf(`set -e
umask 077
d="$HOME/.ssh"; f="$d/authorized_keys"
[ -d "$d" ] || mkdir -m 700 "$d"
if [ -L "$f" ]; then echo "SYMLINK"; exit 3; fi
if [ -f "$f" ]; then now="$(cksum < "$f")"; else now="NONE"; fi
if [ "$now" != %s ]; then echo "CHANGED"; exit 3; fi
if [ -f "$f" ]; then cp -p "$f" "$f.mandos-backup"; else rm -f "$f.mandos-backup"; fi
cat > "$f.mandos-tmp" <<'%s'
%s%s
chmod 600 "$f.mandos-tmp"
mv "$f.mandos-tmp" "$f"
echo OK
echo %s
`, remote.Quote(a.checksum), eof, a.Content, eof, endMarker)
	out, err := remote.Script(a.Target, a.Port, script)
	res, done := scriptDone(out)
	switch {
	case strings.Contains(res, "CHANGED"):
		return fmt.Errorf("the file changed on the server since it was checked — nothing written, run it again")
	case strings.Contains(res, "SYMLINK"):
		return fmt.Errorf("~/.ssh/authorized_keys is a symlink there — nothing written")
	case !done || strings.TrimSpace(res) != "OK":
		// Unknown state: the login check below decides; report what we know.
		if err == nil {
			err = fmt.Errorf("unexpected answer %q", strings.TrimSpace(res))
		}
		if r, msg := remote.Probe(a.Target, a.Port, ""); r != remote.ProbeOK {
			if rerr := restoreAuthorizedKeys(a); rerr != nil {
				return fmt.Errorf("the write didn't confirm (%v), your login now fails (%s) and restoring failed (%v) — log in another way and restore ~/.ssh/authorized_keys.mandos-backup", err, msg, rerr)
			}
			return fmt.Errorf("the write didn't confirm (%v) and your login failed (%s) — the previous file was restored", err, msg)
		}
		return fmt.Errorf("the write didn't confirm (%v) — your login still works; run plan again to see the state", err)
	}
	if res, msg := remote.Probe(a.Target, a.Port, ""); res != remote.ProbeOK {
		if rerr := restoreAuthorizedKeys(a); rerr != nil {
			return fmt.Errorf("after writing, your own login FAILED (%s) and restoring the backup failed too (%v) — log in another way and restore ~/.ssh/authorized_keys.mandos-backup", msg, rerr)
		}
		return fmt.Errorf("after writing, your own login failed (%s) — the previous file was restored", msg)
	}
	return nil
}

// restoreAuthorizedKeys puts the backup back atomically (copy to a temp file, then mv —
// a full disk can't leave a half file) through the still-open shared connection. It
// reports success only if every step worked (the marker comes last, after set -e).
func restoreAuthorizedKeys(a *account) error {
	script := `set -e
umask 077
f="$HOME/.ssh/authorized_keys"
if [ -f "$f.mandos-backup" ]; then
  cp -p "$f.mandos-backup" "$f.mandos-restore"
  mv "$f.mandos-restore" "$f"
else
  rm -f "$f"
fi
echo RESTORED
echo ` + endMarker + `
`
	out, err := remote.Script(a.Target, a.Port, script)
	if res, done := scriptDone(out); done && strings.TrimSpace(res) == "RESTORED" {
		return nil
	}
	if err == nil {
		err = fmt.Errorf("unexpected answer %q", strings.TrimSpace(string(out)))
	}
	return err
}
