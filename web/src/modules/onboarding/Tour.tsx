// The tour engine (docs/ONBOARDING.md, "Tours"). It plays a tour from
// tours.ts: the page dims but for what the step is about, and the step's
// card stands beside it.
//
// Keyboard: focus moves into the card and stays there (the rest of the app
// is inert), the arrows move between steps, Escape closes, and focus goes
// back to where it was. Steps never advance by themselves. Each step is
// read out by a polite live region, since focus stays on the button used.
import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { X } from "lucide-react";
import { keepTabWithin } from "../../components/ConfirmDialog";
import type { Page } from "../../lib/workspaces";
import { english, fill } from "./languages";
import { targetsOf, type Tour, type TourStep } from "./tours";

export type TourEnd = "completed" | "skipped";

/** shownBox says whether an element can be pointed at: drawn, and not in a
 * closed drawer (inert, or off to the side). */
function shownBox(el: Element): boolean {
  const r = el.getBoundingClientRect();
  return (
    r.width > 0 &&
    r.height > 0 &&
    r.right > 0 &&
    r.left < window.innerWidth &&
    !el.closest("#root [inert]") &&
    getComputedStyle(el).visibility !== "hidden"
  );
}

/** findTarget is the element a step is about, the first of its targets on
 * the screen. */
export function findTarget(step: TourStep): HTMLElement | null {
  for (const name of targetsOf(step))
    for (const el of document.querySelectorAll<HTMLElement>(
      `[data-tour="${CSS.escape(name)}"]`,
    ))
      if (shownBox(el)) return el;
  return null;
}

type Box = { top: number; left: number; width: number; height: number };
const gap = 14,
  edge = 12;

/** placeCard puts the card beside the target: on the side the step asks
 * for, else on the first side with room, else at the foot of the window
 * (or its top when the target is low). It never leaves the window. */
export function placeCard(
  target: Box | null,
  card: { width: number; height: number },
  view: { width: number; height: number },
  prefer: TourStep["placement"] = "bottom",
): { top: number; left: number } {
  const clamp = (v: number, max: number) =>
    Math.max(edge, Math.min(v, Math.max(edge, max - edge)));
  if (!target)
    return {
      top: clamp((view.height - card.height) / 2, view.height - card.height),
      left: clamp((view.width - card.width) / 2, view.width - card.width),
    };
  const middleX = target.left + target.width / 2 - card.width / 2,
    middleY = target.top + target.height / 2 - card.height / 2;
  const sides = {
    bottom: {
      fits:
        target.top + target.height + gap + card.height + edge <= view.height,
      top: target.top + target.height + gap,
      left: middleX,
    },
    top: {
      fits: target.top - gap - card.height >= edge,
      top: target.top - gap - card.height,
      left: middleX,
    },
    right: {
      fits: target.left + target.width + gap + card.width + edge <= view.width,
      top: middleY,
      left: target.left + target.width + gap,
    },
    left: {
      fits: target.left - gap - card.width >= edge,
      top: middleY,
      left: target.left - gap - card.width,
    },
  };
  const side = [prefer, "bottom", "top", "right", "left"]
    .map((s) => sides[s as keyof typeof sides])
    .find((s) => s.fits);
  const low = target.top + target.height / 2 > view.height / 2;
  const at = side ?? {
    top: low ? edge : view.height - card.height - edge,
    left: middleX,
  };
  return {
    top: clamp(at.top, view.height - card.height),
    left: clamp(at.left, view.width - card.width),
  };
}

/** words renders a step's text: **bold**, `code` and links to places in
 * this app (#…). Anything else, HTML included, is plain text, so a tour
 * from a plugin cannot put markup or an outside link on the page. A link
 * that allow refuses is its words alone. */
