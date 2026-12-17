import { Outcome, NextStep } from "./ResultBar";

// Turning a finished mandos command (exit code + its output) into a result card in
// plain German. The checks follow mandos's own messages (remote.Classify, the hints in
// cmd/mandos) — if a case isn't recognised, the card still says success or failure
// honestly and points at the Terminal tab for the details.

export interface RunResult {
  code: number | null;
  output: string;
}

const lines = (out: string) => out.split("\n").map((l) => l.trim()).filter(Boolean);

// The most telling line for an error: mandos's own message, else the last real line.
export function reason(out: string): string {
  const ls = lines(out).filter((l) => !l.startsWith("$ ") && !l.startsWith("Befehl "));
  const m = [...ls].reverse().find((l) => l.startsWith("mandos: ") && !/→|warning:|note:/.test(l));
  const pick = m || ls[ls.length - 1] || "";
  return pick.replace(/^mandos: /, "");
}

// mandos's "warning:" / "note:" lines on stderr (success, but worth reading).
const notes = (out: string) =>
  lines(out).filter((l) => /^mandos: (warning|note): /.test(l)).map((l) => l.replace(/^mandos: (warning|note): /, ""));

const Code = ({ children }: { children: string }) => <code className="res-code">{children}</code>;
const TERM_HINT = "Die vollständige Ausgabe steht im Terminal.";

// ---- SSH test ---------------------------------------------------------------

export function sshOutcome(name: string, target: string, mstudio: boolean, r: RunResult, act: {
  retry: () => void; installKey: () => void; copy: () => void;
}): Outcome {
  const context = `SSH-Test · ${name}`;
  const out = r.output;
  const retry: NextStep = { label: "Erneut testen", icon: "refresh", ghost: true, onClick: act.retry };
  if (r.code === 0) {
    return { status: "ok", context, title: "Die SSH-Verbindung funktioniert",
      text: <>Anmeldung bei <Code>{target}</Code> mit deinem Schlüssel hat geklappt.</> };
  }
  if (/Host key verification failed|REMOTE HOST IDENTIFICATION HAS CHANGED/.test(out)) {
    return { status: "err", context, title: "Die Identität des Servers hat sich geändert",
      text: "Nach einem Serverumzug ist das meist harmlos, es kann aber auch ein Angriff sein. Bitte nicht selbst beheben, sondern einem Admin Bescheid geben.",
      next: [{ label: "Für Admin kopieren", icon: "content_copy", onClick: act.copy }] };
  }
  if (/Permission denied|Too many authentication failures|Connection closed by authenticating user|Authentication failed/.test(out)) {
    if (mstudio) {
      return { status: "err", context, title: "mStudio lehnt deinen Schlüssel ab",
        text: "Prüf, ob dein SSH-Schlüssel in deinem mStudio-Profil hinterlegt ist und ob dein mStudio-Benutzer in der Konfiguration stimmt.",
        next: [retry] };
    }
    return { status: "err", context, title: "Der Server lehnt deinen Schlüssel ab",
      text: "Der Server ist erreichbar, kennt deinen SSH-Schlüssel aber noch nicht. Installiere ihn einmal, dann klappt die Anmeldung ohne Passwort.",
      next: [{ label: "Schlüssel installieren", icon: "key", onClick: act.installKey }, retry] };
  }
  if (/timed out|Connection refused|Could not resolve hostname|No route to host|Network is unreachable|Connection reset/i.test(out)) {
    const host = target.split("@").pop() || target;
    return { status: "err", context, title: "Der Server ist nicht erreichbar",
      text: <><Code>{host}</Code> antwortet nicht. Prüf deine Internetverbindung und ggf. das VPN. Klappt es dann immer noch nicht, ist der Server vermutlich gestört.</>,
      next: [{ ...retry, ghost: false }] };
  }
  const why = reason(out);
  return { status: "err", context, title: "Der SSH-Test ist fehlgeschlagen",
    text: why ? <>mandos meldet: <Code>{why}</Code></> : TERM_HINT, next: [retry] };
}

// ---- key install --------------------------------------------------------------

