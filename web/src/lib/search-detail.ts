// How much each search result shows (docs/SEARCH.md, "Levels of detail"):
// five tiers, each adding to the one before, or Custom, where the person
// ticks each item. Pure, so lib/search-detail.test.ts runs it with Node;
// lib/search-detail-sync.ts saves the choice to the account.
import type { SearchTypes } from "./search";

export type Tier = "minimal" | "basic" | "standard" | "detailed" | "full";
export type DetailLevel = Tier | "custom";
export type SearchDetailPrefs = { level: DetailLevel; items: string[] };

export const tiers: readonly Tier[] = [
  "minimal",
  "basic",
  "standard",
  "detailed",
  "full",
];
export const levelLabels: Record<DetailLevel, string> = {
  minimal: "Minimal",
  basic: "Basic",
  standard: "Standard",
  detailed: "Detailed",
  full: "Full",
  custom: "Custom",
};

// The items every result type has, in the order a row shows them. Core
// names them the same (internal/modules/search/prefs.go).
export type CommonItem =
  | "name"
  | "type"
  | "location"
  | "status"
  | "snippet"
  | "tags"
  | "description"
  | "id"
  | "changed";
export const commonItems: { id: CommonItem; label: string }[] = [
  { id: "name", label: "Name" },
  { id: "type", label: "Type" },
  { id: "location", label: "Location" },
  { id: "status", label: "Status" },
  { id: "snippet", label: "Matched Text" },
  { id: "tags", label: "Tags" },
  { id: "description", label: "Description" },
  { id: "id", label: "ID" },
  { id: "changed", label: "Last Changed" },
];

// What each tier adds; "keys" stands for every key field of every type.
const adds: Record<Tier, string[]> = {
  minimal: ["name", "type"],
  basic: ["location"],
  standard: ["status"],
  detailed: ["snippet", "tags"],
  full: ["keys", "description", "id", "changed"],
};

export const defaultPrefs: SearchDetailPrefs = {
  level: "minimal",
  items: ["name"],
};

/** tierItems is what a tier shows, with the ones before it. */
export function tierItems(t: Tier): Set<string> {
  const out = new Set<string>();
  for (const x of tiers) {
    for (const i of adds[x]) out.add(i);
    if (x === t) break;
  }
  return out;
}

/** keyItem names a type's key field in a custom choice. */
export const keyItem = (type: string, field: string) =>
  "key:" + type + "/" + field;

export type KeyFieldGroup = {
  type: string;
  label: string;
  fields: { name: string; label: string }[];
};

/** keyFieldGroups lists each type's key fields (as Core marks them), for
 * the Custom choice; types without any are left out. */
export function keyFieldGroups(types: SearchTypes | null): KeyFieldGroup[] {
  return (types?.types ?? [])
    .map((t) => ({
      type: t.name,
      label: t.label,
      fields: (t.fields ?? [])
        .filter((f) => f.key)
        .map((f) => ({ name: f.name, label: f.label || titleWord(f.name) })),
    }))
    .filter((g) => g.fields.length > 0)
    .sort((a, b) => a.label.localeCompare(b.label));
}

const titleWord = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** parsePrefs reads a saved choice, falling back to Minimal. */
export function parsePrefs(v: unknown): SearchDetailPrefs {
  const o = (v && typeof v === "object" ? v : {}) as Partial<
    Record<string, unknown>
  >;
  const level =
    typeof o.level === "string" &&
    (o.level === "custom" || (tiers as readonly string[]).includes(o.level))
      ? (o.level as DetailLevel)
      : "minimal";
  const items = Array.isArray(o.items)
    ? o.items.filter((i): i is string => typeof i === "string")
    : [];
  return { level, items: ["name", ...items.filter((i) => i !== "name")] };
}

/** shown is what a choice shows: the tier's items, or the ticked ones. */
export function shown(p: SearchDetailPrefs): Set<string> {
  if (p.level !== "custom") return tierItems(p.level);
  return new Set(["name", ...p.items]);
}

/** shows says whether a row shows an item; a key field is named by its
 * type and field. */
export function shows(set: Set<string>, item: string, type?: string): boolean {
  if (item === "name") return true;
  if (type !== undefined)
    return set.has("keys") || set.has(keyItem(type, item));
  return set.has(item);
}

/** expand writes a tier's items out in full, every key field included, so
 * ticking one item from a tier keeps the rest. */
export function expand(set: Set<string>, groups: KeyFieldGroup[]): string[] {
  const out: string[] = commonItems.map((c) => c.id).filter((i) => set.has(i));
  for (const g of groups)
    for (const f of g.fields) {
      const k = keyItem(g.type, f.name);
      if (set.has("keys") || set.has(k)) out.push(k);
    }
  return out;
}

/** toggle ticks or unticks an item; a tier becomes Custom with the tier's
 * items as the starting point. Name stays. */
export function toggle(
  p: SearchDetailPrefs,
  item: string,
  groups: KeyFieldGroup[],
): SearchDetailPrefs {
  if (item === "name") return p;
  const items = new Set(expand(shown(p), groups));
  if (items.has(item)) items.delete(item);
  else items.add(item);
  items.add("name");
  // Keep the order rows show them in.
  return { level: "custom", items: expand(items, groups) };
}

/** choose picks a level. Custom keeps the items ticked before. */
export function choose(
  p: SearchDetailPrefs,
  level: DetailLevel,
): SearchDetailPrefs {
  return { level, items: p.items };
}

/** detailQuery is what the search asks Core for: a tier, or Custom with
 * only the items a row will show, so smaller levels get smaller answers. */
export function detailQuery(p: SearchDetailPrefs): string {
  if (p.level !== "custom") return "detail=" + p.level;
  const set = shown(p);
  const fields: string[] = [
    "location",
    "status",
    "snippet",
    "tags",
    "description",
    "changed",
  ].filter((i) => set.has(i));
  if (p.items.some((i) => i.startsWith("key:"))) fields.push("keys");
  return "detail=custom" + (fields.length ? "&fields=" + fields.join(",") : "");
}

/** rowLines is how many lines a row of this choice takes, for one row
 * height per level. */
export function rowLines(set: Set<string>): number {
  const any = (...i: string[]) => i.some((x) => set.has(x));
  let n = 1;
  if (any("location", "status")) n++;
  if (any("snippet")) n++;
  if (any("tags")) n++;
  if (
    any("description", "id", "changed", "keys") ||
    [...set].some((i) => i.startsWith("key:"))
  )
    n++;
  return n;
}

/** statusLabel writes a status for people: running to Running. */
export const statusLabel = (s: string) =>
  s ? s.charAt(0).toUpperCase() + s.slice(1).replace(/[-_]/g, " ") : "";
