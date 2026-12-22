// What a list or summary shows for each state of its read (lib/liststate.ts):
// placeholders until the first answer, an empty state only after a
// successful one, an error with Retry, and the last good data kept on
// screen, with its time, while a newer read runs or after it failed.
import { useEffect, useState, type ReactNode } from "react";
import { message } from "../lib/api";
import { asOf } from "../lib/asof";
import type { ListState as State, Read } from "../lib/liststate";
import type { Snapshot } from "../lib/pagecache";
import { usePoll } from "../lib/poll";
import { Spinner } from "./Button";
import { LoadingPlaceholder } from "./Skeleton";
import { StateAge } from "./StateAge";
import { ErrorBox } from "./ui";

type Shown = Snapshot<unknown> & State & Pick<Read<unknown>, "retry">;

/** ReadStatus is the line above a list: the failed read's error with Retry
 * (saying that what shows is the last good data, and from when), Updating
 * while other data is read, else how old the data is (StateAge). Place it
 * once per read, above what the read fills. */
export function ReadStatus({ read }: { read: Shown }) {
  if (read.error)
    return (
      <div className="read-error">
        <ErrorBox error={message(read.error)} stay />
        {read.stale && (
          <p className="small muted" role="status">
            Showing the last good data, as of{" "}
            {asOf(read.state?.at ?? read.fetchedAt)}.
          </p>
        )}
        <button type="button" onClick={() => void read.retry()}>
          Retry
        </button>
      </div>
    );
  return (
    <>
      {/* Always present, so screen readers hear it change. */}
      <p className="read-updating small muted" role="status">
        {read.refreshing && (
          <>
            <Spinner /> Updating…
            {read.fetchedAt > 0 &&
              ` Showing data as of ${asOf(read.fetchedAt)}.`}
          </>
        )}
      </p>
      {!read.refreshing && <StateAge snap={read} />}
    </>
  );
}

/** ListState shows children once there is something to list, and otherwise
 * what the read's state calls for. status={false} leaves the error to a
 * ReadStatus placed elsewhere, such as above a toolbar's table. */
export function ListState({
  read,
  loading,
  empty,
  notConfigured = null,
  status = true,
  children = null,
}: {
  read: Shown;
  /** loading is the placeholder, in the shape of what will come; a label
   * alone gives the usual table. */
  loading: ReactNode;
  /** empty shows only after a successful answer with nothing in it. */
  empty: ReactNode;
  notConfigured?: ReactNode;
  status?: boolean;
  children?: ReactNode;
}) {
  const body = {
    loading,
    waiting: loading,
    "not-configured": notConfigured,
    empty,
    loaded: children,
    error: null,
  }[read.phase];
  return (
    <>
      {status && read.phase !== "not-configured" && <ReadStatus read={read} />}
      {typeof body === "string" ? <LoadingPlaceholder label={body} /> : body}
    </>
  );
}

/** knownCount is a count for a heading, tab or tile: the number once an
 * answer gave it, "…" while it is read, "Unknown" when that failed. Never
 * pass a zero that only means "not read yet". */
export function knownCount(
  read: Pick<Shown, "phase">,
  count: number | undefined,
) {
  if (count !== undefined && ["loaded", "empty"].includes(read.phase))
    return count.toLocaleString();
  return read.phase === "error" ? "Unknown" : "…";
}

/** Elapsed counts the seconds since a slow read started. It is a timer, so
 * screen readers can read it but are not told every second. */
export function Elapsed({ since }: { since: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => setNow(Date.now()), [since]);
  usePoll(() => setNow(Date.now()), since ? 1000 : null);
  if (!since) return null;
  const s = Math.max(0, Math.floor((now - since) / 1000));
  return (
    <span role="timer">
      {s} {s === 1 ? "second" : "seconds"}
    </span>
  );
}
