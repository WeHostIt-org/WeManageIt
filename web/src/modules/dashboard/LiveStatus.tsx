// LiveAnnouncer tells screen reader users when live updates change state:
// turned on, paused, resumed, failing and working again. It is a polite
// live region that speaks only on a change of state, never on each update,
// so a dashboard refreshing every 5 seconds stays quiet.
import { useEffect, useRef, useState } from "react";

export function liveStateText(s: {
  refresh: string;
  paused: boolean;
  streaming: boolean;
  stale: boolean;
}): string {
  if (!s.refresh) return "";
  if (s.paused) return "Live updates paused";
  if (s.stale) return "Live updates are failing; panels show older data";
  // Streaming or polling reads the same: how updates arrive is not news.
  return `Live updates on, every ${s.refresh}`;
}

export function LiveAnnouncer(props: {
  refresh: string;
  paused: boolean;
  streaming: boolean;
  stale: boolean;
}) {
  const text = liveStateText(props);
  const [said, setSaid] = useState("");
  const first = useRef(true);
  useEffect(() => {
    // Opening a page that already refreshes is not news.
    if (first.current) {
      first.current = false;
      return;
    }
    const t = setTimeout(() => setSaid(text || "Live updates off"), 600);
    return () => clearTimeout(t);
  }, [text]);
  return (
    <span className="sr-only" role="status" aria-live="polite">
      {said}
    </span>
  );
}
