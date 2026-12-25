// SetupChecklist lists what a page or a resource needs before it works: each
// step says whether it is done and Take Me There opens the screen where it is
// done, with the chosen resource kept (docs/ONBOARDING.md is the first-day
// list; this is per page). NotSetUp and NothingFound tell an empty page that
// waits for setup from one that is set up and has nothing to show.
import { useState, type ReactNode } from "react";
import { ArrowUpRight } from "lucide-react";
import { Status, type Tone } from "./workspace";
import "./setup-checklist.css";

/** SetupState: done, to do, waiting for an earlier step, or not known. */
export type SetupState = "done" | "missing" | "blocked" | "unknown";

export type SetupStep = {
  id: string;
  label: string;
  state: SetupState;
  /** One line on what is there now, or what is missing. */
  detail?: ReactNode;
  /** Recommended, not needed for the page to work. */
  optional?: boolean;
  /** Where the step is done: a link that names the resource, or a dialog on
   * this page. */
  go: string | (() => void);
};

/** setupProgress counts the steps; ready is every needed step done. */
export function setupProgress(steps: SetupStep[]) {
  return {
    done: steps.filter((s) => s.state === "done").length,
    total: steps.length,
    ready: steps.every((s) => s.optional || s.state === "done"),
  };
}

/** after is a step's state once the step it needs is done, else blocked. */
export function after(
  needed: SetupState | boolean,
  state: SetupState,
): SetupState {
  if (state === "done") return state;
  return needed === true || needed === "done" ? state : "blocked";
}

/** stateOf reads a fact that may not be known yet. */
export const stateOf = (fact: boolean | null | undefined): SetupState =>
  fact === null || fact === undefined ? "unknown" : fact ? "done" : "missing";

const words: Record<SetupState, [Tone, string]> = {
  done: ["good", "Done"],
  missing: ["warn", "To Do"],
  blocked: ["neutral", "Waiting"],
  unknown: ["unknown", "Not Known"],
};

function Steps({ steps }: { steps: SetupStep[] }) {
  return (
    <ol className="setup-steps">
      {steps.map((s) => {
        const [tone, word] =
          s.state === "missing" && s.optional
            ? (["neutral", "Recommended"] as [Tone, string])
            : words[s.state];
        const name = "Take Me There: " + s.label;
        const label = (
          <>
            Take Me There
            <ArrowUpRight size={16} aria-hidden="true" />
          </>
        );
        return (
          <li key={s.id} data-state={s.state}>
            <span className="setup-step-state">
              <Status tone={tone}>{word}</Status>
            </span>
            <span className="setup-step-text">
              <strong>{s.label}</strong>
              {s.detail && <span className="muted">{s.detail}</span>}
            </span>
            {typeof s.go === "string" ? (
              <a className="button" href={s.go} aria-label={name}>
                {label}
              </a>
            ) : (
              <button type="button" onClick={s.go} aria-label={name}>
                {label}
              </button>
            )}
          </li>
        );
      })}
    </ol>
  );
}

const storageKey = (id: string) => "wmi.setup." + id;

function remembered(id: string) {
  try {
    return localStorage.getItem(storageKey(id)) === "closed";
  } catch {
    return false;
  }
}

/** SetupChecklist shows a page's steps until they are done, then one closed
 * line. Closing it is remembered per id. */
export default function SetupChecklist({
  id,
  title = "Setup For This Page",
  steps,
  hideWhenDone = false,
}: {
  id: string;
  title?: string;
  /** null while they are read. */
  steps: SetupStep[] | null;
  /** Nothing at all once every step is done, for overview pages. */
  hideWhenDone?: boolean;
}) {
  const [closed, setClosed] = useState(() => remembered(id));
  if (!steps) return null;
  const { done, total, ready } = setupProgress(steps);
  if (hideWhenDone && done === total) return null;
  return (
    <details
      className="panel setup-checklist"
      open={!ready && !closed}
      onToggle={(e) => {
        // Closing by itself when the last step is done is not a choice.
        const now = !e.currentTarget.open;
        if (ready || now === closed) return;
        setClosed(now);
        try {
          if (now) localStorage.setItem(storageKey(id), "closed");
          else localStorage.removeItem(storageKey(id));
        } catch {
          // Private windows may keep nothing.
        }
      }}
    >
      <summary>
        <h2>{title}</h2>
        <span className="muted">
          {done === total
            ? "Every step done"
            : `${done} of ${total} done${ready ? ", ready to use" : ""}`}
        </span>
      </summary>
      <Steps steps={steps} />
    </details>
  );
}

/** NotSetUp is an empty page that needs setting up first, with the steps. */
export function NotSetUp({
  title,
  children,
  steps,
}: {
  title: string;
  children: ReactNode;
  steps: SetupStep[];
}) {
  return (
    <section className="panel setup-empty" aria-label={title}>
      <header>
        <Status tone="warn">Not Set Up</Status>
        <h2>{title}</h2>
        <p>{children}</p>
      </header>
      <Steps steps={steps} />
    </section>
  );
}

/** NothingFound is an empty page whose setup is done: it looked and there is
 * nothing. The link leads back to the setup. */
export function NothingFound({
  title,
  children,
  go,
  goLabel = "Check the Setup",
}: {
  title: string;
  children: ReactNode;
  go?: string | (() => void);
  goLabel?: string;
}) {
  return (
    <section className="setup-empty setup-found" aria-label={title}>
      <header>
        <Status tone="good">Set Up, Nothing Found</Status>
        <h2>{title}</h2>
        <p>{children}</p>
      </header>
      {typeof go === "string" ? (
        <a className="button" href={go}>
          {goLabel}
        </a>
      ) : go ? (
        <button type="button" onClick={go}>
          {goLabel}
        </button>
      ) : null}
    </section>
  );
}