export function words(
  text: string,
  allow: (hash: string) => boolean = () => true,
): ReactNode[] {
  const out: ReactNode[] = [];
  const pattern = /\*\*([^*]+)\*\*|`([^`]+)`|\[([^\]]+)\]\((#[^)\s]*)\)/g;
  let from = 0;
  for (const m of text.matchAll(pattern)) {
    out.push(text.slice(from, m.index));
    from = m.index + m[0].length;
    if (m[1]) out.push(<strong key={m.index}>{m[1]}</strong>);
    else if (m[2])
      out.push(
        ...m[2]
          .split(" ")
          .flatMap((k, i) => [
            i ? " " : "",
            <kbd key={`${m.index}-${i}`}>{k}</kbd>,
          ]),
      );
    else if (!allow(m[4])) out.push(m[3]);
    else
      out.push(
        <a key={m.index} href={m[4]}>
          {m[3]}
        </a>,
      );
  }
  out.push(text.slice(from));
  return out;
}
const plain = (text: string) =>
  text
    .replace(/\*\*([^*]+)\*\*|`([^`]+)`/g, "$1$2")
    .replace(/\[([^\]]+)\]\(#[^)\s]*\)/g, "$1");

const pause = (ms: number) => new Promise((r) => setTimeout(r, ms));

export default function TourPlayer({
  tour,
  steps: given,
  onOpen,
  onEnd,
}: {
  tour: Tour;
  /** The steps this person gets (stepsFor). */
  steps: TourStep[];
  onOpen: (page: Page) => void;
  onEnd: (how: TourEnd) => void;
}) {
  // A step whose target turns out to be missing leaves the list, so the
  // counter always counts what is shown. Those without a page of their own
  // are known now.
  const [steps, setSteps] = useState(() =>
    given.filter(
      (s) =>
        s.page || !targetsOf(s).length || findTarget(s) || missing(tour, s),
    ),
  );
  const [index, setIndex] = useState(0);
  // What is on the screen: the step whose target was found last. It stays
  // while the next step's page opens, so card and spotlight always agree.
  const [view, setView] = useState<{
    step: TourStep;
    target: HTMLElement | null;
  } | null>(null);
  const target = view?.target ?? null,
    ready = view !== null;
  const [box, setBox] = useState<Box | null>(null);
  const [at, setAt] = useState<{ top: number; left: number }>();
  const forward = useRef(true);
  const card = useRef<HTMLDivElement>(null),
    next = useRef<HTMLButtonElement>(null);
  const titleId = useId(),
    textId = useId(),
    fromId = useId();
  const wanted = steps[index];
  const waiting = view?.step !== wanted;
  const step = view?.step ?? wanted;
  const end = useRef(onEnd);
  end.current = onEnd;

  // Nothing left to show ends the tour rather than leaving a dimmed page.
  useEffect(() => {
    if (!wanted) end.current("completed");
  }, [wanted]);

  // The rest of the app is inert while the tour is open, and focus returns
  // to what opened it.
  useEffect(() => {
    const root = document.getElementById("root");
    const opener = document.activeElement as HTMLElement | null;
    root?.setAttribute("inert", "");
    return () => {
      root?.removeAttribute("inert");
      if (
        opener &&
        opener !== document.body &&
        opener.isConnected &&
        opener.getClientRects().length
      )
        opener.focus();
      else document.getElementById("main-content")?.focus();
    };
  }, []);

  // Each step opens its page, then waits a moment for its target.
  useEffect(() => {
    if (!wanted) return;
    const step = wanted;
    let live = true;
    if (step.page) onOpen(step.page);
    void (async () => {
      // The page before this one has a title too: let it go first.
      if (step.page) await pause(60);
      let found = findTarget(step);
      if (targetsOf(step).length)
        for (let i = 0; !found && i < 40 && live; i++) {
          await pause(100);
          found = findTarget(step);
        }
      if (!live) return;
      if (!found && targetsOf(step).length) {
        missing(tour, step);
        setSteps((all) => all.filter((s) => s !== step));
        if (!forward.current) setIndex((i) => Math.max(0, i - 1));
        return;
      }
      found?.scrollIntoView({ block: "nearest", inline: "nearest" });
      setView({ step, target: found });
    })();
    return () => {
      live = false;
    };
    // onOpen changes with every draw of the app.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wanted]);

  // The spotlight and the card follow the target as the page moves.
  const measure = useCallback(() => {
    const r = target?.isConnected ? target.getBoundingClientRect() : null;
    const pad = 6;
    // A target taller than the window is lit only as far as it shows.
    const top = r ? Math.max(4, r.top - pad) : 0,
      left = r ? Math.max(4, r.left - pad) : 0;
    const b = r && {
      top,
      left,
      width: Math.min(window.innerWidth - 4, r.right + pad) - left,
      height: Math.min(window.innerHeight - 4, r.bottom + pad) - top,
    };
    setBox(b);
    const c = card.current?.getBoundingClientRect();
    if (c)
      setAt(
        placeCard(
          b,
          c,
          { width: window.innerWidth, height: window.innerHeight },
          step?.placement,
        ),
      );
  }, [target, step]);
  useLayoutEffect(() => {
    if (!ready) return;
    measure();
    const sizes = new ResizeObserver(measure);
    if (card.current) sizes.observe(card.current);
    if (target) sizes.observe(target);
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, true);
    return () => {
      sizes.disconnect();
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure, true);
    };
  }, [ready, measure, target]);
  // Once the card has its place: until then it is hidden, and a hidden
  // button cannot take focus.
  const placed = ready && at !== undefined;
  useEffect(() => {
    if (placed) next.current?.focus({ preventScroll: true });
  }, [placed]);

  // Where the step on the screen is, which is behind while the next one's
  // page opens.
  const place = Math.max(0, steps.indexOf(step));
  const last = place === steps.length - 1;
  const move = (by: 1 | -1) => {
    if (waiting) return;
    forward.current = by > 0;
    if (by > 0 && last) return onEnd("completed");
    setIndex(Math.max(0, index + by));
  };
  // Keys are taken before the page sees them: Escape must close the tour
  // and nothing under it.
  const keys = useRef<(e: KeyboardEvent) => void>(() => {});
  keys.current = (e) => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onEnd("skipped");
    } else if (e.altKey || e.ctrlKey || e.metaKey) {
      // The browser's own; the palette stays shut while the tour is open.
      if (e.key.toLowerCase() === "k") {
        e.preventDefault();
        e.stopPropagation();
      }
    } else if (e.key === "ArrowRight" || e.key === "ArrowDown") {
      if (!ready) return;
      e.preventDefault();
      // The last step is left on purpose, with Done.
      if (!last) move(1);
    } else if (e.key === "ArrowLeft" || e.key === "ArrowUp") {
      if (!ready) return;
      e.preventDefault();
      move(-1);
    } else if (e.key === "Tab" && card.current) keepTabWithin(card.current, e);
  };
  useEffect(() => {
    const on = (e: KeyboardEvent) => keys.current(e);
    window.addEventListener("keydown", on, true);
    return () => window.removeEventListener("keydown", on, true);
  }, []);

  if (!wanted) return null;
  const { code, card: say } = tour.language ?? english;
  const count = fill(say.count, { step: place + 1, steps: steps.length });
  return createPortal(
    <div className="tour" lang={code}>
      {ready && box ? (
        <div className="tour-spot" style={box as CSSProperties} />
      ) : (
        <div className="tour-dim" />
      )}
      <p className="sr-only" role="status" aria-live="polite">
        {ready
          ? `${count}. ${tour.from ? tour.from + ". " : ""}${step.title}. ${plain(step.text)}`
          : ""}
      </p>
      {ready && (
        <div
          ref={card}
          className="tour-card"
          role="dialog"
          aria-modal="true"
          aria-labelledby={titleId}
          aria-describedby={tour.from ? `${fromId} ${textId}` : textId}
          style={at ?? { top: 0, left: 0, visibility: "hidden" }}
        >
          <header>
            <span>{count}</span>
            <button
              type="button"
              className="icon-button tour-close"
              aria-label={say.close}
              title={say.close}
              onClick={() => onEnd("skipped")}
            >
              <X size={20} aria-hidden="true" />
            </button>
          </header>
          {tour.from && (
            <p id={fromId} className="tour-from">
              {tour.from}
            </p>
          )}
          <h2 id={titleId}>{step.title}</h2>
          {/* A link leaves the tour for the page it names. */}
          <p
            id={textId}
            onClick={(e) => {
              if ((e.target as Element).closest("a")) onEnd("skipped");
            }}
          >
            {words(step.text, tour.links).map((w, i) =>
              typeof w === "string" ? <span key={"t" + i}>{w}</span> : w,
            )}
          </p>
          <div
            className="tour-progress"
            role="progressbar"
            aria-label={say.progress}
            aria-valuemin={1}
            aria-valuemax={steps.length}
            aria-valuenow={place + 1}
            aria-valuetext={count}
          >
            <i style={{ width: `${((place + 1) / steps.length) * 100}%` }} />
          </div>
          <div className="tour-actions">
            {!last && (
              <button
                type="button"
                className="tour-skip"
                onClick={() => onEnd("skipped")}
              >
                {say.skip}
              </button>
            )}
            {place > 0 && (
              <button type="button" onClick={() => move(-1)}>
                {say.back}
              </button>
            )}
            <button
              ref={next}
              type="button"
              className="primary"
              onClick={() => move(1)}
            >
              {last ? say.done : say.next}
            </button>
          </div>
          <footer>{say.keys}</footer>
        </div>
      )}
    </div>,
    document.body,
  );
}

/** missing leaves a step out, and says so in a development build: a target
 * nobody can see is usually a renamed data-tour. */
function missing(tour: Tour, step: TourStep): false {
  if (import.meta.env?.DEV)
    console.warn(
      `Tour ${tour.id}: step ${step.id} has no target on this screen (${targetsOf(step).join(", ")})`,
    );
  return false;
}
