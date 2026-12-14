import { useEffect, useRef, useState } from "react";
import Icon, { IconName } from "./Icon";

// Building blocks of the client page's "Steckbrief": the dark profile card with the
// everyday actions, and the read-only fact list below it (the form only appears on
// "Bearbeiten"). Values (hosts, paths, targets) never wrap — see .fact-value in App.css.

// Clipboard: the async API first; the old execCommand path where the webview refuses it.
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    return ok;
  }
}

export function CopyButton({ value, label }: { value: string; label: string }) {
  const [done, setDone] = useState(false);
  useEffect(() => {
    if (!done) return;
    const t = setTimeout(() => setDone(false), 1400);
    return () => clearTimeout(t);
  }, [done]);
  return (
    <button
      className={`copy-btn ${done ? "done" : ""}`}
      title={done ? "Kopiert" : `${label} kopieren`}
      aria-label={`${label} kopieren`}
      onClick={async () => setDone(await copyText(value))}
    >
      <Icon name={done ? "check" : "content_copy"} size={15} />
    </button>
  );
}

// What mandos knows about a value: checked and found, missing, searching …
export interface FactNote {
  tone: "ok" | "warn" | "err" | "muted" | "busy";
  text: string;
  action?: { label: string; onClick: () => void };
}

// One label/value row. Empty values show a dash (or `empty`) and nothing to copy; a
// `note` goes on its own line under the value.
export function Fact({ label, value, empty, copy = true, mono = true, note }: {
  label: string; value?: string; empty?: string; copy?: boolean; mono?: boolean; note?: FactNote;
}) {
  const v = (value || "").trim();
  return (
    <div className="fact">
      <span className="fact-label">{label}</span>
      <span className={`fact-value ${mono && v ? "mono" : ""} ${v ? "" : "empty"}`} title={v || undefined}>{v || (empty ?? "—")}</span>
      {copy && v ? <CopyButton value={v} label={label} /> : <span />}
      {note && (
        <span className={`fact-note ${note.tone}`}>
          {note.tone === "busy" && <span className="mini-spin" />}
          {note.text}
          {note.action && <> · <button className="link-btn" onClick={note.action.onClick}>{note.action.label}</button></>}
        </span>
      )}
    </div>
  );
}

// An action in the profile card. The explanation is a tooltip, not part of the button;
// aria-disabled (not `disabled`) so the tooltip still says WHY it can't run.
// `mark`: how this action's last run ended for this client (a small dot on the button).
export function ActionButton({ icon, label, tip, cmd, disabled, mark, onClick }: {
  icon: IconName; label: string; tip: string; cmd: string; disabled?: boolean; mark?: "run" | "ok" | "warn" | "err"; onClick: () => void;
}) {
  const markWord = { ok: "erfolgreich", warn: "mit Hinweis", err: "fehlgeschlagen" } as const;
  return (
    <span className="tip-wrap">
      <button className="hero-btn" aria-disabled={disabled || undefined} onClick={() => { if (!disabled) onClick(); }}>
        <Icon name={icon} size={17} />
        {label}
        {mark && mark !== "run" && <span className={`hero-mark ${mark}`} title={`Letzter Lauf: ${markWord[mark]}`} />}
      </button>
      <span className="tip" role="tooltip">{tip}<code>{cmd}</code></span>
    </span>
  );
}

export interface MenuItem {
  label: string;
  icon: IconName;
  danger?: boolean;
  separatorBefore?: boolean;
  onClick: () => void;
}

// The "⋯" menu: rare and destructive things (copy, remove) live here, out of the way.
export function MoreMenu({ items, disabled }: { items: MenuItem[]; disabled?: boolean }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => { if (!ref.current?.contains(e.target as Node)) setOpen(false); };
    const esc = (e: KeyboardEvent) => { if (e.key === "Escape") setOpen(false); };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => { document.removeEventListener("mousedown", close); document.removeEventListener("keydown", esc); };
  }, [open]);
  useEffect(() => { if (disabled) setOpen(false); }, [disabled]);
  return (
    <span className="more-wrap" ref={ref}>
      <button
        className="hero-more"
        aria-label="Weitere Aktionen"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-disabled={disabled || undefined}
        onClick={() => { if (!disabled) setOpen(!open); }}
      >
        <Icon name="more_horiz" size={20} />
      </button>
      {open && (
        <div className="more-menu" role="menu">
          {items.map((it) => [
            it.separatorBefore && <hr key={`${it.label}-sep`} />,
            <button
              key={it.label}
              role="menuitem"
              className={it.danger ? "danger" : ""}
              onClick={() => { setOpen(false); it.onClick(); }}
            >
              <Icon name={it.icon} size={16} />
              {it.label}
            </button>,
          ])}
        </div>
      )}
    </span>
  );
}
