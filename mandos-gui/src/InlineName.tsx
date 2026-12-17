import { useEffect, useState } from "react";
import Icon from "./Icon";

// A name you may change for yourself (customer or server), edited in place: the pencil
// turns it into an input (Enter saves, Esc cancels). The team's name stays visible next
// to it, small, and always keeps working in every command.
interface Props {
  value: string;
  original?: string;                    // the team's name ("" = a private client)
  what: string;                         // "Kunde" | "Server"
  check: (v: string) => string | null;  // why v can't be used (null = fine)
  onSave: (v: string | null) => Promise<void>; // null = the team's name again; throws when refused
  disabled?: boolean;
  small?: boolean;
}

export default function InlineName({ value, original, what, check, onSave, disabled, small }: Props) {
  const [draft, setDraft] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => setDraft(null), [value]);
  const own = !!original && original !== value;

  const save = async (v: string | null) => {
    setBusy(true);
    try { await onSave(v); setDraft(null); } catch { /* the result bar says why; keep editing */ } finally { setBusy(false); }
  };

  if (draft === null) {
    return (
      <span className={`inline-name ${small ? "small" : ""}`}>
        <span className="inline-name-text">{value}</span>
        {own && <span className="orig-name" title={`Im Team heißt er „${original}“ – dieser Name funktioniert überall weiter.`}>{original}</span>}
        <button className="name-edit" disabled={disabled} onClick={() => setDraft(value)}
          title={`${what} umbenennen – nur bei dir`} aria-label={`${what} ${value} umbenennen`}><Icon name="edit" size={small ? 13 : 16} /></button>
      </span>
    );
  }
  const v = draft.trim();
  const error = v === value || v === "" ? null : check(v);
  const ok = v !== "" && v !== value && !error && !busy;
  return (
    <span className={`inline-name editing ${small ? "small" : ""}`}>
      <input className="name-input" value={draft} autoFocus spellCheck={false} autoCapitalize="off" autoCorrect="off" disabled={busy}
        aria-label={`Dein Name für ${original || value}`}
        onChange={(e) => setDraft(e.target.value)} onFocus={(e) => e.target.select()}
        onKeyDown={(e) => { if (e.key === "Escape") setDraft(null); if (e.key === "Enter" && ok) save(v); }} />
      <button className="name-btn" onClick={() => save(v)} disabled={!ok}>Speichern</button>
      {own && <button className="name-btn ghost" onClick={() => save(null)} disabled={busy}>Wie im Team: {original}</button>}
      <button className="name-btn ghost" onClick={() => setDraft(null)} disabled={busy}>Abbrechen</button>
      <span className={`name-hint ${error ? "error" : ""}`}>{error || (original ? `Gilt nur bei dir. „${original}“ funktioniert überall weiter.` : "Gilt nur bei dir.")}</span>
    </span>
  );
}