export function keyOutcome(name: string, target: string, r: RunResult, act: { retry: () => void }): Outcome {
  const context = `Schlüssel installieren · ${name}`;
  const out = r.output;
  const retry: NextStep = { label: "Erneut versuchen", icon: "refresh", onClick: act.retry };
  if (r.code === 0) {
    const key = out.match(/(?:installed|already worked): ([^\s)]+)/)?.[1];
    if (/already worked/.test(out)) {
      return { status: "ok", context, title: key ? `${key} war schon installiert` : "Dein Schlüssel war schon installiert",
        text: "Nichts zu tun: Die Anmeldung mit deinem Schlüssel klappt bereits." };
    }
    return { status: "ok", context, title: key ? `${key} ist installiert` : "Dein Schlüssel ist installiert",
      text: <>Ab jetzt meldest du dich bei <Code>{target}</Code> ohne Passwort an{key ? <> – nur mit diesem Schlüssel</> : null}.</> };
  }
  if (/is gone — choose another/.test(out)) {
    return { status: "err", context, title: "Dein Schlüssel ist nicht mehr da",
      text: "Die Schlüsseldatei, die du für Kundenserver gewählt hast, fehlt in ~/.ssh. Wähl unter „Konfiguration“ einen anderen." };
  }
  if (/gave up waiting for the password/.test(out)) {
    return { status: "err", context, title: "Kein Passwort eingegeben",
      text: "Der Passwort-Dialog wurde nicht beantwortet, deshalb hat mandos abgebrochen. Am Server hat sich nichts geändert.",
      next: [retry] };
  }
  if (/Permission denied|Authentication failed|cancel/i.test(out)) {
    return { status: "err", context, title: "Der Schlüssel wurde nicht installiert",
      text: "Das Server-Passwort wurde abgebrochen oder war falsch. Am Server hat sich nichts geändert.",
      next: [retry] };
  }
  if (/timed out|Connection refused|Could not resolve hostname|No route to host|Network is unreachable/i.test(out)) {
    return { status: "err", context, title: "Der Server ist nicht erreichbar",
      text: "Ohne Verbindung kann der Schlüssel nicht installiert werden. Prüf Internet und ggf. VPN.",
      next: [retry] };
  }
  const why = reason(out);
  return { status: "err", context, title: "Der Schlüssel wurde nicht installiert",
    text: why ? <>mandos meldet: <Code>{why}</Code></> : TERM_HINT, next: [retry] };
}

// ---- Drive check --------------------------------------------------------------

export function cloudOutcome(name: string, info: { path: string; available: boolean; base_available: boolean }, act: {
  retry: () => void; reveal: () => void; edit?: () => void; canEdit: boolean;
}): Outcome {
  const context = `Cloud-Prüfung · ${name}`;
  const folder = info.path.split("/").filter(Boolean).pop() || info.path;
  if (info.available) {
    return { status: "ok", context, title: "Der Projektordner ist da",
      text: <>Der Ordner <Code>{folder}</Code> ist auf diesem Mac in Google Drive erreichbar.</>,
      next: [{ label: "Im Finder zeigen", icon: "folder_open", ghost: true, onClick: act.reveal }] };
  }
  if (!info.base_available) {
    return { status: "warn", context, title: "Nicht geprüft: Google Drive ist nicht erreichbar",
      text: "Google Drive ist auf diesem Mac gerade nicht eingehängt, deshalb konnte mandos nicht nachsehen. Am Kunden ist nichts falsch. Starte Google Drive und prüf noch einmal.",
      next: [{ label: "Erneut prüfen", icon: "refresh", onClick: act.retry }] };
  }
  return { status: "err", context, title: `Den Projektordner „${folder}“ gibt es nicht`,
    text: act.canEdit
      ? "Google Drive läuft, aber der Ordner fehlt. Wurde er umbenannt, z. B. nach einem Domainwechsel? Dann trag den neuen Namen ein."
      : "Google Drive läuft, aber der Ordner fehlt. Wurde er umbenannt, z. B. nach einem Domainwechsel? Sag einem Admin Bescheid, damit er den neuen Namen einträgt.",
    next: [
      ...(act.canEdit && act.edit ? [{ label: "Ordnernamen eintragen", icon: "edit" as const, onClick: act.edit }] : []),
      { label: "Erneut prüfen", icon: "refresh", ghost: act.canEdit, onClick: act.retry },
    ] };
}

export function cloudErrorOutcome(name: string, err: string): Outcome {
  const why = reason(err) || err;
  return { status: "err", context: `Cloud-Prüfung · ${name}`, title: "Der Projektordner lässt sich nicht bestimmen",
    text: /no cloud|cloud_folder|domain|base/i.test(why)
      ? <>Für diesen Kunden ist kein Projektordner (oder keine Live-Domain) eingetragen, oder Google Drive ist in der Konfiguration nicht gesetzt. mandos meldet: <Code>{why}</Code></>
      : <>mandos meldet: <Code>{why}</Code></> };
}

// ---- everything else ------------------------------------------------------------

interface Spec { context: string; running: string; ok: string; err: string }

