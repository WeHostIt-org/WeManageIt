import { Status, type Tone } from "../../../components/workspace";
import { formatDateTime } from "../../../lib/datetime";

export type RunMark = {
  status: string;
  startedAt: string;
  bytesAdded?: number;
};

// Each run is a mark whose shape, not only its colour, says how it went:
// a filled square succeeded, a half-filled one was partial, a crossed
// outline failed, and a hollow one is still running or was interrupted.
const marks: Record<string, string> = {
  succeeded: "ok",
  partial: "partial",
  failed: "failed",
  interrupted: "failed",
  running: "running",
};

const words: Record<string, string> = {
  succeeded: "succeeded",
  partial: "partial",
  failed: "failed",
  interrupted: "interrupted",
  running: "running",
};

// Mark draws one run's shape in the current colour.
function Mark({ kind }: { kind: string }) {
  return (
    <svg viewBox="0 0 11 16" aria-hidden="true" focusable="false">
      <rect x="0.5" y="0.5" width="10" height="15" rx="1.5" className="edge" />
      {kind === "ok" && (
        <rect x="0.5" y="0.5" width="10" height="15" rx="1.5" />
      )}
      {kind === "partial" && (
        <rect x="0.5" y="8" width="10" height="7.5" rx="1" />
      )}
      {kind === "failed" && (
        <path d="M2.5 4.5l6 7M8.5 4.5l-6 7" className="cross" />
      )}
    </svg>
  );
}

// RunTimeline is a policy's last runs, oldest on the left, with a summary
// in words beside them, as backup consoles show a job's session history.
export function RunTimeline({
  runs,
  slots = 14,
  label,
}: {
  runs: RunMark[];
  slots?: number;
  label: string;
}) {
  if (runs.length === 0) return <Status tone="unknown">Never ran</Status>;
  const shown = runs.slice(-slots);
  const counts = shown.reduce<Record<string, number>>((a, r) => {
    const k = r.status === "interrupted" ? "failed" : r.status;
    a[k] = (a[k] ?? 0) + 1;
    return a;
  }, {});
  const tone: Tone = counts.failed
    ? "bad"
    : counts.partial
      ? "warn"
      : counts.running && !counts.succeeded
        ? "neutral"
        : "good";
  const summary = [
    counts.succeeded && `${counts.succeeded} succeeded`,
    counts.partial && `${counts.partial} partial`,
    counts.failed && `${counts.failed} failed`,
    counts.running && `${counts.running} running`,
  ]
    .filter(Boolean)
    .join(" · ");
  return (
    <div className="bk-timeline">
      <ol aria-label={`${label}: last ${shown.length} runs, oldest first`}>
        {Array.from({ length: slots - shown.length }, (_, i) => (
          <li key={"empty" + i} className="bk-mark empty" aria-hidden="true" />
        ))}
        {shown.map((r) => {
          const at = new Date(r.startedAt);
          const text = `${formatDateTime(at)}: ${words[r.status] ?? r.status}`;
          return (
            <li
              key={r.startedAt}
              className={"bk-mark " + (marks[r.status] ?? "running")}
              title={text}
            >
              <Mark kind={marks[r.status] ?? "running"} />
              <span className="sr-only">{text}</span>
            </li>
          );
        })}
      </ol>
      <Status tone={tone}>{summary}</Status>
    </div>
  );
}
