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
let acted = false;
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
  acted = true;
}

/** lastUserAction is when the last one was, and whether there was one at
 * all since the app opened (lib/pagetiming.ts). */
export const lastUserAction = () => ({ at: lastAction, byPerson: acted });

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

// The rule for plain buttons (see DESIGN.md, Loading States):
//
// - A request started while a button's click (or a form's submit) is being
//   handled belongs to that button. So does a request started while the
//   button still has one in flight, or within HANDOFF ms of its last one
//   answering: the next step of the same handler (await a; await b).
// - A new click hands ownership to the new button at once, so a second
//   button never marks the first.
// - The spinner is applied on the next task, and only if the button is
//   still on screen and not behind a dialog that opened since: a button
//   that opens a dialog which then fetches is never marked.
// - Buttons that switch or open things rather than start work are never
//   marked: tabs, toggles (aria-pressed, aria-checked, role="switch"),
//   menu and disclosure buttons (aria-haspopup, aria-expanded), items in
//   menus and navigation, icon-only buttons, text and link buttons, and
//   anything inside [data-no-busy].
// - A hold ends when its request answers or fails, or after MAX_HOLD,
//   whichever is first; the button is never disabled and keeps focus.
// - A busy button always shows its label beside the spinner, never a
//   spinner alone, and is never narrower than at rest.

/** How long after a button's last request answers a new one still
 * belongs to it. */
export const HANDOFF = 100;
/** The longest a request keeps the top bar or a button busy. */
export let MAX_HOLD = 30_000;

const skipSelector = [
  "[data-busy-control]",
  "[data-no-busy]",
  '[role="tab"]',
  '[role="switch"]',
  '[role^="menuitem"]',
  "[aria-pressed]",
  "[aria-checked]",
  "[aria-haspopup]",
  "[aria-expanded]",
  ".icon-button",
  ".text-button",
  ".link-button",
].join(",");
const skipInside =
  '[data-no-busy], [role="tablist"], [role="menu"], [role="menubar"], nav, .action-menu-list';

/** showsBusy says whether a button gets the automatic busy state. */
export function showsBusy(button: HTMLButtonElement) {
  if (button.matches(skipSelector) || button.closest(skipInside)) return false;
  // An icon-only button has nothing beside its icon for the spinner.
  return !!(button.textContent || "").trim();
}

/** behindDialog: an open modal dialog that does not hold the button. */
function behindDialog(button: HTMLButtonElement) {
  const open = button.ownerDocument.querySelectorAll("dialog[open]");
  if (!open.length) return false;
  return button.closest("dialog") !== open[open.length - 1];
}

type Owner = {
  button: HTMLButtonElement;
  holds: number;
  shown: boolean;
  dropped: boolean;
  grace?: ReturnType<typeof setTimeout>;
};
let owner: Owner | null = null;
const owners = new WeakMap<HTMLButtonElement, Owner>();

function show(o: Owner) {
  if (o.dropped || o.shown || o.holds === 0) return;
  const b = o.button;
  if (!b.isConnected || behindDialog(b)) {
    // It opened something else, which does its own loading.
    o.dropped = true;
    if (owner === o) owner = null;
    return;
  }
  o.shown = true;
  // Never narrower than at rest (it may grow to fit the spinner): the
  // spinner takes a leading icon's place, or comes before the label.
  const width = b.offsetWidth;
  if (width) b.style.minWidth = width + "px";
  b.setAttribute("aria-busy", "true");
  b.setAttribute(
    "data-auto-busy",
    b.querySelector(":scope > svg:first-child") ? "icon" : "label",
  );
}

function clearOwner(o: Owner) {
  if (o.shown) {
    o.button.removeAttribute("aria-busy");
    o.button.removeAttribute("data-auto-busy");
    o.button.style.minWidth = "";
  }
  o.shown = false;
  if (owners.get(o.button) === o) owners.delete(o.button);
  if (owner === o) owner = null;
}

/** holdButton marks a plain button busy until every hold is released. */
export function holdButton(button: HTMLButtonElement): () => void {
  if (!showsBusy(button)) return noop;
  let o = owners.get(button);
  if (!o) {
    o = { button, holds: 0, shown: false, dropped: false };
    owners.set(button, o);
  }
  if (o.dropped) return noop;
  clearTimeout(o.grace);
  o.holds++;
  owner = o;
  const own = o;
  if (!own.shown) setTimeout(() => show(own), 0);
  let done = false;
  const release = () => {
    if (done) return;
    done = true;
    clearTimeout(cap);
    own.holds--;
    if (own.holds > 0) return;
    // The handler's next request may follow at once (await a; await b).
    own.grace = setTimeout(() => {
      if (own.holds === 0) clearOwner(own);
    }, HANDOFF);
  };
  const cap = setTimeout(release, MAX_HOLD);
  return release;
}

/** trackRequest is called by api() as a request starts; call the result
 * when it settles. */
export function trackRequest(): () => void {
  let endBar = isForeground() ? beginForeground() : noop;
  if (endBar !== noop) {
    const end = endBar,
      cap = setTimeout(end, MAX_HOLD);
    endBar = () => {
      clearTimeout(cap);
      end();
    };
  }
  let endButton = noop;
  if (backgroundDepth === 0) {
    if (clicked) endButton = holdButton(clicked);
    else if (owner && !owner.dropped) endButton = holdButton(owner.button);
  }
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

/** ignoresClick says whether a click on button is ignored because it is
 * busy: a request it started is still in flight, or something else marked
 * it busy. Once its requests have answered it takes clicks again at once,
 * also while its spinner stays for HANDOFF (a retry after an error). */
export function ignoresClick(button: HTMLButtonElement | null) {
  if (button?.getAttribute("aria-busy") !== "true") return false;
  const o = owners.get(button);
  return !o || o.holds > 0;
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
    if (ignoresClick(button)) {
      e.preventDefault();
      e.stopImmediatePropagation();
      return;
    }
    clicked = button && !button.disabled ? button : null;
    // A new click takes ownership: later requests are not the old button's.
    owner = null;
    const old = clicked && owners.get(clicked);
    if (old && old.dropped) owners.delete(clicked!);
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
  owner = null;
  lastAction = now();
  listeners.clear();
}

/** For tests: shorten how long a request may hold. */
export function setMaxHoldForTests(ms: number) {
  MAX_HOLD = ms;
}

/** For tests: pretend a button is being clicked. */
export function setClickedForTests(button: HTMLButtonElement | null) {
  clicked = button;
}