// Plain-words labels for the streaming commands of the other pages.
export function describe(args: string[]): Spec {
  const [a, b, c] = args;
  const j = args.join(" ");
  if (a === "client" && b === "add") return { context: `Neuer Zugang · ${c}`, running: `„${c}“ wird angelegt …`, ok: `Zugang „${c}“ ist angelegt (nur bei dir)`, err: `„${c}“ konnte nicht angelegt werden` };
  if (a === "client" && b === "remove") return { context: `Kunde entfernen · ${c}`, running: `„${c}“ wird entfernt …`, ok: `Kunde „${c}“ ist entfernt`, err: `„${c}“ konnte nicht entfernt werden` };
  if (a === "client" && b === "setup-key" && c === "--all") return { context: "Schlüssel für alle Server", running: "Schlüssel werden installiert …", ok: "Dein Schlüssel ist auf allen Servern", err: "Nicht alle Server nehmen deinen Schlüssel an" };
  if (a === "client" && b === "remove-key") return { context: `Schlüssel · ${c}`, running: `${args[3]} wird vom Server entfernt …`, ok: `${args[3]} ist vom Server entfernt`, err: `${args[3]} wurde nicht entfernt` };
  if (a === "client" && b === "import") return { context: "Vom Team importieren", running: "Import läuft …", ok: "Der Import ist abgeschlossen", err: "Der Import ist fehlgeschlagen" };
  if (a === "config" && b === "init") return { context: "Konfiguration", running: "Konfiguration wird gespeichert …", ok: "Die Konfiguration ist gespeichert", err: "Die Konfiguration wurde nicht gespeichert" };
  if (a === "team" && b === "keys") return { context: "Personen & Schlüssel", running: "Zugänge werden auf die Server geschrieben …", ok: "Die Zugänge sind auf den Servern aktuell", err: "Die Zugänge konnten nicht überall geschrieben werden" };
  if (a === "team" && b === "add" && c === "--from-local") return { context: "Team-Datei", running: "Kunde wird veröffentlicht …", ok: `„${args[3]}“ steht jetzt in der Team-Datei`, err: "Der Kunde wurde nicht veröffentlicht" };
  if (a === "team" && b === "add") return { context: `Neuer Kunde · ${c}`, running: `„${c}“ wird in die Team-Datei geschrieben …`, ok: `„${c}“ steht jetzt in der Team-Datei`, err: `„${c}“ wurde nicht angelegt` };
  if (a === "team" && b === "rename") return { context: `Team-Datei · ${c}`, running: "Wird umbenannt …", ok: `„${c}“ heißt jetzt „${args[3]}“`, err: `„${c}“ wurde nicht umbenannt` };
  if (a === "team" && b === "remove") return { context: `Team-Datei · ${c}`, running: "Wird aus der Team-Datei entfernt …", ok: `„${c}“ ist aus der Team-Datei entfernt`, err: `„${c}“ wurde nicht entfernt` };
  if (a === "team" && b === "customer" && c === "rename") return { context: `Team-Datei · ${args[3]}`, running: "Kunde wird umbenannt …", ok: `Der Kunde „${args[3]}“ heißt jetzt „${args[4]}“`, err: `Der Kunde „${args[3]}“ wurde nicht umbenannt` };
  if (a === "team" && b === "customer" && c === "move") return { context: `Team-Datei · ${args[3]}`, running: "Server wird verschoben …", ok: `„${args[3]}“ gehört jetzt zum Kunden „${args[4]}“`, err: `„${args[3]}“ wurde nicht verschoben` };
  if (a === "team" && b === "customer" && c === "remove") return { context: `Team-Datei · ${args[3]}`, running: "Kunde wird entfernt …", ok: `Der Kunde „${args[3]}“ ist entfernt`, err: `Der Kunde „${args[3]}“ wurde nicht entfernt` };
  if (a === "team" && b === "assign-ids") return { context: "Team-Datei", running: "IDs werden vergeben …", ok: "Alle Kunden haben jetzt eine ID", err: "Die IDs wurden nicht vergeben" };
  if (a === "team") return { context: "Team-Datei", running: "Team-Datei wird geändert …", ok: "Die Team-Datei ist gespeichert", err: "Die Team-Datei wurde nicht geändert" };
  return { context: `mandos ${args.slice(0, 2).join(" ")}`, running: `mandos ${j} läuft …`, ok: "Der Befehl war erfolgreich", err: "Der Befehl ist fehlgeschlagen" };
}

export function runningOutcome(context: string, title: string, text?: string): Outcome {
  return { status: "run", context, title, text };
}

export function genericOutcome(args: string[], r: RunResult): Outcome {
  const s = describe(args);
  if (r.code === 0) {
    const n = notes(r.output);
    return n.length
      ? { status: "warn", context: s.context, title: s.ok, text: n.join(" ") }
      : { status: "ok", context: s.context, title: s.ok };
  }
  const why = reason(r.output);
  return { status: "err", context: s.context, title: s.err, text: why ? <>mandos meldet: <Code>{why}</Code></> : TERM_HINT };
}

export function syncErrorOutcome(context: string, title: string, err: unknown): Outcome {
  const why = reason(String(err));
  return { status: "err", context, title, text: why ? <>mandos meldet: <Code>{why}</Code></> : TERM_HINT };
}
