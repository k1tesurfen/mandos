import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { FolderSuggest, ScanResult } from "./types";

// A new team client's page while mandos fills in the rest (`mandos server scan`): the
// four checks, what was entered automatically, and a question card for whatever is
// ambiguous (several sites, no domain) and ALWAYS for the Drive folder. Every answer is one
// `team edit` (App.applyCompletion) — for everyone.

export type StepKey = "reach" | "login" | "wordpress" | "cloud";
export type StepState = "wait" | "run" | "ok" | "warn" | "err";
export interface Step { state: StepState; text: string }

export interface Completion {
  client: string;     // the local name (the page it belongs to)
  teamName: string;   // the team file's name (what `team edit` takes)
  scanTarget: string | null;
  port: string;       // the port written at creation ("" = 22)
  phase: "scanning" | "review";
  steps: Record<StepKey, Step>;
  scan?: ScanResult;
  auto: string[];     // what was entered automatically (for the note)
  fresh: string[];    // field keys mandos filled in
  ask: "wp" | "domain" | "folder" | null; // the open question
  what?: string;          // "Neuer Server" | "Neuer Kunde" (the result card's context)
  sharedFolder?: string;  // another server of a customer: the customer's Drive folder, not up for question
  folders?: FolderSuggest; // Drive folders that may fit — suggestions only, a person always picks
  folderSet?: boolean;     // the folder question is answered
}

export const STEP_LABELS: Record<StepKey, string> = {
  reach: "Server erreichbar",
  login: "Anmeldung mit deinem Schlüssel",
  wordpress: "WordPress-Seiten",
  cloud: "Projektordner in Google Drive",
};

export const freshSteps = (): Record<StepKey, Step> => ({
  reach: { state: "run", text: "" }, login: { state: "wait", text: "" },
  wordpress: { state: "wait", text: "" }, cloud: { state: "wait", text: "" },
});

const p = (port: string) => port || "22";

// The checklist after the scan, in words.
export function judgeSteps(s: ScanResult, explicitPort: boolean): Omit<Record<StepKey, Step>, "cloud"> {
  const st = freshSteps();
  if (s.reach !== "ok") {
    st.reach = { state: "err", text: explicitPort
      ? `Auf Port ${p(s.port)} antwortet kein SSH-Server. Stimmen Server und Port?`
      : "Weder Port 22 noch 2222 oder 222 antworten. Stimmt der Servername?" };
    st.login = { state: "wait", text: "übersprungen" };
    st.wordpress = { state: "wait", text: "übersprungen" };
    return st;
  }
  st.reach = { state: "ok", text: s.port && !explicitPort ? `Port 22 ist zu, Port ${s.port} antwortet – eingetragen.` : `Port ${p(s.port)}` };
  const login: Record<ScanResult["login"], Step> = {
    ok: { state: "ok", text: "klappt" },
    installed: { state: "ok", text: "Dein Schlüssel ist jetzt eingetragen – ab jetzt ohne Passwort." },
    mstudio: { state: "warn", text: "Dein Schlüssel fehlt in deinem mStudio-Profil, deshalb kann mandos nicht suchen." },
    missing: { state: "warn", text: "Dein Schlüssel ist dort nicht eingetragen." },
    timeout: { state: "warn", text: "Niemand hat das Server-Passwort eingegeben." },
    failed: { state: "err", text: `Anmeldung fehlgeschlagen${s.login_error ? `: ${s.login_error}` : ""}` },
    skipped: { state: "wait", text: "" },
  };
  st.login = login[s.login];
  if (!s.searched) {
    st.wordpress = { state: "wait", text: "übersprungen – ohne Anmeldung kann mandos nicht suchen" };
    return st;
  }
  const copies = s.wordpress.filter((w) => w.copy).length;
  const real = s.wordpress.length - copies;
  st.wordpress = s.wordpress_error && s.wordpress.length === 0
    ? { state: "warn", text: `Suche fehlgeschlagen: ${s.wordpress_error}` }
    : s.wordpress.length === 0 ? { state: "warn", text: "Keine WordPress-Installation gefunden." }
    : s.pick >= 0 ? { state: "ok", text: `1 Seite: ${s.wordpress[s.pick].domain || s.wordpress[s.pick].root}${copies ? ` (${copies === 1 ? "eine Kopie" : `${copies} Kopien`} ignoriert)` : ""}` }
    : { state: "warn", text: real === 0 ? "Nur Kopien gefunden – bitte wählen." : `${real} Seiten gefunden – bitte wählen.` };
  return st;
}

