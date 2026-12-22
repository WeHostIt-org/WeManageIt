// The working pane of a full page (lib/pagewidth.ts): the editor, log,
// terminal, canvas or board people came for. ref={workPane} on it makes it
// fill what is left of the window under the page's own header, and keeps
// doing so as the window or the header changes. evolution.css gives the
// height, only on a full page in a window wide enough for side by side
// panes; everywhere else the element keeps the size its own CSS gives it.
import { useEffect, useLayoutEffect, useState, type RefObject } from "react";

/** From this width a full page lays its panes out side by side and fills
 * the window's height. evolution.css has the same number. */
export const workPaneFrom = 1101;

/** workHeight is the room from top (measured from the start of the page) to
 * the window's foot, less the page's own bottom padding. */
export const workHeight = (
  top: number,
  windowHeight: number,
  bottom: number,
  least: number,
) => Math.max(least, Math.round(windowHeight - top - bottom));

/** watchTop calls back with the element's distance from the start of the
 * page, now and whenever something above it changes size. */
function watchTop(el: HTMLElement, onTop: (top: number) => void) {
  let last = -1;
  const measure = () => {
    // Hidden (another tab, or a detail page over this one): keep the last.
    if (!el.getClientRects().length) return;
    const top = Math.round(el.getBoundingClientRect().top + window.scrollY);
    if (top === last) return;
    last = top;
    onTop(top);
  };
  measure();
  if (typeof ResizeObserver !== "function") return () => {};
  const observer = new ResizeObserver(measure);
  // Whatever moves the pane down makes the page, or a box around the pane,
  // change size.
  observer.observe(document.body);
  for (let box = el.parentElement; box; box = box.parentElement) {
    observer.observe(box);
    if (box.tagName === "MAIN") break;
  }
  window.addEventListener("resize", measure);
  return () => {
    observer.disconnect();
    window.removeEventListener("resize", measure);
  };
}

function mark(el: HTMLElement | null, kind: "fill" | "least") {
  if (!el || el.closest("dialog")) return;
  el.dataset.workPane = kind;
  const stop = watchTop(el, (top) =>
    el.style.setProperty("--work-top", `${top}px`),
  );
  return () => {
    stop();
    delete el.dataset.workPane;
    el.style.removeProperty("--work-top");
  };
}

/** A ref for the pane that fills the height and scrolls inside itself. */
export const workPane = (el: HTMLElement | null) => mark(el, "fill");

/** A ref for a pane that is at least that tall and grows with its content:
 * a board's columns, a folder that takes dropped files. */
export const workPaneLeast = (el: HTMLElement | null) => mark(el, "least");

/** useWorkPane is either of them for an element that has a ref already and
 * stays while its component does. */
export function useWorkPane(
  ref: RefObject<HTMLElement | null>,
  kind?: "fill" | "least",
) {
  useLayoutEffect(() => (kind ? mark(ref.current, kind) : undefined), [kind]);
}

/** useWorkHeight is the same height as a number, for charts drawn at a
 * given size: usual, or more when a full page has the room. */
export function useWorkHeight(
  ref: RefObject<HTMLElement | null>,
  usual: number,
  fill = true,
) {
  const [height, setHeight] = useState(usual);
  useEffect(() => {
    const el = ref.current;
    if (!fill || !el || el.closest("dialog")) return setHeight(usual);
    let top = 0;
    const size = () => {
      const main = el.closest("main"),
        full = !!el.closest('.main-shell[data-width="full"]');
      setHeight(
        full && main && window.innerWidth >= workPaneFrom
          ? workHeight(
              top,
              window.innerHeight,
              (parseFloat(getComputedStyle(main).paddingBottom) || 0) + 24,
              usual,
            )
          : usual,
      );
    };
    const stop = watchTop(el, (t) => {
      top = t;
      size();
    });
    window.addEventListener("resize", size);
    return () => {
      stop();
      window.removeEventListener("resize", size);
    };
  }, [usual, fill]);
  return height;
}
