// Shapes of the mandos CLI's --json output (not part of its frozen contract — kept in
// sync with cmd/mandos by hand) and of the Tauri backend's own structs.

export interface ClientSummary {
  name: string;
  id?: string;
  origin?: string; // "team" = linked to the team file by id
  ssh?: string;
  port?: string;
  wp_root?: string;
  domain?: string;
  cloud_folder?: string;
  team_name?: string;   // the team's name (≠ name: you renamed it)
  customer_id?: string;
  customer?: string;    // the customer's name as shown here
}

// `mandos customer list --json`: the sidebar. A client without a customer comes as a
// group of its own (no id).
export interface CustomerGroup {
  id?: string;
  name: string;        // yours, else the team's
  team_name?: string;  // none = a private client
  cloud_folder?: string;
  servers: ClientSummary[];
}

// `mandos team customer list --json` ([] = the team file has no customers yet).
export interface TeamCustomer {
  id: string;
  name: string;
  cloud_folder?: string;
  servers: string[];
  problem?: string;
}

// `mandos team people --json` (what the pages here need of it).
export interface PersonAccess {
  name: string;
  all: boolean;
  access: { id: string; name: string }[];    // single servers
  customers: { id: string; name: string }[]; // whole customers
}
export const reaches = (p: PersonAccess, server?: string, customer?: string) =>
  p.all || (!!server && p.access.some((a) => a.id === server)) || (!!customer && p.customers.some((c) => c.id === customer));

export interface Change {
  Key: string;
  From: string;
  To: string;
}

// One row of `mandos client import --dry-run --json` (action = the plan kind) or of a
// real import (action = what happened).
export interface ImportRow {
  action: string; // create | update | unchanged | clash | gone | ignored | need-mstudio | invalid
  name: string;
  team_name?: string;
  id?: string;
  ssh?: string;
  changes?: Change[];
  note?: string;
}

export interface TeamEntry {
  name: string;
  id?: string;
  ssh?: string;
  mstudio?: string;
  port?: string;
  wp_root?: string;
  domain?: string;
  cloud_folder?: string;
  problem?: string;
  local_name?: string;
  customer_id?: string;
  customer?: string; // the customer's team name
}

export interface ConfigInfo {
  local: string;
  clients: string;
  team_config: string;
  team_status: string; // ok | missing | none
  cloud_base: string;
  mstudio_user: string;
  admin: boolean;
}

// A customer's servers, the group's key in lists, and what the search looks at.
export const groupKey = (g: CustomerGroup) => g.id || g.servers[0]?.id || g.name;
export const serverMatches = (c: ClientSummary, q: string) =>
  [c.name, c.team_name, c.domain, c.ssh].some((v) => !!v && v.toLowerCase().includes(q));
export const groupMatches = (g: CustomerGroup, q: string) =>
  [g.name, g.team_name, g.cloud_folder].some((v) => !!v && v.toLowerCase().includes(q));

// "ksk" → "ksk-2026": neutral server names (a role like -live is wrong after the switch).
export const suggestServerName = (customer: string, taken: string[]) => {
  const base = `${customer}-${new Date().getFullYear()}`;
  let n = base;
  for (let i = 2; taken.includes(n); i++) n = `${base}-${i}`;
  return n;
};

export const NAME_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

export const isMstudio = (ssh?: string) => !!ssh && /\.project\.host$/i.test(ssh.slice(ssh.lastIndexOf("@") + 1));

export type RunStream = (args: string[]) => Promise<unknown>;

// `mandos server scan --json` / `mandos cloud folders --json`.
export interface ScanWP {
  root: string;
  version: string;
  url: string;
  domain: string;
  copy: boolean;
}

export interface FolderSuggest {
  base: string;     // cloud_base ("" = not configured)
  mounted: boolean; // Google Drive is mounted
  domain: string;
  exact: string;    // the folder named like the domain ("" = none)
  matches: string[];
}

export interface ScanResult {
  target: string;
  port: string; // "" = 22
  reach: "ok" | "unreachable";
  reach_error?: string;
  login: "ok" | "installed" | "missing" | "mstudio" | "failed" | "timeout" | "skipped";
  login_error?: string;
  searched: boolean;
  wordpress: ScanWP[];
  wordpress_error?: string;
  pick: number; // the one real install, -1 = none or several
  domain: string;
  cloud: FolderSuggest | null;
}

// What people paste as an SSH login: user@host, user@host:2222, ssh://user@host:2222,
// "ssh -p 2222 user@host", "ssh -l user host". Port "" = 22. null = no user@host in it.
export function parseLogin(s: string): { target: string; port: string } | null {
  let f = s.trim().split(/\s+/).filter(Boolean);
  if (f[0] === "ssh") f = f.slice(1);
  let port = "", user = "", dest = "";
  for (let i = 0; i < f.length; i++) {
    const a = f[i];
    if (a === "-p" && f[i + 1]) { port = f[++i]; continue; }
    if (/^-p\d+$/.test(a)) { port = a.slice(2); continue; }
    if (a === "-l" && f[i + 1]) { user = f[++i]; continue; }
    if (/^-[iJoFEbcDeLmOQRSWw]$/.test(a)) { i++; continue; }
    if (a.startsWith("-")) continue;
    if (!dest) dest = a;
  }
  dest = dest.replace(/^ssh:\/\//, "").replace(/\/$/, "");
  const at = dest.lastIndexOf("@");
  if (at >= 0) { user = dest.slice(0, at); dest = dest.slice(at + 1); }
  const m = dest.match(/^(.*):(\d+)$/);
  if (m) { dest = m[1]; port = m[2]; }
  if (!user || !/^[A-Za-z0-9.-]+\.[A-Za-z]{2,}$/.test(dest)) return null;
  if (port && !(+port >= 1 && +port <= 65535)) return null;
  return { target: `${user}@${dest}`, port: port === "22" ? "" : port };
}

// `mandos key list --json`: the user's SSH keys and which one is theirs for client
// servers (the only one mandos installs and logs in with).
export interface KeyInfo {
  name: string;
  path: string;
  type: string;
  comment?: string;
  fingerprint?: string;
  chosen: boolean;
  team?: string; // a person in the team file holds this public key
}
export interface KeyList {
  chosen: string;      // private key path, "" = none chosen
  chosen_name: string;
  missing: boolean;    // chosen, but the file is gone
  keys: KeyInfo[];
}
// A choice is needed before a key is installed: several keys, none (valid) chosen.
export const needsKeyChoice = (k: KeyList | null) => !!k && (k.missing || (!k.chosen && k.keys.length > 1));

// `mandos client keys <name> --json`
export interface KeyCheck {
  client: string;
  target: string;
  mstudio: boolean;
  chosen: string;
  status: "ok" | "missing" | "unreachable" | "host-key" | "none" | "gone";
  detail?: string;
  others: { name: string; fingerprint?: string; team?: string }[];
}
