// Announcements for screen readers: work that takes a moment, that it
// finished, and the messages pages put up when something was done.
//
// A live region is read reliably only when it was on the page before its
// text changed, and most messages here arrive together with their box. So
// the app keeps one region of its own and copies such messages into it.
// Errors carry role="alert", which is read on arrival, and are left alone.
import { pendingCount, subscribePending } from "./loading";

/** How long work may take before it is said to be loading. */
export const SAY_AFTER = 1000;
// The region has to be on the page before its text is set.
const SETTLE = 100;
// The same words again within this time are the same event.
const REPEAT = 2000;

const messages = '.success, .notice[role="status"]';
const live = '[aria-live], [role="status"], [role="alert"], [role="log"]';

let host: HTMLElement | null = null;
let region: HTMLElement | null = null;
let queue: string[] = [];
let timer: ReturnType<typeof setTimeout> | undefined;
let last = { text: "", at: 0 };

// ready puts the region where assistive technology can reach it: a modal
// dialog hides everything outside itself, so the open one holds it. Its text
// is in a closed shadow root, so searching or copying the page never meets
// it twice.
function ready() {
  const open = document.querySelectorAll<HTMLElement>("dialog:modal");
  const parent = open[open.length - 1] ?? document.body;
  if (!host) {
    host = document.createElement("div");
    host.className = "sr-only";
    host.dataset.announcer = "";
    region = document.createElement("div");
    region.setAttribute("aria-live", "polite");
    host.attachShadow({ mode: "closed" }).append(region);
  }
  if (host.parentElement !== parent) parent.append(host);
}

/** announce says text once to screen readers, politely. */
export function announce(text: string) {
  const words = text.replace(/\s+/g, " ").trim().slice(0, 300);
  const now = Date.now();
  if (!words || (words === last.text && now - last.at < REPEAT)) return;
  last = { text: words, at: now };
  queue.push(words);
  ready();
  clearTimeout(timer);
  timer = setTimeout(() => {
    ready();
    const said = queue.join(". ");
    queue = [];
    // The same text twice in a row is no change; clear it first.
    region!.textContent = "";
    region!.textContent = said;
    window.dispatchEvent(new CustomEvent("wmi-announced", { detail: said }));
  }, SETTLE);
}

let installed = false;

/** installAnnouncer says when a person's work is loading, when it is done,
 * and what the messages that appear say. The app calls it once at start. */
export function installAnnouncer() {
  if (installed) return;
  installed = true;
  ready();
  let waiting: ReturnType<typeof setTimeout> | undefined;
  let ending: ReturnType<typeof setTimeout> | undefined;
  let said = false;
  subscribePending(() => {
    if (pendingCount() > 0) {
      clearTimeout(ending);
      waiting ??= setTimeout(() => {
        said = true;
        announce("Loading");
      }, SAY_AFTER);
      return;
    }
    // One step may follow another at once; wait for the last.
    clearTimeout(ending);
    ending = setTimeout(() => {
      clearTimeout(waiting);
      waiting = undefined;
      if (said) announce("Finished loading");
      said = false;
    }, SETTLE);
  });
  new MutationObserver((changes) => {
    for (const c of changes)
      for (const n of c.addedNodes) {
        if (!(n instanceof HTMLElement)) continue;
        const box = n.matches(messages) ? n : n.querySelector(messages);
        // Inside a region that was already there, the browser says it.
        if (box && !box.parentElement?.closest(live))
          announce(box.textContent ?? "");
      }
  }).observe(document.body, { childList: true, subtree: true });
}
