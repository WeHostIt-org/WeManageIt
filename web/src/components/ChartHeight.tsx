import { useViewChoice } from "../lib/viewChoices";
import "./chart-height.css";

// Charts are tall or compact, one choice for every chart, kept per person.
export function useCompactCharts() {
  const [value, set] = useViewChoice("charts");
  return [
    value === "compact",
    (on: boolean) => set(on ? "compact" : ""),
  ] as const;
}

export default function ChartHeight() {
  const [compact, setCompact] = useCompactCharts();
  return (
    <button
      type="button"
      className="text-button"
      aria-pressed={compact}
      onClick={() => setCompact(!compact)}
    >
      Compact Charts
    </button>
  );
}
