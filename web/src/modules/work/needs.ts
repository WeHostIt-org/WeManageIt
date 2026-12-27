// What waits for the person in Work: the approvals they may answer, the
// comments that name them, and their issues that are late or stuck. The
// sidebar's number and Home read the same list, loaded once.
import type { InboxItem } from "../notify/myModel";
import type { IssueRow } from "./model";

export type Asked = {
  id: string;
  title: string;
  sourceName: string;
  startedBy: string;
  createdAt: string;
  canRespond: boolean;
  soleAdmin?: boolean;
  form?: { properties?: Record<string, unknown> };
};

export type Need =
  | { kind: "approval"; id: string; approval: Asked }
  | { kind: "mention"; id: string; key: string; item: InboxItem }
  | { kind: "late"; id: string; issue: IssueRow }
  | { kind: "stuck"; id: string; issue: IssueRow };

/** needsOf puts them in order: what others wait for first, then the
 * person's own late issues, oldest first, and the flagged ones. */
export function needsOf(
  approvals: Asked[],
  inbox: InboxItem[],
  assigned: IssueRow[],
  today: string,
): Need[] {
  const late = assigned
    .filter((i) => i.dueDate && i.dueDate.slice(0, 10) < today)
    .sort((a, b) => a.dueDate!.localeCompare(b.dueDate!));
  return [
    ...approvals
      .filter((a) => a.canRespond)
      .map((a): Need => ({ kind: "approval", id: "a" + a.id, approval: a })),
    ...inbox.flatMap((item): Need[] => {
      const key = /^#work\/([A-Z][A-Z0-9]{1,9}-\d+)/.exec(item.link)?.[1];
      return key && !item.readAt && /^mentioned in /i.test(item.title)
        ? [{ kind: "mention", id: "m" + item.id, key, item }]
        : [];
    }),
    ...late.map((i): Need => ({ kind: "late", id: "l" + i.id, issue: i })),
    // A late issue says so once, flagged or not.
    ...assigned
      .filter((i) => i.flagged && !late.includes(i))
      .map((i): Need => ({ kind: "stuck", id: "s" + i.id, issue: i })),
  ];
}

/** needsTitle is Home's heading. */
export const needsTitle = (n: number) =>
  n === 0
    ? "Nothing Needs You"
    : n === 1
      ? "1 Thing Needs You"
      : `${n} Things Need You`;
