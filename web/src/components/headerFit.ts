// The top bar stays one row. Its items never wrap; when the row is too
// narrow for them, lower-priority items give way step by step, and each
// step is a token in the bar's data-fit (shell.css styles them):
//
//   1  the "Workspace area" label goes
//   2  Quick Access and Help show their icons only
//   3  Add Environment and the update notice show their icons only
//   4  long workspace and tenant names truncate, gaps tighten
//   5  search becomes a button with its icon only
//   6  the tenant switcher shows its icon only
//   7  Help and the Wiki move into the More menu
//   8  Quick Access and Add Environment move into the More menu
//   9  the workspace name and the tenant switcher go too (icons only, the
//      switcher in More) and the buttons get smaller
//  10  the row may wrap: only when even step 9 does not fit (the largest
//      text on a phone)
//
// After any change in width, contents or text size the bar is measured
// again from the step it is on.
import { useLayoutEffect } from "react";

export const fitSteps = 10;

// fitTokens is data-fit for a step: every step up to it.
export function fitTokens(step: number): string {
  return Array.from({ length: step }, (_, i) => String(i + 1)).join(" ");
}

// fitStep is the lowest step at which the row fits, looking from the
// step it is on: up while it does not fit, then down while the step below
// fits too (only when down is allowed, so an item in use, a focused one,
// is not hidden while measuring). fits(step) applies the step and says
// whether the row fits.
export function fitStep(
  current: number,
  fits: (step: number) => boolean,
  down = true,
): number {
  let step = Math.max(0, Math.min(current, fitSteps));
  const start = step;
  while (step < fitSteps && !fits(step)) step++;
  // Down again only from where it began: a step it had to leave does not fit.
  if (step === start) while (down && step > 0 && fits(step - 1)) step--;
  // The bar ends on the step chosen (the last one tried may be another).
  fits(step);
  return step;
}

// overflows: an item of the bar reaches past its padding, or the bar's
// actions run past their own box.
export function overflows(bar: HTMLElement): boolean {
  const s = getComputedStyle(bar);
  const box = bar.getBoundingClientRect();
  const left = box.left + parseFloat(s.paddingLeft) - 0.5,
    right = box.right - parseFloat(s.paddingRight) + 0.5;
  const shown = (el: Element) => {
    const r = el.getBoundingClientRect();
    return r.width > 0 && getComputedStyle(el).position !== "absolute";
  };
  for (const el of bar.children) {
    if (!shown(el)) continue;
    const r = el.getBoundingClientRect();
    if (r.left < left || r.right > right) return true;
    if (el.matches(".header-actions")) {
      for (const item of el.children)
        if (shown(item) && item.getBoundingClientRect().right > r.right + 0.5)
          return true;
    }
  }
  return false;
}

// focusTrigger returns focus to the header button that opened a panel, or
// to the More menu when that button has moved into it.
export function focusTrigger(button: HTMLElement | null) {
  if (button?.getClientRects().length) button.focus();
  else document.querySelector<HTMLElement>(".header-more > summary")?.focus();
}

// useHeaderFit keeps the bar on the lowest step that fits.
// bar is the header element (a callback ref's state, so the hook starts
// once the bar is drawn after sign-in).
export function useHeaderFit(bar: HTMLElement | null) {
  useLayoutEffect(() => {
    if (!bar || typeof ResizeObserver === "undefined") return;
    let frame = 0,
      width = 0;
    const apply = (step: number) => {
      const tokens = fitTokens(step);
      if (bar.dataset.fit !== tokens) bar.dataset.fit = tokens;
      return step === fitSteps || !overflows(bar);
    };
    const measure = () => {
      frame = 0;
      const current = bar.dataset.fit ? bar.dataset.fit.split(" ").length : 0;
      // Steps down show items again; while one of the bar's items has
      // focus only a wider bar tries them (a narrower one never hides the
      // focused item by trying a step down).
      const wider = bar.clientWidth > width;
      width = bar.clientWidth;
      const down = wider || !bar.contains(document.activeElement);
      fitStep(current, apply, down);
    };
    const later = () => {
      if (!frame) frame = requestAnimationFrame(measure);
    };
    measure();
    const sizes = new ResizeObserver(later);
    const watch = () => {
      sizes.disconnect();
      sizes.observe(bar);
      for (const el of bar.children) sizes.observe(el);
      bar
        .querySelectorAll(":scope > .header-actions > *")
        .forEach((el) => sizes.observe(el));
    };
    watch();
    // Items come and go (the tenant switcher, the update notice).
    const items = new MutationObserver(() => {
      watch();
      later();
    });
    items.observe(bar, { childList: true });
    const actions = bar.querySelector(":scope > .header-actions");
    if (actions) items.observe(actions, { childList: true });
    window.addEventListener("wmi-appearance", later);
    // Focus leaving the bar lets it try the steps below again.
    bar.addEventListener("focusout", later);
    void document.fonts?.ready.then(later);
    return () => {
      cancelAnimationFrame(frame);
      sizes.disconnect();
      items.disconnect();
      window.removeEventListener("wmi-appearance", later);
      bar.removeEventListener("focusout", later);
    };
  }, [bar]);
}
