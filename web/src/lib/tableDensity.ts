// Every table's Compact button. Tables are drawn all over the app, in
// TableWrap and in plain .table-scroll boxes, so one watcher gives each its
// button, rather than every page. Comfortable stays the usual density; a
// table made compact stays so for that person (lib/viewChoices).
import { chooseView, onViewChoice, viewChoice } from "./viewChoices";

const boxes = ".table-wrap, .table-scroll";

/** tableKey names a table by the page it is on and its own name. */
export const tableKey = (hash: string, name: string) =>
  "table:" +
  (hash.replace(/^#/, "").split(/[/?]/, 1)[0] ?? "") +
  ":" +
  name.replace(/\s+/g, " ").trim().slice(0, 80);

function nameOf(box: Element, table: HTMLTableElement) {
  return (
    box.getAttribute("aria-label") ||
    table.getAttribute("aria-label") ||
    table.caption?.textContent ||
    // An unnamed table is known by its columns.
    [...table.querySelectorAll("thead th")]
      .map((th) => th.textContent?.trim())
      .filter(Boolean)
      .join(" ")
  );
}

function show(bar: HTMLElement, box: HTMLElement) {
  const compact = viewChoice(bar.dataset.table ?? "") === "compact";
  if (compact) box.dataset.compact = "true";
  else delete box.dataset.compact;
  const button = bar.firstElementChild as HTMLButtonElement;
  button.setAttribute("aria-pressed", String(compact));
  button.title = compact ? "Comfortable Rows" : "Compact Rows";
}

function add(box: HTMLElement) {
  const table = box.querySelector<HTMLTableElement>(":scope > table");
  const bar = box.querySelector<HTMLElement>(":scope > .table-density");
  // A row or two gain nothing from being closer together.
  if (!table || !table.tHead || (table.tBodies[0]?.rows.length ?? 0) < 3) {
    bar?.remove();
    if (bar) delete box.dataset.compact;
    return;
  }
  const name = nameOf(box, table);
  const key = tableKey(location.hash, name);
  if (bar) {
    if (bar.dataset.table === key) return;
    bar.dataset.table = key;
    return show(bar, box);
  }
  const made = document.createElement("div");
  made.className = "table-density";
  made.dataset.table = key;
  const button = document.createElement("button");
  button.type = "button";
  button.className = "icon-button";
  const named = box.getAttribute("aria-label") || table.caption?.textContent;
  button.setAttribute(
    "aria-label",
    "Compact Rows" + (named ? ": " + named.trim() : ""),
  );
  button.innerHTML =
    '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M4 6h16M4 10h16M4 14h16M4 18h16"/></svg>';
  button.addEventListener("click", (e) => {
    // Not a click on the row, card or form around the table.
    e.stopPropagation();
    const k = made.dataset.table ?? "";
    chooseView(k, viewChoice(k) === "compact" ? "" : "compact");
  });
  made.append(button);
  box.prepend(made);
  show(made, box);
}

let started = false;
/** watchTables starts the watcher, once. */
export function watchTables() {
  if (
    started ||
    typeof document === "undefined" ||
    typeof MutationObserver === "undefined" ||
    typeof requestAnimationFrame === "undefined"
  )
    return;
  started = true;
  let due = false;
  const scan = () => {
    due = false;
    document.querySelectorAll<HTMLElement>(boxes).forEach(add);
  };
  const later = () => {
    if (due) return;
    due = true;
    requestAnimationFrame(scan);
  };
  new MutationObserver(later).observe(document.documentElement, {
    childList: true,
    subtree: true,
  });
  onViewChoice(() =>
    document.querySelectorAll<HTMLElement>(".table-density").forEach((bar) => {
      if (bar.parentElement) show(bar, bar.parentElement);
    }),
  );
  later();
}
