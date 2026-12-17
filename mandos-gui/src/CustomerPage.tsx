import { useEffect, useState } from "react";
import { ReactNode } from "react";
import { invoke } from "@tauri-apps/api/core";
import { revealItemInDir } from "@tauri-apps/plugin-opener";
import Icon from "./Icon";
import InlineName from "./InlineName";
import { ClientSummary, CustomerGroup, KeyCheck, KeyList, PersonAccess, isMstudio, reaches } from "./types";

// A customer with several servers: its Drive folder and one card per server (target,
// your key, WordPress, who may reach it). A customer with ONE server has no page of its
// own — the sidebar opens that server directly, with the customer's name above it.
interface Props {
  group: CustomerGroup;
  admin: boolean;
  isRunning: boolean;
  keys: KeyList | null;
  keyChecks: Record<string, KeyCheck | "busy">;
  badge: ReactNode;
  checkName: (v: string) => string | null;
  onRename: (v: string | null) => Promise<void>;
  onOpen: (server: string) => void;
  onAddServer: () => void;
}

export default function CustomerPage({ group, admin, isRunning, keys, keyChecks, badge, checkName, onRename, onOpen, onAddServer }: Props) {
  const [people, setPeople] = useState<PersonAccess[] | null>(null);
  const [folder, setFolder] = useState<{ path: string; available: boolean; base_available: boolean } | null>(null);
  useEffect(() => {
    if (!admin || isRunning) return;
    invoke<PersonAccess[]>("run_json", { args: ["team", "people", "--json"] }).then(setPeople).catch(() => setPeople(null));
  }, [admin, isRunning, group.id]);
  const first = group.servers[0]?.name;
  useEffect(() => {
    let stale = false;
    setFolder(null);
    if (first && group.cloud_folder) {
      invoke<{ path: string; available: boolean; base_available: boolean }>("cloud_info", { name: first })
        .then((f) => { if (!stale) setFolder(f); }).catch(() => {});
    }
    return () => { stale = true; };
  }, [first, group.cloud_folder]);

  return (
    <div className="detail">
      <div className="hero" data-tauri-drag-region>
        <div className="hero-top" data-tauri-drag-region>
          <div className="hero-id" data-tauri-drag-region>
            <h2 className="hero-name" data-tauri-drag-region>
              <InlineName value={group.name} original={group.team_name} what="Kunde" check={checkName} onSave={onRename} disabled={isRunning} />
            </h2>
            <div className="hero-meta">
              <span>{group.servers.length} Server</span>
              {!group.cloud_folder && <span className="hero-warn">Kein Drive-Ordner eingetragen</span>}
              {group.cloud_folder && (
                <span className={folder && !folder.available && folder.base_available ? "hero-warn" : ""}>
                  Drive-Ordner {folder?.available
                    ? <button className="hero-link" title="Im Finder zeigen" onClick={() => revealItemInDir(folder.path).catch(() => {})}>{group.cloud_folder}</button>
                    : <>„{group.cloud_folder}“{folder && (folder.base_available ? " – in Google Drive nicht gefunden" : " (Google Drive ist nicht eingehängt)")}</>}
                </span>
              )}
            </div>
          </div>
          <div className="hero-side">{badge}</div>
        </div>
        {admin && (
          <div className="hero-actions">
            <button className="hero-btn" onClick={onAddServer} disabled={isRunning}><Icon name="cloud_add" size={17} />Server hinzufügen</button>
          </div>
        )}
      </div>

      <div className="server-grid">
        {group.servers.map((s) => (
          <button key={s.id || s.name} className="server-card" onClick={() => onOpen(s.name)} disabled={isRunning}>
            <div className="server-card-head">
              <b>{s.name}</b>
              {s.team_name && s.team_name !== s.name && <span className="orig-name">{s.team_name}</span>}
            </div>
            <dl>
              <dt>SSH</dt><dd className="mono">{s.ssh}{s.port ? ` · Port ${s.port}` : ""}</dd>
              <dt>Website</dt><dd>{s.wp_root ? s.domain || "WordPress" : "keine WordPress-Seite – nur Zugang"}</dd>
              <dt>Dein Schlüssel</dt><dd>{keyText(s, keys, keyChecks[s.name])}</dd>
              {people && (<><dt>Zugang</dt><dd>{whoText(people, s, group.id)}</dd></>)}
            </dl>
          </button>
        ))}
      </div>
    </div>
  );
}

function keyText(s: ClientSummary, keys: KeyList | null, c?: KeyCheck | "busy"): ReactNode {
  if (!keys?.chosen || keys.missing) return <span className="muted">noch nicht festgelegt</span>;
  if (c === "busy") return <span className="muted">wird geprüft …</span>;
  if (!c) return <span className="muted">nicht geprüft</span>;
  switch (c.status) {
    case "ok": return <span className="tone-ok">✓ meldet sich an</span>;
    case "missing": return <span className="tone-warn">{isMstudio(s.ssh) ? "fehlt in deinem mStudio-Profil" : "noch nicht auf dem Server"}</span>;
    case "host-key": return <span className="tone-err">Host-Schlüssel prüfen</span>;
    default: return <span className="muted">Server antwortet nicht</span>;
  }
}

function whoText(people: PersonAccess[], s: ClientSummary, customer?: string): ReactNode {
  if (isMstudio(s.ssh)) return <span className="muted">über die mStudio-Profile</span>;
  const who = people.filter((p) => reaches(p, s.id, customer)).map((p) => p.name);
  return who.length ? who.join(", ") : <span className="muted">noch niemand eingetragen</span>;
}
