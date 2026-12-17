import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { CustomerGroup, KeyList, NAME_RE, TeamCustomer, TeamEntry, needsKeyChoice, parseLogin, suggestServerName } from "./types";
import KeyPicker, { KeyLine, suggestedKey } from "./KeyPicker";

// NEUER KUNDE (admins only): name + SSH login is all it takes. The client goes into the
// team file at once (App.addTeamClient), its page opens, and mandos fills in the rest
// there in the background (`mandos server scan`: key, WordPress, domain); the Drive folder
// is asked there.
// With `customer` it adds ANOTHER server to that customer ("Server hinzufügen"): same
// flow, but the Drive folder is already known. Once the team file has customers, a new
// customer is created along with its first server, which gets a neutral name of its own.

export interface NewTeamClientArgs {
  name: string;
  args: string[];          // the `mandos team add …` command
  scanTarget: string | null; // what `server scan` gets (null = can't scan)
  port: string;            // the port written now ("" = 22)
  customer?: CustomerGroup | null; // another server of this customer
}

interface Props {
  customer: CustomerGroup | null;
  isRunning: boolean;
  mstudioUser: string;
  onAdd: (a: NewTeamClientArgs) => Promise<void>;
  goLocal: () => void;
  keys: KeyList | null;                        // your keys (`mandos key list`)
  onChooseKey: (path: string) => Promise<void>; // `mandos key use`
  goConfig: () => void;
}

