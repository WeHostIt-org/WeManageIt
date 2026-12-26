// After a button is pressed in a long form or dialog, an error that appears
// out of view (above the fields, say) would look like nothing happened.
// revealError brings such an error into view and moves the focus to it, so
// it is seen, read out, and the next Tab starts from it. Only an error that
// answers a press moves the focus: one that comes on its own, or while the
// person is typing again, does not.

// pressed is the last button used, until something is typed.
let pressed: Element | null = null;
if (typeof document !== "undefined") {
  document.addEventListener(
    "click",
    (e) => {
      pressed =
        e.target instanceof Element
          ? e.target.closest("button, input[type=submit]")
          : null;
    },
    true,
  );
  document.addEventListener(
    "submit",
    (e) => {
      pressed = e.submitter ?? (e.target as Element);
    },
    true,
  );
  document.addEventListener("input", () => (pressed = null), true);
}

// seen says whether an element's start and end show, and are not under
// something else, such as a dialog's title bar.
function seen(el: Element, r: DOMRect) {
  const x = r.left + r.width / 2;
  return [r.top + 2, r.bottom - 2].every((y) => {
    const top = document.elementFromPoint(x, y);
    return !!top && el.contains(top);
  });
}

/** revealError shows and focuses an error box that is out of view, when a
 * button of its own form or dialog was pressed. */
export function revealError(box: HTMLElement | null) {
  if (!box || !pressed) return;
  const next = box.nextElementSibling;
  const scope =
    box.closest("dialog, [role=dialog]") ??
    box.closest("form") ??
    (next?.tagName === "FORM" ? next : null);
  if (!scope?.contains(pressed)) return;
  pressed = null;
  const r = box.getBoundingClientRect();
  if (!r.width || seen(box, r)) return;
  box.tabIndex = -1;
  box.scrollIntoView({ block: "center" });
  box.focus({ preventScroll: true });
}
