// Freshness is a panel's "Updated N s ago" line while its view refreshes,
// and a warning when the last refresh failed and the panel still shows
// older data. The age is plain text, not a live region: it changes every
// second and would flood a screen reader. The view's live status
// (LiveStatus.tsx) announces changes of state once.
import { AlertTriangle } from "lucide-react";
import { freshnessText, useNow } from "../../dashboard/live";

export function Freshness({ at, stale }: { at?: number; stale?: string }) {
  const now = useNow();
  return (
    <p className={"obs-freshness" + (stale ? " is-stale" : "")}>
      {stale && <AlertTriangle size={14} aria-hidden="true" />}
      {stale && <span className="obs-freshness-stale">Not Current</span>}
      {at ? <span>{freshnessText(at, now)}</span> : null}
      {stale && <span className="obs-freshness-why">{stale}</span>}
    </p>
  );
}
