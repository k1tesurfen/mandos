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
}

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

export const NAME_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

export const isMstudio = (ssh?: string) => !!ssh && /\.project\.host$/i.test(ssh.slice(ssh.lastIndexOf("@") + 1));

export type RunStream = (args: string[]) => Promise<unknown>;
