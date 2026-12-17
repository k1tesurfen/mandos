import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { ConfigInfo, ImportRow, NAME_RE, RunStream } from "./types";

// "Vom Team importieren": shows the plan (`client import --dry-run --json`), lets the
// user decide name clashes and dropped sites, then runs the import with those decisions
// as flags (--link / --as / --drop). The CLI never asks the GUI anything.

const LABEL: Record<string, string> = {
  create: "neu",
  update: "aktualisieren",
  unchanged: "unverändert",
  clash: "Name belegt",
  gone: "nicht mehr im Team",
  ignored: "von dir entfernt",
  "need-mstudio": "mStudio-Login fehlt",
  invalid: "fehlerhaft im Team",
};

interface Props {
  runStream: RunStream;
  isRunning: boolean;
  config: ConfigInfo | null;
  takenNames: string[];
  goConfig: () => void;
}

export default function ImportView({ runStream, isRunning, config, takenNames, goConfig }: Props) {
  const [plan, setPlan] = useState<ImportRow[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [includeIgnored, setIncludeIgnored] = useState(false);
  // clash decisions: id → "link" | new name
  const [clash, setClash] = useState<Record<string, string>>({});
  const [drop, setDrop] = useState<Record<string, boolean>>({});

  const load = async () => {
    try {
      const args = ["client", "import", "--dry-run", "--json"];
      if (includeIgnored) args.push("--include-ignored");
      const rows = (await invoke<ImportRow[]>("run_json", { args })).filter((r) => r.action !== "notice");
      setPlan(rows);
      setError(null);
      const c: Record<string, string> = {};
      for (const r of rows) if (r.action === "clash" && r.id) c[r.id] = `${r.name}-team`;
      setClash(c);
      setDrop({});
    } catch (e: any) {
      setPlan(null);
      setError(String(e));
    }
  };

  // Reload after every command (the import itself, setup-key, config changes).
  useEffect(() => {
    if (!isRunning && config?.team_status === "ok") load();
  }, [isRunning, config?.team_status, includeIgnored]);

  if (!config || config.team_status === "none") {
    return (
      <div className="detail-card">
        <div className="detail-card-title">Keine Team-Datei eingerichtet</div>
        <p className="form-hint">Trage unter Konfiguration die Team-Datei (mandos.team.yml in Google Drive) ein — sie ist die Quelle für den Import.</p>
        <div className="detail-actions"><button className="btn-primary" onClick={goConfig}>Zur Konfiguration</button></div>
      </div>
    );
  }
  if (config.team_status === "missing") {
    return <div className="detail-card"><div className="detail-card-title">Team-Datei nicht erreichbar</div><p className="form-hint error">{config.team_config} — ist Google Drive eingehängt?</p></div>;
  }

  const rows = plan || [];
  const count = (a: string) => rows.filter((r) => r.action === a).length;
  const clashNameOk = (id: string) => {
    const v = clash[id];
    return v === "link" || (NAME_RE.test(v || "") && !takenNames.includes(v));
  };
  const allClashesOk = rows.filter((r) => r.action === "clash").every((r) => clashNameOk(r.id || ""));
  const work = rows.some((r) => ["create", "update", "clash"].includes(r.action) || (r.action === "gone" && drop[r.name]));

  const runImport = async () => {
    const args = ["client", "import"];
    if (includeIgnored) args.push("--include-ignored");
    for (const r of rows) {
      if (r.action === "clash" && r.id) {
        if (clash[r.id] === "link") args.push("--link", r.id);
        else args.push("--as", `${r.id}=${clash[r.id]}`);
      }
      if (r.action === "gone" && drop[r.name]) args.push("--drop", r.name);
    }
    await runStream(args);
  };

  return (
    <div className="detail">
      <div className="detail-card">
        <div className="detail-card-title">Vorschau</div>
        {error && <p className="form-hint error">{error}</p>}
        {plan && (
          <p className="form-hint">
            {count("create")} neu · {count("update")} zu aktualisieren · {count("unchanged")} unverändert
            {count("clash") > 0 && ` · ${count("clash")} Namenskonflikt(e)`}
            {count("gone") > 0 && ` · ${count("gone")} nicht mehr im Team`}
          </p>
        )}
        <table className="plan-table">
          <tbody>
            {rows.filter((r) => r.action !== "unchanged").map((r) => (
              <tr key={(r.id || "") + r.name} className={`plan-${r.action}`}>
                <td><span className={`pill pill-${r.action}`}>{LABEL[r.action] || r.action}</span></td>
                <td>
                  <strong>{r.name}</strong>
                  {r.team_name && r.team_name !== r.name && <span className="muted"> (Team: {r.team_name})</span>}
                  {r.ssh && <div className="muted mono">{r.ssh}</div>}
                  {(r.changes || []).map((c) => (
                    <div key={c.Key} className="mono small">{c.Key === "name" ? "Name" : c.Key}: {c.From || "—"} → {c.To}</div>
                  ))}
                  {r.action === "need-mstudio" && (
                    <div className="small">Dein mStudio-Login fehlt. <button className="link-btn" onClick={goConfig}>In der Konfiguration eintragen</button></div>
                  )}
                  {["invalid", "ignored"].includes(r.action) && r.note && <div className="small muted">{r.note}</div>}
                </td>
                <td className="plan-decision">
                  {r.action === "clash" && r.id && (
                    <div className="decision">
                      <label><input type="radio" checked={clash[r.id] === "link"} onChange={() => setClash({ ...clash, [r.id!]: "link" })} /> dieselbe Seite – deinen Kunden verknüpfen</label>
                      <label>
                        <input type="radio" checked={clash[r.id] !== "link"} onChange={() => setClash({ ...clash, [r.id!]: `${r.name}-team` })} /> als
                        <input className="field-input inline" value={clash[r.id] === "link" ? "" : clash[r.id] || ""} disabled={clash[r.id] === "link"}
                          onChange={(e) => setClash({ ...clash, [r.id!]: e.target.value })} spellCheck={false} />
                      </label>
                      {!clashNameOk(r.id) && <span className="field-hint error">Name ungültig oder belegt</span>}
                    </div>
                  )}
                  {r.action === "gone" && (
                    <label className="decision"><input type="checkbox" checked={!!drop[r.name]} onChange={(e) => setDrop({ ...drop, [r.name]: e.target.checked })} /> hier auch entfernen</label>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        <label className="checkbox-row">
          <input type="checkbox" checked={includeIgnored} onChange={(e) => setIncludeIgnored(e.target.checked)} />
          <span>Von mir entfernte Kunden wieder holen</span>
        </label>
        <div className="detail-actions">
          <button className="btn-primary" onClick={runImport} disabled={isRunning || !plan || !allClashesOk || !work}>Importieren</button>
          <button className="btn-cancel" onClick={load} disabled={isRunning}>Neu laden</button>
        </div>
      </div>

      <div className="actions-grid">
        <button className="action-card" onClick={() => runStream(["client", "setup-key", "--all"])} disabled={isRunning}>
          <div className="action-card-header">
            <span className="action-title">Schlüssel überall installieren</span>
            <span className="action-cmd">mandos client setup-key --all</span>
          </div>
          <p className="action-desc">Testet alle Server und installiert deinen SSH-Schlüssel nur dort, wo er fehlt. Pro Server-Konto erscheint ein Passwort-Dialog. mStudio-Seiten werden übersprungen – dein Schlüssel liegt in deinem mStudio-Profil.</p>
        </button>
      </div>
    </div>
  );
}
