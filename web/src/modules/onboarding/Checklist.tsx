// The setup checklist, one component wherever it shows: the welcome page,
// the Dashboard and a tenant's Overview. An item is done or not in words and
// by its icon's shape, never by colour alone.
import { useState } from "react";
import { CheckCircle2, Circle, CircleMinus, X } from "lucide-react";
import { message } from "../../lib/api";
import { pageHash, type Page } from "../../lib/workspaces";
import { ErrorBox } from "../../components/ui";
import RowMenu from "../../components/RowMenu";
import { progressOf, stepsOf, type Step } from "./items";
import { changeOnboarding, setChecklistItem, useOnboarding } from "./model";

const icons = { open: Circle, done: CheckCircle2, skipped: CircleMinus };
const words = { open: "", done: "Done", skipped: "Skipped" };

export function ChecklistCard({
  title = "Setup Checklist",
  steps,
  headingLevel = 2,
  onOpen,
  onMark,
  onDismiss,
}: {
  title?: string;
  steps: Step[];
  headingLevel?: 2 | 3;
  /** Called when an item is opened. A step without a hash relies on it. */
  onOpen?: (step: Step) => void;
  /** Lets the person mark an item themselves. */
  onMark?: (step: Step, state: "done" | "skipped" | "auto") => Promise<void>;
  onDismiss?: () => Promise<void>;
}) {
  const [error, setError] = useState(""),
    [said, setSaid] = useState("");
  const { finished, total } = progressOf(steps);
  const Heading = `h${headingLevel}` as "h2" | "h3";
  async function run(work: () => Promise<void>, done: string) {
    setError("");
    try {
      await work();
      setSaid(done);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel ob-checklist" aria-label={title}>
      <Heading>{title}</Heading>
      <div className="ob-progress">
        <progress
          max={total}
          value={finished}
          aria-label={title + " progress"}
        />
        <span>
          {finished} of {total} done
        </span>
      </div>
      <ErrorBox error={error} stay />
      <ul className="ob-steps">
        {steps.map((s) => {
          const Icon = icons[s.state];
          return (
            <li key={s.key} data-state={s.state}>
              <Icon size={18} aria-hidden="true" />
              {s.state !== "open" ? (
                <span className="ob-step-name">{s.title}</span>
              ) : s.hash ? (
                <a
                  className="ob-step-name"
                  href={s.hash}
                  onClick={() => onOpen?.(s)}
                >
                  {s.title}
                </a>
              ) : (
                <button
                  type="button"
                  className="text-button ob-step-name"
                  onClick={() => onOpen?.(s)}
                >
                  {s.title}
                </button>
              )}
              {s.state !== "open" && (
                <span className="ob-step-state">{words[s.state]}</span>
              )}
              {onMark && !s.detected && (
                <RowMenu
                  label={`More for ${s.title}`}
                  actions={
                    s.state === "open"
                      ? [
                          {
                            label: "Mark As Done",
                            onSelect: () =>
                              void run(
                                () => onMark(s, "done"),
                                s.title + " marked as done",
                              ),
                          },
                          {
                            label: "Skip This",
                            onSelect: () =>
                              void run(
                                () => onMark(s, "skipped"),
                                s.title + " skipped",
                              ),
                          },
                        ]
                      : [
                          {
                            label: "Put Back On The List",
                            onSelect: () =>
                              void run(
                                () => onMark(s, "auto"),
                                s.title + " is back on the list",
                              ),
                          },
                        ]
                  }
                />
              )}
            </li>
          );
        })}
      </ul>
      {onDismiss && (
        <button
          type="button"
          className="ob-dismiss"
          onClick={() => void run(onDismiss, "Checklist dismissed")}
        >
          <X size={16} aria-hidden="true" /> Dismiss Checklist
        </button>
      )}
      <p className="sr-only" role="status">
        {said}
      </p>
    </section>
  );
}

/** The person's steps, as this app shows them. */
export function useSteps(shown: (page: Page) => boolean): Step[] {
  const s = useOnboarding();
  return s ? stepsOf(s.checklist.items, s.goals, shown) : [];
}

/** SetupChecklist is the person's own list. evenDismissed shows it on the
 * welcome page's request after it was put away. */
export function SetupChecklist({
  shown,
  headingLevel,
  onAddServer,
}: {
  shown: (page: Page) => boolean;
  headingLevel?: 2 | 3;
  /** Opens the add server form, for the item that needs one. */
  onAddServer?: () => void;
}) {
  const s = useOnboarding();
  const steps = useSteps(shown);
  if (!s || steps.length === 0 || s.checklist.dismissed) return null;
  return (
    <ChecklistCard
      headingLevel={headingLevel}
      steps={
        onAddServer
          ? steps.map((x) => (x.key === "server" ? { ...x, hash: "" } : x))
          : steps
      }
      onOpen={(x) => {
        if (x.key === "server") onAddServer?.();
        // Nobody has to hide a section for this one: looking is enough.
        if (x.key === "sections") void setChecklistItem(x.key, "done");
      }}
      onMark={(x, state) => setChecklistItem(x.key, state)}
      onDismiss={() => changeOnboarding({ checklistDismissed: true })}
    />
  );
}

/** ChecklistRing is the sidebar's reminder until the list is finished or
 * dismissed: how far it is, as a ring and in words. */
export function ChecklistRing({
  shown,
  collapsed,
}: {
  shown: (page: Page) => boolean;
  collapsed: boolean;
}) {
  const s = useOnboarding();
  const { finished, total } = progressOf(useSteps(shown));
  if (!s?.enabled || !total || finished === total || s.checklist.dismissed)
    return null;
  const text = `Setup Checklist: ${finished} of ${total} done`;
  const round = 2 * Math.PI * 8;
  return (
    <a
      className="ob-ring"
      href={pageHash("Welcome")}
      title={collapsed ? text : undefined}
      aria-label={text}
    >
      <svg viewBox="0 0 20 20" width={20} height={20} aria-hidden="true">
        <circle cx="10" cy="10" r="8" className="ob-ring-track" />
        <circle
          cx="10"
          cy="10"
          r="8"
          className="ob-ring-value"
          strokeDasharray={`${(finished / total) * round} ${round}`}
          transform="rotate(-90 10 10)"
        />
      </svg>
      <span className="nav-text">
        Setup Checklist{" "}
        <small>
          {finished} of {total}
        </small>
      </span>
    </a>
  );
}
