// Firewall Management's live view helpers (docs/FIREWALL.md#how-fresh-it-is):
// a ticking clock, a read every 1 to 5 seconds while the page is visible
// and not paused, and the bar that shows freshness with Pause and Resume.
import { useEffect, useRef, useState } from "react";
import { Pause, Play, RefreshCw } from "lucide-react";
import { inBackground } from "../../lib/loading";
import { Status } from "../../components/workspace";
import { freshness, intervals } from "./model";

/** useNow re-renders every second, so ages stay current. */
export function useNow() {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, []);
  return now;
}

/** useLiveRead calls read every interval seconds while the page is visible
 * and not paused. */
export function useLiveRead(
  read: () => unknown,
  seconds: number,
  paused: boolean,
) {
  const latest = useRef(read);
  latest.current = read;
  useEffect(() => {
    if (paused) return;
    let running = false;
    const t = setInterval(() => {
      if (running || document.visibilityState !== "visible") return;
      running = true;
      Promise.resolve(inBackground(() => latest.current())).finally(() => {
        running = false;
      });
    }, seconds * 1000);
    return () => clearInterval(t);
  }, [seconds, paused]);
}

/** LiveBar shows how fresh the view is, with Pause and the interval. */
export function LiveBar({
  checkedAt,
  reason,
  on,
  interval,
  paused,
  onInterval,
  onPause,
  onRefresh,
  busy,
}: {
  checkedAt: string | null;
  reason: string;
  on: boolean;
  interval: number;
  paused: boolean;
  onInterval: (n: number) => void;
  onPause: () => void;
  onRefresh?: () => void;
  busy?: boolean;
}) {
  const now = useNow();
  const f = freshness(checkedAt, now, 5, reason);
  return (
    <div className="toolbar" role="group" aria-label="Live updates">
      <span aria-live="polite">
        <Status tone={paused ? "neutral" : f.fresh ? "good" : "warn"}>
          {paused ? "Paused. " + f.text : f.fresh ? f.text : "Stale. " + f.text}
        </Status>
      </span>
      {on ? (
        <>
          <label className="inline-field">
            Every{" "}
            <select
              value={interval}
              onChange={(e) => onInterval(Number(e.target.value))}
            >
              {intervals.map((n) => (
                <option key={n} value={n}>
                  {n} s
                </option>
              ))}
            </select>
          </label>
          <button type="button" onClick={onPause} aria-pressed={paused}>
            {paused ? (
              <>
                <Play size={16} aria-hidden="true" /> Resume
              </>
            ) : (
              <>
                <Pause size={16} aria-hidden="true" /> Pause
              </>
            )}
          </button>
        </>
      ) : (
        <span className="help-text">Live reads are off in the settings.</span>
      )}
      {onRefresh && (
        <button type="button" onClick={onRefresh} disabled={busy}>
          <RefreshCw size={16} aria-hidden="true" /> Read Now
        </button>
      )}
    </div>
  );
}
