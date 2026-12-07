// Tables on phones: under 600px wide, the list tables in a TableWrap or
// .table-scroll restack as cards (styles in evolution.css, "Tables on
// phones") instead of scrolling sideways. This module gives each cell
// the label the card shows beside it, read from the table's header, and
// marks the row's select box, its title and its actions. It keeps the
// table's meaning for screen readers by naming the roles explicitly,
// since a table drawn as blocks loses them in some browsers.
//
// A table restacks when it has a header row of at least three columns.
// A data grid (logs, wide metric tables) keeps scrolling sideways in its
// own box: give its wrapper or table data-grid (TableWrap's grid prop).
// A table with a phone layout of its own takes data-own-cards.

export const CARDS_QUERY = "(max-width: 600px)";
const WRAPS = ".table-wrap, .table-scroll";

/** headerLabels lists a header row's column labels by column, spreading
 * a header cell's colSpan over its columns. */
export function headerLabels(cells: { text: string; span: number }[]) {
  const labels: string[] = [];
  for (const c of cells)
    for (let i = 0; i < Math.max(1, c.span); i++) labels.push(c.text);
  return labels;
}

/** cleanLabel is a header's text as a card label: one line, without
 * a sort arrow's or select box's leftovers. */
export function cleanLabel(text: string) {
  return text.replace(/\s+/g, " ").trim();
}

/** isActionsLabel tells a row-actions column by its header. */
export const isActionsLabel = (label: string) =>
  label === "" || /^(row )?actions?$/i.test(label);

const text = (el: Element) => cleanLabel(el.textContent ?? "");

// isSelectCell is a cell holding only a row's select box.
function isSelectCell(cell: Element) {
  return (
    cell.querySelectorAll("input, button, select, a").length === 1 &&
    !!cell.querySelector("input[type=checkbox], input[type=radio]") &&
    text(cell) === ""
  );
}

/** label marks one table for cards; it returns false for a table that
 * stays a table (too few columns, no header, or a data grid). */
export function label(table: HTMLTableElement) {
  if (table.closest("[data-grid]")) return false;
  const head = table.tHead?.rows[0];
  if (!head || head.cells.length < 3) return false;
  const labels = headerLabels(
    Array.from(head.cells).map((c) => ({
      text: c.getAttribute("aria-label") || text(c),
      span: c.colSpan,
    })),
  );
  // A table with its own phone layout (data-own-cards) only gets the
  // roles, which keep its meaning however it is drawn.
  if (!table.closest("[data-own-cards]")) table.setAttribute("data-cards", "");
  table.setAttribute("role", "table");
  for (const group of [table.tHead, ...Array.from(table.tBodies), table.tFoot])
    group?.setAttribute("role", "rowgroup");
  for (const cell of Array.from(head.cells)) {
    cell.setAttribute("role", "columnheader");
    // Headers that hold no control (a sort button or select-all box) are
    // read by screen readers but not drawn above the cards.
    cell.toggleAttribute(
      "data-control",
      !!cell.querySelector("button, input, select"),
    );
  }
  head.setAttribute("role", "row");
  for (const body of Array.from(table.tBodies))
    for (const row of Array.from(body.rows)) {
      row.setAttribute("role", "row");
      let column = 0,
        primary = false;
      for (const cell of Array.from(row.cells)) {
        const name = labels[column] ?? "";
        column += Math.max(1, cell.colSpan);
        cell.setAttribute("role", cell.tagName === "TH" ? "rowheader" : "cell");
        if (cell.colSpan >= labels.length && labels.length > 1) {
          // A row-wide cell (an empty or detail row) has no label.
          cell.setAttribute("data-label", "");
          cell.setAttribute("data-span", "");
          continue;
        }
        cell.setAttribute("data-label", name);
        const select = isSelectCell(cell);
        cell.toggleAttribute("data-select", select);
        const actions =
          !select &&
          isActionsLabel(name) &&
          !!cell.querySelector("button, a, [role=button]");
        // One button (a row menu) sits top right; more close the card.
        if (actions)
          cell.setAttribute(
            "data-actions",
            cell.querySelectorAll("button, a, [role=button]").length === 1 &&
              text(cell) === ""
              ? "menu"
              : "row",
          );
        else cell.removeAttribute("data-actions");
        // The row's title: its row header, else its first cell with words.
        const title =
          !primary &&
          !select &&
          !actions &&
          (cell.tagName === "TH" || !row.querySelector(":scope > th")) &&
          text(cell) !== "";
        cell.toggleAttribute("data-primary", !!title);
        if (title) primary = true;
      }
    }
  return true;
}

function labelAll(root: ParentNode) {
  for (const table of Array.from(
    root.querySelectorAll<HTMLTableElement>(`:is(${WRAPS}) table`),
  ))
    if (!table.parentElement?.closest("table")) label(table);
}

/** startTableCards labels tables while the screen is narrow, and again
 * whenever the page changes; on a wide screen it does nothing. */
export function startTableCards() {
  if (typeof window === "undefined" || !window.matchMedia) return;
  const narrow = window.matchMedia(CARDS_QUERY);
  let frame = 0;
  const run = () => {
    frame = 0;
    labelAll(document);
  };
  const observer = new MutationObserver(() => {
    if (!frame) frame = requestAnimationFrame(run);
  });
  const follow = () => {
    if (narrow.matches) {
      run();
      observer.observe(document.body, {
        childList: true,
        subtree: true,
      });
    } else observer.disconnect();
  };
  narrow.addEventListener("change", follow);
  follow();
}
