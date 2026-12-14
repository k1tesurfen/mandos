import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { ClientSummary, ImportRow, NAME_RE, RunStream, TeamEntry } from "./types";
import TeamEntryEditor from "./TeamEntryEditor";
import { Outcome } from "./ResultBar";

// TEAM (admins only — `admin: true` in the local settings): the team file colleagues
// import from. Every change goes through `mandos team …`, which refuses to write if
// the file changed meanwhile (Drive has no locking).


interface Props {
  runStream: RunStream;
  isRunning: boolean;
  clients: ClientSummary[];
  log: (s: string) => void;
  report: (o: Outcome) => void;
  onChanged: () => void | Promise<void>; // a team edit was written: the app pulls it in
  onNew: () => void; // "Neuer Kunde" (its own page)
}

export default function TeamView({ runStream, isRunning, clients, log, report, onChanged, onNew }: Props) {
  const [entries, setEntries] = useState<TeamEntry[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [sel, setSel] = useState<string | null>(null); // team name
  const [rename, setRename] = useState("");
  const [confirm, setConfirm] = useState("");
  const [publish, setPublish] = useState("");

  // Per team id: this Mac's import plan action — so the list can flag the entries that
  // did NOT arrive here (removed by you, name clash, no mStudio login). Normal = no pill.
  const [planById, setPlanById] = useState<Record<string, ImportRow>>({});
  const load = async () => {
    try {
      setEntries(await invoke<TeamEntry[]>("run_json", { args: ["team", "list", "--json"] }));
      setError(null);
    } catch (e: any) {
      setError(String(e));
    }
    try {
      const plan = await invoke<ImportRow[]>("run_json", { args: ["client", "import", "--dry-run", "--json"] });
      setPlanById(Object.fromEntries(plan.filter((r) => r.id).map((r) => [r.id as string, r])));
    } catch {
      setPlanById({});
    }
  };
  useEffect(() => { if (!isRunning) load(); }, [isRunning]);

  // Only exceptions get a pill: normally every team client is on this Mac (the app
  // syncs by itself), so "bei dir" on every row said nothing.
  const status = (e: TeamEntry) => {
    if (e.problem) return <span className="pill pill-invalid" title={e.problem}>Fehler im Eintrag</span>;
    switch (e.id ? planById[e.id]?.action : undefined) {
      case "ignored": return <span className="pill pill-gone" title="Du hast diesen Kunden bei dir entfernt. „Vom Team importieren“ kann ihn zurückholen.">von dir entfernt</span>;
      case "clash": return <span className="pill pill-clash" title="Bei dir gibt es schon einen anderen Kunden mit diesem Namen – entscheide in „Vom Team importieren“.">Namenskonflikt</span>;
      case "need-mstudio": return <span className="pill pill-need-mstudio" title="mStudio-Kunde: trag deinen mStudio-Login in der Konfiguration ein.">mStudio-Login fehlt</span>;
      case "create": return <span className="pill pill-create" title="Kommt mit dem nächsten automatischen Abgleich.">noch nicht bei dir</span>;
    }
    return null;
  };
  const pick = (e: TeamEntry) => { setSel(e.name); setRename(e.name); setConfirm(""); };
  const saved = async () => { await load(); await onChanged(); };
  const current = entries.find((e) => e.name === sel);
  const missingIDs = entries.filter((e) => !e.id).length;
  const localOnly = clients.filter((c) => c.origin !== "team");

  return (
    <div className="detail">
      {error && <div className="detail-card"><p className="form-hint error">{error}</p></div>}
      {missingIDs > 0 && (
        <div className="detail-card warn-card">
          <div className="detail-card-title">{missingIDs} Einträge ohne ID</div>
          <p className="form-hint">Ohne ID kann niemand diese Kunden importieren. Einmalig vergeben – Kommentare in der Datei bleiben erhalten.</p>
          <div className="detail-actions"><button className="btn-primary" onClick={() => runStream(["team", "assign-ids"])} disabled={isRunning}>IDs vergeben</button></div>
        </div>
      )}

      <div className="detail-card">
        <div className="detail-card-title">Team-Kunden ({entries.length})</div>
        <table className="plan-table selectable">
          <tbody>
            {entries.map((e) => (
              <tr key={e.name} className={sel === e.name ? "selected" : ""} onClick={() => pick(e)}>
                <td><strong>{e.name}</strong>{e.local_name && e.local_name !== e.name && <span className="muted"> (bei dir: {e.local_name})</span>}</td>
                <td className="mono small">{e.mstudio ? `mStudio: ${e.mstudio}` : e.ssh}</td>
                <td>{status(e)}</td>
              </tr>
            ))}
          </tbody>
        </table>
        <div className="detail-actions">
          <button className="btn-primary" onClick={onNew} disabled={isRunning}>Neuer Kunde</button>
        </div>
      </div>

      {current && (
        <div className="detail-card">
          <div className="detail-card-title">Team-Eintrag: {current.name}</div>
          {current.problem && <p className="form-hint error">{current.problem}</p>}
          <p className="form-hint mono small">ID {current.id || "—"}</p>
          <TeamEntryEditor entry={current} isRunning={isRunning} log={log} report={report} onSaved={saved} />
          <div className="field-grid">
            <label className="field-row">
              <span className="field-label">Team-Name ändern (die ID bleibt)</span>
              <input className="field-input" value={rename} onChange={(e) => setRename(e.target.value)} spellCheck={false} />
            </label>
          </div>
          <div className="detail-actions">
            <button className="btn-cancel" onClick={async () => { await runStream(["team", "rename", current.name, rename]); setSel(rename); }}
              disabled={isRunning || rename === current.name || !NAME_RE.test(rename)}>Umbenennen</button>
          </div>
          <div className="field-grid">
            <label className="field-row">
              <span className="field-label">Aus dem Team entfernen – zum Bestätigen „{current.name}“ eingeben</span>
              <input className="field-input" value={confirm} onChange={(e) => setConfirm(e.target.value)} spellCheck={false} />
              <span className="field-hint">Kolleg:innen werden beim nächsten Import gefragt, ob sie ihre Kopie entfernen. Drive-Ordner bleiben unberührt.</span>
            </label>
          </div>
          <div className="detail-actions">
            <button className="btn-danger" onClick={async () => { await runStream(["team", "remove", current.name]); setSel(null); }}
              disabled={isRunning || confirm !== current.name}>Aus dem Team entfernen</button>
          </div>
        </div>
      )}

      {localOnly.length > 0 && (
        <div className="detail-card">
          <div className="detail-card-title">Eigenen Kunden im Team veröffentlichen</div>
          <p className="form-hint">Übernimmt einen deiner lokalen Kunden mit seiner ID ins Team (bei mStudio ohne deinen Login) und verknüpft ihn.</p>
          <div className="detail-actions">
            <select className="field-input inline" value={publish} onChange={(e) => setPublish(e.target.value)}>
              <option value="">Kunde wählen …</option>
              {localOnly.map((c) => <option key={c.name} value={c.name}>{c.name}</option>)}
            </select>
            <button className="btn-primary" onClick={() => runStream(["team", "add", "--from-local", publish])} disabled={isRunning || !publish}>Veröffentlichen</button>
          </div>
        </div>
      )}
    </div>
  );
}
