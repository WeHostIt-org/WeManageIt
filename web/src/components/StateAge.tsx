import { useState } from "react";
import { AlertTriangle } from "lucide-react";
import { ageNote, asOf } from "../lib/asof";
import type { Snapshot } from "../lib/pagecache";
import { usePoll } from "../lib/poll";
import { HelpTip } from "./HelpTip";

/** StateAge says, quietly, how old a page's data is when it is not recent:
 * "As Of <time>", with the Server's problem when its last refresh failed
 * (X-WMI-State-Error) or the last read failed while the page shows what it
 * had. While a Server has not answered yet it says Waiting For The Server
 * (the read retries by itself). Nothing shows while the data is current. */
export function StateAge({
  snap,
}: {
  snap: Pick<
    Snapshot<unknown>,
    "data" | "error" | "waiting" | "fetchedAt" | "state"
  >;
}) {
  const [now, setNow] = useState(() => Date.now());
  usePoll(() => setNow(Date.now()), 15_000);
  if (snap.waiting && snap.data === undefined)
    return (
      <p className="small muted" role="status">
        Waiting For The Server…
      </p>
    );
  if (snap.data === undefined) return null;
  // A failed read while rows still show (the page shows the error): they
  // are as of the last good read.
  const note = snap.error
    ? {
        text: "As Of " + asOf(snap.state?.at ?? snap.fetchedAt, now),
        problem: "",
      }
    : ageNote(snap.state?.at, snap.state?.error ?? "", now);
  if (!note) return null;
  return (
    <p className="small muted" role="status">
      {note.problem && <AlertTriangle size={14} aria-hidden="true" />}{" "}
      {note.text}
      {note.problem && <>: {note.problem}</>}{" "}
      <HelpTip as="span" doc="cache" section="How a read is answered">
        Core shows the Server's last known state at once and refreshes it in the
        background. The time is when it was read from the Server.
      </HelpTip>
    </p>
  );
}
