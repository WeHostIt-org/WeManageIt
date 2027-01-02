// Board logic kept apart from the page so it is unit tested.
import {
  priorityLabels,
  type AvailableTransition,
  type BoardColumn,
  type BoardConfig,
  type Card,
  type Epic,
  type OutlineItem,
  type QuickFilter,
  type Status,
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

/** epicLane names an epic's swimlane. */
export const epicLane = (key: string, summary: string) => `${key} ${summary}`;

/** noEpic is the swimlane of the cards in no epic. */
export const noEpic = "No Epic";

/** epicLanes puts the epic swimlanes in the epics' order, No Epic last. Epics
 * without a card get an empty lane when empty is set. */
export function epicLanes(
  lanes: Map<string, Card[]>,
  epics: Epic[],
  empty: boolean,
) {
  const rest = new Map(lanes);
  const out: { name: string; cards: Card[]; epic?: Epic }[] = [];
  for (const epic of epics) {
    const name = epicLane(epic.key, epic.summary);
    const cards = rest.get(name);
    if (cards || empty) out.push({ name, cards: cards ?? [], epic });
    rest.delete(name);
  }
  const none = rest.get(noEpic);
  rest.delete(noEpic);
  for (const [name, cards] of rest) out.push({ name, cards });
  if (none || !out.length) out.push({ name: noEpic, cards: none ?? [] });
  return out;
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
      return c.epicKey ? epicLane(c.epicKey, c.epicSummary) : noEpic;
    case "priority":
      return priorityLabels[c.priority] ?? c.priority;
  }
  return "";
}

/** laneFields is what a new issue needs to stand in the swimlane of a card:
 * the lane's assignee, epic or priority. */
export function laneFields(
  c: Card | undefined,
  swimlane: BoardConfig["swimlane"],
  can: string[],
): Record<string, unknown> {
  if (!c) return {};
  if (swimlane === "assignee")
    return c.assigneeId && can.includes("assign")
      ? { assigneeId: c.assigneeId }
      : {};
  if (swimlane === "epic") return c.epicKey ? { parentId: c.epicKey } : {};
  if (swimlane === "priority") return { priority: c.priority };
  return {};
}

/** perPerson adds up a list's issues and estimates for each assignee, most
 * work first and nobody last. */
export function perPerson(
  items: {
    assigneeId: string;
    assigneeName: string;
    storyPoints?: number | null;
    originalEstimate?: number | null;
  }[],
  unit: string,
) {
  const people = new Map<
    string,
    { id: string; name: string; issues: number; estimate: number }
  >();
  for (const i of items) {
    const p = people.get(i.assigneeId) ?? {
      id: i.assigneeId,
      name: i.assigneeName,
      issues: 0,
      estimate: 0,
    };
    p.issues++;
    p.estimate += (unit === "time" ? i.originalEstimate : i.storyPoints) ?? 0;
    people.set(p.id, p);
  }
  return [...people.values()].sort(
    (a, b) =>
      Number(!a.id) - Number(!b.id) ||
      b.estimate - a.estimate ||
      b.issues - a.issues ||
      a.name.localeCompare(b.name),
  );
}

/** blockedColumns are the positions of the columns a card cannot move to: no
 * transition it may use leads to one of their statuses. A column whose
 * transition needs more, such as an approval, is not blocked: the board says
 * what it needs. */
export function blockedColumns(
  columns: Pick<BoardColumn, "statusIds">[],
  statusId: string,
  transitions: Pick<AvailableTransition, "toId">[],
) {
  return columns.flatMap((c, i) =>
    c.statusIds.includes(statusId) ||
    transitions.some((t) => c.statusIds.includes(t.toId))
      ? []
      : [i],
  );
}

/** isDoneColumn says whether a column holds finished work only. A status of
 * another project is not among the statuses; its cards say what it is. */
export function isDoneColumn(
  column: Pick<BoardColumn, "statusIds">,
  statuses: Pick<Status, "id" | "category">[],
  cards: Pick<Card, "statusId" | "statusCategory">[],
) {
  const categories = [
    ...statuses
      .filter((s) => column.statusIds.includes(s.id))
      .map((s) => s.category),
    ...cards
      .filter((c) => column.statusIds.includes(c.statusId))
      .map((c) => c.statusCategory),
  ];
  return categories.length > 0 && categories.every((c) => c === "done");
}

/** OutlineNode is an initiative or epic with what it holds. */
export type OutlineNode = { item: OutlineItem; children: OutlineNode[] };

/** outlineTree nests a project's initiatives and epics, in the order given;
 * loose are the epics in no initiative. */
export function outlineTree(items: OutlineItem[]) {
  const nodes = new Map<string, OutlineNode>();
  for (const item of items) nodes.set(item.id, { item, children: [] });
  const top: OutlineNode[] = [],
    loose: OutlineNode[] = [];
  for (const n of nodes.values()) {
    const up = nodes.get(n.item.parentId);
    (up ? up.children : n.item.level > 1 ? top : loose).push(n);
  }
  return { top, loose };
}

/** dragLevel is the kind of data that says at what level a dragged issue is:
 * while it is held, a page may read the kinds but not the data. */
export const dragLevel = (level: number) => `text/x-work-level${level}`;

/** levelIn says whether what is held is an issue of a level. */
export const levelIn = (kinds: readonly string[], level: number) =>
  kinds.includes(dragLevel(level));
