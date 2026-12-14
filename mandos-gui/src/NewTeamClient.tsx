import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { NAME_RE, TeamEntry } from "./types";
import { TEAM_FIELDS } from "./TeamEntryEditor";

// NEUER KUNDE (admins only): a client for the whole team — one `mandos team add`. The
// app then pulls it in right away (App.addTeamClient), opens its page, installs the
// admin's own key if asked, and puts the keys of everyone with "alle Kunden" on it.

type Draft = Record<string, string>;
const emptyDraft = (): Draft => Object.fromEntries(TEAM_FIELDS.map((f) => [f.key, ""]));

interface Props {
  isRunning: boolean;
  onAdd: (args: string[], name: string, installKey: boolean) => Promise<void>;
  goLocal: () => void;
}

export default function NewTeamClient({ isRunning, onAdd, goLocal }: Props) {
  const [names, setNames] = useState<string[]>([]);
  const [draft, setDraft] = useState<Draft>(emptyDraft());
  const [name, setName] = useState("");
  const [kind, setKind] = useState<"ssh" | "mstudio">("ssh");
  const [noWP, setNoWP] = useState(false);
  const [installKey, setInstallKey] = useState(true);

  useEffect(() => {
    if (isRunning) return;
    invoke<TeamEntry[]>("run_json", { args: ["team", "list", "--json"] })
      .then((es) => setNames(es.map((e) => e.name)))
      .catch(() => setNames([]));
  }, [isRunning]);

  const t = (k: string) => (draft[k] || "").trim();
  const nameValid = NAME_RE.test(name);
  const nameTaken = names.includes(name);
  const ready = nameValid && !nameTaken && t(kind) !== "" && (noWP || t("wp_root").startsWith("/"));

  const submit = async () => {
    if (!ready || isRunning) return;
    const args = ["team", "add", name, `--${kind}`, t(kind)];
    if (noWP) args.push("--no-wordpress"); else args.push("--wp-root", t("wp_root"));
    if (kind === "ssh" && t("port")) args.push("--port", t("port"));
    if (t("domain")) args.push("--domain", t("domain"));
    if (t("cloud_folder")) args.push("--cloud-folder", t("cloud_folder"));
    const n = name;
    await onAdd(args, n, kind === "ssh" && installKey);
    setName(""); setDraft(emptyDraft()); setNoWP(false); setKind("ssh"); setInstallKey(true);
  };

  return (
    <div className="detail">
      <div className="detail-card">
        <div className="detail-card-title">Kunde fürs Team</div>
        <p className="form-hint">
          Der Kunde landet in der Team-Datei: bei dir sofort, bei allen anderen automatisch, sobald sie mandos öffnen.
          Wer unter „Personen &amp; Schlüssel“ Zugang zu allen Kunden hat, bekommt den Schlüssel auf diesem Server gleich mit eingetragen.
          {" "}Nur einen SSH-Zugang für dich selbst? <button className="link-btn" onClick={goLocal} disabled={isRunning}>Neuer Zugang (nur für dich)</button>
        </p>
        <div className="field-grid">
          <label className="field-row">
            <span className="field-label">Name<em className="req">*</em></span>
            <input className="field-input" value={name} onChange={(e) => setName(e.target.value)} spellCheck={false}
              autoCapitalize="off" autoCorrect="off" autoFocus placeholder="z. B. acme" />
            {name.length > 0 && !nameValid
              ? <span className="field-hint error">Nur Kleinbuchstaben, Ziffern und Bindestriche (nicht am Anfang/Ende).</span>
              : nameValid && nameTaken
              ? <span className="field-hint error">„{name}“ gibt es in der Team-Datei schon.</span>
              : <span className="field-hint">Kurzer, eindeutiger Name. Jede:r kann ihn bei sich später umbenennen.</span>}
          </label>
          <div className="field-row">
            <span className="field-label">Server-Art</span>
            <div className="decision">
              <label><input type="radio" checked={kind === "ssh"} onChange={() => setKind("ssh")} /> Agenturserver (ein Konto für alle)</label>
              <label><input type="radio" checked={kind === "mstudio"} onChange={() => setKind("mstudio")} /> mittwald mStudio (jeder mit eigenem Login)</label>
            </div>
            {kind === "mstudio" && <span className="field-hint">Nur den Teil nach dem Login eintragen, z. B. a-xxxxxx@ssh.cluster.project.host – jede:r setzt automatisch den eigenen mStudio-Login davor.</span>}
          </div>
          {TEAM_FIELDS.filter((f) => f.key !== (kind === "ssh" ? "mstudio" : "ssh") && !(kind === "mstudio" && f.key === "port") && !(noWP && f.key === "wp_root")).map((f) => (
            <label className="field-row" key={f.key}>
              <span className="field-label">{f.label}{(f.key === kind || f.key === "wp_root") && <em className="req">*</em>}</span>
              <input className="field-input" value={draft[f.key]} placeholder={f.placeholder} spellCheck={false}
                autoCapitalize="off" autoCorrect="off" onChange={(e) => setDraft({ ...draft, [f.key]: e.target.value })} />
            </label>
          ))}
        </div>
        <label className="checkbox-row"><input type="checkbox" checked={noWP} onChange={(e) => setNoWP(e.target.checked)} /><span>Keine WordPress-Seite</span></label>
        {kind === "ssh" && (
          <label className="checkbox-row">
            <input type="checkbox" checked={installKey} onChange={(e) => setInstallKey(e.target.checked)} />
            <span>Meinen SSH-Schlüssel gleich dort installieren (fragt ggf. einmal nach dem Server-Passwort)</span>
          </label>
        )}
        <div className="detail-actions">
          <button className="btn-primary" onClick={submit} disabled={!ready || isRunning}>Kunde anlegen</button>
        </div>
      </div>
    </div>
  );
}
