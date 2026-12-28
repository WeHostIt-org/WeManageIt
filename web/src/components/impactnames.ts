// The names in a confirmation's impact (ImpactSummary.tsx). A Compose Stack
// puts its project name before every container ("shop-web-1", "shop_db_1"),
// so what belongs to one Stack is listed under its name, said once. A
// service and its container that are called the same are listed once too.
import type { ImpactItem } from "../modules/inventory/types";

export type NameGroup = {
  /** The Stack's name; empty for what belongs to none. */
  stack: string;
  items: { item: ImpactItem; name: string }[];
};

/** byStack groups the items named after one of the Stacks, in the order they
 * come. A Stack with one such item, which shortens nothing, is no group. */
export function byStack(items: ImpactItem[], stacks: string[]): NameGroup[] {
  // The longest name first: "shop-eu" before "shop".
  const names = [...new Set(stacks)]
    .filter(Boolean)
    .sort((a, b) => b.length - a.length);
  const stackOf = (i: ImpactItem) =>
    names.find(
      (s) =>
        i.name.length > s.length + 1 &&
        i.name.startsWith(s) &&
        "-_/".includes(i.name[s.length]),
    ) ?? "";
  const count = new Map<string, number>();
  for (const i of items)
    count.set(stackOf(i), (count.get(stackOf(i)) ?? 0) + 1);
  const groups = new Map<string, NameGroup>();
  for (const item of items) {
    const found = stackOf(item),
      stack = found && count.get(found)! > 1 ? found : "";
    const group = groups.get(stack) ?? { stack, items: [] };
    const name = stack ? item.name.slice(stack.length + 1) : item.name;
    if (!stack || !group.items.some((i) => i.name === name))
      group.items.push({ item, name });
    groups.set(stack, group);
  }
  return [...groups.values()];
}
