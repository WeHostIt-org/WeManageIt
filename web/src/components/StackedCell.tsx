// Stacked table cells (lib/stackedCells.ts explains the pattern; styles in
// tables.css, "Stacked cells").
//
//   <td>
//     <CellStack
//       primary={<strong>{c.name}</strong>}
//       lines={[
//         { label: "Image", value: c.image, mono: true },
//         { label: "Stack", value: c.stack },
//       ]}
//     />
//   </td>
//
// Each line is a small, muted line under the main value with a visually
// hidden label, so a screen reader says what the value is. A long line
// wraps (breaking anywhere, so a path or image reference never forces the
// column wider); a line marked truncate is cut to the width the column
// already has, with the full value on hover and focus.
import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ArrowDown, ArrowUp } from "lucide-react";
import {
  mergedSort,
  nextSort,
  stackLines,
  type SortField,
  type StackLine,
} from "../lib/stackedCells";

/** CellStack is a cell's main value with its secondary lines under it. */
export function CellStack({
  primary,
  lines,
}: {
  primary: ReactNode;
  lines?: (StackLine | null | undefined | false)[];
}) {
  return (
    <span className="cell-stack">
      <span className="cell-primary">{primary}</span>
      {stackLines(lines).map((l) => (
        <CellLine
          key={l.label}
          label={l.label}
          mono={l.mono}
          truncate={l.truncate}
        >
          {l.value as ReactNode}
        </CellLine>
      ))}
    </span>
  );
}

/** CellLine is one secondary line, labelled for screen readers. An empty
 * label is for a line whose visible text already says what it is
 * ("Warranty ends 2027-03-01"). */
export function CellLine({
  label,
  mono = false,
  truncate = false,
  children,
}: {
  label: string;
  mono?: boolean;
  truncate?: boolean;
  children: ReactNode;
}) {
  const text =
    typeof children === "string" || typeof children === "number"
      ? String(children)
      : undefined;
  return (
    <small className={"cell-line" + (mono ? " mono" : "")}>
      {label && <span className="sr-only">{label}: </span>}
      {truncate && text !== undefined ? (
        <Truncated text={text} />
      ) : (
        <span className="cell-wrap">{children}</span>
      )}
    </small>
  );
}

/** Truncated cuts a value to its box with an ellipsis. Its full text shows
 * on hover (a tooltip) and, when it is cut, it takes keyboard focus and
 * unfolds in place, so the keyboard reaches it too. */
export function Truncated({
  text,
  children,
  className,
}: {
  text: string;
  children?: ReactNode;
  className?: string;
}) {
  const ref = useRef<HTMLSpanElement>(null);
  const [cut, setCut] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const check = () =>
      setCut(el.matches(":focus") ? true : el.scrollWidth > el.clientWidth + 1);
    check();
    if (typeof ResizeObserver === "undefined") return;
    const watch = new ResizeObserver(check);
    watch.observe(el);
    return () => watch.disconnect();
  }, [text]);
  return (
    <span
      ref={ref}
      className={"cell-truncate" + (className ? " " + className : "")}
      title={text}
      tabIndex={cut ? 0 : undefined}
    >
      {children ?? text}
    </span>
  );
}

/** StackedSortHeader heads a merged column whose values were sortable
 * columns of their own: one sort button per value, stacked as the values
 * are, so each can still order the table. */
export function StackedSortHeader<T extends string>({
  fields,
  sort,
  onSort,
}: {
  fields: SortField<T>[];
  sort: { field: T; desc: boolean };
  onSort: (sort: { field: T; desc: boolean }) => void;
}) {
  return (
    <th
      aria-sort={mergedSort(fields, sort)}
      aria-label={fields.map((f) => f.label).join(" / ")}
    >
      <span className="stacked-header">
        {fields.map((f) => {
          const active = sort.field === f.field;
          return (
            <button
              key={f.field}
              type="button"
              className="sort-header"
              aria-pressed={active}
              onClick={() => onSort(nextSort(f.field, sort))}
            >
              {f.label}
              {active &&
                (sort.desc ? (
                  <ArrowDown size={13} aria-hidden="true" />
                ) : (
                  <ArrowUp size={13} aria-hidden="true" />
                ))}
            </button>
          );
        })}
      </span>
    </th>
  );
}
