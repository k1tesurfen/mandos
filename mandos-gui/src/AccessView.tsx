import { ReactNode, useEffect, useMemo, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { NAME_RE, TeamCustomer, TeamEntry, isMstudio } from "./types";
import { Outcome } from "./ResultBar";
import { runningOutcome, syncErrorOutcome } from "./outcomes";

// PERSONEN & SCHLÜSSEL (admins only): who may reach which agenturserver account with
// which public key. People and their access live in the team file (`mandos team person
// …`); keys get in only by an admin pasting them here. Every change is written to the
// team file AND straight onto the servers (`team keys apply --yes --json`, with the
// admin's own key) — one click, no separate check/confirm. mandos removes only keys it
// placed itself and never the admin's own. "Stand prüfen" (`team keys plan --json`) is
// an optional read-only look at every server. Access is per customer (all its servers,
// future ones too) or per server; before the migration to customers only per server.

interface PersonKey { type: string; fingerprint: string; comment?: string; error?: string; }
interface Person { name: string; keys: PersonKey[]; all: boolean; access: { id: string; name: string }[]; customers: { id: string; name: string }[]; problem?: string; }
interface PlanItem { person?: string; fingerprint: string; type: string; comment?: string; options?: boolean; }
interface PlanAccount {
  target: string; port?: string; clients: string[]; status: string; error?: string;
  outcome?: "written" | "failed" | "unchanged" | "skipped"; // only from `apply --json`
  add?: PlanItem[]; adopt?: PlanItem[]; remove?: PlanItem[]; keep?: PlanItem[]; protected?: PlanItem[]; unknown?: PlanItem[];
}
export interface Plan { accounts: PlanAccount[]; mstudio: string[]; skipped: string[]; problems: string[]; }

interface Props {
  isRunning: boolean;
  log: (s: string) => void;
  report: (o: Outcome) => void;
}

const STATUS_LABEL: Record<string, string> = {
  "no-access": "dein Schlüssel passt dort nicht", unreachable: "nicht erreichbar", "host-key": "Host-Schlüssel prüfen", error: "Fehler",
};

const changes = (a: PlanAccount) => (a.add?.length || 0) + (a.adopt?.length || 0) + (a.remove?.length || 0);
const label = (a: PlanAccount) => a.clients.join(", ");
const uniq = (xs: (string | undefined)[]) => [...new Set(xs.filter(Boolean) as string[])];

// The result card for one `team keys apply --json` run.
export function applyOutcome(context: string, saved: string, p: Plan, retry: () => void): Outcome {
  const written = p.accounts.filter((a) => a.outcome === "written");
  const failed = p.accounts.filter((a) => a.outcome === "failed");
  const skipped = p.accounts.filter((a) => a.outcome === "skipped");
  const added = uniq(written.flatMap((a) => (a.add || []).map((i) => i.person)));
  const removed = uniq(written.flatMap((a) => (a.remove || []).map((i) => i.person)));
  const parts: ReactNode[] = [];
  if (written.length > 0) {
    parts.push(<span key="w">Auf {written.length} Server{written.length === 1 ? "" : "n"} geändert ({written.map(label).join("; ")})
      {added.length > 0 && <> – Schlüssel eingetragen für {added.join(", ")}</>}
      {removed.length > 0 && <> – entfernt für {removed.join(", ")}</>}. </span>);
  } else if (failed.length === 0) {
    parts.push(<span key="n">Auf den Servern war schon alles auf diesem Stand. </span>);
  }
  if (failed.length > 0) {
    parts.push(<span key="f">Nicht geschrieben: {failed.map((a) => `${label(a)} (${a.error})`).join("; ")}. </span>);
  }
  if (skipped.length > 0) {
    parts.push(<span key="s">Nicht erreicht, dort gilt es noch nicht: {skipped.map((a) => `${label(a)} (${STATUS_LABEL[a.status] || a.status})`).join("; ")}. </span>);
  }
  const next = failed.length + skipped.length > 0 ? [{ label: "Erneut auf die Server bringen", icon: "refresh" as const, onClick: retry }] : undefined;
  if (failed.length > 0) return { status: "err", context, title: `${saved} – aber nicht auf allen Servern`, text: <>{parts}</>, next };
  if (skipped.length > 0) return { status: "warn", context, title: `${saved} – ${skipped.length} Server nicht erreicht`, text: <>{parts}</>, next };
  return { status: "ok", context, title: `${saved} und auf den Servern eingetragen`, text: <>{parts}</> };
}

export default function AccessView({ isRunning, log, report }: Props) {
  const [people, setPeople] = useState<Person[]>([]);
  const [entries, setEntries] = useState<TeamEntry[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [sel, setSel] = useState<string | null>(null); // person name, or "+new"
  const [newName, setNewName] = useState("");
  const [newKey, setNewKey] = useState("");
  const [extraKey, setExtraKey] = useState("");
  const [all, setAll] = useState(false);
  const [chosen, setChosen] = useState<Set<string>>(new Set()); // client ids
  const [customers, setCustomers] = useState<TeamCustomer[]>([]);
  const [whole, setWhole] = useState<Set<string>>(new Set()); // customer ids
  const [confirmRemove, setConfirmRemove] = useState("");
  const [busy, setBusy] = useState(false);
  const [plan, setPlan] = useState<Plan | null>(null); // last look at the servers (check or apply)
  const [checking, setChecking] = useState(false);

  const load = async () => {
    try {
      const [p, e, c] = await Promise.all([
        invoke<Person[]>("run_json", { args: ["team", "people", "--json"] }),
        invoke<TeamEntry[]>("run_json", { args: ["team", "list", "--json"] }),
        invoke<TeamCustomer[]>("run_json", { args: ["team", "customer", "list", "--json"] }),
      ]);
      setPeople(p); setEntries(e); setCustomers(c); setError(null);
      return p;
    } catch (e: any) {
      setError(String(e));
      return null;
    }
  };
  useEffect(() => { if (!isRunning) load(); }, [isRunning]);

  // Agenturserver clients (the ones keys can go to), grouped by server account.
  const agentur = useMemo(() => entries.filter((e) => e.id && !e.problem && !e.mstudio && !isMstudio(e.ssh)), [entries]);
  const mstudioNames = useMemo(() => entries.filter((e) => e.mstudio || isMstudio(e.ssh)).map((e) => e.name), [entries]);
  const accountOf = (e: TeamEntry) => `${e.ssh}:${e.port || ""}`;
  const siblings = (id: string) => {
    const e = agentur.find((x) => x.id === id);
    return e ? agentur.filter((x) => accountOf(x) === accountOf(e)) : [];
  };

  // A person's access list can hold clients keys can't go to (any more): moved to mStudio
  // or gone from the team file. They're not counted or ticked, and the next save of that
  // person's access drops them.
  // (A client with a problem in its entry is NOT stale: it's kept, just not shown.)
  const isStale = (id: string) => {
    const e = entries.find((x) => x.id === id);
    return !e || !!e.mstudio || isMstudio(e.ssh);
  };
  const valid = (p: Person) => p.access.filter((a) => !isStale(a.id));
  const stale = (p: Person) => p.access.filter((a) => isStale(a.id));
  const isGone = (customer: string) => !customers.some((c) => c.id === customer);
  const validCustomers = (p: Person) => p.customers.filter((c) => !isGone(c.id));
  const hasStale = (p: Person) => stale(p).length > 0 || p.customers.some((c) => isGone(c.id));
  // Single servers of a ticked customer are part of it, not counted or written again.
  const singles = (servers: Iterable<string>, customerIds: Set<string>) =>
    [...servers].filter((id) => !customerIds.has(entries.find((e) => e.id === id)?.customer_id || "-"));
  const staleText = (p: Person) => [...stale(p).map((a) => {
    const e = entries.find((x) => x.id === a.id);
    return e ? `${e.name} (jetzt mStudio)` : `${a.name || a.id} (nicht mehr in der Team-Datei)`;
  }), ...p.customers.filter((c) => isGone(c.id)).map((c) => `Kunde ${c.name || c.id} (nicht mehr in der Team-Datei)`)].join(", ");

  const current = people.find((p) => p.name === sel);
  const pick = (p: Person) => {
    setSel(p.name); setAll(p.all); setChosen(new Set(valid(p).map((a) => a.id))); setWhole(new Set(validCustomers(p).map((c) => c.id)));
    setExtraKey(""); setConfirmRemove("");
  };
  const startNew = () => { setSel("+new"); setNewName(""); setNewKey(""); setAll(false); setChosen(new Set()); setWhole(new Set()); };

  // Write the team file to the servers (the admin's key) and report what happened.
  const pushKeys = async (context: string, saved: string) => {
    report(runningOutcome(context, `${saved} – wird auf die Server gebracht …`,
      "mandos meldet sich mit deinem Schlüssel auf jedem Agenturserver an und trägt die Änderung ein. Die vorige Fassung bleibt dort als .mandos-backup."));
    try {
      const p = await invoke<Plan>("run_json", { args: ["team", "keys", "apply", "--yes", "--json"] });
      setPlan(p);
      log(`$ mandos team keys apply --yes\n${p.accounts.map((a) =>
        `${a.outcome === "written" ? "✓" : a.outcome === "unchanged" ? "=" : "✗"} ${a.target}${a.port ? ` -p ${a.port}` : ""} (${label(a)})${a.outcome === "written" ? ` +${a.add?.length || 0} −${a.remove?.length || 0} ~${a.adopt?.length || 0}` : ""}${a.error ? `: ${a.error}` : ""}`).join("\n")}\n`);
      report(applyOutcome(context, saved, p, () => run(context, saved, null)));
    } catch (e: any) {
      log(String(e) + "\n");
      report(syncErrorOutcome(context, `${saved}, aber die Server wurden nicht geändert`, e));
    }
  };

  // One change: the team-file writes (in order), then straight onto the servers.
  const run = async (context: string, saved: string, steps: string[][] | null, after?: () => Promise<void>) => {
    setBusy(true);
    try {
      if (steps) {
        report(runningOutcome(context, "Wird gespeichert …"));
        for (const args of steps) log(await invoke<string>("run_sync", { args }));
      }
      if (after) await after();
      await pushKeys(context, saved);
    } catch (e: any) {
      log(String(e));
      report(syncErrorOutcome(context, "Das hat nicht geklappt – auf den Servern wurde nichts geändert", e));
    } finally {
      setBusy(false);
    }
  };
  const refreshAndPick = async (name: string | null) => {
    const p = await load();
    const found = p?.find((x) => x.name === name);
    if (found) pick(found); else setSel(null);
  };

  const accessArgs = (name: string) => {
    const args = ["team", "person", "access", name];
    if (all) args.push("--all");
    else if (chosen.size + whole.size === 0) args.push("--none");
    else args.push(...[...whole].flatMap((c) => ["--customer", c]), ...singles(chosen, whole));
    return args;
  };

  const addPerson = () => {
    const name = newName;
    const steps = [["team", "person", "add", name, newKey.trim()]];
    if (all || chosen.size + whole.size > 0) steps.push(accessArgs(name));
    return run(`Personen · ${name}`, `„${name}“ ist angelegt`, steps, () => refreshAndPick(name));
  };
  const addKey = () => current && run(`Personen · ${current.name}`, "Der Schlüssel ist hinzugefügt",
    [["team", "person", "add-key", current.name, extraKey.trim()]], () => refreshAndPick(current.name));
  const removeKey = (fp: string) => current && run(`Personen · ${current.name}`, "Der Schlüssel ist entfernt",
    [["team", "person", "remove-key", current.name, fp]], () => refreshAndPick(current.name));
  const saveAccess = () => current && run(`Personen · ${current.name}`, "Der Zugang ist gespeichert",
    [accessArgs(current.name)], () => refreshAndPick(current.name));
  const removePerson = () => current && run(`Personen · ${current.name}`, `„${current.name}“ ist entfernt`,
    [["team", "person", "remove", current.name]], async () => { setSel(null); await load(); });

  const toggle = (id: string) => {
    const next = new Set(chosen);
    const on = !next.has(id);
    for (const s of siblings(id)) { if (on) next.add(s.id!); else next.delete(s.id!); } // one account = one grant
    setChosen(next);
  };
  const toggleCustomer = (id: string) => {
    const next = new Set(whole);
    if (next.has(id)) next.delete(id); else next.add(id);
    setWhole(next);
    // Unticking takes the customer's single servers along: "off" means off.
    if (!next.has(id)) setChosen(new Set([...chosen].filter((s) => entries.find((e) => e.id === s)?.customer_id !== id)));
  };
  const same = (a: string[], b: string[]) => a.length === b.length && a.every((x) => b.includes(x));
  const accessDirty = current && (all !== current.all || (!current.all && hasStale(current)) ||
    (!all && !(same([...whole], validCustomers(current).map((c) => c.id)) &&
      same(singles(chosen, whole), singles(valid(current).map((a) => a.id), new Set(validCustomers(current).map((c) => c.id)))))));

  const check = async () => {
    setChecking(true); setPlan(null);
    const context = "Personen · Server";
    report(runningOutcome(context, "Alle Server werden geprüft …", "mandos liest auf jedem Agenturserver-Konto die erlaubten Schlüssel. Es wird nichts geschrieben."));
    try {
      const p = await invoke<Plan>("run_json", { args: ["team", "keys", "plan", "--json"] });
      setPlan(p);
      setError(null);
      const bad = p.accounts.filter((a) => a.status !== "ok").length;
      const todo = p.accounts.filter((a) => a.status === "ok" && changes(a) > 0).length;
      const n = p.accounts.length;
      const todoText = todo === 0 ? "Alle erreichbaren Server sind auf dem Stand der Liste." : `${todo} Server ${todo === 1 ? "weicht" : "weichen"} ab – „Jetzt abgleichen“ bringt sie auf den Stand.`;
      report(bad > 0
        ? { status: "warn", context, title: `${bad} von ${n} Server-Konten ließen sich nicht prüfen`, text: `Die Gründe stehen in der Liste. ${todoText}` }
        : { status: "ok", context, title: `${n} Server-Konten geprüft`, text: todoText });
    } catch (e: any) {
      report(syncErrorOutcome(context, "Die Server konnten nicht geprüft werden", e));
    } finally {
      setChecking(false);
    }
  };
  const behind = plan?.accounts.filter((a) => a.status === "ok" && changes(a) > 0 && a.outcome !== "written") || [];

  const accessSummary = (p: Person) => {
    if (p.all) return "alle Kunden";
    const c = validCustomers(p);
    const n = singles(valid(p).map((a) => a.id), new Set(c.map((x) => x.id))).length;
    const parts = [
      c.length > 0 && `${c.length} Kunde${c.length === 1 ? "" : "n"}`,
      n > 0 && (customers.length > 0 ? `${n} einzelne${n === 1 ? "r" : ""} Server` : `${n} Kunde${n === 1 ? "" : "n"}`),
    ].filter(Boolean);
    return parts.length ? parts.join(" + ") : "kein Zugang";
  };
  const lock = isRunning || busy || checking;

  const serverRow = (e: TeamEntry, covered = false) => {
    const sib = siblings(e.id!).filter((s) => s.id !== e.id).map((s) => s.name);
    return (
      <label key={e.id} className="checkbox-row">
        <input type="checkbox" checked={covered || chosen.has(e.id!)} disabled={covered} onChange={() => toggle(e.id!)} />
        <span>{e.name}{sib.length > 0 && <span className="muted small"> – gleicher Server-Zugang wie {sib.join(", ")}</span>}</span>
      </label>
    );
  };

  // The client checklist, shared by "Neue Person" and a person's page.
  const accessPicker = (
    <>
      <label className="checkbox-row"><input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /><span>Alle Kunden auf Agenturservern – auch künftige</span></label>
      {!all && (
        <div className="access-list">
          {customers.map((c) => {
            const servers = agentur.filter((e) => e.customer_id === c.id);
            if (servers.length === 0 && !whole.has(c.id)) return null; // only mStudio
            const on = whole.has(c.id);
            return (
              <div key={c.id} className="access-group">
                <label className="checkbox-row">
                  <input type="checkbox" checked={on} onChange={() => toggleCustomer(c.id)} />
                  <span>{c.name}<span className="muted small"> – alle Server, auch künftige</span></span>
                </label>
                {servers.length > 0 && <div className="access-servers">{servers.map((e) => serverRow(e, on))}</div>}
              </div>
            );
          })}
          {agentur.filter((e) => !customers.some((c) => c.id === e.customer_id)).map((e) => serverRow(e))}
        </div>
      )}
      {mstudioNames.length > 0 && <p className="form-hint">mStudio-Seiten ({mstudioNames.join(", ")}) stehen hier nicht: dort kommt der Zugang über das eigene mStudio-Profil.</p>}
    </>
  );

  return (
    <div className="detail">
      {error && <div className="detail-card"><p className="form-hint error">{error}</p></div>}

      <div className="detail-card">
        <div className="detail-card-title">Personen ({people.length})</div>
        <p className="form-hint">Kolleg:innen schicken dir ihren öffentlichen Schlüssel (Inhalt von <code>~/.ssh/id_ed25519.pub</code>). Du fügst ihn hier ein und hakst an, welche Kunden sie erreichen dürfen. Beim Speichern trägt mandos die Schlüssel sofort auf den Servern ein (mit deinem Schlüssel) – und entfernt sie dort, wo der Zugang wegfällt.</p>
        {people.length > 0 && (
          <table className="plan-table selectable">
            <tbody>
              {people.map((p) => (
                <tr key={p.name} className={sel === p.name ? "selected" : ""} onClick={() => !lock && pick(p)}>
                  <td><strong>{p.name}</strong>{p.problem && <span className="pill pill-invalid" title={p.problem}> Problem</span>}</td>
                  <td className="small">{p.keys.length} Schlüssel{p.keys.some((k) => k.error) && <span className="pill pill-invalid"> defekt</span>}</td>
                  <td><span className={`pill ${p.all ? "pill-create" : p.access.length + p.customers.length ? "pill-update" : ""}`}>{accessSummary(p)}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <div className="detail-actions">
          <button className="btn-primary" onClick={startNew} disabled={lock}>Neue Person</button>
        </div>
      </div>

      {sel === "+new" && (
        <div className="detail-card">
          <div className="detail-card-title">Neue Person</div>
          <div className="field-grid">
            <label className="field-row">
              <span className="field-label">Name<em className="req">*</em></span>
              <input className="field-input" value={newName} onChange={(e) => setNewName(e.target.value.toLowerCase())} spellCheck={false} placeholder="z. B. anna" />
              <span className="field-hint">Kleinbuchstaben, Ziffern, Bindestriche. Steht auf den Servern im Kommentar des Schlüssels (mandos:anna).</span>
            </label>
            <label className="field-row">
              <span className="field-label">Öffentlicher Schlüssel<em className="req">*</em></span>
              <textarea className="field-input key-input" value={newKey} onChange={(e) => setNewKey(e.target.value)} spellCheck={false} rows={4} placeholder="ssh-ed25519 AAAA… anna@macbook" />
              <span className="field-hint">Nur der <strong>öffentliche</strong> Schlüssel (.pub). Private Schlüssel und unvollständige Kopien lehnt mandos ab. Vergleiche danach den Fingerabdruck mit der Person.</span>
            </label>
          </div>
          <span className="field-label">Zugang</span>
          {accessPicker}
          <div className="detail-actions">
            <button className="btn-primary" onClick={addPerson} disabled={lock || !NAME_RE.test(newName) || newKey.trim() === ""}>
              {all || chosen.size + whole.size > 0 ? "Anlegen und Schlüssel installieren" : "Anlegen"}
            </button>
            <button className="btn-cancel" onClick={() => setSel(null)} disabled={lock}>Abbrechen</button>
          </div>
        </div>
      )}

      {current && (
        <div className="detail-card">
          <div className="detail-card-title">{current.name}</div>
          {current.problem && <p className="form-hint error">Eintrag in der Team-Datei fehlerhaft: {current.problem}. Solange das so ist, ändert mandos auf keinem Server etwas.</p>}

          <span className="field-label">Zugang</span>
          {!current.all && hasStale(current) && (
            <p className="form-hint">Noch eingetragen, bekommt aber keine Schlüssel: {staleText(current)}. Beim Speichern wird das aus der Liste entfernt – auf den Servern ändert sich dadurch nichts.</p>
          )}
          {accessPicker}
          <div className="detail-actions">
            <button className="btn-primary" onClick={saveAccess} disabled={lock || !accessDirty}>Speichern und Schlüssel installieren</button>
            {accessDirty && <button className="btn-cancel" onClick={() => pick(current)} disabled={lock}>Verwerfen</button>}
          </div>

          <span className="field-label">Schlüssel</span>
          <table className="plan-table">
            <tbody>
              {current.keys.map((k, i) => (
                <tr key={k.fingerprint || i}>
                  {k.error
                    ? <td colSpan={2} className="form-hint error">Defekter Eintrag: {k.error}</td>
                    : <>
                        <td className="mono small">{k.type}<br />{k.fingerprint}</td>
                        <td className="small">{k.comment}</td>
                      </>}
                  <td>{!k.error && current.keys.length > 1 && (
                    <button className="link-btn" onClick={() => removeKey(k.fingerprint)} disabled={lock}>entfernen</button>
                  )}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <p className="form-hint">Fingerabdruck mit der Person vergleichen – sie sieht ihn mit <code>ssh-keygen -lf ~/.ssh/id_ed25519.pub</code>.</p>
          <div className="field-grid">
            <label className="field-row">
              <span className="field-label">Weiteren Schlüssel hinzufügen (z. B. zweiter Mac)</span>
              <textarea className="field-input key-input" value={extraKey} onChange={(e) => setExtraKey(e.target.value)} spellCheck={false} rows={3} placeholder="ssh-ed25519 AAAA…" />
            </label>
          </div>
          <div className="detail-actions">
            <button className="btn-cancel" onClick={addKey} disabled={lock || extraKey.trim() === ""}>Schlüssel hinzufügen und installieren</button>
          </div>

          <div className="field-grid">
            <label className="field-row">
              <span className="field-label">Person entfernen – zum Bestätigen „{current.name}“ eingeben</span>
              <input className="field-input" value={confirmRemove} onChange={(e) => setConfirmRemove(e.target.value)} spellCheck={false} />
              <span className="field-hint">Ihre Schlüssel werden dabei sofort von allen Servern entfernt.</span>
            </label>
          </div>
          <div className="detail-actions">
            <button className="btn-danger" onClick={removePerson} disabled={lock || confirmRemove !== current.name}>Person entfernen</button>
          </div>
        </div>
      )}

      <div className={`detail-card ${behind.length > 0 ? "warn-card" : ""}`}>
        <div className="detail-card-title">Stand auf den Servern</div>
        <p className="form-hint">
          Normalerweise nicht nötig – jede Änderung oben landet sofort auf den Servern. „Stand prüfen“ liest auf jedem Agenturserver
          die Datei <code>authorized_keys</code> (mit deinem Schlüssel) und zeigt, wer dort eingetragen ist. Dabei wird nichts geschrieben.
          mandos entfernt nur Schlüssel, die es selbst eingetragen hat, nie deine eigenen.
        </p>
        <div className="detail-actions">
          <button className="btn-cancel" onClick={check} disabled={lock}>{checking ? "Prüfe alle Server …" : "Stand prüfen"}</button>
          {behind.length > 0 && (
            <button className="btn-primary" onClick={() => run("Personen · Server", "Abgeglichen", null)} disabled={lock}>Jetzt abgleichen ({behind.length} Server)</button>
          )}
        </div>

        {plan && (
          <>
            <table className="plan-table">
              <tbody>
                {plan.accounts.map((a) => {
                  const n = changes(a);
                  const done = a.outcome === "written";
                  return (
                    <tr key={a.target + (a.port || "")}>
                      <td><strong>{label(a)}</strong><br /><span className="mono small muted">{a.target}{a.port ? ` -p ${a.port}` : ""}</span></td>
                      <td className="small">
                        {a.status !== "ok" && <span className="pill pill-invalid" title={a.error}>{STATUS_LABEL[a.status] || a.status}</span>}
                        {a.outcome === "failed" && <span className="pill pill-invalid" title={a.error}>nicht geschrieben</span>}
                        {a.status === "ok" && n === 0 && <span className="pill pill-unchanged">aktuell</span>}
                        {done && <span className="pill pill-create">eben geändert</span>}
                        {a.add?.map((i) => <div key={"a" + i.fingerprint}><span className="change-add">+ {i.person}</span></div>)}
                        {a.adopt?.map((i) => <div key={"d" + i.fingerprint}><span className="change-adopt">~ {i.person}</span> <span className="muted">(war schon da, jetzt markiert)</span></div>)}
                        {a.remove?.map((i) => <div key={"r" + i.fingerprint}><span className="change-remove">− {i.person}</span></div>)}
                        {a.protected?.map((i) => <div key={"p" + i.fingerprint} className="muted">! {i.person}: dein eigener Schlüssel – bleibt</div>)}
                        {(a.status !== "ok" || a.outcome === "failed") && <div className="muted">{a.error}</div>}
                        {a.status === "no-access" && <div className="muted">Installiere zuerst deinen eigenen Schlüssel dort (Kundenseite → „Schlüssel installieren“).</div>}
                        {(a.keep?.length || 0) > 0 && <div className="muted">eingetragen: {uniq(a.keep!.map((i) => i.person)).join(", ")}</div>}
                        {(a.unknown?.length || 0) > 0 && (
                          <details>
                            <summary className="muted">{a.unknown!.length} weitere Schlüssel, nicht von mandos – bleiben unberührt</summary>
                            {a.unknown!.map((i) => <div key={"u" + i.fingerprint} className="mono small">{i.type} {i.fingerprint} {i.comment}{i.options ? " (mit Optionen)" : ""}</div>)}
                          </details>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            {plan.mstudio.length > 0 && <p className="form-hint">mStudio, nicht berührt: {plan.mstudio.join(", ")}</p>}
            {plan.problems.map((p) => <p key={p} className="form-hint error">{p}</p>)}
            {plan.problems.length > 0 && (
              <p className="form-hint error">Erst die Probleme oben beheben – vorher ändert mandos nichts auf den Servern (sonst könnte ein kaputter Eintrag jemandem den Zugang nehmen).</p>
            )}
          </>
        )}
      </div>
    </div>
  );
}
