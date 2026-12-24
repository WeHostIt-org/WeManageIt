// The header's executions button, with how many of the person's executions
// run now, and the notice that says one finished, on whatever page they are
// (docs/JOBS.md, Closing The Window). tracker.ts decides what is in both.
import {
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { Activity, X } from "lucide-react";
import { api, executionStartedEvent } from "../../lib/api";
import { feed } from "../../lib/live";
import { inBackground } from "../../lib/loading";
import { poll } from "../../lib/poll";
import ErrorBoundary from "../../components/ErrorBoundary";
import { Ago, Status } from "../../components/workspace";
import { stateWords, toneOf, type Job } from "./model";
import { ExecutionTracker, retry } from "./tracker";
import "./running.css";

const JobDialog = lazy(() =>
  import("./JobDialog").then((m) => ({ default: m.JobDialog })),
);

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
const useExecutions = () =>
  useSyncExternalStore(
    executions.subscribe,
    executions.snapshot,
    executions.snapshot,
  );

/** countName is the button's name, with what it counts. */
export function countName(running: number, more = false) {
  if (!running) return "Your executions, none running";
  return `Your executions, ${running}${more ? " or more" : ""} running`;
}
/** whatRan names an execution. A Stack's label is its name and Server, so
 * its action goes first. */
export function whatRan(job: Job) {
  const action = /^compose\.(\w+)$/.exec(job.kind)?.[1];
  return action
    ? `${action[0].toUpperCase()}${action.slice(1)} ${job.label}`
    : job.label;
}
/** outcome is a finished execution in one sentence. */
export const outcome = (job: Job) =>
  `${whatRan(job)} ${
    job.interrupted
      ? "was interrupted"
      : job.state === "succeeded"
        ? "succeeded"
        : job.state === "cancelled"
          ? "was cancelled"
          : "failed"
  }.`;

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

/** ExecutionsButton shows only while there is something in it. */
export function ExecutionsButton({ onAll }: { onAll: () => void }) {
  const { on, running, more, finished } = useExecutions();
  const panel = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    const dismiss = (e: PointerEvent) => {
      if (panel.current && !panel.current.contains(e.target as Node))
        panel.current.open = false;
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key === "Escape" && panel.current?.open) {
        panel.current.open = false;
        panel.current.querySelector("summary")?.focus();
      }
    };
    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("keydown", escape);
    };
  }, []);
  if (!on || (!running.length && !finished.length)) return null;
  // The window takes focus, and gives it back to the button.
  const close = () => {
    if (!panel.current) return;
    panel.current.open = false;
    panel.current.querySelector("summary")?.focus();
  };
  const open = (id: string) => {
    close();
    showExecution(id);
  };
  return (
    <details
      className="account-menu notification-inbox running-executions"
      ref={panel}
    >
      <summary
        className="notification-button"
        aria-label={countName(running.length, more)}
        title="Your Executions"
      >
        <Activity size={20} aria-hidden="true" />
        {running.length > 0 && (
          <span className="notification-count running-count" aria-hidden="true">
            {running.length}
            {more && "+"}
          </span>
        )}
      </summary>
      <div
        className="account-popover inbox-popover"
        role="group"
        aria-label="Your Executions"
      >
        <h2>Running</h2>
        {running.length ? (
          <ul>
            {running.map((j) => (
              <Row key={j.id} job={j} onOpen={open} />
            ))}
          </ul>
        ) : (
          <p className="muted small">Nothing is running.</p>
        )}
        {finished.length > 0 && (
          <>
            <h2>Just Finished</h2>
            <ul>
              {finished.map((j) => (
                <Row key={j.id} job={j} onOpen={open} />
              ))}
            </ul>
          </>
        )}
        <div className="running-foot">
          <button
            type="button"
            onClick={() => {
              close();
              onAll();
            }}
          >
            All Executions
          </button>
          {finished.length > 0 && (
            <button
              type="button"
              onClick={() => {
                close();
                executions.clear();
              }}
            >
              Clear Finished
            </button>
          )}
        </div>
      </div>
    </details>
  );
}

