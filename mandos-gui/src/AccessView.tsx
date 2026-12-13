import { useEffect, useMemo, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { NAME_RE, RunStream, TeamEntry, isMstudio } from "./types";
import { Outcome } from "./ResultBar";
import { runningOutcome, syncErrorOutcome } from "./outcomes";

// ZUGÄNGE (admins only): who may reach which agenturserver account with which public
// key. People and their access live in the team file (`mandos team person …`); keys
// get in only by an admin pasting them here. "Server prüfen" reads every account's
// authorized_keys with the admin's own key (`team keys plan --json`), "übernehmen"
// writes (`team keys apply --yes`) — mandos removes only keys it placed itself and
// never the admin's own.

interface PersonKey { type: string; fingerprint: string; comment?: string; error?: string; }
interface Person { name: string; keys: PersonKey[]; all: boolean; access: { id: string; name: string }[]; problem?: string; }
interface PlanItem { person?: string; fingerprint: string; type: string; comment?: string; options?: boolean; }
interface PlanAccount {
  target: string; port?: string; clients: string[]; status: string; error?: string;
  add?: PlanItem[]; adopt?: PlanItem[]; remove?: PlanItem[]; keep?: PlanItem[]; protected?: PlanItem[]; unknown?: PlanItem[];
}
interface Plan { accounts: PlanAccount[]; mstudio: string[]; skipped: string[]; problems: string[]; }

interface Props {
  runStream: RunStream;
  isRunning: boolean;
  log: (s: string) => void;
  report: (o: Outcome) => void;
}

// Changes to people/access land in the team file; the servers follow only on "übernehmen".
const SERVER_NOTE = "Gespeichert in der Team-Datei. Auf den Servern gilt es erst nach „Server prüfen“ und „Änderungen übernehmen“.";

const STATUS_LABEL: Record<string, string> = {
  "no-access": "dein Schlüssel passt nicht", unreachable: "nicht erreichbar", "host-key": "Host-Schlüssel prüfen", error: "Fehler",
};

export default function AccessView({ runStream, isRunning, log, report }: Props) {
  const [people, setPeople] = useState<Person[]>([]);
  const [entries, setEntries] = useState<TeamEntry[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [sel, setSel] = useState<string | null>(null); // person name, or "+new"
  const [newName, setNewName] = useState("");
  const [newKey, setNewKey] = useState("");
  const [extraKey, setExtraKey] = useState("");
  const [all, setAll] = useState(false);
  const [chosen, setChosen] = useState<Set<string>>(new Set()); // client ids
  const [confirmRemove, setConfirmRemove] = useState("");
  const [busy, setBusy] = useState(false);
  const [plan, setPlan] = useState<Plan | null>(null);
  const [checking, setChecking] = useState(false);
  const [confirmApply, setConfirmApply] = useState(false);
  const [dirtyServers, setDirtyServers] = useState(false); // list changed since the last apply

  const load = async () => {
    try {
      const [p, e] = await Promise.all([
        invoke<Person[]>("run_json", { args: ["team", "people", "--json"] }),
        invoke<TeamEntry[]>("run_json", { args: ["team", "list", "--json"] }),
      ]);
      setPeople(p); setEntries(e); setError(null);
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

  const current = people.find((p) => p.name === sel);
  const pick = (p: Person) => {
    setSel(p.name); setAll(p.all); setChosen(new Set(p.access.map((a) => a.id)));
    setExtraKey(""); setConfirmRemove("");
  };

  // One mandos call; its output goes to the terminal, the outcome to the result bar.
  const call = async (args: string[], o: { who: string; running: string; ok: string; err: string }): Promise<boolean> => {
    const context = `Zugänge · ${o.who}`;
    setBusy(true);
    report(runningOutcome(context, o.running));
    try {
      log(await invoke<string>("run_sync", { args }));
      report({ status: "ok", context, title: o.ok, text: SERVER_NOTE });
      return true;
    } catch (e: any) {
      log(String(e));
      report(syncErrorOutcome(context, o.err, e));
      return false;
    } finally {
      setBusy(false);
    }
  };
  const refreshAndPick = async (name: string | null) => {
    const p = await load();
    const found = p?.find((x) => x.name === name);
    if (found) pick(found); else setSel(null);
  };

  const addPerson = async () => {
    if (await call(["team", "person", "add", newName, newKey.trim()],
      { who: newName, running: "Person wird angelegt …", ok: `„${newName}“ ist angelegt`, err: `„${newName}“ wurde nicht angelegt` })) {
      setNewName(""); setNewKey(""); setDirtyServers(true);
      await refreshAndPick(newName);
    }
  };
  const addKey = async () => {
    if (!current) return;
    if (await call(["team", "person", "add-key", current.name, extraKey.trim()],
      { who: current.name, running: "Schlüssel wird hinzugefügt …", ok: "Der Schlüssel ist hinzugefügt", err: "Der Schlüssel wurde nicht hinzugefügt" })) {
      setDirtyServers(true); await refreshAndPick(current.name);
    }
  };
  const removeKey = async (fp: string) => {
    if (!current) return;
    if (await call(["team", "person", "remove-key", current.name, fp],
      { who: current.name, running: "Schlüssel wird entfernt …", ok: "Der Schlüssel ist entfernt", err: "Der Schlüssel wurde nicht entfernt" })) {
      setDirtyServers(true); await refreshAndPick(current.name);
    }
  };
  const toggle = (id: string) => {
    const next = new Set(chosen);
    const on = !next.has(id);
    for (const s of siblings(id)) { if (on) next.add(s.id!); else next.delete(s.id!); } // one account = one grant
    setChosen(next);
  };
  const accessDirty = current && (all !== current.all ||
    (!all && (chosen.size !== current.access.length || current.access.some((a) => !chosen.has(a.id)))));
  const saveAccess = async () => {
    if (!current) return;
    const args = ["team", "person", "access", current.name];
    if (all) args.push("--all");
    else if (chosen.size === 0) args.push("--none");
    else args.push(...[...chosen]);
    if (await call(args, { who: current.name, running: "Zugang wird gespeichert …", ok: "Der Zugang ist gespeichert", err: "Der Zugang wurde nicht gespeichert" })) {
      setDirtyServers(true); await refreshAndPick(current.name);
    }
  };
  const removePerson = async () => {
    if (!current) return;
    if (await call(["team", "person", "remove", current.name],
      { who: current.name, running: "Person wird entfernt …", ok: `„${current.name}“ ist entfernt`, err: `„${current.name}“ wurde nicht entfernt` })) {
      setDirtyServers(true); setSel(null); await load();
    }
  };

  const check = async () => {
    setChecking(true); setConfirmApply(false); setPlan(null);
    const context = "Zugänge · Server";
    report(runningOutcome(context, "Alle Server werden geprüft …", "mandos liest auf jedem Agenturserver-Konto die erlaubten Schlüssel."));
    try {
      const p = await invoke<Plan>("run_json", { args: ["team", "keys", "plan", "--json"] });
      setPlan(p);
      setError(null);
      const bad = p.accounts.filter((a) => a.status !== "ok").length;
      const todo = p.accounts.filter((a) => a.status === "ok" && ((a.add?.length || 0) + (a.adopt?.length || 0) + (a.remove?.length || 0)) > 0).length;
      const n = p.accounts.length;
      const todoText = todo === 0 ? "Alles ist auf dem Stand der Team-Datei." : `${todo} Server ${todo === 1 ? "braucht" : "brauchen"} Änderungen – siehe Liste, dann „Änderungen übernehmen“.`;
      report(bad > 0
        ? { status: "warn", context, title: `${bad} von ${n} Server-Konten ließen sich nicht prüfen`, text: `Die Gründe stehen in der Liste. ${todoText}` }
        : { status: "ok", context, title: `${n} Server-Konten geprüft`, text: todoText });
    } catch (e: any) {
      report(syncErrorOutcome(context, "Die Server konnten nicht geprüft werden", e));
    } finally {
      setChecking(false);
    }
  };
  const toChange = plan?.accounts.filter((a) => a.status === "ok" && ((a.add?.length || 0) + (a.adopt?.length || 0) + (a.remove?.length || 0)) > 0) || [];
  const apply = async () => {
    setConfirmApply(false);
    await runStream(["team", "keys", "apply", "--yes"]);
    setDirtyServers(false);
    await check();
  };

  const accessSummary = (p: Person) => p.all ? "alle Kunden" : p.access.length === 0 ? "kein Zugang" : `${p.access.length} Kunde${p.access.length === 1 ? "" : "n"}`;
  const lock = isRunning || busy || checking;

  return (
    <div className="detail">
      {error && <div className="detail-card"><p className="form-hint error">{error}</p></div>}

      <div className="detail-card">
        <div className="detail-card-title">Personen ({people.length})</div>
        <p className="form-hint">Kolleg:innen schicken dir ihren öffentlichen Schlüssel (Inhalt von <code>~/.ssh/id_ed25519.pub</code>). Du fügst ihn hier ein und wählst, welche Kunden sie erreichen dürfen. Auf die Server kommt erst etwas mit „Server abgleichen“.</p>
        {people.length > 0 && (
          <table className="plan-table selectable">
            <tbody>
              {people.map((p) => (
                <tr key={p.name} className={sel === p.name ? "selected" : ""} onClick={() => pick(p)}>
                  <td><strong>{p.name}</strong>{p.problem && <span className="pill pill-invalid" title={p.problem}> Problem</span>}</td>
                  <td className="small">{p.keys.length} Schlüssel{p.keys.some((k) => k.error) && <span className="pill pill-invalid"> defekt</span>}</td>
                  <td><span className={`pill ${p.all ? "pill-create" : p.access.length ? "pill-update" : ""}`}>{accessSummary(p)}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <div className="detail-actions">
          <button className="btn-primary" onClick={() => { setSel("+new"); setNewName(""); setNewKey(""); }} disabled={lock}>Neue Person</button>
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
          <div className="detail-actions">
            <button className="btn-primary" onClick={addPerson} disabled={lock || !NAME_RE.test(newName) || newKey.trim() === ""}>Hinzufügen</button>
            <button className="btn-cancel" onClick={() => setSel(null)}>Abbrechen</button>
          </div>
        </div>
      )}

      {current && (
        <div className="detail-card">
          <div className="detail-card-title">{current.name}</div>
          {current.problem && <p className="form-hint error">Eintrag in der Team-Datei fehlerhaft: {current.problem}. Solange das so ist, gleicht mandos keine Server ab.</p>}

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
            <button className="btn-cancel" onClick={addKey} disabled={lock || extraKey.trim() === ""}>Schlüssel hinzufügen</button>
          </div>

          <span className="field-label">Zugang</span>
          <label className="checkbox-row"><input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /><span>Alle Kunden auf Agenturservern – auch künftige</span></label>
          {!all && (
            <div className="access-list">
              {agentur.map((e) => {
                const sib = siblings(e.id!).filter((s) => s.id !== e.id).map((s) => s.name);
                return (
                  <label key={e.id} className="checkbox-row">
                    <input type="checkbox" checked={chosen.has(e.id!)} onChange={() => toggle(e.id!)} />
                    <span>{e.name}{sib.length > 0 && <span className="muted small"> – gleicher Server-Zugang wie {sib.join(", ")}</span>}</span>
                  </label>
                );
              })}
            </div>
          )}
          {mstudioNames.length > 0 && <p className="form-hint">mStudio-Seiten ({mstudioNames.join(", ")}) stehen hier nicht: dort kommt der Zugang über das eigene mStudio-Profil.</p>}
          <div className="detail-actions">
            <button className="btn-primary" onClick={saveAccess} disabled={lock || !accessDirty}>Zugang speichern</button>
            {accessDirty && <button className="btn-cancel" onClick={() => pick(current)} disabled={lock}>Verwerfen</button>}
          </div>

          <div className="field-grid">
            <label className="field-row">
              <span className="field-label">Person entfernen – zum Bestätigen „{current.name}“ eingeben</span>
              <input className="field-input" value={confirmRemove} onChange={(e) => setConfirmRemove(e.target.value)} spellCheck={false} />
              <span className="field-hint">Beim nächsten Abgleich verschwinden ihre Schlüssel von allen Servern.</span>
            </label>
          </div>
          <div className="detail-actions">
            <button className="btn-danger" onClick={removePerson} disabled={lock || confirmRemove !== current.name}>Person entfernen</button>
          </div>
        </div>
      )}

      <div className={`detail-card ${dirtyServers ? "warn-card" : ""}`}>
        <div className="detail-card-title">Server abgleichen</div>
        <p className="form-hint">
          {dirtyServers ? "Die Liste hat sich geändert – auf den Servern ist noch alles wie vorher. " : ""}
          „Prüfen“ liest auf jedem Agenturserver die Datei <code>authorized_keys</code> (mit deinem Schlüssel) und zeigt, was sich ändern würde. Nichts wird geschrieben, bevor du bestätigst.
          mandos entfernt nur Schlüssel, die es selbst eingetragen hat, nie deine eigenen.
        </p>
        <div className="detail-actions">
          <button className="btn-primary" onClick={check} disabled={lock}>{checking ? "Prüfe alle Server …" : "Server prüfen"}</button>
        </div>

        {plan && (
          <>
            <table className="plan-table">
              <tbody>
                {plan.accounts.map((a) => {
                  const n = (a.add?.length || 0) + (a.adopt?.length || 0) + (a.remove?.length || 0);
                  return (
                    <tr key={a.target + (a.port || "")}>
                      <td><strong>{a.clients.join(", ")}</strong><br /><span className="mono small muted">{a.target}{a.port ? ` -p ${a.port}` : ""}</span></td>
                      <td className="small">
                        {a.status !== "ok" && <span className="pill pill-invalid" title={a.error}>{STATUS_LABEL[a.status] || a.status}</span>}
                        {a.status === "ok" && n === 0 && <span className="pill pill-unchanged">aktuell</span>}
                        {a.add?.map((i) => <div key={"a" + i.fingerprint}><span className="change-add">+ {i.person}</span></div>)}
                        {a.adopt?.map((i) => <div key={"d" + i.fingerprint}><span className="change-adopt">~ {i.person}</span> <span className="muted">(schon da, wird markiert)</span></div>)}
                        {a.remove?.map((i) => <div key={"r" + i.fingerprint}><span className="change-remove">− {i.person}</span></div>)}
                        {a.protected?.map((i) => <div key={"p" + i.fingerprint} className="muted">! {i.person}: dein eigener Schlüssel – bleibt</div>)}
                        {a.status !== "ok" && <div className="muted">{a.error}</div>}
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
            {plan.problems.length > 0 ? (
              <p className="form-hint error">Erst die Probleme oben beheben – vorher ändert mandos nichts auf den Servern (sonst könnte ein kaputter Eintrag jemandem den Zugang nehmen).</p>
            ) : toChange.length === 0 ? (
              <p className="form-hint">Alle erreichbaren Server sind aktuell.</p>
            ) : !confirmApply ? (
              <div className="detail-actions">
                <button className="btn-primary" onClick={() => setConfirmApply(true)} disabled={lock}>Änderungen übernehmen ({toChange.length} Server) …</button>
              </div>
            ) : (
              <div className="change-preview">
                <p className="form-hint">Auf {toChange.length} Server-Zugängen wird <code>authorized_keys</code> geändert (die vorige Fassung bleibt als <code>.mandos-backup</code>). Nach jedem Schreiben prüft mandos, ob du dich noch anmelden kannst, und stellt sonst die alte Datei wieder her.</p>
                <div className="detail-actions">
                  <button className="btn-primary" onClick={apply} disabled={lock}>Bestätigen</button>
                  <button className="btn-cancel" onClick={() => setConfirmApply(false)} disabled={lock}>Abbrechen</button>
                </div>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
