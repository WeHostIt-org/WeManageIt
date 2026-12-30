// The Component Catalog's types (docs/COMPONENT-CATALOG.md) and what its
// parts share.
import type { ResourceType } from "../connections/Connections";

export type Kind = "script" | "flow" | "app" | "resource_type";
export type Added = {
  itemId: string;
  version: string;
  update: boolean;
  changed: boolean;
};
export type Card = {
  id: string;
  kind: Kind;
  name: string;
  title: string;
  description: string;
  detail: string;
  version: string;
  asks: string[];
  sharedBy?: string;
  workspace?: string;
  sharedAt?: string;
  note?: string;
  state?: "waiting" | "sent_back";
  reviewedBy?: string;
  reviewNote?: string;
  mine?: boolean;
  source?: string;
  added?: Added;
};
export type ComponentFile = { name: string; language: string; text: string };
export type Detail = Card & {
  files: ComponentFile[];
  fill: string[];
  previous?: ComponentFile[];
  previousVersion?: string;
  dialect?: string;
};
export type Source = {
  id: string;
  name: string;
  url: string;
  components: number;
  fetchedAt: string | null;
  error: string;
};
export type Catalog = {
  approved: Card[];
  community: Card[];
  waiting: Card[];
  sources: Source[];
  reviewer: boolean;
  canAdd: boolean;
};
export type { ResourceType };

export const builtinSource = "builtin";
export const kindNames: Record<Kind, string> = {
  script: "Script",
  flow: "Flow",
  app: "App",
  resource_type: "Connection type",
};
export const kinds = Object.keys(kindNames) as Kind[];

/** sourceOf is the source a community component's ID names. */
export const sourceOf = (id: string) => id.slice(0, id.indexOf("."));

/** matching filters cards by text, kind and source; empty means any. */
export function matching(
  cards: Card[],
  { text = "", kind = "", source = "" },
): Card[] {
  const words = text.toLowerCase().split(/\s+/).filter(Boolean);
  return cards.filter((c) => {
    if (kind && c.kind !== kind) return false;
    if (source && sourceOf(c.id) !== source) return false;
    const all = [c.name, c.title, c.description, c.detail, ...c.asks]
      .join("\n")
      .toLowerCase();
    return words.every((w) => all.includes(w));
  });
}

export type FilePair = {
  name: string;
  language: string;
  before: string;
  after: string;
  state: "added" | "removed" | "changed" | "same";
};

/** compared pairs a version's files with the approved version's, changed
 * ones first. */
export function compared(d: Pick<Detail, "files" | "previous">): FilePair[] {
  const before = new Map((d.previous ?? []).map((f) => [f.name, f]));
  const pairs: FilePair[] = d.files.map((f) => {
    const old = before.get(f.name);
    before.delete(f.name);
    return {
      name: f.name,
      language: f.language,
      before: old?.text ?? "",
      after: f.text,
      state: !old ? "added" : old.text === f.text ? "same" : "changed",
    };
  });
  for (const f of before.values())
    pairs.push({ ...f, before: f.text, after: "", state: "removed" });
  return pairs.sort(
    (a, b) => Number(a.state === "same") - Number(b.state === "same"),
  );
}

/** connectionType is the connection type that fits a SQL script's database,
 * or "" for one that only reads a shared secret. */
export const connectionType = (dialect: string) =>
  ({
    postgresql: "postgresql",
    mysql: "mysql",
    mssql: "mssql",
    oracle: "oracledb",
  })[dialect] ?? "";
