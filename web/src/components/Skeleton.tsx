import type { CSSProperties, ReactNode } from "react";

/** Skeleton is one grey rounded placeholder shape (--panel-raised) with a
 * subtle sweep, still with reduced motion (the system setting or Appearance
 * & Reading). Size it with width and height. */
export function Skeleton({
  width,
  height,
  round = false,
  className = "",
}: {
  width?: CSSProperties["width"];
  height?: CSSProperties["height"];
  round?: boolean;
  className?: string;
}) {
  return (
    <span
      className={"skeleton" + (round ? " round" : "") + " " + className}
      style={{ width, height }}
      aria-hidden="true"
    />
  );
}

// Widths vary a little row to row so a placeholder does not look like a
// grid of bars.
const widths = ["72%", "54%", "64%", "46%", "68%", "58%"];
const at = (i: number) => widths[i % widths.length];

export type SkeletonKind =
  | "table"
  | "list"
  | "card"
  | "cards"
  | "stats"
  | "overview"
  | "detail"
  | "dialog";

/** LoadingPlaceholder stands where content is still loading: the matching
 * skeleton, a status named label for screen readers. Never show an empty
 * state ("No … Yet") until the data has arrived; show this instead. A table
 * shows its real header (headers), or none when it sits under a table that
 * has one (headers={false}), so the page does not jump when rows arrive. */
export function LoadingPlaceholder({
  label = "Loading…",
  kind = "table",
  rows,
  columns,
  headers,
  inset = false,
  className = "",
}: {
  label?: string;
  kind?: SkeletonKind;
  /** inset suits a placeholder inside a panel: no frame of its own, the
   * panel's padding. */
  inset?: boolean;
  /** rows is the table's or list's rows, the card's facts or the stat
   * tiles. */
  rows?: number;
  /** columns is the table's columns (headers sets it when given). */
  columns?: number;
  /** headers are the table's column labels, shown as they will be. */
  headers?: readonly string[] | false;
  className?: string;
}) {
  let body: ReactNode;
  switch (kind) {
    case "list":
      body = <SkeletonList rows={rows} />;
      break;
    case "card":
      body = <SkeletonCard facts={rows} />;
      break;
    case "cards":
      body = <SkeletonCards cards={rows} columns={columns} />;
      break;
    case "stats":
      body = <SkeletonStats tiles={rows} />;
      break;
    case "overview":
      body = (
        <>
          <SkeletonStats tiles={columns} />
          <SkeletonTable rows={rows ?? 3} />
        </>
      );
      break;
    case "detail":
      body = <SkeletonDetail />;
      break;
    case "dialog":
      body = <SkeletonDialog fields={rows} />;
      break;
    default:
      body = <SkeletonTable rows={rows} columns={columns} headers={headers} />;
  }
  return (
    <div
      className={
        "loading-placeholder" + (inset ? " inset" : "") + " " + className
      }
      role="status"
      aria-busy="true"
      aria-label={label}
    >
      <span className="sr-only">{label}</span>
      {body}
    </div>
  );
}

/** SkeletonTable looks like a list's table: a header and rows of bars at
 * varied widths. headers shows the real column labels; false leaves the
 * header out. */
export function SkeletonTable({
  rows = 5,
  columns = 4,
  headers,
}: {
  rows?: number;
  columns?: number;
  headers?: readonly string[] | false;
}) {
  const count = headers ? headers.length : columns;
  const cols = Array.from({ length: count }, (_, c) => c);
  return (
    <div
      className="skeleton-table"
      style={{ gridTemplateColumns: `2fr repeat(${count - 1}, 1fr)` }}
    >
      {headers
        ? headers.map((h, c) => (
            <span key={"h" + c} className="skeleton-th" aria-hidden="true">
              {h}
            </span>
          ))
        : headers !== false &&
          cols.map((c) => <Skeleton key={"h" + c} width="40%" height={10} />)}
      {Array.from({ length: rows }, (_, r) =>
        cols.map((c) => (
          <Skeleton
            key={r + "-" + c}
            width={c === 0 ? at(r) : at(r + c + 2)}
            height={14}
          />
        )),
      )}
    </div>
  );
}

/** SkeletonList looks like a list of rows or small cards: a round mark, a
 * title and a shorter line under it. */
export function SkeletonList({ rows = 4 }: { rows?: number }) {
  return (
    <ul className="skeleton-list" aria-hidden="true">
      {Array.from({ length: rows }, (_, i) => (
        <li key={i}>
          <Skeleton round width={28} height={28} />
          <span>
            <Skeleton width={at(i)} height={14} />
            <Skeleton width={at(i + 3)} height={10} className="short" />
          </span>
        </li>
      ))}
    </ul>
  );
}

/** SkeletonCard looks like a card with a title and a list of facts. */
export function SkeletonCard({ facts = 4 }: { facts?: number }) {
  return (
    <div className="skeleton-card">
      <Skeleton width="45%" height={18} />
      <dl>
        {Array.from({ length: facts }, (_, i) => (
          <div key={i}>
            <Skeleton width="70%" height={12} />
            <Skeleton width={at(i)} height={14} />
          </div>
        ))}
      </dl>
    </div>
  );
}

/** SkeletonCards looks like a grid of cards, such as Servers or settings
 * panels; columns fixes how many sit side by side. */
export function SkeletonCards({
  cards = 3,
  columns,
}: {
  cards?: number;
  columns?: number;
}) {
  return (
    <div
      className="skeleton-cards"
      style={
        columns
          ? { gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }
          : undefined
      }
    >
      {Array.from({ length: cards }, (_, i) => (
        <SkeletonCard key={i} facts={4} />
      ))}
    </div>
  );
}

/** SkeletonStats looks like a row of stat tiles. */
export function SkeletonStats({ tiles = 4 }: { tiles?: number }) {
  return (
    <div className="skeleton-stats">
      {Array.from({ length: tiles }, (_, i) => (
        <div key={i} className="skeleton-tile">
          <Skeleton width="55%" height={12} />
          <Skeleton width="35%" height={26} />
        </div>
      ))}
    </div>
  );
}

/** SkeletonDetail looks like a detail pane: a heading, facts and a body. */
export function SkeletonDetail() {
  return (
    <div className="skeleton-detail">
      <Skeleton width="38%" height={26} />
      <Skeleton width="62%" height={14} />
      <SkeletonStats tiles={3} />
      <SkeletonCard facts={5} />
    </div>
  );
}

/** SkeletonDialog looks like a dialog's form: labelled fields. */
export function SkeletonDialog({ fields = 3 }: { fields?: number }) {
  return (
    <div className="skeleton-dialog">
      {Array.from({ length: fields }, (_, i) => (
        <div key={i}>
          <Skeleton width="30%" height={12} />
          <Skeleton width="100%" height={38} />
        </div>
      ))}
    </div>
  );
}