export function folderStep(f?: FolderSuggest): Step {
  if (f && !f.base) return { state: "warn", text: "Kein Google-Drive-Ordner eingestellt (Einstellungen) – bitte Namen eintragen." };
  if (f && !f.mounted) return { state: "warn", text: "Google Drive ist nicht eingehängt – bitte Namen eintragen." };
  return { state: "warn", text: "bitte wählen" };
}

// The folders to choose from: those that resemble the domain first in the question.
export async function suggestFolders(domain: string): Promise<FolderSuggest | undefined> {
  try { return await invoke<FolderSuggest>("run_json", { args: ["cloud", "folders", ...(domain ? ["--match", domain] : []), "--json"] }); }
  catch { return undefined; }
}

const ICON: Record<StepState, string> = { wait: "", run: "", ok: "✓", warn: "!", err: "✕" };

interface Props {
  c: Completion;
  isRunning: boolean;
  onApply: (set: Record<string, string>, patch: Partial<Completion>, said: string) => Promise<void>;
  onRescan: () => void;
  onDismiss: () => void;
  onEdit: () => void;
}

export default function ClientCompletion({ c, isRunning, onApply, onRescan, onDismiss, onEdit }: Props) {
  const s = c.scan;
  const [wp, setWp] = useState<string>(""); // index | "none" | "manual"
  const [path, setPath] = useState("");
  const [domain, setDomain] = useState("");
  const busy = isRunning || c.phase === "scanning";

  // What is asked next: the Drive folder, unless it's the customer's or already chosen.
  const next: Completion["ask"] = c.sharedFolder || c.folderSet ? null : "folder";
  const later = () => onApply({}, { ask: c.ask === "folder" ? null : next }, "");
  const withDomain = async (set: Record<string, string>, dom: string, said: string, base = c.steps) => {
    if (!next) { await onApply(set, { ask: null, steps: base }, said); return; }
    const f = await suggestFolders(dom);
    await onApply(set, { folders: f, ask: next, steps: { ...base, cloud: folderStep(f) } }, said);
  };

  const applyWP = async () => {
    if (!s) return;
    if (wp === "none") { await onApply({}, { ask: next }, "Keine WordPress-Seite – so bleibt es."); return; }
    if (wp === "manual") {
      const root = path.trim().replace(/\/+$/, "") || "/";
      const dom = domain.trim().replace(/^https?:\/\//, "").replace(/^www\./, "").replace(/\/.*$/, "").toLowerCase();
      const set: Record<string, string> = { wp_root: root };
      if (dom) set.domain = dom;
      await withDomain(set, dom, `WordPress-Verzeichnis ${root} eingetragen`);
      return;
    }
    const w = s.wordpress[+wp];
    const dom = w.domain || domain.trim().toLowerCase();
    const set: Record<string, string> = { wp_root: w.root };
    if (dom) set.domain = dom;
    const st = { ...c.steps, wordpress: { state: "ok" as const, text: `gewählt: ${dom || w.root}` } };
    if (!dom) { await onApply(set, { ask: "domain", steps: st }, `WordPress-Verzeichnis ${w.root} eingetragen`); return; }
    await withDomain(set, dom, `${w.root} · ${dom} eingetragen`, st);
  };
  const applyDomain = async () => {
    const dom = domain.trim().replace(/^https?:\/\//, "").replace(/^www\./, "").replace(/\/.*$/, "").toLowerCase();
    if (!dom) return;
    await withDomain({ domain: dom }, dom, `Live-Domain ${dom} eingetragen`);
  };
  const applyFolder = (name: string) =>
    onApply({ cloud_folder: name }, { ask: null, folderSet: true, steps: { ...c.steps, cloud: { state: "ok", text: `„${name}“ eingetragen.` } } }, `Drive-Ordner „${name}“ eingetragen`);

  const domainOk = /^[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$/i.test(domain.trim().replace(/^https?:\/\//, "").replace(/^www\./, "").replace(/\/.*$/, ""));
  const failed = s && (s.reach !== "ok" || !s.searched);

  return (
    <div className={`detail-card completion ${failed ? "warn-card" : ""}`}>
      <div className="card-head">
        <div className="detail-card-title">
          {c.phase === "scanning" ? "mandos untersucht den Server …" : failed ? "Den Rest konnte mandos nicht selbst herausfinden" : c.ask ? "Fast fertig: eine Frage" : "Zugangsdaten ergänzt"}
        </div>
        {c.phase === "review" && <button className="btn-ghost" onClick={onDismiss} disabled={isRunning}>Ausblenden</button>}
      </div>

      <div className="scan-checks">
        {(Object.keys(STEP_LABELS) as StepKey[]).map((k) => (
          <div key={k} className={`scan-check ${c.steps[k].state}`}>
            <span className="scan-ic">{ICON[c.steps[k].state]}</span>
            <div>{STEP_LABELS[k]}{c.steps[k].text && <small>{c.steps[k].text}</small>}</div>
          </div>
        ))}
      </div>

      {c.phase === "review" && c.auto.length > 0 && (
        <p className="scan-note ok">Automatisch eingetragen, für alle: {c.auto.join(" · ")}
          {s && s.wordpress.length > 1 && c.ask !== "wp" && <> · <button className="link-btn" onClick={() => onApply({}, { ask: "wp" }, "")} disabled={busy}>andere Seite wählen</button></>}
        </p>
      )}

      {c.phase === "review" && failed && (
        <>
          <p className="form-hint">
            {s!.reach !== "ok"
              ? "Der Kunde ist trotzdem angelegt – nur ohne WordPress-Verzeichnis und Domain. Stimmt der Zugang, probier es noch einmal; sonst korrigier ihn unter „Bearbeiten“."
              : s!.login === "mstudio"
              ? "Trag deinen Schlüssel in deinem mStudio-Profil ein und probier es dann noch einmal – oder füll die Felder unter „Bearbeiten“ selbst aus."
              : "Ohne Anmeldung kann mandos nicht nach WordPress suchen. Probier es noch einmal (der Passwort-Dialog erscheint dann wieder) – oder füll die Felder unter „Bearbeiten“ selbst aus."}
          </p>
          <div className="detail-actions">
            <button className="btn-primary" onClick={onRescan} disabled={busy}>Erneut untersuchen</button>
            <button className="btn-ghost" onClick={onEdit} disabled={busy}>Bearbeiten</button>
          </div>
        </>
      )}
      {c.phase === "review" && !s && (
        <>
          <p className="form-hint">Dein mStudio-Login ist nicht eingetragen (Einstellungen), deshalb kann mandos diesen Server nicht untersuchen. Füll die Felder unter „Bearbeiten“ selbst aus.</p>
          <div className="detail-actions"><button className="btn-ghost" onClick={onEdit} disabled={busy}>Bearbeiten</button></div>
        </>
      )}

      {c.phase === "review" && s && c.ask === "wp" && (
        <div className="scan-ask">
          <div className="scan-q">{s.wordpress.length === 0 ? "Auf dem Server liegt keine WordPress-Seite an den üblichen Stellen." : "Welche WordPress-Seite gehört zu diesem Kunden?"}</div>
          {s.wordpress.map((w, i) => (
            <label key={w.root} className={`choice ${wp === String(i) ? "sel" : ""} ${w.copy ? "copy" : ""}`}>
              <input type="radio" checked={wp === String(i)} onChange={() => setWp(String(i))} />
              <div><div className="choice-t">{w.domain || "(Domain unbekannt – wp-cli fehlt)"}</div><div className="choice-m mono">{w.root} · WP {w.version}</div></div>
              <span className={`pill ${w.copy ? "pill-clash" : "pill-create"}`}>{w.copy ? "Kopie?" : "Live"}</span>
            </label>
          ))}
          <label className={`choice ${wp === "manual" ? "sel" : ""}`}>
            <input type="radio" checked={wp === "manual"} onChange={() => setWp("manual")} />
            <div><div className="choice-t">Pfad selbst eintragen</div>
              {wp === "manual" && <input className="field-input mono" value={path} placeholder="/var/www/…" onChange={(e) => setPath(e.target.value)} />}
            </div><span />
          </label>
          <label className={`choice ${wp === "none" ? "sel" : ""}`}>
            <input type="radio" checked={wp === "none"} onChange={() => setWp("none")} />
            <div><div className="choice-t">Keine WordPress-Seite</div><div className="choice-m">wpsite lässt den Kunden dann in Ruhe.</div></div><span />
          </label>
          {(wp === "manual" || (wp !== "" && wp !== "none" && !s.wordpress[+wp]?.domain)) && (
            <label className="field-row">
              <span className="field-label">Live-Domain</span>
              <input className="field-input mono" value={domain} placeholder="kunde.de" onChange={(e) => setDomain(e.target.value)} />
            </label>
          )}
          <div className="detail-actions">
            <button className="btn-primary" onClick={applyWP} disabled={busy || wp === "" || (wp === "manual" && !path.trim().startsWith("/"))}>Übernehmen</button>
            <button className="btn-ghost" onClick={later} disabled={busy}>Später</button>
          </div>
        </div>
      )}

      {c.phase === "review" && c.ask === "domain" && (
        <div className="scan-ask">
          <div className="scan-q">Die Live-Domain konnte mandos nicht lesen (wp-cli fehlt auf dem Server). Wie lautet sie?</div>
          <input className="field-input mono" value={domain} placeholder="kunde.de" onChange={(e) => setDomain(e.target.value)} />
          <div className="detail-actions">
            <button className="btn-primary" onClick={applyDomain} disabled={busy || !domainOk}>Übernehmen</button>
            <button className="btn-ghost" onClick={later} disabled={busy}>Später</button>
          </div>
        </div>
      )}

      {c.phase === "review" && c.ask === "folder" && <FolderQuestion folders={c.folders} busy={busy} onPick={applyFolder} onLater={later} />}
    </div>
  );
}

const norm = (t: string) => t.toLowerCase().replace(/[^\p{L}\p{N}]/gu, "");

// Which Drive folder is the customer's? Always a person's choice: folders that resemble
// the domain are only listed first, the search covers all of them.
function FolderQuestion({ folders, busy, onPick, onLater }: { folders?: FolderSuggest; busy: boolean; onPick: (name: string) => void; onLater: () => void }) {
  const [all, setAll] = useState<string[]>([]);
  const [q, setQ] = useState("");
  const [folder, setFolder] = useState(""); // name | "@manual"
  const [manual, setManual] = useState("");
  useEffect(() => { suggestFolders("").then((f) => setAll(f?.matches || [])); }, []);
  const close = folders?.domain ? folders.matches : [];
  const hits = norm(q) ? all.filter((f) => norm(f).includes(norm(q))) : close;
  const shown = hits.slice(0, 10);
  if (folder && folder !== "@manual" && !shown.includes(folder)) shown.unshift(folder);
  const name = folder === "@manual" ? manual.trim() : folder;
  return (
    <div className="scan-ask">
      <div className="scan-q">Welcher Ordner in Google Drive gehört zu diesem Kunden?</div>
      <p className="form-hint">Dort liegen auch die Backups. Der Ordner bleibt, auch wenn sich die Domain ändert.</p>
      {all.length > 0 && <input className="field-input" value={q} placeholder={`${all.length} Ordner durchsuchen`} aria-label="Ordner suchen" spellCheck={false} onChange={(e) => setQ(e.target.value)} />}
      {shown.map((m) => (
        <label key={m} className={`choice ${folder === m ? "sel" : ""}`}>
          <input type="radio" checked={folder === m} onChange={() => setFolder(m)} />
          <div><div className="choice-t mono">{m}</div></div><span />
        </label>
      ))}
      {hits.length > 10 && <p className="form-hint">{hits.length - 10} weitere – genauer suchen.</p>}
      {norm(q) !== "" && hits.length === 0 && <p className="form-hint">Kein Ordner passt zu „{q}“.</p>}
      <label className={`choice ${folder === "@manual" ? "sel" : ""}`}>
        <input type="radio" checked={folder === "@manual"} onChange={() => setFolder("@manual")} />
        <div><div className="choice-t">Name selbst eintragen</div>
          {folder === "@manual" && <input className="field-input mono" value={manual} placeholder="genau wie in Google Drive" onChange={(e) => setManual(e.target.value)} />}
        </div><span />
      </label>
      <div className="detail-actions">
        <button className="btn-primary" onClick={() => onPick(name)} disabled={busy || !name}>Übernehmen</button>
        <button className="btn-ghost" onClick={onLater} disabled={busy}>Später</button>
      </div>
    </div>
  );
}
