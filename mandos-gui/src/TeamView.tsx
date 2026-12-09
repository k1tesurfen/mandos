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

const FIELD_LABEL: Record<string, string> = {
  ssh: "SSH-Ziel", mstudio: "mStudio-Ziel", port: "Port", wp_root: "WordPress-Verzeichnis",
  domain: "Live-Domain", cloud_folder: "Cloud-Projektordner",
};

// One line of `mandos team edit --json` (Go struct, so capitalised keys).
interface Change { Key: string; From: string; To: string; }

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
  const [origKind, setOrigKind] = useState<"ssh" | "mstudio">("ssh");
  const [preview, setPreview] = useState<Change[] | null>(null); // dry-run result, awaiting confirm
  const [editError, setEditError] = useState<string | null>(null);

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
    const k = e.mstudio ? "mstudio" : "ssh";
    setSel(e.name); setDraft(d); setOrig(d); setRename(e.name); setConfirm("");
    setKind(k); setOrigKind(k); setNoWP(!e.wp_root); setPreview(null); setEditError(null);
  };
  // Any edit invalidates a shown preview — the user confirms exactly what is written.
  const editDraft = (key: string, v: string) => { setDraft({ ...draft, [key]: v }); setPreview(null); setEditError(null); };
  const current = entries.find((e) => e.name === sel);
  const missingIDs = entries.filter((e) => !e.id).length;
  const localOnly = clients.filter((c) => c.origin !== "team");

  // Saving a team entry = ONE `mandos team edit` (all fields in one checked write, all
  // or nothing). First a dry run shows exactly what changes; only "Bestätigen" writes.
  const t = (k: string) => (draft[k] || "").trim();
  const o = (k: string) => (orig[k] || "").trim();
  const editArgs = (): string[] => {
    const a: string[] = [];
    if (kind !== origKind || t(kind) !== o(kind)) a.push(`--${kind}`, t(kind));
    if (kind === "ssh" && t("port") !== o("port")) a.push("--port", t("port"));
    if (noWP) { if (o("wp_root") !== "") a.push("--no-wordpress"); }
    else if (t("wp_root") !== o("wp_root")) a.push("--wp-root", t("wp_root"));
    if (t("domain") !== o("domain")) a.push("--domain", t("domain"));
    if (t("cloud_folder") !== o("cloud_folder")) a.push("--cloud-folder", t("cloud_folder"));
    return a;
  };
  const editValid = t(kind) !== "" && (noWP || t("wp_root").startsWith("/"));
  const editDirty = editArgs().length > 0;

  const review = async () => {
    if (!sel || !editDirty) return;
    try {
      setPreview(await invoke<Change[]>("run_json", { args: ["team", "edit", sel, ...editArgs(), "--dry-run", "--json"] }));
      setEditError(null);
    } catch (e: any) {
      setPreview(null);
      setEditError(String(e));
    }
  };
  const save = async () => {
    if (!sel || !preview) return;
    try {
      log(await invoke<string>("run_sync", { args: ["team", "edit", sel, ...editArgs()] }));
    } catch (e: any) {
      log(String(e));
      setEditError(String(e));
      return;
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
          <button className="btn-primary" onClick={() => { setSel("+new"); setDraft(emptyDraft()); setNewName(""); setNoWP(false); setKind("ssh"); }} disabled={isRunning}>Neuer Team-Kunde</button>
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
            <div className="field-row">
              <span className="field-label">Server-Art</span>
              <div className="decision">
                <label><input type="radio" checked={kind === "ssh"} onChange={() => { setKind("ssh"); setPreview(null); }} /> Agenturserver (ein Konto für alle)</label>
                <label><input type="radio" checked={kind === "mstudio"} onChange={() => { setKind("mstudio"); setPreview(null); }} /> mittwald mStudio (jeder mit eigenem Login)</label>
              </div>
              {kind !== origKind && (
                <span className="field-hint">Die Server-Art wechselt. Die ID bleibt; Kolleg:innen bekommen das neue Ziel beim nächsten Import.
                  {kind === "mstudio" && o("port") !== "" && " Der Port fällt weg (mStudio nutzt immer 22)."}</span>
              )}
            </div>
            {TEAM_FIELDS.filter((f) => f.key !== (kind === "ssh" ? "mstudio" : "ssh") && !(kind === "mstudio" && f.key === "port") && !(noWP && f.key === "wp_root")).map((f) => (
              <label className="field-row" key={f.key}>
                <span className="field-label">{f.label}</span>
                <input className="field-input" value={draft[f.key]} placeholder={f.placeholder} spellCheck={false}
                  onChange={(e) => editDraft(f.key, e.target.value)} />
              </label>
            ))}
          </div>
          <label className="checkbox-row"><input type="checkbox" checked={noWP} onChange={(e) => { setNoWP(e.target.checked); setPreview(null); }} /><span>Keine WordPress-Seite</span></label>
          {editError && <p className="form-hint error">{editError}</p>}
          {preview === null ? (
            <div className="detail-actions">
              <button className="btn-primary" onClick={review} disabled={isRunning || !editDirty || !editValid}>Speichern …</button>
              {editDirty && <button className="btn-cancel" onClick={() => current && pick(current)} disabled={isRunning}>Verwerfen</button>}
            </div>
          ) : (
            <div className="change-preview">
              <p className="form-hint">{preview.length === 0 ? "Nichts zu ändern." : "Diese Änderungen werden in die Team-Datei geschrieben (alle zusammen oder keine):"}</p>
              {preview.length > 0 && (
                <table className="plan-table">
                  <tbody>
                    {preview.map((c) => (
                      <tr key={c.Key}>
                        <td>{FIELD_LABEL[c.Key] || c.Key}</td>
                        <td className="mono small">{c.From || "—"}</td>
                        <td>→</td>
                        <td className="mono small">{c.To || <em className="muted">entfernt</em>}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
              <div className="detail-actions">
                <button className="btn-primary" onClick={save} disabled={isRunning || preview.length === 0}>Bestätigen</button>
                <button className="btn-cancel" onClick={() => setPreview(null)} disabled={isRunning}>Zurück</button>
              </div>
            </div>
          )}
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
