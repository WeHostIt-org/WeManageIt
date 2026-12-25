// The tour of the header (Help, Take The Tour): one card at a time, beside
// the part it is about. A part that is not on the screen, for this person or
// at this width, is skipped. Nothing about it is saved.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import "./tour.css";

export type TourStep = { target: string; title: string; text: string };

export const tourSteps: TourStep[] = [
  {
    target: '[data-tour="workspaces"]',
    title: "Workspaces",
    text: "This button names the workspace you are in and opens the switcher, with every workspace you can use. Pin the ones you open most.",
  },
  {
    target: '[data-tour="search"]',
    title: "Search",
    text: "Find workspaces, pages, servers and docs. Ctrl+K opens it on any page. Start with > to run a command.",
  },
  {
    target: "#app-navigation",
    title: "Pages",
    text: "The sidebar lists the pages of the workspace you are in. The button at the left of the header makes it narrow.",
  },
  {
    target: ".app-header .qa-button",
    title: "Quick Access",
    text: "Your favourite pages. The star beside a page's title adds the page here.",
  },
  {
    target: ".app-header .running-executions",
    title: "Running Now",
    text: "What you started and what just finished. You can close an execution's window and find it here again.",
  },
  {
    target: '[data-tour="needs"]',
    title: "Needs You",
    text: "Approvals that wait for your answer, open incidents and your notifications.",
  },
  {
    target: '[data-tour="help"]',
    title: "Help",
    text: "The Wiki, the documentation of the page you are on, and this tour.",
  },
  {
    target: '[data-tour="account"]',
    title: "Your Account",
    text: "Your settings, sign-in, accessibility and theme. Use Classic Header brings back the old header and workspace menu.",
  },
];

const boxOf = (s: TourStep) => {
  const r = document.querySelector(s.target)?.getBoundingClientRect();
  return r && r.width > 0 && r.height > 0 && r.right > 0 && r.left < innerWidth
    ? r
    : null;
};

export default function Tour({ onClose }: { onClose: () => void }) {
  const [steps] = useState(() => tourSteps.filter(boxOf)),
    [at, setAt] = useState(0),
    [, moved] = useState(0);
  const dialog = useRef<HTMLDialogElement>(null),
    title = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);
  useEffect(() => title.current?.focus(), [at]);
  useEffect(() => {
    const again = () => moved((n) => n + 1);
    addEventListener("resize", again);
    return () => removeEventListener("resize", again);
  }, []);
  const step = steps[at],
    box = step && boxOf(step),
    last = at >= steps.length - 1;
  const close = () => {
    dialog.current?.close();
    onClose();
  };
  // The sidebar is as tall as the window: the card goes beside it.
  const beside = !!box && box.height > innerHeight / 2;
  return (
    <dialog
      ref={dialog}
      className="head-tour"
      aria-labelledby="head-tour-title"
      aria-describedby="head-tour-text"
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
    >
      {box && (
        <div
          className="head-tour-ring"
          aria-hidden="true"
          style={{
            left: box.left - 4,
            top: box.top - 4,
            width: box.width + 8,
            height: box.height + 8,
          }}
        />
      )}
      <div
        className="head-tour-card"
        style={
          (box && {
            // clamped in the style sheet, so it never leaves the window
            ["--at-x" as string]: (beside ? box.right + 16 : box.left) + "px",
            ["--at-y" as string]:
              (beside ? box.top + 24 : box.bottom + 14) + "px",
          }) ||
          undefined
        }
      >
        <h2 id="head-tour-title" ref={title} tabIndex={-1}>
          {step?.title ?? "Nothing To Show"}
        </h2>
        <p id="head-tour-text">
          {step?.text ?? "The header is hidden on this page."}
        </p>
        <div className="head-tour-foot">
          <span className="muted small">
            {step && `Step ${at + 1} of ${steps.length}`}
          </span>
          {at > 0 && (
            <button type="button" onClick={() => setAt(at - 1)}>
              Back
            </button>
          )}
          {!last && (
            <button type="button" onClick={close}>
              Skip
            </button>
          )}
          <button
            type="button"
            className="primary"
            onClick={() => (last ? close() : setAt(at + 1))}
          >
            {last ? "Done" : "Next"}
          </button>
        </div>
      </div>
    </dialog>
  );
}
