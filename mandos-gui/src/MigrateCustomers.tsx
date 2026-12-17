import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { Outcome } from "./ResultBar";
import { runningOutcome, syncErrorOutcome } from "./outcomes";

// "Auf Kunden umstellen" (admins, once): `mandos team migrate-customers` gives every team
// client a customer of the same name. Nothing is renamed; the preview is the dry run. The
// card is only there while entries without a customer exist.
interface Item { server: string; customer: string; cloud_folder?: string; joins?: boolean; skipped?: string; note?: string; }
interface Result { items: Item[]; backup?: string; }

interface Props {
  isRunning: boolean;
  refresh: unknown; // changes when the team file was read again
  log: (s: string) => void;
  report: (o: Outcome) => void;
  onDone: () => Promise<void>;
}

const CONTEXT = "Auf Kunden umstellen";

export default function MigrateCustomers({ isRunning, refresh, log, report, onDone }: Props) {
  const [items, setItems] = useState<Item[]>([]);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    try {
      setItems((await invoke<Result>("run_json", { args: ["team", "migrate-customers", "--json"] })).items);
    } catch {
      setItems([]); // the team view already says what's wrong with the file
    }
  };
  useEffect(() => { if (!isRunning) load(); }, [isRunning, refresh]);

  const todo = items.filter((i) => !i.skipped);
  if (items.length === 0) return null;

  const apply = async () => {
    setBusy(true);
    report(runningOutcome(CONTEXT, "Die Team-Datei wird umgestellt …"));
    try {
      const r = await invoke<Result>("run_json", { args: ["team", "migrate-customers", "--apply", "--json"] });
      const done = r.items.filter((i) => !i.skipped).length;
      const left = r.items.length - done;
      log(`$ mandos team migrate-customers --apply\n${r.items.map((i) => i.skipped ? `✗ ${i.server}: ${i.skipped}` : `+ ${i.server} → ${i.customer}`).join("\n")}\n${r.backup ? `Vorige Fassung: ${r.backup}\n` : ""}`);
      setOpen(false);
      await onDone();
      report({ status: left > 0 ? "warn" : "ok", context: CONTEXT, title: `${done} Einträge gehören jetzt zu einem Kunden`,
        text: <>{left > 0 && `${left} blieben, wie sie sind (siehe Team-Datei). `}Ab jetzt kannst du weitere Server hinzufügen und Zugänge pro Kunde vergeben.{r.backup && <> Die vorige Fassung liegt daneben: <span className="mono small">{r.backup.split("/").pop()}</span></>}</> });
    } catch (err: any) {
      log(`${err}\n`);
      report(syncErrorOutcome(CONTEXT, "Die Team-Datei wurde nicht umgestellt", err));
    } finally {
      setBusy(false);
      await load();
    }
  };

  return (
    <div className="detail-card">
      <div className="detail-card-title">Auf Kunden umstellen</div>
      <p className="form-hint">
        {todo.length > 0
          ? <>Danach kann ein Kunde mehrere Server haben. {todo.length === 1 ? "Ein Eintrag bekommt" : `${todo.length} Einträge bekommen`} dafür einen Kunden mit demselben Namen. Namen, IDs und Zugänge bleiben, und die vorige Fassung der Datei wird daneben gesichert.</>
          : "Diese Einträge haben noch keinen Kunden und lassen sich nicht automatisch umstellen:"}
      </p>
      {todo.length > 0 && <p className="form-hint">Vorher sollten alle anderen <b>Admins</b> ihr mandos aktualisiert haben. Bei allen anderen läuft auch die alte Version weiter.</p>}
      {(open || todo.length === 0) && (
        <table className="plan-table">
          <tbody>
            {items.map((i) => (
              <tr key={i.server}>
                <td><strong>{i.server}</strong></td>
                <td className="small">
                  {i.skipped
                    ? <><span className="pill pill-invalid">bleibt</span> {i.skipped}</>
                    : <>{i.joins ? "kommt zum Kunden" : "neuer Kunde"} <b>{i.customer}</b> · Drive-Ordner {i.cloud_folder || "—"}</>}
                  {i.note && <div className="muted">{i.note}</div>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {todo.length > 0 && (
        <div className="detail-actions">
          {open
            ? <><button className="btn-primary" onClick={apply} disabled={isRunning || busy}>Jetzt umstellen</button>
                <button className="btn-cancel" onClick={() => setOpen(false)} disabled={busy}>Abbrechen</button></>
            : <button className="btn-primary" onClick={() => setOpen(true)} disabled={isRunning}>Vorschau ansehen</button>}
        </div>
      )}
    </div>
  );
}
