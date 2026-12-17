import { useState, useEffect, useRef } from "react";
import { invoke } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import Icon from "./Icon";
import "./App.css";
import SortSwitch, { SortMode } from "./SortSwitch";
import ImportView from "./ImportView";
import TeamView from "./TeamView";
import AccessView, { Plan, applyOutcome } from "./AccessView";
import NewTeamClient, { NewTeamClientArgs } from "./NewTeamClient";
import ClientCompletion, { Completion, StepKey, freshSteps, judgeSteps } from "./ClientCompletion";
import CustomerPage from "./CustomerPage";
import InlineName from "./InlineName";
import { ClientSummary, ConfigInfo, Change, CustomerGroup, ImportRow, KeyCheck, KeyList, NAME_RE, PersonAccess, ScanResult, TeamEntry, groupKey, groupMatches, isMstudio, needsKeyChoice, reaches, serverMatches } from "./types";
import KeyPicker, { KeyLine, suggestedKey } from "./KeyPicker";
import TeamEntryEditor from "./TeamEntryEditor";
import OriginIcon from "./OriginIcon";
import { openUrl, revealItemInDir } from "@tauri-apps/plugin-opener";
import { ActionButton, Fact, FactNote, MoreMenu, copyText } from "./ClientProfile";
import ResultBar, { Outcome, Status } from "./ResultBar";
import {
  RunResult, cloudErrorOutcome, cloudOutcome, describe, genericOutcome, keyOutcome,
  runningOutcome, sshOutcome, syncErrorOutcome,
} from "./outcomes";

// One editable field of a client. `addFlag` is the `mandos client add` flag name; a
// field without it is edit-only (mandos client add has no flag for it — it's set later
// via `client set`). `required` fields (ssh/wp_root) can never be cleared.
interface FieldDef {
  key: string;
  label: string;
  placeholder: string;
  hint: string;
  required?: boolean;
  addFlag?: string;
}

// Note the German wording: the production site is called "Live", never "Produktion".
// ACCESS fields only — mandos is the keyholder. WordPress/maintenance settings (local
// host, backup temp dir, login path, hold lists, …) belong to wpsite's own registry
// (`wpsite show|hold|manual <client>`), never here.
const FIELDS: FieldDef[] = [
  { key: "ssh", label: "SSH-Ziel", placeholder: "benutzer@server", required: true, addFlag: "ssh",
    hint: "Benutzer und Server für den SSH-Zugang, z. B. web123@ssh.hoster.de." },
  { key: "wp_root", label: "WordPress-Verzeichnis", placeholder: "/var/www/html", addFlag: "wp-root",
    hint: "Absoluter Pfad zur WordPress-Installation auf dem Server. Leer = keine WordPress-Seite." },
  { key: "domain", label: "Live-Domain", placeholder: "beispiel.de", addFlag: "domain",
    hint: "Die Live-Domain der Website – wird für die Cloud-Zuordnung genutzt." },
  { key: "cloud_folder", label: "Cloud-Projektordner", placeholder: "beispiel.de", addFlag: "cloud-folder",
    hint: "Name des Projektordners in Google Drive (portabel – bevorzugt gegenüber dem festen Pfad)." },
];

// "new" = a local access just for this Mac ("Neuer Zugang"); "team-new" = an admin's new
// client for the whole team ("Neuer Kunde"), or another server for addTo. "client" is one
// server's page; "customer" the page of a customer with several servers.
type View = "client" | "customer" | "new" | "team-new" | "import" | "team" | "access" | "config";

interface CloudInfo {
  path: string;
  available: boolean;
  base_available: boolean;
}

const emptyRecord = (): Record<string, string> =>
  Object.fromEntries(FIELDS.map((f) => [f.key, ""]));

