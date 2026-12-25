// The lines a timeline draws from an issue to the ones it blocks.
import { daysBetween, type TimelineItem } from "./model";

export type DependencyLine = {
  id: string;
  path: string;
  /** The blocked issue starts before the other ends. */
  late: boolean;
};

/** dependencyLines are the lines between items drawn one per row, from the
 * end of the blocking bar to the start of the blocked one. An item without
 * dates, or outside the days shown, has none. */
export function dependencyLines(
  items: TimelineItem[],
  from: string,
  to: string,
  dayWidth: number,
  rowHeight: number,
): DependencyLine[] {
  const rows = new Map(items.map((i, n) => [i.id, n]));
  const out: DependencyLine[] = [];
  const bend = 8;
  for (const blocked of items) {
    const start = blocked.startDate || blocked.dueDate;
    if (!start || start < from || start > to) continue;
    for (const id of blocked.blockedBy) {
      const row = rows.get(id);
      if (row === undefined) continue;
      const end = items[row].dueDate || items[row].startDate;
      if (!end || end < from || end > to) continue;
      const mine = rows.get(blocked.id)!;
      const x1 = (daysBetween(from, end) + 1) * dayWidth;
      const y1 = (row + 0.5) * rowHeight;
      const x2 = daysBetween(from, start) * dayWidth;
      const y2 = (mine + 0.5) * rowHeight;
      // Down the gap between the bars, or around below the first when the
      // second starts before it ends.
      const between = (row + (mine > row ? 1 : 0)) * rowHeight;
      const path =
        x2 - x1 >= bend * 2
          ? `M${x1} ${y1}H${x2 - bend}V${y2}H${x2}`
          : `M${x1} ${y1}H${x1 + bend}V${between}H${x2 - bend}V${y2}H${x2}`;
      out.push({ id: id + ">" + blocked.id, path, late: start <= end });
    }
  }
  return out;
}
