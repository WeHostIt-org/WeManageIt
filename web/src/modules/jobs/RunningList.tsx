// The person's running and just finished executions as a list that any page
// or panel can show, with its data hook. The header's button is one user
// (RunningExecutions.tsx); tracker.ts decides what is in it.
import { useEffect, useRef, useSyncExternalStore } from "react";
import { Clock } from "lucide-react";
import { api } from "../../lib/api";
import { inBackground } from "../../lib/loading";
import { poll } from "../../lib/poll";
import { PanelRow } from "../../components/PanelRow";
import { toneIcons } from "../../components/workspace";
import { active, stateWords, toneOf, type Job } from "./model";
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

/** progressWords is a row's line: the state, then how far it is while it
 * runs, when the execution reports that. */
export function progressWords(job: Job) {
  const p = active(job) ? job.progress : undefined;
  const state =
    stateWords(job) +
    (p?.percent === undefined ? "" : ` ${Math.round(p.percent)}%`);
  return p?.message ? `${state} · ${p.message}` : state;
}

// A running one turns, a waiting one shows a clock: neither is a problem,
// so neither has a warning's icon or colour.
function StateIcon({ job }: { job: Job }) {
  if (job.state === "running" && !job.interrupted)
    return <span className="spinner" aria-hidden="true" />;
  const tone = toneOf(job),
    Icon = active(job) ? Clock : toneIcons[tone];
  return (
    <Icon
      size={18}
      className={active(job) ? undefined : tone}
      aria-hidden="true"
    />
  );
}

function Row({ job, onOpen }: { job: Job; onOpen: (id: string) => void }) {
  return (
    <li>
      <button type="button" onClick={() => onOpen(job.id)}>
        <PanelRow
          icon={<StateIcon job={job} />}
          title={whatRan(job)}
          meta={progressWords(job)}
          at={job.finishedAt ?? job.startedAt ?? job.createdAt}
        >
          {/* The line above says it in words. */}
          {active(job) && job.progress?.percent !== undefined && (
            <progress max={100} value={job.progress.percent} aria-hidden />
          )}
        </PanelRow>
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
  const list = useRef<HTMLDivElement>(null);
  // The event stream says when an execution starts and ends, not how far it
  // is, so that is read again while the list is on screen.
  useEffect(
    () =>
      poll(() => {
        if (list.current?.checkVisibility()) executions.refresh();
      }, 5000),
    [],
  );
  const open = (id: string) => {
    onOpen?.();
    showExecution(id);
  };
  return (
    <div className="running-list" ref={list}>
      <Heading>{title}</Heading>
      {running.length ? (
        <ul className="need-list">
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
          <ul className="need-list">
            {finished.map((j) => (
              <Row key={j.id} job={j} onOpen={open} />
            ))}
          </ul>
        </>
      )}
    </div>
  );
}
