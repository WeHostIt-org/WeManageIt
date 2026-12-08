import { beatStatus, ms, type Beat } from "./model";
import { formatDateTime } from "../../lib/datetime";

// BeatBar draws a monitor's latest checks, oldest first. Marks differ by
// shape as well as tone, so state never rests on colour: up is a filled
// bar, down a crossed bar, pending half filled, maintenance a dashed
// outline and a slot with no check yet a dot.
export default function BeatBar({
  beats,
  slots = 40,
  label,
  large = false,
}: {
  beats: Beat[];
  slots?: number;
  label: string;
  large?: boolean;
}) {
  const shown = beats.slice(-slots);
  const empty = slots - shown.length;
  const w = 6,
    gap = 3,
    h = large ? 28 : 20;
  const width = slots * (w + gap) - gap;
  const counts = { up: 0, down: 0, pending: 0, maintenance: 0 };
  shown.forEach((b) => {
    const s = beatStatus(b.status);
    if (s in counts) counts[s as keyof typeof counts]++;
  });
  const summary =
    shown.length === 0
      ? `${label}: no checks yet`
      : `${label}: last ${shown.length} checks, ` +
        Object.entries(counts)
          .filter(([, n]) => n > 0)
          .map(([k, n]) => `${n} ${k}`)
          .join(", ");
  return (
    <svg
      className={"st-beats" + (large ? " large" : "")}
      viewBox={`0 0 ${width} ${h}`}
      role="img"
      aria-label={summary}
      preserveAspectRatio="none"
    >
      {Array.from({ length: empty }, (_, i) => (
        <circle
          key={"e" + i}
          className="st-beat-empty"
          cx={i * (w + gap) + w / 2}
          cy={h / 2}
          r={1.25}
        />
      ))}
      {shown.map((b, i) => {
        const x = (empty + i) * (w + gap);
        const s = beatStatus(b.status);
        const title = `${formatDateTime(b.at)}: ${s}${b.latencyMs !== null ? ", " + ms(b.latencyMs) : ""}${b.message ? " — " + b.message : ""}`;
        return (
          <g key={b.at + i} className={"st-beat " + s}>
            <title>{title}</title>
            {s === "up" && <rect x={x} y={0} width={w} height={h} rx={2} />}
            {s === "down" && (
              <>
                <rect x={x} y={0} width={w} height={h} rx={2} />
                <path
                  className="st-beat-cross"
                  d={`M${x + 1} ${h / 2 - 2.5}L${x + w - 1} ${h / 2 + 2.5}M${x + w - 1} ${h / 2 - 2.5}L${x + 1} ${h / 2 + 2.5}`}
                />
              </>
            )}
            {s === "pending" && (
              <>
                <rect
                  className="st-beat-outline"
                  x={x + 0.5}
                  y={0.5}
                  width={w - 1}
                  height={h - 1}
                  rx={2}
                />
                <rect x={x} y={h / 2} width={w} height={h / 2} rx={2} />
              </>
            )}
            {s === "maintenance" && (
              <rect
                className="st-beat-outline dashed"
                x={x + 0.5}
                y={0.5}
                width={w - 1}
                height={h - 1}
                rx={2}
              />
            )}
          </g>
        );
      })}
    </svg>
  );
}
