import Icon from "./Icon";
import { KeyInfo, KeyList } from "./types";

// The user's SSH keys as choice cards: name, type, comment, fingerprint, and a hint
// which one the team file knows. One of them is "your key for client servers".

const short = (fp?: string) => (fp ? fp.replace(/^SHA256:(.{4}).*(.{4})$/, "SHA256:$1…$2") : "");

export default function KeyPicker({ keys, value, onChange, disabled, name = "key" }: {
  keys: KeyInfo[]; value: string; onChange: (path: string) => void; disabled?: boolean; name?: string;
}) {
  return (
    <div className="scan-ask key-picker">
      {keys.map((k) => (
        <label key={k.path} className={`choice keychoice ${value === k.path ? "sel" : ""}`}>
          <input type="radio" name={name} checked={value === k.path} disabled={disabled} onChange={() => onChange(k.path)} />
          <span className="key-ic"><Icon name="key" size={18} /></span>
          <div>
            <div className="choice-t mono">{k.name}</div>
            <div className="choice-m">
              {k.type.replace(/^ssh-/, "").toUpperCase()}{k.comment ? ` · ${k.comment}` : ""}
              {k.fingerprint && <span className="fp" title={k.fingerprint}>{short(k.fingerprint)}</span>}
            </div>
          </div>
          <div className="keypills">
            {k.team && <span className="pill pill-known" title={`Ein Admin hat diesen öffentlichen Schlüssel in der Team-Datei bei „${k.team}“ eingetragen`}>dem Team bekannt</span>}
            {k.type === "ssh-rsa" && <span className="pill pill-off">RSA – veraltet</span>}
          </div>
        </label>
      ))}
    </div>
  );
}

// The team's key is the natural suggestion — but only if exactly one of the keys is it.
export function suggestedKey(k: KeyList | null): string {
  if (!k) return "";
  const team = k.keys.filter((x) => x.team);
  return team.length === 1 ? team[0].path : "";
}

// One line "your key: <name> · ändern" for the forms that install a key.
export function KeyLine({ keys, onChange }: { keys: KeyList; onChange: () => void }) {
  return (
    <div className="key-line">
      <span className="key-ic"><Icon name="key" size={18} /></span>
      <div className="grow">
        <b className="mono">{keys.chosen_name}</b>
        <div className="choice-m">Dein Schlüssel für Kundenserver – kommt auf den Server, falls er dort noch fehlt</div>
      </div>
      <button className="link-btn" onClick={onChange}>ändern</button>
    </div>
  );
}