// The host below shows the window, so it outlives the button and the notice
// it was opened from.
let show: (id: string) => void = () => {};
export const showExecution = (id: string) => show(id);

// A success goes away by itself after this long, unless it is pointed at or
// has focus; it stays in the button's list. Anything else stays.
const successStays = 20_000;

function Notice({ job }: { job: Job }) {
  const [held, setHeld] = useState(false);
  const passing = job.state === "succeeded" && !job.interrupted;
  useEffect(() => {
    if (!passing || held) return;
    // A window over the page hides the notice; it waits for that to close.
    const timer = setInterval(() => {
      if (!document.querySelector("dialog:modal")) executions.dismiss(job.id);
    }, successStays);
    return () => clearInterval(timer);
  }, [passing, held, job.id]);
  return (
    <li
      className={"running-notice " + toneOf(job)}
      onPointerEnter={() => setHeld(true)}
      onPointerLeave={() => setHeld(false)}
      onFocus={() => setHeld(true)}
      onBlur={() => setHeld(false)}
    >
      <div>
        <Status tone={toneOf(job)}>{stateWords(job)}</Status>
        <p>{whatRan(job)}</p>
        <button
          type="button"
          className="text-button"
          aria-label={`View Execution: ${whatRan(job)}`}
          onClick={() => {
            executions.dismiss(job.id);
            showExecution(job.id);
          }}
        >
          View Execution
        </button>
      </div>
      <button
        type="button"
        className="icon-button"
        aria-label={`Dismiss: ${whatRan(job)}`}
        title="Dismiss"
        onClick={() => executions.dismiss(job.id)}
      >
        <X size={16} aria-hidden="true" />
      </button>
    </li>
  );
}

/** ExecutionWatch follows the person's executions, shows the notices and
 * holds the reopened window. Mount it once, for people who may read
 * executions. */
export function ExecutionWatch({
  user,
}: {
  user: { id: string; username: string };
}) {
  const [id, setId] = useState("");
  const { notices } = useExecutions();
  useEffect(() => {
    void executions.start(user.username, user.id);
    const started = (e: Event) =>
      executions.started((e as CustomEvent<string>).detail);
    window.addEventListener(executionStartedEvent, started);
    const unsubscribe = feed().subscribeAll((b) => executions.changed(b));
    let stopPoll: (() => void) | undefined;
    const unwatch = feed().watch((s) => {
      stopPoll?.();
      stopPoll = undefined;
      if (s === "down") stopPoll = poll(() => executions.read(), retry);
    });
    show = setId;
    return () => {
      show = () => {};
      window.removeEventListener(executionStartedEvent, started);
      stopPoll?.();
      unwatch();
      unsubscribe();
      executions.stop();
    };
  }, [user.id, user.username]);
  // The region is there before its words, so screen readers say them. Under
  // an open window nothing is announced; the words wait until it closes.
  const [said, setSaid] = useState("");
  const words = notices.map(outcome).join(" ");
  useEffect(() => {
    if (!words) return setSaid("");
    const say = () => {
      if (document.querySelector("dialog:modal")) return;
      setSaid(words);
      clearInterval(timer);
    };
    const timer = setInterval(say, 500);
    return () => clearInterval(timer);
  }, [words]);
  return (
    <>
      <div className="sr-only" role="status" aria-label="Finished executions">
        {said}
      </div>
      {notices.length > 0 && (
        <ul className="running-notices" aria-label="Finished Executions">
          {notices.map((j) => (
            <Notice key={j.id} job={j} />
          ))}
        </ul>
      )}
      {id && (
        <ErrorBoundary label="Execution" compact>
          <Suspense fallback={null}>
            <JobDialog key={id} id={id} onClose={() => setId("")} />
          </Suspense>
        </ErrorBoundary>
      )}
    </>
  );
}
