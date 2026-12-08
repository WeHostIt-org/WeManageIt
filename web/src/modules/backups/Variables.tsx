import { Plus, X } from "lucide-react";
import { HelpTip } from "../../components/HelpTip";

// Row is a write-only variable. Saved values are never shown: an empty
// value keeps the saved one, and removing the row deletes it.
export type Row = { key: string; value: string; saved: boolean };

export const rowsOf = (keys: string[]): Row[] =>
  keys.map((key) => ({ key, value: "", saved: true }));

export const envOf = (rows: Row[]) =>
  Object.fromEntries(
    rows.filter((r) => r.key.trim()).map((r) => [r.key.trim(), r.value]),
  );

export default function Variables({
  label,
  hint,
  rows,
  onChange,
}: {
  label: string;
  hint: string;
  rows: Row[];
  onChange: (rows: Row[]) => void;
}) {
  const update = (i: number, change: Partial<Row>) =>
    onChange(rows.map((r, j) => (j === i ? { ...r, ...change } : r)));
  return (
    <fieldset className="variables">
      <legend>{label}</legend>
      <HelpTip as="small" doc="backups" className="muted">
        {hint}
      </HelpTip>
      {rows.map((r, i) => (
        <div className="variable-row" key={i}>
          <input
            aria-label={`Variable ${i + 1} name`}
            className="mono"
            placeholder="NAME"
            value={r.key}
            disabled={r.saved}
            onChange={(e) => update(i, { key: e.target.value })}
          />
          <input
            aria-label={`Variable ${r.key || i + 1} value`}
            type="password"
            autoComplete="off"
            placeholder={r.saved ? "Saved · leave empty to keep" : "Value"}
            value={r.value}
            onChange={(e) => update(i, { value: e.target.value })}
          />
          <button
            type="button"
            className="icon-button"
            aria-label={"Remove " + (r.key || "variable")}
            onClick={() => onChange(rows.filter((_, j) => j !== i))}
          >
            <X size={16} />
          </button>
        </div>
      ))}
      <div>
        <button
          type="button"
          onClick={() =>
            onChange([...rows, { key: "", value: "", saved: false }])
          }
        >
          <Plus size={16} />
          Add Variable
        </button>
      </div>
    </fieldset>
  );
}
