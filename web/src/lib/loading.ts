// Loading signals: one place decides when the app shows that it is working.
//
// - The top bar (components/TopProgress) shows while foreground work is
//   pending: a lazy page still loading its code (RouteLoading), or an api()
//   request started by a user action.
// - A request started while a <button> is being clicked, or a form
//   submitted, marks that button busy (aria-busy, a spinner, further clicks
//   ignored) until it settles, so plain buttons show progress too.
//
// A request is foreground when it starts within ACTION_WINDOW of the last
// click, key press or navigation (or the first page load), or while other
// foreground work is still pending (a page's follow-up requests). Work run
// through inBackground (live-update refreshes and their polling) never is,
// and neither is a timer's poll that fires away from any user action.

type Listener = () => void;

/** How long after a user action a new request still counts as caused by it. */
export const ACTION_WINDOW = 1000;

let now = () =>
  typeof performance !== "undefined" ? performance.now() : Date.now();
let pending = 0;
let lastAction = now();
let backgroundDepth = 0;
let clicked: HTMLButtonElement | null = null;
const listeners = new Set<Listener>();
const noop = () => {};

function emit() {
  for (const l of listeners) l();
}

/** pendingCount is the number of foreground jobs in flight. */
export const pendingCount = () => pending;

export function subscribePending(listener: Listener) {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

/** beginForeground counts one job for the top bar; call the result when it
 * ends (calling it again does nothing). */
export function beginForeground(): () => void {
  pending++;
  emit();
  let done = false;
  return () => {
    if (done) return;
    done = true;
    pending--;
    emit();
  };
}

/** markUserAction starts a new window in which requests are foreground. */
export function markUserAction() {
  lastAction = now();
}

/** inBackground runs fn so that requests it starts synchronously (before
 * its first await) never show the top bar or a busy button. */
export function inBackground<T>(fn: () => T): T {
  backgroundDepth++;
  try {
    return fn();
  } finally {
    backgroundDepth--;
  }
}

export function isForeground() {
  return (
    backgroundDepth === 0 && (pending > 0 || now() - lastAction < ACTION_WINDOW)
  );
}

// ---- busy buttons ------------------------------------------------------

const holds = new WeakMap<HTMLButtonElement, number>();

/** holdButton marks a plain button busy until every hold is released.
 * Buttons from the shared Button component (data-busy-control) manage
 * their own busy state and are left alone. */
export function holdButton(button: HTMLButtonElement): () => void {
  if (button.hasAttribute("data-busy-control")) return noop;
  const count = holds.get(button) || 0;
  holds.set(button, count + 1);
  if (count === 0) {
    // Keep the width the label had, so the spinner does not move things.
    const width = button.offsetWidth;
    if (width) button.style.minWidth = width + "px";
    button.setAttribute("aria-busy", "true");
    button.setAttribute("data-auto-busy", "");
  }
  let done = false;
  return () => {
    if (done) return;
    done = true;
    const left = (holds.get(button) || 1) - 1;
    holds.set(button, left);
    if (left === 0) {
      button.removeAttribute("aria-busy");
      button.removeAttribute("data-auto-busy");
      button.style.minWidth = "";
    }
  };
}

/** trackRequest is called by api() as a request starts; call the result
 * when it settles. */
export function trackRequest(): () => void {
  const endBar = isForeground() ? beginForeground() : noop;
  const endButton =
    clicked && backgroundDepth === 0 ? holdButton(clicked) : noop;
  return () => {
    endBar();
    endButton();
  };
}

/** clickedButton is the button whose click (or form submit) is being
 * handled right now, if any. */
export const clickedButton = () => clicked;

function buttonOf(target: EventTarget | null) {
  const el = target as Element | null;
  const b =
    el && typeof el.closest === "function" ? el.closest("button") : null;
  return b instanceof HTMLButtonElement ? b : null;
}

let installed = false;

/** installLoadingSignals watches clicks, keys, submits and navigation on
 * the document. The app calls it once at start. */
export function installLoadingSignals(doc: Document = document) {
  if (installed) return;
  installed = true;
  const clear = () => {
    clicked = null;
  };
  const begin = (button: HTMLButtonElement | null, e: Event) => {
    markUserAction();
    // A busy button ignores further clicks until its work settles.
    if (button?.getAttribute("aria-busy") === "true") {
      e.preventDefault();
      e.stopImmediatePropagation();
      return;
    }
    clicked = button && !button.disabled ? button : null;
    // React stops propagation in some handlers; this clears it regardless.
    setTimeout(clear, 0);
  };
  doc.addEventListener("click", (e) => begin(buttonOf(e.target), e), true);
  doc.addEventListener("click", clear);
  doc.addEventListener(
    "submit",
    (e) => begin((e as SubmitEvent).submitter as HTMLButtonElement | null, e),
    true,
  );
  doc.addEventListener("submit", clear);
  doc.addEventListener("pointerdown", markUserAction, true);
  doc.addEventListener(
    "keydown",
    (e) => {
      if (e.key === "Enter" || e.key === " ") markUserAction();
    },
    true,
  );
  doc.defaultView?.addEventListener("popstate", markUserAction);
  doc.defaultView?.addEventListener("hashchange", markUserAction);
}

/** For tests: replace the clock and reset all state. */
export function resetLoadingForTests(clock?: () => number) {
  if (clock) now = clock;
  pending = 0;
  backgroundDepth = 0;
  clicked = null;
  lastAction = now();
  listeners.clear();
}

/** For tests: pretend a button is being clicked. */
export function setClickedForTests(button: HTMLButtonElement | null) {
  clicked = button;
}
