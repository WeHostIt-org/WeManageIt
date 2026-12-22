// What Changed: the changes shortly before a problem, to what it is about or
// near it on the service map, ranked by Core. They are likely related, and
// the panel never calls one the cause (docs/CHANGE-TIMELINE.md).
import { useState } from "react";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import { Panel, Status } from "../../components/workspace";
import { apiRead, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { serves, useEdition } from "../../lib/edition";
import { useRead } from "../../lib/liststate";
import {
  areaLabel,
  changesHref,
  relatedPath,
  states,
  type Related,
  type RelatedChange,
} from "./timeline";
import "./changes.css";

export function RelatedList({ changes }: { changes: RelatedChange[] }) {
  return (
    <ol className="change-related">
      {changes.map((c) => {
        const state = states[c.state];
        return (
          <li key={c.id}>
            <span className="change-related-what">
              <strong>{c.summary}</strong>
              {c.state === "failed" && state && (
                <Status tone={state[0]}>{state[1]}</Status>
              )}
            </span>
            <span className="small">{c.why}</span>
            <span className="small muted">
              {areaLabel(c.area)} ·{" "}
              <time dateTime={c.at}>{formatDateTime(c.at)}</time>
              {c.actor && ` · ${c.actor}`}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

/** relatedNotes says what the list leaves out, in words. */
export function relatedNotes(r: Related): string[] {
  const out: string[] = [];
  if (!r.mapped)
    out.push(
      "The service map does not know this yet, so only changes to the object itself are listed.",
    );
  if (r.hidden)
    out.push(
      `${r.hidden} more near it that you do not have permission to see.`,
    );
  if (r.truncated)
    out.push("There were more changes than one read covers; the newest count.");
  return out;
}

/** WhatChangedBody is the list alone, for a table row or dialog. */
export function WhatChangedBody({
  objects,
  at,
}: {
  objects: string[];
  at: string;
}) {
  const path = relatedPath(objects, at);
  const read = useRead<Related>(
    path,
    async (signal) => (await apiRead<Related>(path, signal)).data,
    { isEmpty: (r) => r.changes.length === 0 },
  );
  const notes = read.data ? relatedNotes(read.data) : [];
  // Nothing here is theirs to read: say so, with nothing to retry.
  if ((read.error as { status?: number } | null)?.status === 404)
    return <p className="muted">{message(read.error)}</p>;
  return (
    <>
      <ListState
        read={read}
        loading="Loading what changed…"
        empty={
          <p className="muted">
            Nothing changed near it in the {read.data?.minutes} minutes before.
          </p>
        }
      >
        {read.data && <RelatedList changes={read.data.changes} />}
      </ListState>
      {notes.map((n) => (
        <p key={n} className="small muted">
          {n}
        </p>
      ))}
      {!!read.data?.others && (
        <p className="small">
          <a href={changesHref()}>
            {read.data.others === 1
              ? "1 change elsewhere in the same time"
              : `${read.data.others.toLocaleString()} changes elsewhere in the same time`}
          </a>
        </p>
      )}
    </>
  );
}

/** WhatChanged is the panel of an incident, monitor or service. at is when
 * the problem began; empty asks about now. */
export default function WhatChanged({
  objects,
  at = "",
}: {
  objects: string[];
  at?: string;
}) {
  const edition = useEdition();
  if (!serves(edition, "changes") || !objects.length) return null;
  return (
    <Panel title="What Changed" meta="Likely related, not the cause">
      <HelpTip as="p" doc="recent-changes" className="muted small">
        Changes shortly before, to this or near it on the service map: nearest
        and newest first.
      </HelpTip>
      <WhatChangedBody objects={objects} at={at} />
    </Panel>
  );
}

/** WhatChangedToggle opens the same list under an alert, reading only when
 * asked. */
export function WhatChangedToggle({
  object,
  at,
  title,
}: {
  object: string;
  at: string;
  title: string;
}) {
  const edition = useEdition();
  const [open, setOpen] = useState(false);
  if (!serves(edition, "changes") || !object) return null;
  return (
    <div className="change-what">
      <button
        type="button"
        className="text-button"
        aria-expanded={open}
        aria-label={`What changed before ${title}`}
        onClick={() => setOpen(!open)}
      >
        What Changed
      </button>
      {open && (
        <div>
          <p className="small muted">Likely related, not the cause.</p>
          <WhatChangedBody objects={[object]} at={at} />
        </div>
      )}
    </div>
  );
}
