import type { QuickRange } from "./model";
import { isValidTime, type Range } from "./time";

// QuickRanges offers the dashboard's own ranges (time.quickRanges, as in
// Grafana's time picker settings) as a select beside the time picker.
export function QuickRanges({
  ranges,
  value,
  onChange,
}: {
  ranges?: QuickRange[];
  value: Range;
  onChange: (r: Range) => void;
}) {
  const usable = (ranges ?? []).filter(
    (r) => r.display && isValidTime(r.from) && isValidTime(r.to),
  );
  if (!usable.length) return null;
  const current = usable.findIndex(
    (r) => r.from === value.from && r.to === value.to,
  );
  return (
    <label className="dg-quick-ranges">
      <span className="sr-only">Quick Ranges</span>
      <select
        value={current < 0 ? "" : String(current)}
        onChange={(e) => {
          const r = usable[Number(e.target.value)];
          if (r) onChange({ from: r.from, to: r.to });
        }}
      >
        <option value="">Quick Ranges</option>
        {usable.map((r, i) => (
          <option key={i} value={i}>
            {r.display}
          </option>
        ))}
      </select>
    </label>
  );
}
