import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { Outcome } from "./ResultBar";
import { runningOutcome, syncErrorOutcome } from "./outcomes";
import { TeamEntry } from "./types";

// The admin's form for ONE team entry's access fields — used in "Team-Datei" and on a
// team client's own page. "Speichern" is ONE `mandos team edit --json` (all fields in
// one checked write, all or nothing — it refuses if the file changed meanwhile); the
// result card lists what changed. No preview/confirm step: the form itself shows the new
// values, a second approval only got in the way. onSaved runs afterwards (the app then
// pulls the change into this Mac's list). On a client's own page the admin's LOCAL name
// sits in the same form (`localName`) and is renamed after the team write — the team
// file never learns it.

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
  // The result bar (App): saving reports its outcome there, like every action.
  report: (o: Outcome) => void;
  onSaved: () => void | Promise<void>;
  localName?: {
    from: string;
    to: string;
    ok: boolean;
    rename: () => Promise<void>;
    reset: () => void;
  };
}

export default function TeamEntryEditor({ entry, isRunning, log, report, onSaved, localName }: Props) {
  const origKind: "ssh" | "mstudio" = entry.mstudio ? "mstudio" : "ssh";
  const [draft, setDraft] = useState<Draft>(draftOf(entry));
  const [kind, setKind] = useState<"ssh" | "mstudio">(origKind);
  const [noWP, setNoWP] = useState(!entry.wp_root);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const reset = () => {
    setDraft(draftOf(entry)); setKind(origKind); setNoWP(!entry.wp_root); setError(null);
  };
  // A freshly loaded entry (other client, or after saving) resets the form.
  useEffect(reset, [JSON.stringify(entry)]);

  const edit = (key: string, v: string) => { setDraft({ ...draft, [key]: v }); setError(null); };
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
  const valid = t(kind) !== "" && (noWP || t("wp_root").startsWith("/")) && (localName?.ok ?? true);
  const teamDirty = editArgs().length > 0;
  const nameDirty = !!localName && localName.to !== localName.from;
  const dirty = teamDirty || nameDirty;
  const busy = isRunning || saving;

  const save = async () => {
    if (!dirty || !valid) return;
    setSaving(true);
    setError(null);
    const context = `Team-Datei · ${entry.name}`;
    report(runningOutcome(context, "Änderungen werden gespeichert …"));
    try {
      let changed: Change[] = [];
      if (teamDirty) {
        const args = ["team", "edit", entry.name, ...editArgs(), "--json"];
        changed = await invoke<Change[]>("run_json", { args });
        log(`$ mandos ${args.join(" ")}\n${changed.map((c) => `  ${c.Key}: ${c.From || "—"} → ${c.To || "—"}`).join("\n") || "  (keine Änderung)"}\n`);
      }
      if (nameDirty) await localName!.rename();
      await onSaved();
      const rows = [
        ...(nameDirty ? [`Name: ${localName!.from} → ${localName!.to} (nur bei dir)`] : []),
        ...changed.map((c) => c.Key === "access_dropped"
          ? `Aus dem Schlüssel-Zugang von ${c.From} entfernt (mStudio läuft über das eigene mStudio-Profil)`
          : `${FIELD_LABEL[c.Key] || c.Key}: ${c.From || "—"} → ${c.To || "entfernt"}`),
      ];
      const scope = changed.length > 0
        ? (nameDirty ? "Die Zugangsdaten gelten für alle im Team, der neue Name nur bei dir." : "Das gilt für alle im Team – bei den anderen kommt es automatisch an.")
        : nameDirty ? "Der neue Name gilt nur bei dir." : "In der Team-Datei stand schon alles so.";
      report({ status: "ok", context, title: "Die Änderungen sind gespeichert",
        text: rows.length > 0 ? `${rows.join(" · ")}. ${scope}` : scope });
    } catch (e: any) {
      log(String(e) + "\n");
      setError(String(e));
      report(syncErrorOutcome(context, "Die Änderungen wurden nicht gespeichert", e));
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
            <label><input type="radio" checked={kind === "ssh"} onChange={() => setKind("ssh")} /> Agenturserver (ein Konto für alle)</label>
            <label><input type="radio" checked={kind === "mstudio"} onChange={() => setKind("mstudio")} /> mittwald mStudio (jeder mit eigenem Login)</label>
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
      <label className="checkbox-row"><input type="checkbox" checked={noWP} onChange={(e) => setNoWP(e.target.checked)} /><span>Keine WordPress-Seite</span></label>
      {error && <p className="form-hint error">{error}</p>}
      <div className="detail-actions">
        <button className="btn-primary" onClick={save} disabled={busy || !dirty || !valid}>{saving ? "Wird gespeichert …" : "Speichern"}</button>
        {dirty && <button className="btn-cancel" onClick={() => { reset(); localName?.reset(); }} disabled={busy}>Verwerfen</button>}
      </div>
    </>
  );
}
