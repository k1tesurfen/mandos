import { useLayoutEffect, useRef, useState } from "react";

export type SortMode = "az" | "new" | "group";

const MODES: { key: SortMode; label: string; tip: string }[] = [
  { key: "az", label: "A–Z", tip: "Alphabetisch" },
  { key: "new", label: "Neueste", tip: "Zuletzt hinzugefügte zuerst" },
  { key: "group", label: "Gruppiert", tip: "Eigene Kunden zuerst, dann die des Teams – jeweils A–Z" },
];

// Pill switch for the sidebar: the white thumb (like the selected client) slides to the
// active option.
export default function SortSwitch({ mode, onChange }: { mode: SortMode; onChange: (m: SortMode) => void }) {
  const refs = useRef<Record<string, HTMLButtonElement | null>>({});
  const [thumb, setThumb] = useState<{ left: number; width: number } | null>(null);

  useLayoutEffect(() => {
    const place = () => {
      const b = refs.current[mode];
      if (b) setThumb({ left: b.offsetLeft, width: b.offsetWidth });
    };
    place();
    window.addEventListener("resize", place);
    return () => window.removeEventListener("resize", place);
  }, [mode]);

  return (
    <div className="sort-switch" role="radiogroup" aria-label="Kunden sortieren">
      {thumb && (
        <span className="sort-thumb" style={{ width: thumb.width, transform: `translateX(${thumb.left}px)` }} />
      )}
      {MODES.map((m) => (
        <button
          key={m.key}
          ref={(el) => { refs.current[m.key] = el; }}
          role="radio"
          aria-checked={mode === m.key}
          className={mode === m.key ? "on" : ""}
          title={m.tip}
          onClick={() => onChange(m.key)}
        >
          {m.label}
        </button>
      ))}
    </div>
  );
}
