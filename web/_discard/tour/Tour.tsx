// To be replaced by the Onboarding tour engine when it merges: this panel
// and lib/tour.ts go then, and steps.ts is what that engine takes over. Until
// then it is off unless Core runs with WMI_GUIDED_TOUR=on.
//
// The guided tour (docs/TOUR.md): a small panel beside the pages it opens,
// one after the other. It never starts by itself, can be left at any step,
// and shows only pages the person has. It is not modal: the page behind
// stays usable, and the keyboard reaches both.
import { useEffect, useRef, useState } from "react";
import { tourEvent } from "../../lib/tour";
import { pageTitle, type Page } from "../../lib/workspaces";
import { stepsFor, type TourStep } from "./steps";
import "./tour.css";

export default function Tour({
  pages,
  onOpen,
}: {
  pages: readonly string[];
  onOpen: (p: Page) => void;
}) {
  const [at, setAt] = useState(-1);
  const heading = useRef<HTMLHeadingElement>(null);
  const back = useRef<HTMLElement | null>(null);
  const steps = stepsFor(pages);
  const step = steps[at];

  const move = (n: number) => {
    if (n < 0 || n >= steps.length) {
      setAt(-1);
      // Back to where it was started from, or the page when that is gone.
      const to = back.current?.isConnected
        ? back.current
        : document.getElementById("main-content");
      to?.focus();
      return;
    }
    setAt(n);
    onOpen(steps[n].page);
  };
  const latest = useRef(move);
  latest.current = move;

  useEffect(() => {
    const start = () => {
      back.current = document.activeElement as HTMLElement | null;
      latest.current(0);
    };
    window.addEventListener(tourEvent, start);
    return () => window.removeEventListener(tourEvent, start);
  }, []);
  // Each step is read out: focus moves to its title.
  useEffect(() => {
    if (at >= 0) heading.current?.focus();
  }, [at]);

  if (!step) return null;
  return (
    <TourPanel
      {...{ step, at, count: steps.length, heading }}
      onMove={(n) => latest.current(n)}
    />
  );
}

/** TourPanel is one step. */
export function TourPanel({
  step,
  at,
  count,
  heading,
  onMove,
}: {
  step: TourStep;
  at: number;
  count: number;
  heading?: React.Ref<HTMLHeadingElement>;
  onMove: (n: number) => void;
}) {
  const last = at === count - 1;
  return (
    <section
      className="panel tour-panel"
      role="dialog"
      aria-labelledby="tour-title"
      aria-describedby="tour-text"
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.stopPropagation();
          onMove(-1);
        }
      }}
    >
      <p className="muted">
        Step {at + 1} of {count}: {pageTitle(step.page)}
      </p>
      <h2 id="tour-title" ref={heading} tabIndex={-1}>
        {step.title}
      </h2>
      <p id="tour-text">{step.text}</p>
      <div className="button-row">
        <button
          type="button"
          className="primary"
          onClick={() => onMove(at + 1)}
        >
          {last ? "Finish" : "Next"}
        </button>
        {at > 0 && (
          <button type="button" onClick={() => onMove(at - 1)}>
            Back
          </button>
        )}
        {!last && (
          <button type="button" onClick={() => onMove(-1)}>
            Leave Tour
          </button>
        )}
      </div>
    </section>
  );
}