function App() {
  // The sidebar's data: customers with their servers. A "client" is one server.
  const [groups, setGroups] = useState<CustomerGroup[]>([]);
  const clientList: ClientSummary[] = groups.flatMap((g) => g.servers);
  const clients = clientList.map((c) => c.name);
  // Sidebar order. "new" uses the registry's file order (= order added on this Mac);
  // "group" puts the clients only on this Mac first, then the team's, each A–Z.
  const [sortMode, setSortMode] = useState<SortMode>(() => {
    try {
      const v = localStorage.getItem("mandos.sort");
      if (v === "az" || v === "new" || v === "group") return v;
    } catch {}
    return "az";
  });
  const chooseSort = (m: SortMode) => {
    setSortMode(m);
    try { localStorage.setItem("mandos.sort", m); } catch {}
  };
  const byName = (a: string, b: string) => a.localeCompare(b, "de");
  const isTeamGroup = (g: CustomerGroup) => g.servers.some((c) => c.origin === "team");
  const sortedGroups = (() => {
    const az = (gs: CustomerGroup[]) => [...gs].sort((a, b) => byName(a.name, b.name));
    return sortMode === "new" ? [...groups].reverse()
      : sortMode === "group" ? [...az(groups.filter((g) => !isTeamGroup(g))), ...az(groups.filter(isTeamGroup))]
      : az(groups);
  })();
  // The search finds customers and servers, by your name, the team's, domain or target.
  const [query, setQuery] = useState("");
  const q = query.trim().toLowerCase();
  // ⌘K jumps to the search from anywhere in the app (the window only gets the key while
  // mandos is in front). Not behind the remove dialog.
  const searchRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!e.metaKey || e.ctrlKey || e.altKey || e.shiftKey || e.key.toLowerCase() !== "k") return;
      e.preventDefault();
      if (document.querySelector(".modal-backdrop")) return;
      searchRef.current?.focus();
      searchRef.current?.select();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  const shownGroups = q ? sortedGroups.filter((g) => groupMatches(g, q) || g.servers.some((c) => serverMatches(c, q))) : sortedGroups;
  // Group headings, only in "group" mode and only when both groups exist.
  const localCount = shownGroups.filter((g) => !isTeamGroup(g)).length;
  const showGroups = sortMode === "group" && localCount > 0 && localCount < shownGroups.length;
  // Linked clients whose values differ from the team file: name → changes (from the
  // import dry run). Applied by the next import.
  const [drift, setDrift] = useState<Record<string, Change[]>>({});
  const [error, setError] = useState<string | null>(null);
  const [view, setView] = useState<View>("config");
  const [selected, setSelected] = useState<string | null>(null);
  const sel = clientList.find((c) => c.name === selected);
  const [openCustomer, setOpenCustomer] = useState<string | null>(null); // groupKey
  const customerOf = (name: string | null) => groups.find((g) => g.servers.some((c) => c.name === name));
  const selGroup = view === "customer" ? groups.find((g) => groupKey(g) === openCustomer) : customerOf(selected);
  const [addTo, setAddTo] = useState<CustomerGroup | null>(null); // "Server hinzufügen"

  const [logs, setLogs] = useState<string>("");
  const [isRunning, setIsRunning] = useState<boolean>(false);
  // The result bar's card (the last action only — no history) and, per client + action,
  // how its last run ended (the dot on the profile card's buttons).
  const [result, setResult] = useState<Outcome | null>(null);
  const [marks, setMarks] = useState<Record<string, Status>>({});
  const markOf = (action: string) => (selected ? marks[`${selected}:${action}`] : undefined);
  const finish = (o: Outcome, mark?: { client: string; action: string }) => {
    setResult(o);
    if (mark && o.status !== "run") setMarks((m) => ({ ...m, [`${mark.client}:${mark.action}`]: o.status }));
  };
  // The streaming command in flight: its output so far, and who waits for the end.
  const pending = useRef<{ out: string; done: (r: RunResult) => void } | null>(null);

  // Selected client's fields (editable) + the last-loaded values (for the dirty diff).
  const [fields, setFields] = useState<Record<string, string>>(emptyRecord());
  const [orig, setOrig] = useState<Record<string, string>>(emptyRecord());

  // "Neuer Kunde" form
  const [addName, setAddName] = useState<string>("");
  const [addFields, setAddFields] = useState<Record<string, string>>(emptyRecord());
  const [addInstallKey, setAddInstallKey] = useState<boolean>(true);

  // Config form
  const [config, setConfig] = useState<ConfigInfo | null>(null);
  const [cfgTeam, setCfgTeam] = useState<string>("");
  const [cfgCloud, setCfgCloud] = useState<string>("");
  const [cfgMstudio, setCfgMstudio] = useState<string>("");
  const [cfgAdmin, setCfgAdmin] = useState<boolean>(false);
  const [addWordPress, setAddWordPress] = useState<boolean>(true);

  // Admin: the selected team client's entry in the team file (edited right on its page).
  const [teamEntry, setTeamEntry] = useState<TeamEntry | null>(null);
  // The client page shows the data read-only; "Bearbeiten" turns it into the form.
  const [editing, setEditing] = useState(false);
  // Bumped when the background sync changed clients, so the open page reloads its fields.
  const [syncTick, setSyncTick] = useState(0);
  const syncing = useRef(false);

  // Destructive confirm (remove) — type the client name
  const [confirmRemove, setConfirmRemove] = useState<string | null>(null);
  const [confirmInput, setConfirmInput] = useState<string>("");

  // Your key for client servers (`mandos key list`): the only key mandos installs and
  // logs in with. keyAsk: the one-time question before an install (several keys, none
  // chosen). keyChecks: per client, does your key get in there and which OTHER keys of
  // yours do (`client keys --json`) — once per client and session: every check is a few
  // real logins, some with keys the server refuses (fail2ban counts those).
  const [keys, setKeys] = useState<KeyList | null>(null);
  const [keyAsk, setKeyAsk] = useState<{ client: string; pick: string } | null>(null);
  const [keyChecks, setKeyChecks] = useState<Record<string, KeyCheck | "busy">>({});
  const [hiddenOthers, setHiddenOthers] = useState<Record<string, boolean>>({});
  const [addKeyPick, setAddKeyPick] = useState<string>("");

  // Self-update (GitHub Releases): checked once at start; installing restarts the app.
  const [update, setUpdate] = useState<{ version: string; current: string } | null>(null);
  const [updating, setUpdating] = useState(false);

  const log = (s: string) => setLogs((prev) => prev + s);

  // ---- data loading -------------------------------------------------------

  // The list from the registry. An open page stays open when its server got another name
  // (a team rename arriving); it closes when the server is gone.
  const listRef = useRef<ClientSummary[]>([]);
  const loadList = async (): Promise<ClientSummary[]> => {
    const gs = await invoke<CustomerGroup[]>("run_json", { args: ["customer", "list", "--json"] });
    const before = listRef.current;
    const now = gs.flatMap((g) => g.servers);
    listRef.current = now;
    setGroups(gs);
    setSelected((prev) => {
      if (!prev) return prev;
      const id = before.find((c) => c.name === prev)?.id;
      const same = now.find((c) => (id ? c.id === id : c.name === prev));
      return same ? same.name : null;
    });
    return now;
  };

  const refreshClients = async () => {
    // Team sync FIRST, best effort — no team file / Drive unmounted means nothing to do.
    // What needs no decision (new team clients, changed team fields) is applied right
    // away (`import --auto`); clashes and dropped clients wait for the import view.
    try {
      const dryRun = () => invoke<ImportRow[]>("run_json", { args: ["client", "import", "--dry-run", "--json"] });
      let plan = await dryRun();
      if (!syncing.current && plan.some((r) => r.action === "create" || r.action === "update" || r.action === "notice")) {
        syncing.current = true;
        try {
          const res = await invoke<ImportRow[]>("run_json", { args: ["client", "import", "--auto", "--no-probe", "--json"] });
          const done = res.filter((r) => r.action === "created" || r.action === "updated");
          if (done.length > 0) {
            log(`\n[Team] Automatisch übernommen: ${done.map((r) => r.action === "created"
              ? `${r.name} (neu)`
              : `${r.name} (${(r.changes || []).map((c) => c.Key === "name" ? `hieß ${c.From}` : c.Key).join(", ")})`).join("; ")}\n`);
            setSyncTick((n) => n + 1);
          }
          // One of your own names had to give way to the team's (or a private client's).
          const notes = [...new Set(res.filter((r) => r.note && (r.action === "notice" || r.action === "updated")).map((r) => r.note!))];
          if (notes.length > 0) {
            log(`\n[Team] ${notes.join("\n[Team] ")}\n`);
            setResult({ status: "warn", context: "Namen", title: "Ein Name in deiner Liste hat sich geändert",
              text: <>Im Team wird ein Name jetzt anders benutzt: {notes.map((n) => <span key={n} className="mono small"> {n}.</span>)} Unter dem Stift neben dem Namen kannst du einen neuen eigenen vergeben.</> });
          }
          plan = await dryRun();
        } finally {
          syncing.current = false;
        }
      }
      const d: Record<string, Change[]> = {};
      for (const r of plan) {
        if (r.action === "update" && r.changes?.length) d[r.name] = r.changes;
      }
      setDrift(d);
    } catch {
      setDrift({});
    }
    // The list AFTER the sync (`client list` would sync silently too, but then this
    // view couldn't say what arrived or reload an open client page).
    try {
      await loadList();
      setError(null);
    } catch (err: any) {
      setError(err.toString());
    }
  };

  const loadClientFields = async (name: string) => {
    try {
      const data = await invoke<Record<string, any>>("get_client", { name });
      const rec = emptyRecord();
      for (const f of FIELDS) {
        if (data[f.key] != null) rec[f.key] = String(data[f.key]);
      }
      setFields(rec);
      setOrig(rec);
    } catch (err: any) {
      log(`\n[Fehler] Kunde konnte nicht geladen werden: ${err}\n`);
    }
  };

  const loadConfig = async () => {
    try {
      const c = await invoke<ConfigInfo>("get_config");
      setConfig(c);
      setCfgTeam(c.team_config);
      setCfgCloud(c.cloud_base);
      setCfgMstudio(c.mstudio_user);
      setCfgAdmin(c.admin);
    } catch (err: any) {
      log(`\n[Fehler] Konfiguration konnte nicht geladen werden: ${err}\n`);
    }
  };

  const loadKeys = async () => {
    try {
      setKeys(await invoke<KeyList>("run_json", { args: ["key", "list", "--json"] }));
    } catch {
      setKeys(null);
    }
  };

  // Choose your key for client servers (`mandos key use`). Throws when mandos refuses.
  const chooseKey = async (path: string) => {
    log(await invoke<string>("run_sync", { args: ["key", "use", path] }));
    await loadKeys();
    setKeyChecks({}); // every server's answer depended on the old key
  };
  const chooseKeyReported = async (path: string) => {
    try {
      await chooseKey(path);
      const name = path.split("/").pop();
      setResult({ status: "ok", context: "Dein Schlüssel", title: `Dein Schlüssel für Kundenserver: ${name}`,
        text: "mandos installiert ab jetzt nur noch diesen Schlüssel und meldet sich nur noch mit ihm an. Fehlt er auf einem Server, bringt ihn „Auf alle Server bringen“ dorthin." });
    } catch (err: any) {
      log(`${err}\n`);
      setResult(syncErrorOutcome("Dein Schlüssel", "Der Schlüssel wurde nicht übernommen", err));
    }
  };

  const checkKeys = async (name: string) => {
    setKeyChecks((m) => ({ ...m, [name]: "busy" }));
    try {
      const r = await invoke<KeyCheck>("run_json", { args: ["client", "keys", name, "--json"] });
      setKeyChecks((m) => ({ ...m, [name]: r }));
    } catch {
      setKeyChecks((m) => { const n = { ...m }; delete n[name]; return n; });
    }
  };

  // Team changes arrive while the app is open, too: re-sync when the window comes back
  // to the front (at most every 15 s — Drive is a file read, but no need to hammer it).
  const refreshRef = useRef(refreshClients);
  refreshRef.current = refreshClients;
  useEffect(() => {
    let last = Date.now();
    const onFocus = () => {
      if (Date.now() - last < 15000) return;
      last = Date.now();
      refreshRef.current();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, []);

  useEffect(() => {
    refreshClients();
    loadConfig();
    loadKeys();
    invoke<{ version: string; current: string } | null>("check_update").then(setUpdate).catch(() => {});
  }, []);

  const installUpdate = async () => {
    setUpdating(true);
    try {
      await invoke("install_update"); // restarts the app on success
    } catch (err: any) {
      log(`\n[Update] ${err}\n`);
      setUpdating(false);
    }
  };

  // Load the selected client's fields whenever the selection changes. Skipped while a
  // command runs — when it finishes (isRunning → false) this re-fires and loads the
  // fresh values, so a just-added client isn't queried before `client add` completes.
  useEffect(() => {
    if (view === "client" && selected && !isRunning) loadClientFields(selected);
  }, [selected, view, isRunning, syncTick]);
  useEffect(() => { setEditing(false); }, [selected]);

  // Safety net for domain changes: Drive is mounted but this client's project folder
  // isn't there (typically renamed to the new domain, mandos not updated yet). Just a
  // hint — the folder name is the one shown; nothing else is checked.
  // The same check feeds the status next to "Cloud-Projektordner": found / missing /
  // not checked (Drive unmounted) — every time the page opens, not only on request.
  const [cloudState, setCloudState] = useState<{ kind: "ok" | "missing" | "unmounted"; folder: string } | null>(null);
  useEffect(() => {
    if (view !== "client" || !selected || isRunning) return;
    let stale = false;
    invoke<CloudInfo>("cloud_info", { name: selected })
      .then((c) => {
        if (stale) return;
        const folder = c.path.split("/").pop() || c.path;
        setCloudState({ kind: c.available ? "ok" : c.base_available ? "missing" : "unmounted", folder });
      })
      .catch(() => { if (!stale) setCloudState(null); }); // no folder/domain set, no cloud base: nothing to say
    return () => { stale = true; };
  }, [selected, view, isRunning, syncTick]);
  useEffect(() => { setCloudState(null); }, [selected]);
  useEffect(() => {
    if (view !== "client" || !selected || isRunning || !keys?.chosen || keys.missing) return;
    if (!keyChecks[selected] && clients.includes(selected)) checkKeys(selected);
  }, [selected, view, isRunning, keys?.chosen, keyChecks, clients.join("|")]);
  // A customer's page shows your key on every server (checked once per session).
  useEffect(() => {
    if (view !== "customer" || !selGroup || isRunning || !keys?.chosen || keys.missing) return;
    for (const c of selGroup.servers) if (!keyChecks[c.name]) checkKeys(c.name);
  }, [openCustomer, view, isRunning, keys?.chosen, keyChecks, clients.join("|")]);
  useEffect(() => { if (keyAsk && keyAsk.client !== selected) setKeyAsk(null); }, [selected]);
  const missingFolder = cloudState?.kind === "missing" ? cloudState.folder : null;

  // Backend event stream (logs + finished). The `cancelled` guard prevents the
  // classic React.StrictMode double-listener (which doubles every logged line).
  useEffect(() => {
    let cancelled = false;
    const unlisteners: Array<() => void> = [];
    async function setup() {
      const un1 = await listen<string>("mandos-log", (e) => {
        setLogs((p) => p + e.payload);
        if (pending.current) pending.current.out += e.payload;
      });
      const un2 = await listen<number | null>("mandos-finished", (e) => {
        const p = pending.current;
        pending.current = null;
        p?.done({ code: e.payload ?? null, output: p.out });
        // Flipping isRunning false re-fires the field-load effect for the selected client.
        setIsRunning(false);
        refreshClients();
        loadConfig();
        loadKeys();
      });
      if (cancelled) { un1(); un2(); return; }
      unlisteners.push(un1, un2);
    }
    setup();
    return () => { cancelled = true; unlisteners.forEach((u) => u()); };
  }, []);

  // ---- command helpers ----------------------------------------------------

  // Streaming command (add/remove/setup-key/ssh/config-init): the runner emits
  // mandos-finished (with the exit code), which clears isRunning + refreshes. Resolves
  // with the code and the command's output; the result bar shows the outcome — the
  // generic one for the command, unless the caller judges it itself (`custom`).
  const runStream = async (args: string[], custom?: { running: Outcome }): Promise<RunResult | null> => {
    if (isRunning) return null;
    setIsRunning(true);
    const spec = describe(args);
    setResult(custom?.running || runningOutcome(spec.context, spec.running));
    const done = new Promise<RunResult>((resolve) => { pending.current = { out: "", done: resolve }; });
    try {
      await invoke("run_mandos", { args });
    } catch (err: any) {
      pending.current = null;
      log(`\n[GUI-Fehler] Befehl konnte nicht gestartet werden: ${err}\n`);
      setResult({ status: "err", context: spec.context, title: "Der Befehl konnte nicht gestartet werden", text: String(err) });
      setIsRunning(false);
      return null;
    }
    const r = await done;
    if (!custom) setResult(genericOutcome(args, r));
    return r;
  };

  // ---- the profile card's actions (each judged into a result card) ---------

  const testSsh = async (name = selected) => {
    if (!name) return;
    const target = orig.ssh || sel?.ssh || "";
    const r = await runStream(["ssh", name, "--", "uname", "-a"],
      { running: runningOutcome(`SSH-Test · ${name}`, "SSH-Verbindung wird geprüft …", `Verbindung zu ${target.split("@").pop()}`) });
    if (!r) return;
    finish(sshOutcome(name, target, isMstudio(target), r, {
      retry: () => testSsh(name),
      installKey: () => installKey(name),
      copy: () => { copyText(`mandos ssh ${name}\n${r.output}`); },
    }), { client: name, action: "ssh" });
    // A key installed outside mandos (ssh-copy-id by hand) shows up right away.
    if (r.code === 0 && keys?.chosen) checkKeys(name);
  };

  const installKey = async (name = selected, target = orig.ssh || sel?.ssh || "", asked = false): Promise<RunResult | null> => {
    if (!name) return null;
    if (!asked && needsKeyChoice(keys)) {
      // Several keys, none chosen: ask once (on the page), then install.
      setSelected(name);
      setView("client");
      setKeyAsk({ client: name, pick: suggestedKey(keys) });
      return null;
    }
    setKeyAsk(null);
    const r = await runStream(["client", "setup-key", name],
      { running: runningOutcome(`Schlüssel installieren · ${name}`, "Schlüssel wird installiert …", "Falls nötig, fragt gleich ein Dialog nach dem Server-Passwort.") });
    if (!r) return null;
    finish(keyOutcome(name, target, r, { retry: () => installKey(name, target) }), { client: name, action: "key" });
    if (r.code === 0) checkKeys(name);
    return r;
  };

  // One of your OTHER keys off a server, so only your key for client servers stays.
  const removeOtherKey = async (name: string, key: string) => {
    const r = await runStream(["client", "remove-key", name, key]);
    if (!r) return;
    if (r.code === 0 && /nothing to remove/.test(r.output)) {
      setResult({ status: "warn", context: `Schlüssel · ${name}`, title: `${key} stand gar nicht in authorized_keys`,
        text: "Es wurde nichts entfernt. Die Liste wird neu geprüft." });
    }
    checkKeys(name);
  };

  // ---- client detail actions ----------------------------------------------

  const changed: Record<string, string> = {};
  for (const f of FIELDS) {
    const cur = (fields[f.key] || "").trim();
    const was = (orig[f.key] || "").trim();
    if (cur !== was) changed[f.key] = cur;
  }
  // Team clients: the access fields belong to the team file (read-only here, admins change
  // them right here). The names are everyone's own, edited next to the name itself.
  const isTeamClient = sel?.origin === "team";
  const dirty = !isTeamClient && Object.keys(changed).length > 0;
  const requiredOk = (fields.ssh || "").trim() !== "";

  const serverNameError = (v: string): string | null =>
    !NAME_RE.test(v) ? "Nur Kleinbuchstaben, Ziffern und Bindestriche (nicht am Anfang/Ende)."
    : clients.includes(v) ? `„${v}“ ist bereits vergeben.` : null;
  const customerNameError = (v: string): string | null =>
    v.length > 80 ? "Höchstens 80 Zeichen."
    : groups.some((g) => g !== selGroup && g.name.toLowerCase() === v.toLowerCase()) ? `„${v}“ heißt schon ein anderer Kunde.` : null;

  // Your own name for a server / customer (null = the team's again). Throws when refused.
  const renameServer = async (v: string | null) => {
    if (!selected || !sel) return;
    const id = sel.id;
    const context = `Name · ${sel.team_name || selected}`;
    try {
      log(await invoke<string>("run_sync", { args: ["client", "rename", selected, v ?? "--reset"] }));
      const now = await loadList();
      const name = now.find((c) => c.id === id)?.name || selected;
      setSelected(name);
      setResult({ status: "ok", context, title: v === null ? `Heißt wieder wie im Team: ${name}` : `Heißt bei dir jetzt ${name}`,
        text: sel.team_name && v !== null ? `Nur bei dir. „mandos ssh ${sel.team_name}“ funktioniert weiter.` : undefined });
    } catch (err: any) {
      log(`${err}\n`);
      setResult(syncErrorOutcome(context, "Der Name wurde nicht geändert", err));
      throw err;
    }
  };
  const renameCustomer = async (v: string | null) => {
    if (!selGroup?.id) return;
    const context = `Name · ${selGroup.team_name}`;
    try {
      log(await invoke<string>("run_sync", { args: ["customer", "rename", selGroup.id, v ?? "--reset"] }));
      await loadList();
      setResult({ status: "ok", context, title: v === null ? "Der Kunde heißt wieder wie im Team" : `Der Kunde heißt bei dir jetzt „${v}“`,
        text: v === null ? undefined : `Nur bei dir. Im Team bleibt es bei „${selGroup.team_name}“.` });
    } catch (err: any) {
      log(`${err}\n`);
      setResult(syncErrorOutcome(context, "Der Name wurde nicht geändert", err));
      throw err;
    }
  };

  const saveClient = async () => {
    if (!selected || !dirty || !requiredOk || isRunning) return;
    setIsRunning(true);
    const context = `Kundendaten · ${selected}`;
    try {
      const summary = await invoke<string>("save_client", { name: selected, changes: changed });
      log(`\n${summary}\n`);
      await loadClientFields(selected);
      await refreshClients();
      setEditing(false);
      setResult({ status: "ok", context, title: "Die Änderungen sind gespeichert" });
    } catch (err: any) {
      log(`\n[Fehler] Speichern fehlgeschlagen: ${err}\n`);
      setResult(syncErrorOutcome(context, "Die Änderungen wurden nicht gespeichert", err));
    } finally {
      setIsRunning(false);
    }
  };
  const cancelEdit = () => { setFields(orig); setEditing(false); };

  // Admins edit a team client's access fields right here — written to the team file
  // (for everyone), then pulled into this Mac's list at once.
  const adminEditsTeam = isTeamClient && !!config?.admin;
  const loadTeamEntry = async () => {
    if (!adminEditsTeam || !sel?.id) { setTeamEntry(null); return; }
    try {
      const es = await invoke<TeamEntry[]>("run_json", { args: ["team", "list", "--json"] });
      setTeamEntry(es.find((e) => e.id === sel.id) || null);
    } catch {
      setTeamEntry(null);
    }
  };
  useEffect(() => { if (view === "client") loadTeamEntry(); }, [view, sel?.id, adminEditsTeam]);
  const teamSaved = async () => {
    await refreshClients();
    await loadTeamEntry();
    setSyncTick((n) => n + 1); // reload the fields
    setEditing(false);
  };

  const checkCloud = async (name = selected) => {
    if (!name || isRunning) return;
    setIsRunning(true);
    setResult(runningOutcome(`Cloud-Prüfung · ${name}`, "Projektordner wird gesucht …"));
    log(`$ mandos cloud path/available ${name}\n`);
    try {
      const info = await invoke<CloudInfo>("cloud_info", { name });
      log(`Projektordner: ${info.path}\nErreichbar: ${info.available ? "ja" : "nein (Drive nicht eingehängt oder Projektordner fehlt)"}\n`);
      const local = clientList.find((c) => c.name === name)?.origin !== "team";
      finish(cloudOutcome(name, info, {
        retry: () => checkCloud(name),
        reveal: () => { revealItemInDir(info.path).catch((e) => log(`[Fehler] Finder: ${e}\n`)); },
        edit: () => { setSelected(name); setEditing(true); },
        canEdit: local || !!config?.admin,
      }), { client: name, action: "cloud" });
    } catch (err: any) {
      log(`[Fehler] ${err}\n`);
      finish(cloudErrorOutcome(name, String(err)), { client: name, action: "cloud" });
    } finally {
      setIsRunning(false);
    }
  };

  const doRemove = async () => {
    if (!confirmRemove) return;
    if (confirmInput !== confirmRemove) {
      alert(`Bestätigung fehlgeschlagen. Bitte „${confirmRemove}“ genau so eingeben.`);
      return;
    }
    const name = confirmRemove;
    setConfirmRemove(null);
    setConfirmInput("");
    if (selected === name) { setSelected(null); setView("config"); }
    await runStream(["client", "remove", name]);
  };

  // ---- new client ----------------------------------------------------------

  const addNameValid = NAME_RE.test(addName);
  const addNameTaken = clients.includes(addName);
  const addRequiredOk = (addFields.ssh || "").trim() !== "" && (!addWordPress || (addFields.wp_root || "").trim().startsWith("/"));
  const addKeyOk = !addInstallKey || !needsKeyChoice(keys) || (addKeyPick || suggestedKey(keys)) !== "";
  const addReady = addNameValid && !addNameTaken && addRequiredOk && addKeyOk;

  const submitAdd = async () => {
    if (!addReady || isRunning) return;
    if (addInstallKey && needsKeyChoice(keys)) {
      try {
        await chooseKey(addKeyPick || suggestedKey(keys));
      } catch (err: any) {
        log(`${err}\n`);
        setResult(syncErrorOutcome(`Neuer Zugang · ${addName}`, "Der Schlüssel wurde nicht übernommen", err));
        return;
      }
    }
    const args = ["client", "add", addName];
    for (const f of FIELDS) {
      if (!f.addFlag || (f.key === "wp_root" && !addWordPress)) continue;
      const v = (addFields[f.key] || "").trim();
      if (v !== "") args.push(`--${f.addFlag}`, v);
    }
    if (!addWordPress) args.push("--no-wordpress");
    if (!addInstallKey) args.push("--no-key");
    // Reset the form; the new client will appear after refresh, then select it.
    const newName = addName;
    setAddName("");
    setAddFields(emptyRecord());
    setAddInstallKey(true);
    await runStream(args);
    setSelected(newName);
    setView("client");
  };

  // ---- new team client (admins) ---------------------------------------------
  // One click: write the team file, pull the client in right away, open its page,
  // install the admin's own key there (if asked), then put the keys of everyone with
  // "alle Kunden" on it — no detour through the import, the Team-Datei or the key page.

  const addTeamClient = async (a: NewTeamClientArgs) => {
    const teamName = a.name;
    const what = a.customer ? "Neuer Server" : "Neuer Kunde";
    const r = await runStream(a.args);
    if (!r || r.code !== 0) return;
    const id = r.output.match(/\(id ([0-9a-f-]{8,})\)/)?.[1];
    // The import that runs after every command may still be busy — mandos serialises
    // imports, so this one simply waits for it (and then has nothing left to do).
    let local: ClientSummary | undefined;
    try {
      await invoke("run_json", { args: ["client", "import", "--auto", "--no-probe", "--json"] });
      const cl = await loadList();
      local = cl.find((c) => (id ? c.id === id : c.name === teamName));
    } catch (err: any) {
      log(`\n[Fehler] ${err}\n`);
    }
    if (!local) {
      setResult({ status: "warn", context: `${what} · ${teamName}`, title: `„${teamName}“ steht in der Team-Datei`,
        text: "Bei dir ist er noch nicht angekommen (z. B. weil es schon einen Kunden mit diesem Namen gibt). Schau unter „Vom Team importieren“.",
        next: [{ label: "Vom Team importieren", icon: "cloud_download", onClick: () => setView("import") }] });
      return;
    }
    setSelected(local.name);
    setView("client");
    // Fill in the rest: the scan installs the admin's key (it needs it to search) and
    // finds WordPress, domain and Drive folder; unambiguous answers go straight into
    // the team file, the rest is asked on the client's page.
    await scanClient({ client: local.name, teamName, scanTarget: a.scanTarget, port: a.port,
      phase: "scanning", steps: freshSteps(), auto: [], fresh: [], ask: null, what, sharedFolder: a.customer ? a.customer.cloud_folder : undefined });
    try { // whoever may reach every client, or every server of this customer, gets a key there
      const people = await invoke<PersonAccess[]>("run_json", { args: ["team", "people", "--json"] });
      if (!people.some((p) => reaches(p, undefined, local.customer_id))) return;
    } catch {
      return;
    }
    const context = `${what} · ${teamName}`;
    const push = async () => {
      setIsRunning(true);
      setResult(runningOutcome(context, "Schlüssel des Teams werden eingetragen …", "Wer alle Kunden oder diesen Kunden erreichen darf, bekommt seinen Schlüssel auf diesem Server."));
      try {
        const p = await invoke<Plan>("run_json", { args: ["team", "keys", "apply", "--yes", "--json"] });
        setResult(applyOutcome(context, `„${teamName}“ ist angelegt`, p, push));
      } catch (err: any) {
        log(`${err}\n`);
        setResult(syncErrorOutcome(context, `„${teamName}“ ist angelegt, die Schlüssel des Teams aber noch nicht eingetragen`, err));
      } finally {
        setIsRunning(false);
      }
    };
    await push();
  };

  // ---- a new team client's missing fields (`mandos server scan`) -------------

  const [completion, setCompletion] = useState<Completion | null>(null);

  // Pull the team file in at once (after a team write) and reload the page.
  const pullTeam = async () => {
    await invoke("run_json", { args: ["client", "import", "--auto", "--no-probe", "--json"] });
    await loadList();
    setSyncTick((n) => n + 1);
  };

  // One `mandos team edit` — "" for wp_root means "no WordPress site".
  const teamEdit = async (teamName: string, set: Record<string, string>) => {
    const args = ["team", "edit", teamName];
    for (const [k, v] of Object.entries(set)) {
      if (k === "wp_root" && v === "") args.push("--no-wordpress");
      else args.push(`--${k.replace(/_/g, "-")}`, v);
    }
    args.push("--json");
    log(`$ mandos ${args.join(" ")}\n`);
    await invoke("run_json", { args });
  };

  const scanClient = async (base: Completion) => {
    const context = `${base.what || "Neuer Kunde"} · ${base.client}`;
    let c: Completion = { ...base, phase: "scanning", steps: freshSteps(), scan: undefined, auto: [], fresh: [], ask: null, folders: undefined };
    if (!base.scanTarget) { // mStudio without the admin's own login
      setCompletion({ ...c, phase: "review", steps: { ...freshSteps(), reach: { state: "wait", text: "nicht untersucht – kein mStudio-Login eingetragen" } } });
      return;
    }
    setIsRunning(true);
    setCompletion(c);
    setResult(runningOutcome(context, "mandos untersucht den Server …",
      "WordPress-Verzeichnis, Live-Domain und Drive-Ordner. Fehlt dein Schlüssel dort noch, fragt gleich ein Dialog nach dem Server-Passwort."));
    const order: StepKey[] = ["reach", "login", "wordpress", "cloud"];
    const un = await listen<string>("mandos-progress", (e) => {
      const m = e.payload.match(/^scan: (reach|login|wordpress|cloud) /);
      if (!m) return;
      const k = m[1] as StepKey;
      setCompletion((cur) => {
        if (!cur || cur.phase !== "scanning") return cur;
        const steps = { ...cur.steps };
        order.forEach((o, i) => { if (i < order.indexOf(k) && steps[o].state === "run") steps[o] = { state: "ok", text: "" }; });
        if (steps[k].state === "wait") steps[k] = { state: "run", text: "" };
        if (k === "login" && /installing/.test(e.payload)) steps.login = { state: "run", text: "Dein Schlüssel fehlt dort noch – bitte im Dialog das Server-Passwort eingeben." };
        return { ...cur, steps };
      });
    });
    let s: ScanResult;
    try {
      s = await invoke<ScanResult>("run_json_progress", { args: ["server", "scan", base.scanTarget, "--json"] });
    } catch (err: any) {
      un();
      log(`[Fehler] ${err}\n`);
      setCompletion({ ...c, phase: "review", steps: { ...freshSteps(), reach: { state: "err", text: String(err) } } });
      setResult(syncErrorOutcome(context, "Die Server-Untersuchung lief nicht", err));
      setIsRunning(false);
      return;
    }
    un();
    const set: Record<string, string> = {};
    const auto: string[] = [];
    let ask: Completion["ask"] = null;
    if (s.reach === "ok" && s.port !== base.port) { set.port = s.port || "22"; auto.push(`Port ${s.port || "22"}`); }
    const w = s.pick >= 0 ? s.wordpress[s.pick] : null;
    if (w) {
      set.wp_root = w.root;
      auto.push(`WordPress ${w.root}`);
      if (w.domain) { set.domain = w.domain; auto.push(`Live-Domain ${w.domain}`); } else ask = "domain";
    } else if (s.searched) ask = "wp";
    // Another server of a customer: the Drive folder is the customer's, never the one
    // that fits this server's domain.
    const f = base.sharedFolder ? undefined : s.cloud || undefined;
    if (f?.exact) { set.cloud_folder = f.exact; auto.push(`Drive-Ordner „${f.exact}“ ✓`); }
    else if (!ask && f && f.mounted && f.domain) ask = "folder";
    c = { ...c, phase: "review", scan: s, steps: judgeSteps(s, /:\d+$/.test(base.scanTarget), undefined, base.sharedFolder), ask, folders: f, auto, fresh: Object.keys(set) };
    try {
      if (Object.keys(set).length) {
        await teamEdit(base.teamName, set);
        await pullTeam();
      }
      setCompletion(c);
      const failed = s.reach !== "ok" || !s.searched;
      setResult(failed
        ? { status: "warn", context, title: `„${base.client}“ ist angelegt, aber noch unvollständig`, text: "mandos konnte den Server nicht untersuchen – was fehlt, steht auf der Kundenseite." }
        : ask
        ? { status: "warn", context, title: "Fast fertig: eine Frage ist offen", text: <>{auto.length ? `Eingetragen: ${auto.join(" · ")}. ` : ""}Bitte auf der Kundenseite auswählen.</> }
        : { status: "ok", context, title: "Zugangsdaten vollständig", text: `Eingetragen, für alle: ${auto.join(" · ")}` });
    } catch (err: any) {
      log(`[Fehler] ${err}\n`);
      setCompletion({ ...c, auto: [], fresh: [] });
      setResult(syncErrorOutcome(context, "Gefunden, aber nicht in die Team-Datei geschrieben", err));
    } finally {
      setIsRunning(false);
    }
  };

  const applyCompletion = async (set: Record<string, string>, patch: Partial<Completion>, said: string) => {
    const cur = completion;
    if (!cur) return;
    const context = `${cur.what || "Neuer Kunde"} · ${cur.client}`;
    if (Object.keys(set).length === 0) {
      setCompletion({ ...cur, ...patch });
      if (said) setResult({ status: "ok", context, title: said });
      return;
    }
    setIsRunning(true);
    try {
      await teamEdit(cur.teamName, set);
      await pullTeam();
      setCompletion({ ...cur, ...patch, fresh: [...new Set([...cur.fresh, ...Object.keys(set)])], auto: [...cur.auto, said] });
      setResult({ status: "ok", context, title: "Gespeichert – für alle", text: said });
    } catch (err: any) {
      log(`[Fehler] ${err}\n`);
      setResult(syncErrorOutcome(context, "Nicht gespeichert", err));
    } finally {
      setIsRunning(false);
    }
  };

  // A folder found only through the live domain: write its name down (team clients:
  // in the team file, for everyone), so a later domain change can't lose it.
  const adoptFolder = async (folder: string) => {
    if (!selected || isRunning) return;
    const context = `Kundendaten · ${selected}`;
    setIsRunning(true);
    try {
      if (isTeamClient && teamEntry) {
        await teamEdit(teamEntry.name, { cloud_folder: folder });
        await pullTeam();
      } else {
        log(`\n${await invoke<string>("save_client", { name: selected, changes: { cloud_folder: folder } })}\n`);
        await loadClientFields(selected);
      }
      setResult({ status: "ok", context, title: `Drive-Ordner „${folder}“ eingetragen`, text: isTeamClient ? "In der Team-Datei – für alle." : undefined });
    } catch (err: any) {
      log(`[Fehler] ${err}\n`);
      setResult(syncErrorOutcome(context, "Nicht eingetragen", err));
    } finally {
      setIsRunning(false);
    }
  };

  // ---- config --------------------------------------------------------------

  const saveConfig = async () => {
    const args = ["config", "init"];
    if (cfgTeam.trim() !== "") args.push("--team-config", cfgTeam.trim());
    if (cfgCloud.trim() !== "") args.push("--cloud-base", cfgCloud.trim());
    if (cfgMstudio.trim() !== "") args.push("--mstudio-user", cfgMstudio.trim());
    args.push("--admin", cfgAdmin ? "yes" : "no");
    await runStream(args);
  };

  // ---- selection handlers --------------------------------------------------

  const selectClient = (name: string) => {
    if (isRunning) return;
    setSelected(name);
    setView("client");
  };
  // A customer with one server opens that server directly.
  const selectGroup = (g: CustomerGroup) => {
    if (isRunning) return;
    if (g.servers.length === 1) { selectClient(g.servers[0].name); return; }
    setOpenCustomer(groupKey(g));
    setView("customer");
  };
  const goAddServer = (g?: CustomerGroup) => { if (!isRunning && g?.id) { setAddTo(g); setView("team-new"); } };
  const goNew = () => { if (!isRunning) { setView("new"); } };
  const goTeamNew = () => { if (!isRunning) { setAddTo(null); setView("team-new"); } };
  const goConfig = () => { if (!isRunning) { setView("config"); } };
  const goImport = () => { if (!isRunning) { setView("import"); } };
  const goTeam = () => { if (!isRunning) { setView("team"); } };
  const goAccess = () => { if (!isRunning) { setView("access"); } };

  // ---- header text ---------------------------------------------------------

  // ---- the client page's field statuses -----------------------------------
  const comp = completion && completion.client === selected ? completion : null;
  const scanningHere = comp?.phase === "scanning";
  const fieldNote = (k: string): FactNote | undefined => {
    if (scanningHere && !orig[k]) return { tone: "busy", text: "wird gesucht …" };
    if (comp && comp.fresh.includes(k) && orig[k]) return { tone: "ok", text: "von mandos gefunden und eingetragen" };
    return undefined;
  };
  const cloudNote = (): FactNote | undefined => {
    if (scanningHere && !orig.cloud_folder) return { tone: "busy", text: "wird gesucht …" };
    if (!cloudState) return undefined; // nothing set to look for, or no Drive configured
    const canWrite = !isTeamClient || (adminEditsTeam && !!teamEntry);
    if (orig.cloud_folder) {
      return cloudState.kind === "ok" ? { tone: "ok", text: "✓ in Google Drive vorhanden" }
        : cloudState.kind === "missing" ? { tone: "err", text: "✕ in Google Drive nicht gefunden (umbenannt?)" }
        : { tone: "muted", text: "nicht geprüft – Google Drive ist nicht eingehängt" };
    }
    return cloudState.kind === "ok"
      ? { tone: "warn", text: `nicht eingetragen – der Ordner „${cloudState.folder}“ wird nur über die Live-Domain gefunden`,
          action: canWrite ? { label: "Eintragen", onClick: () => adoptFolder(cloudState.folder) } : undefined }
      : cloudState.kind === "missing" ? { tone: "err", text: `nicht eingetragen, und in Google Drive heißt keiner „${cloudState.folder}“` }
      : { tone: "muted", text: "nicht geprüft – Google Drive ist nicht eingehängt" };
  };

  // ---- your key on this client's server ------------------------------------
  const keyCheck = selected ? keyChecks[selected] : undefined;
  const kc = keyCheck && keyCheck !== "busy" ? keyCheck : null;
  const keyNote = (): FactNote | undefined => {
    if (!keys) return undefined;
    if (keys.missing) return { tone: "err", text: "die Schlüsseldatei fehlt – wähl in der Konfiguration einen anderen", action: { label: "Konfiguration", onClick: goConfig } };
    if (!keys.chosen) {
      return keys.keys.length > 1
        ? { tone: "warn", text: "noch nicht festgelegt – mandos fragt beim ersten Installieren einmal nach", action: { label: "Jetzt festlegen", onClick: goConfig } }
        : undefined;
    }
    if (keyCheck === "busy") return { tone: "busy", text: "wird geprüft …" };
    if (!kc) return undefined;
    const others = kc.others.map((o) => o.name).join(", ");
    switch (kc.status) {
      case "ok": return { tone: "ok", text: "✓ meldet sich an", action: { label: "Erneut prüfen", onClick: () => checkKeys(kc.client) } };
      case "missing":
        return kc.mstudio
          ? { tone: "warn", text: `mStudio nimmt ihn nicht – trag ${keys.chosen_name}.pub in deinem mStudio-Profil ein` }
          : { tone: "warn", text: `noch nicht auf dem Server${others ? ` – dort kommst du gerade mit ${others} rein` : ""}`,
              action: { label: "Jetzt installieren", onClick: () => installKey() } };
      case "host-key": return { tone: "err", text: "der Host-Schlüssel des Servers ist unbekannt oder hat sich geändert" };
      case "unreachable": return { tone: "muted", text: "nicht geprüft – der Server antwortet nicht", action: { label: "Erneut prüfen", onClick: () => checkKeys(kc.client) } };
      default: return undefined;
    }
  };

  const headerTitle = {
    client: `Kunde: ${selected}`, customer: "", new: "Neuer Zugang", "team-new": addTo ? `Server hinzufügen: ${addTo.name}` : "Neuer Kunde", import: "Vom Team importieren", team: "Team-Datei", access: "Personen & Schlüssel", config: "Konfiguration",
  }[view];
  const headerSubtitle = {
    client: "SSH-Zugang und Cloud-Zuordnung dieses Kunden verwalten",
    customer: "",
    new: "Ein SSH-Zugang nur für dich – kommt nicht in die Team-Datei, niemand sonst sieht ihn",
    "team-new": addTo ? "Ein weiterer Server für diesen Kunden – alle bekommen ihn automatisch" : "Einen Kunden fürs ganze Team anlegen – alle bekommen ihn automatisch",
    import: "Die Kunden des Teams in deine lokale Liste übernehmen – jederzeit wiederholbar",
    team: "Die geteilte Liste, aus der alle importieren (nur für Admins)",
    access: "Wer mit welchem Schlüssel auf welche Server darf – Änderungen gelten sofort (nur für Admins)",
    config: "Diesen Rechner mit Team-Datei, Google Drive und mStudio verbinden",
  }[view];

  // ---- field input helper --------------------------------------------------

  const FieldInput = (
    rec: Record<string, string>,
    setRec: (r: Record<string, string>) => void,
    f: FieldDef,
    editOnly: boolean,
  ) => (
    <label className="field-row" key={f.key}>
      <span className="field-label">
        {f.label}
        {f.required && <em className="req">*</em>}
        {editOnly && !f.addFlag && <span className="field-tag">nur Bearbeiten</span>}
      </span>
      <input
        className="field-input"
        type="text"
        value={rec[f.key] || ""}
        placeholder={f.placeholder}
        onChange={(e) => setRec({ ...rec, [f.key]: e.target.value })}
        spellCheck={false}
        autoCapitalize="off"
        autoCorrect="off"
      />
      <span className="field-hint">{f.hint}</span>
    </label>
  );

  const statusBadge = isRunning
    ? <div className="status-badge running"><span className="spinner" />Befehl läuft</div>
    : <div className="status-badge idle"><span className="dot" />Bereit</div>;

  return (
    <div className="app-container">
      {/* No title bar: these strips (and the page header) move the window. */}
      <div className="drag-strip" data-tauri-drag-region />
      {/* Sidebar */}
      <aside className="sidebar">
        <div className="sidebar-drag" data-tauri-drag-region />
        <div className="sidebar-header">
          <div className="app-brand">
            <img className="brand-logo" src="/mandos-logo-solo.png" alt="mandos" />
            <h1 className="brand-title">mandos</h1>
          </div>
        </div>

        <nav className="sidebar-nav">
          <div className="nav-section clients-section">
            <div className="section-header">
              <span>KUNDEN</span>
              <button onClick={() => { setKeyChecks({}); setHiddenOthers({}); refreshClients(); }} disabled={isRunning} className="refresh-btn" title="Kundenliste neu laden (und Schlüssel neu prüfen)">
                <Icon name="refresh" size={19} />
              </button>
            </div>
            {groups.length > 1 && <SortSwitch mode={sortMode} onChange={chooseSort} />}
            {clients.length > 1 && (
              <input ref={searchRef} className="client-search" type="search" value={query} placeholder="Kunde oder Server suchen  ⌘K" aria-label="Kunde oder Server suchen"
                onChange={(e) => setQuery(e.target.value)} spellCheck={false} autoCapitalize="off" autoCorrect="off"
                onKeyDown={(e) => {
                  if (e.key === "Escape") setQuery("");
                  if (e.key === "Enter" && shownGroups.length === 1) {
                    const g = shownGroups[0];
                    const hits = g.servers.filter((c) => serverMatches(c, q));
                    if (!groupMatches(g, q) && hits.length === 1) selectClient(hits[0].name); else selectGroup(g);
                  }
                }} />
            )}
            <div className="client-well">
            <div className="client-well-scroll">
            <ul className="nav-list">
              {shownGroups.map((g, i) => {
                const many = g.servers.length > 1;
                const active = (view === "client" || view === "customer") && selGroup === g;
                // The servers show under the open customer, and as search hits.
                const hits = q && !groupMatches(g, q) ? g.servers.filter((c) => serverMatches(c, q)) : g.servers;
                const single = many ? undefined : g.servers[0];
                // Small under the name: the team's name, or the server's when it says more.
                const sub = g.team_name && g.team_name !== g.name ? g.team_name
                  : single && single.name !== g.name ? single.name : "";
                return (
                  <li key={groupKey(g)}>
                    {showGroups && (i === 0 || i === localCount) && (
                      <div className="group-heading">{i === 0 ? "Eigene" : "Team"}</div>
                    )}
                    <button
                      className={`nav-item ${active && (view === "customer" || !many) ? "active" : ""}`}
                      onClick={() => selectGroup(g)}
                      disabled={isRunning}
                      title={isTeamGroup(g) ? "Aus dem Team" : "Nur auf diesem Mac"}
                    >
                      <span className="client-icon"><OriginIcon team={isTeamGroup(g)} /></span>
                      <span className="client-name">{g.name}{sub && <span className="nav-sub">{sub}</span>}</span>
                      {many && <span className="server-count" title={`${g.servers.length} Server`}>{g.servers.length}</span>}
                      {g.servers.some((c) => drift[c.name]) && <span className="drift-dot" title="Weicht vom Team ab – wird beim nächsten Import übernommen" />}
                    </button>
                    {many && (active || q) && (
                      <ul className="server-list">
                        {hits.map((c) => (
                          <li key={c.id || c.name}>
                            <button className={`nav-item ${view === "client" && selected === c.name ? "active" : ""}`} onClick={() => selectClient(c.name)} disabled={isRunning}>
                              <span className="client-name">{c.name}{c.team_name && c.team_name !== c.name && <span className="nav-sub">{c.team_name}</span>}</span>
                            </button>
                          </li>
                        ))}
                      </ul>
                    )}
                  </li>
                );
              })}
              {q && shownGroups.length === 0 && groups.length > 0 && <li className="empty-state">Nichts gefunden.</li>}
              {clients.length === 0 && !error && (
                <li className="empty-state">Noch keine Kunden – importiere die des Teams.</li>
              )}
              {error && <li className="error-state" title={error}>Registry konnte nicht geladen werden</li>}
            </ul>
            </div>
            </div>
          </div>

          <div className="nav-section system-section">
            <div className="section-header">SYSTEM</div>
            <ul className="nav-list">
              <li>
                <button className={`nav-item ${view === "import" ? "active" : ""}`} onClick={goImport} disabled={isRunning}>
                  <span className="client-icon"><Icon name="cloud_download" /></span>
                  <span>Vom Team importieren</span>
                </button>
              </li>
              {config?.admin && (
                <li>
                  <button className={`nav-item ${view === "team-new" ? "active" : ""}`} onClick={goTeamNew} disabled={isRunning}
                    title="Einen Kunden fürs ganze Team anlegen">
                    <span className="client-icon"><Icon name="cloud_add" /></span>
                    <span>Neuer Kunde</span>
                  </button>
                </li>
              )}
              <li>
                <button className={`nav-item ${view === "new" ? "active" : ""}`} onClick={goNew} disabled={isRunning}
                  title="Ein SSH-Zugang nur für dich – nicht in der Team-Datei">
                  <span className="client-icon"><Icon name="person_add" /></span>
                  <span className="nav-label">Neuer Zugang<span className="nav-sub">nur für dich</span></span>
                </button>
              </li>
              {config?.admin && (
                <li>
                  <button className={`nav-item ${view === "team" ? "active" : ""}`} onClick={goTeam} disabled={isRunning}>
                    <span className="client-icon"><Icon name="cloud_upload" /></span>
                    <span>Team-Datei</span>
                  </button>
                </li>
              )}
              {config?.admin && (
                <li>
                  <button className={`nav-item ${view === "access" ? "active" : ""}`} onClick={goAccess} disabled={isRunning}>
                    <span className="client-icon"><Icon name="key" /></span>
                    <span>Personen &amp; Schlüssel</span>
                  </button>
                </li>
              )}
              <li>
                <button className={`nav-item ${view === "config" ? "active" : ""}`} onClick={goConfig} disabled={isRunning}>
                  <span className="client-icon"><Icon name="settings" /></span>
                  <span>Konfiguration</span>
                </button>
              </li>
            </ul>
          </div>
        </nav>
      </aside>

      {/* Main */}
      <main className="main-content">
        <section className="actions-section">
          {/* The page head scrolls with the content (the console below is the only fixed
              part). The client page has its own head: the profile card. */}
          {update && (
            <div className="update-banner">
              <span>Update {update.version} verfügbar (du hast {update.current})</span>
              <button className="btn-primary" onClick={installUpdate} disabled={updating || isRunning}>
                {updating ? "Wird installiert …" : "Update installieren"}
              </button>
            </div>
          )}
          {!(view === "client" && selected) && !(view === "customer" && selGroup) && (
            <header className="content-header" data-tauri-drag-region>
              <div className="header-info" data-tauri-drag-region>
                <h2 className="current-title" data-tauri-drag-region>{headerTitle}</h2>
                <p className="current-subtitle" data-tauri-drag-region>{headerSubtitle}</p>
              </div>
              <div className="status-indicator">{statusBadge}</div>
            </header>
          )}

          {view === "customer" && selGroup && (
            <CustomerPage key={groupKey(selGroup)} group={selGroup} admin={!!config?.admin} isRunning={isRunning} keys={keys} keyChecks={keyChecks} badge={statusBadge}
              checkName={customerNameError} onRename={renameCustomer} onOpen={selectClient} onAddServer={() => goAddServer(selGroup)} />
          )}

          {/* ---- Client detail ("Steckbrief") ---- */}
          {view === "client" && selected && (
            <div className="detail">
              <div className="hero" data-tauri-drag-region>
                <div className="hero-top" data-tauri-drag-region>
                  <div className="hero-id" data-tauri-drag-region>
                    {selGroup?.id && (
                      <div className="hero-customer">
                        {selGroup.servers.length > 1
                          ? <><button className="hero-link" onClick={() => selectGroup(selGroup)}>‹ {selGroup.name}</button>{selGroup.team_name !== selGroup.name && <span className="orig-name">{selGroup.team_name}</span>}</>
                          : <>Kunde <InlineName small value={selGroup.name} original={selGroup.team_name} what="Kunde" check={customerNameError} onSave={renameCustomer} disabled={isRunning} /></>}
                      </div>
                    )}
                    <h2 className="hero-name" data-tauri-drag-region>
                      <InlineName value={selected} original={sel?.team_name} what="Server" check={serverNameError} onSave={renameServer} disabled={isRunning} />
                      <span className={`origin-badge ${isTeamClient ? "team" : "local"}`}>{isTeamClient ? "aus dem Team" : "nur lokal"}</span>
                    </h2>
                    <div className="hero-meta">
                      {orig.domain && (
                        <button className="hero-link" title={`https://${orig.domain}`} onClick={() => openUrl(`https://${orig.domain}`).catch(() => {})}>
                          {orig.domain}<Icon name="open_in_new" size={13} />
                        </button>
                      )}
                      {orig.ssh && <span className="mono" title={orig.ssh}>{orig.ssh}{sel?.port ? ` · Port ${sel.port}` : ""}</span>}
                      {keys?.chosen_name && !keys.missing && (
                        <span className="key-chip" title="Dein Schlüssel für Kundenserver – mandos meldet sich nur mit ihm an">
                          <Icon name="key" size={13} />{keys.chosen_name}
                        </span>
                      )}
                    </div>
                  </div>
                  <div className="hero-side">
                    {statusBadge}
                    <MoreMenu
                      disabled={isRunning}
                      items={[
                        { label: "SSH-Befehl kopieren", icon: "content_copy", onClick: () => copyText(`mandos ssh ${selected}`).then((ok) => ok && log(`[Kopiert] mandos ssh ${selected}\n`)) },
                        ...(sel?.id ? [{ label: "ID kopieren", icon: "content_copy" as const, onClick: () => copyText(sel.id!).then((ok) => ok && log(`[Kopiert] ${sel.id}\n`)) }] : []),
                        ...(config?.admin && selGroup?.id ? [{ label: "Server hinzufügen …", icon: "cloud_add" as const, separatorBefore: true, onClick: () => goAddServer(selGroup) }] : []),
                        { label: selGroup && selGroup.servers.length > 1 ? "Server entfernen …" : "Kunde entfernen …", icon: "delete", danger: true, separatorBefore: true, onClick: () => { setConfirmRemove(selected); setConfirmInput(""); } },
                      ]}
                    />
                  </div>
                </div>
                <div className="hero-actions">
                  <ActionButton
                    icon="terminal" label="SSH testen" cmd={`mandos ssh ${selected} -- uname -a`} disabled={isRunning}
                    tip="Prüft die SSH-Verbindung zum Server, indem ein harmloser Befehl ausgeführt wird."
                    mark={markOf("ssh")}
                    onClick={() => testSsh()}
                  />
                  <ActionButton
                    icon="cloud_done" label="Cloud prüfen" cmd={`mandos cloud path ${selected}`} disabled={isRunning}
                    tip="Zeigt den Projektordner dieses Kunden in Google Drive und ob er gerade erreichbar ist."
                    mark={markOf("cloud")}
                    onClick={() => checkCloud()}
                  />
                  <ActionButton
                    icon="key" label="Schlüssel installieren" cmd={`mandos client setup-key ${selected}`}
                    disabled={isRunning || isMstudio(orig.ssh || sel?.ssh)}
                    tip={isMstudio(orig.ssh || sel?.ssh)
                      ? "mStudio-Seite: dein Schlüssel liegt in deinem mStudio-Profil (Onboarding) – hier gibt es nichts zu installieren."
                      : `Installiert ${keys?.chosen_name && !keys.missing ? `deinen Schlüssel ${keys.chosen_name}` : "deinen SSH-Schlüssel"} auf dem Server (per ssh-copy-id). Falls ein Server-Passwort nötig ist, erscheint ein Passwort-Dialog.`}
                    mark={markOf("key")}
                    onClick={() => installKey()}
                  />
                </div>
              </div>

              {keyAsk && keyAsk.client === selected && keys && (
                <div className="detail-card completion">
                  <div className="card-head">
                    <div className="detail-card-title">{keys.missing ? "Dein Schlüssel fehlt: wähl einen anderen" : "Einmal festlegen: dein Schlüssel für Kundenserver"}</div>
                    <button className="btn-ghost" onClick={() => setKeyAsk(null)} disabled={isRunning}>Abbrechen</button>
                  </div>
                  <p className="form-hint">
                    Du hast {keys.keys.length} SSH-Schlüssel. mandos installiert ab jetzt <b>nur noch diesen einen</b> auf Kundenservern und meldet sich auch nur mit ihm an.
                    Ändern kannst du das jederzeit unter „Konfiguration“.
                  </p>
                  <KeyPicker keys={keys.keys} value={keyAsk.pick} onChange={(p) => setKeyAsk({ ...keyAsk, pick: p })} disabled={isRunning} name="key-ask" />
                  <div className="detail-actions">
                    <button className="btn-primary" disabled={!keyAsk.pick || isRunning} onClick={async () => {
                      const name = keyAsk.client;
                      try { await chooseKey(keyAsk.pick); } catch (err: any) {
                        log(`${err}\n`);
                        setResult(syncErrorOutcome("Dein Schlüssel", "Der Schlüssel wurde nicht übernommen", err));
                        return;
                      }
                      await installKey(name, orig.ssh || sel?.ssh || "", true);
                    }}>Festlegen und auf {keyAsk.client} installieren</button>
                  </div>
                </div>
              )}
              {kc && kc.status === "ok" && kc.others.length > 0 && !kc.mstudio && !hiddenOthers[selected] && (
                <div className="detail-card warn-card">
                  <div className="card-head">
                    <div className="detail-card-title">Noch {kc.others.length === 1 ? "ein Schlüssel" : `${kc.others.length} Schlüssel`} von dir auf dem Server</div>
                    <button className="btn-ghost" onClick={() => setHiddenOthers((h) => ({ ...h, [selected]: true }))} disabled={isRunning}>Lassen</button>
                  </div>
                  <p className="form-hint">
                    Auf <span className="mono">{kc.target}</span> kommst du außer mit <b className="mono">{kc.chosen}</b> auch mit diesen Schlüsseln rein.
                    Soll nur dein Schlüssel für Kundenserver drauf sein?
                  </p>
                  <div className="other-keys">
                    {kc.others.map((o) => (
                      <div key={o.name} className="key-line">
                        <span className="key-ic"><Icon name="key" size={18} /></span>
                        <div className="grow">
                          <b className="mono">{o.name}</b>
                          {o.team && <div className="choice-m">Steht in der Team-Datei bei „{o.team}“ – hat ein Admin ihn dort eingetragen, entfernt ihn auch nur ein Admin.</div>}
                        </div>
                        <button className="btn-primary" onClick={() => removeOtherKey(selected, o.name)} disabled={isRunning}>Vom Server entfernen</button>
                      </div>
                    ))}
                  </div>
                  <p className="form-hint">
                    Entfernt wird nur die Zeile mit genau diesem Schlüssel; alles andere in <span className="mono">authorized_keys</span> bleibt, wie es ist.
                    mandos legt vorher eine Sicherung an und stellt sie wieder her, falls du danach nicht mehr reinkommst.
                  </p>
                </div>
              )}
              {comp && (
                <ClientCompletion
                  key={comp.client}
                  c={comp}
                  isRunning={isRunning}
                  onApply={applyCompletion}
                  onRescan={() => scanClient(comp)}
                  onDismiss={() => setCompletion(null)}
                  onEdit={() => setEditing(true)}
                />
              )}
              {missingFolder && !comp && (
                <div className="detail-card warn-card">
                  <div className="detail-card-title">Drive-Ordner nicht gefunden</div>
                  <p className="form-hint">
                    Im Google Drive gibt es keinen Projektordner „{missingFolder}“. Wurde er umbenannt, z.&nbsp;B. nach einem Domainwechsel?{" "}
                    {!isTeamClient
                      ? "Trag den neuen Namen über „Bearbeiten“ bei „Cloud-Projektordner“ ein."
                      : config?.admin
                      ? "Trag den neuen Namen über „Bearbeiten“ bei „Cloud-Projektordner“ (und ggf. die neue Live-Domain) ein – das gilt dann für alle."
                      : "Sag einem Admin Bescheid, damit er den neuen Ordnernamen in mandos einträgt."}
                  </p>
                </div>
              )}
              {drift[selected] && (
                <div className="detail-card warn-card">
                  <div className="detail-card-title">Weicht vom Team ab</div>
                  {drift[selected].map((c) => (
                    <div key={c.Key} className="mono small">{c.Key}: {c.From || "—"} → {c.To}</div>
                  ))}
                  <p className="form-hint">Der nächste Import übernimmt die Werte des Teams.</p>
                  <div className="detail-actions"><button className="btn-primary" onClick={goImport} disabled={isRunning}>Zum Import</button></div>
                </div>
              )}

              <div className="detail-card">
                <div className="card-head">
                  <div className="detail-card-title">Kundendaten</div>
                  {editing ? (
                    <button className="btn-ghost" onClick={cancelEdit} disabled={isRunning}>Abbrechen</button>
                  ) : (!isTeamClient || (adminEditsTeam && teamEntry)) && (
                    <button className="btn-ghost" onClick={() => setEditing(true)} disabled={isRunning}><Icon name="edit" size={15} />Bearbeiten</button>
                  )}
                </div>

                {!editing && (
                  <div className="facts-wrap">
                    <div className="facts">
                      <div className="fact-list">
                        <div className="fact-head">Verbindung</div>
                        <Fact label="Server-Art" value={isMstudio(orig.ssh) ? "mittwald mStudio" : "Agenturserver"} copy={false} mono={false} />
                        <Fact label="SSH-Ziel" value={orig.ssh} />
                        {sel?.port && <Fact label="Port" value={sel.port} />}
                        {keys && (
                          <Fact label="Dein Schlüssel" copy={false}
                            value={keys.missing ? "" : keys.chosen_name || (keys.keys.length === 1 ? keys.keys[0].name : "")}
                            empty={keys.missing ? "fehlt" : keys.keys.length === 0 ? "noch keiner – mandos legt beim Installieren einen an" : "noch nicht festgelegt"}
                            note={keyNote()} />
                        )}
                      </div>
                      <div className="fact-list">
                        <div className="fact-head">Website &amp; Ablage</div>
                        <Fact label="WordPress-Verzeichnis" value={orig.wp_root} empty={scanningHere ? "" : "keine WordPress-Seite"} note={fieldNote("wp_root")} />
                        <Fact label="Live-Domain" value={orig.domain} empty={scanningHere ? "" : undefined} note={fieldNote("domain")} />
                        <Fact label="Cloud-Projektordner" value={orig.cloud_folder} empty={scanningHere ? "" : undefined} note={cloudNote()} />
                      </div>
                    </div>
                  </div>
                )}

                {editing && isTeamClient && adminEditsTeam && teamEntry && (
                  <>
                    <div className="sub-head">
                      <h4>Zugang &amp; Ablage</h4>
                      <span className="origin-badge team">Team-Datei – gilt für alle</span>
                    </div>
                    <p className="form-hint">
                      Du bist Admin: Änderungen hier landen in der Team-Datei, bei dir sofort und bei allen anderen automatisch, sobald sie mandos öffnen oder wieder nach vorne holen.
                      {selGroup && selGroup.servers.length > 1 && ` Der Cloud-Projektordner gehört dem Kunden: Er ändert sich auch für ${selGroup.servers.filter((c) => c.name !== selected).map((c) => c.name).join(", ")}.`}
                    </p>
                    <TeamEntryEditor
                      entry={teamEntry}
                      isRunning={isRunning}
                      log={log}
                      report={setResult}
                      onSaved={teamSaved}
                    />
                  </>
                )}

                {editing && !isTeamClient && (
                  <>
                    <div className="field-grid">{FIELDS.map((f) => FieldInput(fields, setFields, f, true))}</div>
                    {!requiredOk && <span className="form-hint error">Das SSH-Ziel darf nicht leer sein.</span>}
                    <div className="detail-actions">
                      <button className="btn-primary" onClick={saveClient} disabled={!dirty || !requiredOk || isRunning}>
                        Speichern
                      </button>
                    </div>
                  </>
                )}
                {isTeamClient && !editing && !(adminEditsTeam && teamEntry) && (
                  <p className="form-hint team-managed lock-hint">
                    <Icon name="lock" size={14} />
                    {adminEditsTeam
                      ? "Die Daten kommen aus der Team-Datei – die ist gerade nicht erreichbar (Drive eingehängt?), deshalb hier nur zum Ansehen."
                      : "SSH-Ziel, Verzeichnis, Domain und Ordner pflegt ein Admin in der Team-Datei – Änderungen kommen automatisch bei dir an."}
                  </p>
                )}

                {sel?.id && <p className="form-hint mono small">ID {sel.id}</p>}
              </div>
            </div>
          )}

          {/* ---- New client ---- */}
          {view === "new" && (
            <div className="detail">
              <div className="detail-card">
                <div className="sub-head"><h4>Nur für dich</h4><span className="origin-badge local">nur lokal</span></div>
                <p className="form-hint">
                  Ein SSH-Zugang, den nur du auf diesem Mac brauchst – z. B. ein eigener Testserver. Er kommt nicht in die Team-Datei,
                  Kolleg:innen sehen ihn nicht, und es werden keine Schlüssel für andere eingetragen.{" "}
                  {config?.admin
                    ? <>Ein Kunde fürs ganze Team? <button className="link-btn" onClick={goTeamNew} disabled={isRunning}>Neuer Kunde</button></>
                    : "Kunden des Teams legt ein Admin an – sie kommen dann automatisch zu dir."}
                </p>
                <label className="field-row">
                  <span className="field-label">Name<em className="req">*</em></span>
                  <input
                    className="field-input"
                    type="text"
                    value={addName}
                    placeholder="z. B. acme"
                    onChange={(e) => setAddName(e.target.value)}
                    spellCheck={false}
                    autoCapitalize="off"
                    autoCorrect="off"
                    autoFocus
                  />
                  {addName.length > 0 && !addNameValid && (
                    <span className="field-hint error">Nur Kleinbuchstaben, Ziffern und Bindestriche (nicht am Anfang/Ende).</span>
                  )}
                  {addNameValid && addNameTaken && (
                    <span className="field-hint error">„{addName}“ ist bereits vergeben.</span>
                  )}
                  {!(addName.length > 0 && !addNameValid) && !(addNameValid && addNameTaken) && (
                    <span className="field-hint">Kurzer, eindeutiger Name – so heißt der Zugang in deiner Liste und in <code>mandos ssh &lt;name&gt;</code>.</span>
                  )}
                </label>
                <label className="checkbox-row">
                  <input type="checkbox" checked={addWordPress} onChange={(e) => setAddWordPress(e.target.checked)} />
                  <span>WordPress-Seite</span>
                </label>
                <div className="field-grid">
                  {FIELDS.filter((f) => f.addFlag && (addWordPress || f.key !== "wp_root")).map((f) => FieldInput(addFields, setAddFields, f, false))}
                </div>
                <label className="checkbox-row">
                  <input type="checkbox" checked={addInstallKey} onChange={(e) => setAddInstallKey(e.target.checked)} />
                  <span>Deinen Schlüssel jetzt installieren (ssh-copy-id)</span>
                </label>
                {addInstallKey && keys && (needsKeyChoice(keys) ? (
                  <div className="field-row">
                    <span className="field-label">Dein Schlüssel für Kundenserver<em className="req">*</em></span>
                    <span className="field-hint">Einmal festlegen – gilt dann für alle Kunden. Nur dieser Schlüssel kommt auf Server, und mandos meldet sich nur mit ihm an.</span>
                    <KeyPicker keys={keys.keys} value={addKeyPick || suggestedKey(keys)} onChange={setAddKeyPick} disabled={isRunning} name="add-key" />
                  </div>
                ) : keys.chosen ? <KeyLine keys={keys} onChange={goConfig} /> : null)}
                <div className="detail-actions">
                  <button className="btn-primary" onClick={submitAdd} disabled={!addReady || isRunning}>
                    Zugang anlegen
                  </button>
                </div>
              </div>
            </div>
          )}

          {view === "import" && (
            <ImportView runStream={runStream} isRunning={isRunning} config={config} takenNames={clients} goConfig={goConfig} />
          )}

          {view === "team-new" && config?.admin && (
            <NewTeamClient key={addTo?.id || "new"} customer={addTo} isRunning={isRunning} mstudioUser={config?.mstudio_user || ""} onAdd={addTeamClient} goLocal={goNew}
              keys={keys} onChooseKey={chooseKey} goConfig={goConfig} />
          )}

          {view === "team" && config?.admin && (
            <TeamView runStream={runStream} isRunning={isRunning} clients={clientList} log={log} report={setResult} onChanged={refreshClients} onNew={goTeamNew} />
          )}

          {view === "access" && config?.admin && (
            <AccessView isRunning={isRunning} log={log} report={setResult} />
          )}

          {/* ---- Config ---- */}
          {view === "config" && (
            <div className="detail">
              <div className="detail-card">
                <div className="detail-card-title">Aktuelle Konfiguration</div>
                <dl className="config-list">
                  <div className="config-row">
                    <dt>Lokale Datei</dt>
                    <dd><code>{config?.local || "…"}</code></dd>
                  </div>
                  <div className="config-row">
                    <dt>Deine Kunden</dt>
                    <dd><code>{config?.clients || "…"}</code></dd>
                  </div>
                  <div className="config-row">
                    <dt>Team-Datei (Import-Quelle)</dt>
                    <dd>
                      <code>{config?.team_config || "(keine)"}</code>
                      {config && config.team_status !== "none" && (
                        <span className={`cfg-badge ${config.team_status === "ok" ? "ok" : "bad"}`}>
                          {config.team_status === "ok" ? "erreichbar" : "fehlt (Drive nicht eingehängt?)"}
                        </span>
                      )}
                    </dd>
                  </div>
                  <div className="config-row">
                    <dt>Cloud-Basis</dt>
                    <dd><code>{config?.cloud_base || "(nicht gesetzt)"}</code></dd>
                  </div>
                  <div className="config-row">
                    <dt>mStudio-Login</dt>
                    <dd><code>{config?.mstudio_user || "(nicht gesetzt)"}</code></dd>
                  </div>
                  <div className="config-row">
                    <dt>Dein Schlüssel</dt>
                    <dd><code>{keys?.chosen || "(nicht festgelegt)"}</code></dd>
                  </div>
                </dl>
              </div>

              <div className="detail-card">
                <div className="detail-card-title">Dein Schlüssel für Kundenserver</div>
                <p className="form-hint">
                  Nur dieser Schlüssel kommt auf Kundenserver, und mandos meldet sich nur mit ihm an – auch bei <span className="mono">mandos ssh</span>
                  {" "}und <span className="mono">mandos wp</span>. Deine anderen Schlüssel (GitHub, Deploy, privat) bleiben, wo sie sind.
                  {" "}Für mStudio-Seiten muss sein öffentlicher Teil in deinem mStudio-Profil stehen.
                </p>
                {keys?.missing && <p className="form-hint error">Die gewählte Datei <code>{keys.chosen}</code> gibt es nicht mehr – wähl einen anderen Schlüssel.</p>}
                {!keys ? null : keys.keys.length === 0 ? (
                  <p className="form-hint">Noch kein SSH-Schlüssel in <code>~/.ssh</code> – mandos legt beim ersten Installieren <code>~/.ssh/id_ed25519</code> an.</p>
                ) : (
                  <KeyPicker keys={keys.keys} value={keys.missing ? "" : keys.chosen} onChange={chooseKeyReported} disabled={isRunning} name="cfg-key" />
                )}
                {keys?.chosen && !keys.missing && (
                  <div className="detail-actions">
                    <button className="btn-ghost" onClick={() => runStream(["client", "setup-key", "--all"])} disabled={isRunning}>
                      <Icon name="key" size={15} />Auf alle Server bringen, wo er fehlt
                    </button>
                  </div>
                )}
              </div>

              <div className="detail-card">
                <div className="detail-card-title">Einrichten</div>
                <div className="field-grid">
                  <label className="field-row">
                    <span className="field-label">Team-Datei</span>
                    <input
                      className="field-input"
                      type="text"
                      value={cfgTeam}
                      placeholder="/…/Google Drive/…/mandos/mandos.team.yml"
                      onChange={(e) => setCfgTeam(e.target.value)}
                      spellCheck={false}
                    />
                    <span className="field-hint">Pfad zur mandos.team.yml in Google Drive – die Liste, aus der du importierst. mandos schreibt sie nur über die Admin-Funktionen.</span>
                  </label>
                  <label className="field-row">
                    <span className="field-label">Cloud-Basis</span>
                    <input
                      className="field-input"
                      type="text"
                      value={cfgCloud}
                      placeholder="/…/Google Drive/…/LIVE_WEB"
                      onChange={(e) => setCfgCloud(e.target.value)}
                      spellCheck={false}
                    />
                    <span className="field-hint">Projekte-Wurzel in Drive – darunter liegen die Kunden-Projektordner.</span>
                  </label>
                  <label className="field-row">
                    <span className="field-label">mStudio-Login</span>
                    <input
                      className="field-input"
                      type="text"
                      value={cfgMstudio}
                      placeholder="vorname@agentur.de"
                      onChange={(e) => setCfgMstudio(e.target.value)}
                      spellCheck={false}
                    />
                    <span className="field-hint">Dein mittwald-mStudio-Login (E-Mail). Er steht vorn in jedem mStudio-SSH-Ziel: &lt;Login&gt;@&lt;App&gt;@ssh.….project.host</span>
                  </label>
                </div>
                <label className="checkbox-row">
                  <input type="checkbox" checked={cfgAdmin} onChange={(e) => setCfgAdmin(e.target.checked)} />
                  <span>Admin: dieser Rechner darf die Team-Datei ändern</span>
                </label>
                <div className="detail-actions">
                  <button className="btn-primary" onClick={saveConfig} disabled={isRunning}>
                    Speichern
                  </button>
                </div>
              </div>
            </div>
          )}
        </section>

        {/* Result bar: the outcome of the last action in plain words + the full terminal. */}
        <ResultBar result={result} running={isRunning} logs={logs} onDismiss={() => setResult(null)} onClear={() => setLogs("")} />
      </main>

      {/* Remove confirmation overlay */}
      {confirmRemove && (
        <div className="modal-backdrop" onClick={() => setConfirmRemove(null)}>
          <div className="confirm-overlay" onClick={(e) => e.stopPropagation()}>
            <div className="confirm-card">
              <h3>⚠️ {(customerOf(confirmRemove)?.servers.length || 1) > 1 ? "Server" : "Kunde"} entfernen</h3>
              <p>
                Du bist dabei, <strong>{confirmRemove}</strong> aus deiner Kundenliste zu löschen.
              </p>
              <p className="confirm-desc">Der Projektordner in Google Drive bleibt unberührt. Der Eintrag (SSH-Zugang, Cloud-Zuordnung) geht verloren.</p>
              <div className="confirm-form">
                <label htmlFor="confirm-input">Zum Bestätigen bitte <strong>{confirmRemove}</strong> eingeben:</label>
                <input
                  id="confirm-input"
                  type="text"
                  value={confirmInput}
                  onChange={(e) => setConfirmInput(e.target.value)}
                  placeholder={confirmRemove}
                  autoFocus
                />
                <div className="confirm-buttons">
                  <button className="btn-cancel" onClick={() => setConfirmRemove(null)}>Abbrechen</button>
                  <button className="btn-danger" onClick={doRemove} disabled={confirmInput !== confirmRemove}>
                    Entfernen
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

export default App;
