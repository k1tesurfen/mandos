import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { ClientSummary, NAME_RE, RunStream, TeamEntry } from "./types";

// TEAM (admins only — `admin: true` in the local settings): the team file colleagues
// import from. Every change goes through `mandos team …`, which refuses to write if
// the file changed meanwhile (Drive has no locking).

const TEAM_FIELDS: { key: keyof TeamEntry; label: string; placeholder: string }[] = [
  { key: "ssh", label: "SSH-Ziel (Agenturserver)", placeholder: "konto@server.de" },
  { key: "mstudio", label: "mStudio-Ziel (ohne Login)", placeholder: "a-xxxxxx@ssh.cluster.project.host" },
  { key: "port", label: "Port (nur wenn ≠ 22)", placeholder: "" },
  { key: "wp_root", label: "WordPress-Verzeichnis", placeholder: "/html/wordpress" },
  { key: "domain", label: "Live-Domain", placeholder: "beispiel.de" },
  { key: "cloud_folder", label: "Cloud-Projektordner", placeholder: "beispiel.de" },
];

type Draft = Record<string, string>;
const emptyDraft = (): Draft => Object.fromEntries(TEAM_FIELDS.map((f) => [f.key, ""]));

interface Props {
  runStream: RunStream;
  isRunning: boolean;
  clients: ClientSummary[];
  log: (s: string) => void;
}

export default function TeamView({ runStream, isRunning, clients, log }: Props) {
  const [entries, setEntries] = useState<TeamEntry[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [sel, setSel] = useState<string | null>(null); // team name, or "+new"
  const [draft, setDraft] = useState<Draft>(emptyDraft());
  const [orig, setOrig] = useState<Draft>(emptyDraft());
  const [newName, setNewName] = useState("");
  const [kind, setKind] = useState<"ssh" | "mstudio">("ssh");
  const [noWP, setNoWP] = useState(false);
  const [rename, setRename] = useState("");
  const [confirm, setConfirm] = useState("");
  const [publish, setPublish] = useState("");

  const load = async () => {
    try {
      setEntries(await invoke<TeamEntry[]>("run_json", { args: ["team", "list", "--json"] }));
      setError(null);
    } catch (e: any) {
      setError(String(e));
    }
  };
  useEffect(() => { if (!isRunning) load(); }, [isRunning]);

  const pick = (e: TeamEntry) => {
    const d = emptyDraft();
    for (const f of TEAM_FIELDS) d[f.key] = String(e[f.key] || "");
    setSel(e.name); setDraft(d); setOrig(d); setRename(e.name); setConfirm("");
  };
  const current = entries.find((e) => e.name === sel);
  const missingIDs = entries.filter((e) => !e.id).length;
  const localOnly = clients.filter((c) => c.origin !== "team");

  // Edits as one set/unset per changed field (each is its own safe write), run one after
  // another; the first refusal stops the rest.
  const save = async () => {
    if (!sel) return;
    for (const f of TEAM_FIELDS) {
      const v = (draft[f.key] || "").trim();
      if (v === (orig[f.key] || "").trim()) continue;
      try {
        log(await invoke<string>("run_sync", { args: v === "" ? ["team", "unset", sel, f.key] : ["team", "set", sel, f.key, v] }));
      } catch (e: any) {
        log(String(e));
        break;
      }
    }
    await load();
    const e = (await invoke<TeamEntry[]>("run_json", { args: ["team", "list", "--json"] })).find((x) => x.name === sel);
    if (e) pick(e);
  };

  const addReady = NAME_RE.test(newName) && !entries.some((e) => e.name === newName) &&
    (draft[kind] || "").trim() !== "" && (noWP || (draft.wp_root || "").startsWith("/"));
  const add = async () => {
    const args = ["team", "add", newName, `--${kind}`, draft[kind].trim()];
    if (noWP) args.push("--no-wordpress"); else args.push("--wp-root", draft.wp_root.trim());
    if (kind === "ssh" && draft.port.trim()) args.push("--port", draft.port.trim());
    if (draft.domain.trim()) args.push("--domain", draft.domain.trim());
    if (draft.cloud_folder.trim()) args.push("--cloud-folder", draft.cloud_folder.trim());
    await runStream(args);
    setSel(null); setNewName("");
  };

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
                <td>{e.problem ? <span className="pill pill-invalid" title={e.problem}>Problem</span> : e.local_name ? <span className="pill pill-unchanged">bei dir</span> : <span className="pill pill-create">nicht bei dir</span>}</td>
              </tr>
            ))}
          </tbody>
        </table>
        <div className="detail-actions">
          <button className="btn-primary" onClick={() => { setSel("+new"); setDraft(emptyDraft()); setNewName(""); setNoWP(false); }} disabled={isRunning}>Neuer Team-Kunde</button>
        </div>
      </div>

      {sel === "+new" && (
        <div className="detail-card">
          <div className="detail-card-title">Neuer Team-Kunde</div>
          <div className="field-grid">
            <label className="field-row">
              <span className="field-label">Name<em className="req">*</em></span>
              <input className="field-input" value={newName} onChange={(e) => setNewName(e.target.value)} spellCheck={false} placeholder="z. B. acme" />
            </label>
            <div className="field-row">
              <span className="field-label">Server-Art</span>
              <div className="decision">
                <label><input type="radio" checked={kind === "ssh"} onChange={() => setKind("ssh")} /> Agenturserver (ein Konto für alle)</label>
                <label><input type="radio" checked={kind === "mstudio"} onChange={() => setKind("mstudio")} /> mittwald mStudio (jeder mit eigenem Login)</label>
              </div>
            </div>
            {TEAM_FIELDS.filter((f) => f.key !== (kind === "ssh" ? "mstudio" : "ssh") && !(kind === "mstudio" && f.key === "port") && !(noWP && f.key === "wp_root")).map((f) => (
              <label className="field-row" key={f.key}>
                <span className="field-label">{f.label}</span>
                <input className="field-input" value={draft[f.key]} placeholder={f.placeholder} spellCheck={false}
                  onChange={(e) => setDraft({ ...draft, [f.key]: e.target.value })} />
              </label>
            ))}
          </div>
          <label className="checkbox-row"><input type="checkbox" checked={noWP} onChange={(e) => setNoWP(e.target.checked)} /><span>Keine WordPress-Seite</span></label>
          <div className="detail-actions">
            <button className="btn-primary" onClick={add} disabled={!addReady || isRunning}>Zum Team hinzufügen</button>
            <button className="btn-cancel" onClick={() => setSel(null)}>Abbrechen</button>
          </div>
        </div>
      )}

      {current && (
        <div className="detail-card">
          <div className="detail-card-title">Team-Eintrag: {current.name}</div>
          {current.problem && <p className="form-hint error">{current.problem}</p>}
          <p className="form-hint mono small">ID {current.id || "—"}</p>
          <div className="field-grid">
            {TEAM_FIELDS.map((f) => (
              <label className="field-row" key={f.key}>
                <span className="field-label">{f.label}</span>
                <input className="field-input" value={draft[f.key]} placeholder={f.placeholder} spellCheck={false}
                  onChange={(e) => setDraft({ ...draft, [f.key]: e.target.value })} />
              </label>
            ))}
          </div>
          <div className="detail-actions">
            <button className="btn-primary" onClick={save} disabled={isRunning || TEAM_FIELDS.every((f) => (draft[f.key] || "").trim() === (orig[f.key] || "").trim())}>Speichern</button>
          </div>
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