export default function NewTeamClient({ customer, isRunning, mstudioUser, onAdd, goLocal, keys, onChooseKey, goConfig }: Props) {
  const [names, setNames] = useState<string[]>([]);
  const [customers, setCustomers] = useState<TeamCustomer[]>([]);
  // With customers in the team file: `name` is the customer, `server` its first server
  // (follows the customer's name until edited). Before that: one name for both.
  const [name, setName] = useState("");
  const [serverDraft, setServer] = useState<string | null>(null);
  const [kind, setKind] = useState<"ssh" | "mstudio">("ssh");
  const [login, setLogin] = useState("");
  // Several keys, none chosen: the admin picks theirs here once (the scan installs it).
  const [keyPick, setKeyPick] = useState("");
  const askKey = needsKeyChoice(keys);
  const pick = keyPick || suggestedKey(keys);

  useEffect(() => {
    if (isRunning) return;
    invoke<TeamEntry[]>("run_json", { args: ["team", "list", "--json"] })
      .then((es) => setNames(es.map((e) => e.name)))
      .catch(() => setNames([]));
    invoke<TeamCustomer[]>("run_json", { args: ["team", "customer", "list", "--json"] })
      .then(setCustomers)
      .catch(() => setCustomers([]));
  }, [isRunning]);

  const withCustomers = !!customer || customers.length > 0;
  const base = customer ? customer.team_name || customer.name : name;
  const server = withCustomers ? serverDraft ?? (base ? suggestServerName(base, names) : "") : name;
  const nameValid = !!customer || NAME_RE.test(name);
  const nameTaken = !customer && (withCustomers ? customers.some((c) => c.name === name) || names.includes(name) : names.includes(name));
  // A server may carry its own customer's name, never another's.
  const serverError = !server ? "" : !NAME_RE.test(server) ? "Nur Kleinbuchstaben, Ziffern und Bindestriche (nicht am Anfang/Ende)."
    : names.includes(server) ? `„${server}“ gibt es in der Team-Datei schon.`
    : server !== base && customers.some((c) => c.name === server) ? `„${server}“ heißt schon ein anderer Kunde.` : "";
  const raw = login.trim();
  const parsed = kind === "ssh" ? parseLogin(raw) : null;
  const msPart = kind === "mstudio" ? raw.replace(/^ssh\s+/, "") : "";
  const msValid = /^[^@\s]+@ssh\.[a-z0-9-]+\.project\.host$/i.test(msPart);
  const ready = nameValid && !nameTaken && server !== "" && !serverError && (kind === "ssh" ? !!parsed : msValid) && (!askKey || pick !== "");

  const submit = async () => {
    if (!ready || isRunning) return;
    if (askKey) {
      try { await onChooseKey(pick); } catch { return; }
    }
    let a: NewTeamClientArgs;
    const to = customer ? ["--customer", base] : withCustomers ? ["--new-customer", name] : [];
    if (kind === "ssh" && parsed) {
      const args = ["team", "add", server, "--ssh", parsed.target, "--no-wordpress", ...to];
      if (parsed.port) args.push("--port", parsed.port);
      // An explicit port is the only one tried; without one the scan also tries 2222/222.
      a = { name: server, customer, args, port: parsed.port, scanTarget: parsed.port ? `${parsed.target}:${parsed.port}` : parsed.target };
    } else {
      a = { name: server, customer, args: ["team", "add", server, "--mstudio", msPart, "--no-wordpress", ...to], port: "",
        scanTarget: mstudioUser ? `${mstudioUser}@${msPart}` : null };
    }
    await onAdd(a);
    setName(""); setServer(null); setLogin(""); setKind("ssh");
  };

  return (
    <div className="detail">
      <div className="detail-card">
        <div className="detail-card-title">{customer ? `Weiterer Server für ${customer.name}` : "Kunde fürs Team"}</div>
        {customer ? (
        <p className="form-hint">
          Zum Beispiel ein Relaunch auf einem anderen Server oder eine Nextcloud. Der Server steht sofort in der Team-Datei, seine Seite öffnet sich, und mandos sucht
          dort WordPress-Verzeichnis und Live-Domain selbst heraus.{customer.cloud_folder && <> Der Drive-Ordner ist der des Kunden: <code>{customer.cloud_folder}</code>.</>}
          {" "}Läuft dort kein WordPress, gibt es nur den Zugang – wpsite lässt ihn in Ruhe.
        </p>
        ) : (
        <p className="form-hint">
          Name und SSH-Zugang genügen. Der Kunde steht sofort in der Team-Datei (bei den anderen, sobald sie mandos öffnen),
          seine Seite öffnet sich, und mandos sucht dort WordPress-Verzeichnis und Live-Domain selbst heraus. Den Drive-Ordner wählst du dort aus.
          {" "}Nur einen SSH-Zugang für dich selbst? <button className="link-btn" onClick={goLocal} disabled={isRunning}>Neuer Zugang (nur für dich)</button>
        </p>
        )}
        <div className="field-grid">
          {!customer && <label className="field-row">
            <span className="field-label">{withCustomers ? "Kunde" : "Name"}<em className="req">*</em></span>
            <input className="field-input" value={name} onChange={(e) => setName(e.target.value)} spellCheck={false}
              autoCapitalize="off" autoCorrect="off" autoFocus placeholder="z. B. acme" />
            {name.length > 0 && !nameValid
              ? <span className="field-hint error">Nur Kleinbuchstaben, Ziffern und Bindestriche (nicht am Anfang/Ende).</span>
              : nameValid && nameTaken
              ? <span className="field-hint error">„{name}“ gibt es in der Team-Datei schon.</span>
              : <span className="field-hint">Kurzer, eindeutiger Name. Jede:r kann ihn bei sich später umbenennen.</span>}
          </label>}
          {withCustomers && (
            <label className="field-row">
              <span className="field-label">Name des Servers<em className="req">*</em></span>
              <input className="field-input" value={server} onChange={(e) => setServer(e.target.value)} spellCheck={false}
                autoCapitalize="off" autoCorrect="off" autoFocus={!!customer} placeholder="z. B. acme-2026" />
              {serverError
                ? <span className="field-hint error">{serverError}</span>
                : <span className="field-hint">So heißt er in <code>mandos ssh {server || "acme-2026"}</code>. Jahr oder Hoster statt „live“ oder „relaunch“ – das stimmt nach der Umstellung nicht mehr.</span>}
            </label>
          )}
          <div className="field-row">
            <span className="field-label">Server-Art</span>
            <div className="decision">
              <label><input type="radio" checked={kind === "ssh"} onChange={() => setKind("ssh")} /> Agenturserver (ein Konto für alle)</label>
              <label><input type="radio" checked={kind === "mstudio"} onChange={() => setKind("mstudio")} /> mittwald mStudio (jeder mit eigenem Login)</label>
            </div>
          </div>
          <label className="field-row">
            <span className="field-label">{kind === "ssh" ? "SSH-Zugang" : "mStudio-Ziel"}<em className="req">*</em></span>
            <input className="field-input mono" value={login} onChange={(e) => setLogin(e.target.value)} spellCheck={false}
              autoCapitalize="off" autoCorrect="off"
              placeholder={kind === "ssh" ? "web1@server.de  ·  ssh -p 2222 web1@server.de" : "a-xxxxxx@ssh.cluster.project.host"} />
            {kind === "ssh" ? (
              raw && !parsed
                ? <span className="field-hint error">Noch kein vollständiges <code>benutzer@server</code>.</span>
                : parsed
                ? <span className="field-hint">Erkannt: <code>{parsed.target}</code>{parsed.port ? ` · Port ${parsed.port}` : " · Port 22 (sonst probiert mandos 2222 und 222)"}</span>
                : <span className="field-hint">So wie du ihn bekommen hast: <code>benutzer@server</code>, <code>server:2222</code> oder der ganze <code>ssh</code>-Befehl.</span>
            ) : (
              raw && !msValid
                ? <span className="field-hint error">Nur den Teil nach deinem Login, z. B. <code>a-xxxxxx@ssh.cluster.project.host</code>.</span>
                : <span className="field-hint">
                    Nur den Teil nach dem Login – jede:r setzt den eigenen mStudio-Login davor.
                    {!mstudioUser && " Dein mStudio-Login ist nicht eingetragen (Einstellungen), deshalb kann mandos den Server nicht selbst untersuchen."}
                  </span>
            )}
          </label>
          {keys && askKey && (
            <div className="field-row">
              <span className="field-label">Dein Schlüssel für Kundenserver<em className="req">*</em></span>
              <span className="field-hint">Einmal festlegen – gilt dann für alle Kunden. mandos installiert nur diesen Schlüssel und meldet sich nur mit ihm an.</span>
              <KeyPicker keys={keys.keys} value={pick} onChange={setKeyPick} disabled={isRunning} name="new-key" />
            </div>
          )}
          {keys && !askKey && keys.chosen && (
            <div className="field-row">
              <span className="field-label">Dein Schlüssel</span>
              <KeyLine keys={keys} onChange={goConfig} />
              {kind === "mstudio" && <span className="field-hint">Bei mStudio muss er in deinem mStudio-Profil stehen – mandos kann ihn dort nicht installieren.</span>}
            </div>
          )}
        </div>
        <div className="detail-actions">
          <button className="btn-primary" onClick={submit} disabled={!ready || isRunning}>{customer ? "Server anlegen" : "Kunde anlegen"}</button>
        </div>
      </div>
    </div>
  );
}
