// Board logic kept apart from the page so it is unit tested.
import {
  priorityLabels,
  type BoardConfig,
  type Card,
  type QuickFilter,
} from "./model";

/** neighbours are the cards a dropped card ranks beside: the nearest of its
 * own project from index on, else the last before it. A card's rank is
 * among its project's issues only. */
export function neighbours(
  key: string,
  cards: { key: string }[],
  index: number,
) {
  const project = (k: string) => k.slice(0, k.lastIndexOf("-"));
  const mine = (c: { key: string }) => project(c.key) === project(key);
  const before = cards.slice(index).find(mine)?.key ?? "";
  return {
    before,
    after: before
      ? ""
      : (cards.slice(0, index).reverse().find(mine)?.key ?? ""),
  };
}

/** passes says whether a card passes a quick filter. */
export function passes(c: Card, f: QuickFilter, me: string) {
  switch (f.field) {
    case "assignee":
      return f.value === "me"
        ? c.assigneeId === me
        : f.value === "none"
          ? !c.assigneeId
          : c.assigneeId === f.value;
    case "label":
      return c.labels.includes(f.value);
    case "priority":
      return c.priority === f.value;
    case "type":
      return c.typeId === f.value;
    case "component":
      return c.componentIds.includes(f.value);
    case "epic":
      return c.epicId === f.value;
    case "updated":
      return (
        Date.now() - new Date(c.updatedAt).getTime() <
        Number(f.value || 0) * 86_400_000
      );
  }
  return true;
}

export function laneOf(
  c: Card,
  swimlane: BoardConfig["swimlane"],
  lanes: BoardConfig["lanes"] = [],
) {
  switch (swimlane) {
    case "query":
      return lanes[c.lane ?? lanes.length]?.name ?? "Everything Else";
    case "assignee":
      return c.assigneeName || "Unassigned";
    case "epic":
      return c.epicKey ? `${c.epicKey} ${c.epicSummary}` : "No Epic";
    case "priority":
      return priorityLabels[c.priority] ?? c.priority;
  }
  return "";
}
