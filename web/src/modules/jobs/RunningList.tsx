// The person's running and just finished executions as a list that any page
// or panel can show, with its data hook. The header's button is one user
// (RunningExecutions.tsx); tracker.ts decides what is in it.
import { useSyncExternalStore } from "react";
import { api } from "../../lib/api";
import { inBackground } from "../../lib/loading";
import { Ago, Status } from "../../components/workspace";
import { stateWords, toneOf, type Job } from "./model";
import { ExecutionTracker } from "./tracker";
import "./running.css";

/** executions is the app's one tracker. */
export const executions = new ExecutionTracker({
  read: (path) => inBackground(() => api(path)),
  setTimer: (fn, ms) => setTimeout(fn, ms),
  clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
  // Storage can be off or full; then a reload starts afresh.
  load: (key) => {
    try {
      return sessionStorage.getItem(key);
    } catch {
      return null;
    }
  },
  save: (key, value) => {
    try {
      sessionStorage.setItem(key, value);
    } catch {
      /* As above. */
    }
  },
});
/** useExecutions is the person's running and just finished executions, live.
 * ExecutionWatch, mounted once by the app, keeps it fed; using it asks Core
 * for nothing more. */
export const useExecutions = () =>
  useSyncExternalStore(
    executions.subscribe,
    executions.snapshot,
    executions.snapshot,
  );

// ExecutionWatch holds the window, so it outlives whatever it was opened
// from.
export const executionWindow = { show: (_id: string) => {} };
/** showExecution opens an execution's window over the page. */
export const showExecution = (id: string) => executionWindow.show(id);

/** whatRan names an execution. A Stack's label is its name and Server, so
 * its action goes first. */
export function whatRan(job: Job) {
  const action = /^compose\.(\w+)$/.exec(job.kind)?.[1];
  return action
    ? `${action[0].toUpperCase()}${action.slice(1)} ${job.label}`
    : job.label;
}

function Row({ job, onOpen }: { job: Job; onOpen: (id: string) => void }) {
  return (
    <li>
      <button type="button" onClick={() => onOpen(job.id)}>
        <span>
          <strong>{whatRan(job)}</strong>
          <small>
            <Status tone={toneOf(job)}>{stateWords(job)}</Status>{" "}
            <Ago at={job.finishedAt ?? job.startedAt ?? job.createdAt} />
          </small>
        </span>
      </button>
    </li>
  );
}

/** RunningList lists them; choosing one opens its window. onOpen is called
 * first, for a panel that closes itself. */
export function RunningList({
  onOpen,
  heading: Heading = "h2",
  title = "Running",
  finished: withFinished = true,
}: {
  onOpen?: () => void;
  heading?: "h2" | "h3" | "h4";
  title?: string;
  finished?: boolean;
}) {
  const { running, finished } = useExecutions();
  const open = (id: string) => {
    onOpen?.();
    showExecution(id);
  };
  return (
    <div className="running-list">
      <Heading>{title}</Heading>
      {running.length ? (
        <ul>
          {running.map((j) => (
            <Row key={j.id} job={j} onOpen={open} />
          ))}
        </ul>
      ) : (
        <p className="muted small">Nothing is running.</p>
      )}
      {withFinished && finished.length > 0 && (
        <>
          <Heading>Just Finished</Heading>
          <ul>
            {finished.map((j) => (
              <Row key={j.id} job={j} onOpen={open} />
            ))}
          </ul>
        </>
      )}
    </div>
  );
}
