// The banner of the read-only demo and of an installation's own sample data
// (docs/DEMO.md, docs/SAMPLE-DATA.md): on every page, and it cannot be
// closed, so nobody takes invented servers for their own.
import { formatRelative, formatTime } from "../../lib/datetime";
import { startTour, tourOffered } from "../../lib/tour";
import "./demo.css";

/** What GET /api/auth/status says about a demo; absent on every other Core. */
export type DemoStatus = {
  resetsAt?: string;
  link?: string;
  sandbox?: boolean;
};

/** demoText is the banner's sentence after its bold beginning. */
export function demoText(d: DemoStatus, now = Date.now()) {
  if (d.sandbox)
    return "Every server, person and number here is invented, and nothing can be changed.";
  const soon = d.resetsAt && Date.parse(d.resetsAt) > now;
  return (
    "Look around freely: everything here is invented and nothing can be changed." +
    (soon
      ? ` The demo starts afresh at ${formatTime(d.resetsAt!)} (${formatRelative(d.resetsAt!, now)}).`
      : "")
  );
}

export function DemoBanner({ demo }: { demo: DemoStatus | null }) {
  if (!demo) return null;
  return (
    <div className="notice demo-banner state-surface state-warn" role="status">
      <span>
        <strong>
          {demo.sandbox ? "This is sample data." : "This is a read-only demo."}
        </strong>{" "}
        {demoText(demo)}
      </span>
      {tourOffered() && (
        <button type="button" onClick={startTour}>
          Take The Tour
        </button>
      )}
      {demo.sandbox ? (
        <a href="/sample-data/leave">Leave Sample Data</a>
      ) : (
        demo.link && (
          <a href={demo.link} rel="noopener noreferrer">
            Get WeManageIt
          </a>
        )
      )}
    </div>
  );
}
