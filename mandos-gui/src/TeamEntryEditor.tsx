import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { TeamEntry } from "./types";

// The admin's form for ONE team entry's access fields — used in "Team-Datei" and on a
// team client's own page. Saving is ONE `mandos team edit` (all fields in one checked
// write, all or nothing): first a dry run shows exactly what changes, only "Bestätigen"
// writes. onSaved runs afterwards (the app then pulls the change into this Mac's list).

export const TEAM_FIELDS: { key: keyof TeamEntry; label: string; placeholder: string }[] = [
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
const draftOf = (e: TeamEntry): Draft =>
  Object.fromEntries(TEAM_FIELDS.map((f) => [f.key, String(e[f.key] || "")]));

interface Props {
  entry: TeamEntry;
  isRunning: boolean;
  log: (s: string) => void;
  onSaved: () => void | Promise<void>;
}

export default function TeamEntryEditor({ entry, isRunning, log, onSaved }: Props) {
  const origKind: "ssh" | "mstudio" = entry.mstudio ? "mstudio" : "ssh";
  const [draft, setDraft] = useState<Draft>(draftOf(entry));
  const [kind, setKind] = useState<"ssh" | "mstudio">(origKind);
  const [noWP, setNoWP] = useState(!entry.wp_root);
  const [preview, setPreview] = useState<Change[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const reset = () => {
    setDraft(draftOf(entry)); setKind(origKind); setNoWP(!entry.wp_root); setPreview(null); setError(null);
  };
  // A freshly loaded entry (other client, or after saving) resets the form.
  useEffect(reset, [JSON.stringify(entry)]);

  // Any edit invalidates a shown preview — the admin confirms exactly what is written.
  const edit = (key: string, v: string) => { setDraft({ ...draft, [key]: v }); setPreview(null); setError(null); };
  const t = (k: string) => (draft[k] || "").trim();
  const o = (k: string) => String(entry[k as keyof TeamEntry] || "").trim();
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
  const valid = t(kind) !== "" && (noWP || t("wp_root").startsWith("/"));
  const dirty = editArgs().length > 0;
  const busy = isRunning || saving;

  const review = async () => {
    if (!dirty) return;
    try {
      setPreview(await invoke<Change[]>("run_json", { args: ["team", "edit", entry.name, ...editArgs(), "--dry-run", "--json"] }));
      setError(null);
    } catch (e: any) {
      setPreview(null);
      setError(String(e));
    }
  };
  const save = async () => {
    if (!preview) return;
    setSaving(true);
    try {
      log(await invoke<string>("run_sync", { args: ["team", "edit", entry.name, ...editArgs()] }));
      await onSaved();
    } catch (e: any) {
      log(String(e));
      setError(String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <>
      <div className="field-grid">
        <div className="field-row">
          <span className="field-label">Server-Art</span>
          <div className="decision">
            <label><input type="radio" checked={kind === "ssh"} onChange={() => { setKind("ssh"); setPreview(null); }} /> Agenturserver (ein Konto für alle)</label>
            <label><input type="radio" checked={kind === "mstudio"} onChange={() => { setKind("mstudio"); setPreview(null); }} /> mittwald mStudio (jeder mit eigenem Login)</label>
          </div>
          {kind !== origKind && (
            <span className="field-hint">Die Server-Art wechselt. Die ID bleibt; alle bekommen das neue Ziel automatisch.
              {kind === "mstudio" && o("port") !== "" && " Der Port fällt weg (mStudio nutzt immer 22)."}
              {kind === "mstudio" && " Nur den Teil nach dem Login eintragen, z. B. a-xxxxxx@ssh.cluster.project.host – jede:r setzt automatisch den eigenen mStudio-Login davor."}</span>
          )}
        </div>
        {TEAM_FIELDS.filter((f) => f.key !== (kind === "ssh" ? "mstudio" : "ssh") && !(kind === "mstudio" && f.key === "port") && !(noWP && f.key === "wp_root")).map((f) => (
          <label className="field-row" key={f.key}>
            <span className="field-label">{f.label}</span>
            <input className="field-input" value={draft[f.key]} placeholder={f.placeholder} spellCheck={false}
              autoCapitalize="off" autoCorrect="off" onChange={(e) => edit(f.key, e.target.value)} />
          </label>
        ))}
      </div>
      <label className="checkbox-row"><input type="checkbox" checked={noWP} onChange={(e) => { setNoWP(e.target.checked); setPreview(null); }} /><span>Keine WordPress-Seite</span></label>
      {error && <p className="form-hint error">{error}</p>}
      {preview === null ? (
        <div className="detail-actions">
          <button className="btn-primary" onClick={review} disabled={busy || !dirty || !valid}>Speichern …</button>
          {dirty && <button className="btn-cancel" onClick={reset} disabled={busy}>Verwerfen</button>}
        </div>
      ) : (
        <div className="change-preview">
          <p className="form-hint">{preview.length === 0 ? "Nichts zu ändern." : "Diese Änderungen werden in die Team-Datei geschrieben und gelten dann für alle:"}</p>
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
            <button className="btn-primary" onClick={save} disabled={busy || preview.length === 0}>{saving ? "Wird gespeichert …" : "Bestätigen"}</button>
            <button className="btn-cancel" onClick={() => setPreview(null)} disabled={busy}>Zurück</button>
          </div>
        </div>
      )}
    </>
  );
}
