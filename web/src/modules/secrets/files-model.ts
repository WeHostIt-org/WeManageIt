// Config files: what the tab works out without the page (docs/CONFIG-FILES.md).
import type { Tone } from "../../components/workspace";
import type { PendingTarget } from "./model";

export type TreeFile = {
  path: string;
  mode: string;
  sensitive: boolean;
  hidden: boolean;
  content: string;
  keep?: boolean;
  from?: string;
  refs?: string[];
};
export type Tree = {
  id: string;
  parentId: string;
  name: string;
  path: string;
  description: string;
  version: number;
  files: number;
  assignments: number;
  archivedAt: string | null;
  updatedAt: string;
  updatedBy: string;
};
export type TreeDetail = Tree & {
  own: TreeFile[];
  effective: TreeFile[];
  values: Record<string, string> | null;
  inherited: Record<string, string> | null;
  problem: string;
  versions: {
    number: number;
    note: string;
    username: string;
    createdAt: string;
  }[];
  checkpoints: {
    name: string;
    number: number;
    username: string;
    createdAt: string;
  }[];
};
export type TreeChange = {
  path: string;
  what: "added" | "removed" | "changed" | "hidden";
  before: string;
  after: string;
  masked: boolean;
};
export type Delivery = {
  serverId: string;
  server: string;
  state: "delivered" | "failed" | "offline";
  digest: string;
  versions: string;
  path: string;
  message: string;
  swap: boolean;
  deliveredAt: string | null;
  checkedAt: string;
  driftAt: string | null;
};
export type Release = {
  treeId: string;
  path: string;
  released: number;
  latest: number;
};
export type Assignment = {
  id: string;
  treeId: string;
  treePath: string;
  folder: string;
  targetKind: "server" | "host_group" | "stack";
  targetRef: string;
  targetName: string;
  uid: number;
  gid: number;
  production: boolean;
  reload: { container: string; signal: string }[];
  reason: string;
  createdBy: string;
  createdAt: string;
  endsAt: string | null;
  endedAt: string | null;
  unreleased: Release[];
  deliveries: Delivery[];
  /** pending are Servers that joined the host group later. */
  pending: PendingTarget[];
};

export const targetKinds: Record<Assignment["targetKind"], string> = {
  server: "Server",
  host_group: "Host Group",
  stack: "Stack",
};

export const deliveryState: Record<
  Delivery["state"],
  { label: string; tone: Tone }
> = {
  delivered: { label: "Delivered", tone: "good" },
  failed: { label: "Not Delivered", tone: "bad" },
  offline: { label: "Offline", tone: "warn" },
};

/** parseValues reads one NAME=text a line; it throws what is wrong. */
export function parseValues(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  text.split("\n").forEach((line, i) => {
    if (!line.trim()) return;
    const at = line.indexOf("=");
    const name = line.slice(0, Math.max(at, 0)).trim();
    if (!/^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(name))
      throw new Error(`Line ${i + 1} of the values needs the form NAME=text.`);
    if (name in out) throw new Error(`The value ${name} is there twice.`);
    out[name] = line.slice(at + 1);
  });
  return out;
}

export const valuesText = (values: Record<string, string> | null) =>
  Object.entries(values ?? {})
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");

/** toSave keeps a sensitive file's content unless a new one was typed. */
export const toSave = (f: TreeFile & { fresh?: boolean }): TreeFile => ({
  path: f.path.trim(),
  mode: f.mode,
  sensitive: f.sensitive,
  hidden: f.hidden,
  content: f.content,
  keep: f.sensitive && !f.fresh && !f.content,
});

/** releaseVersions are the versions a release of everything new names. */
export function releaseVersions(
  chain: Pick<Tree, "id" | "version">[],
): Record<string, number> {
  return Object.fromEntries(chain.map((t) => [t.id, t.version]));
}

/** chainOf is a tree with its parents. */
export function chainOf<T extends { id: string; parentId: string }>(
  trees: T[],
  id: string,
): T[] {
  const out: T[] = [];
  let next = trees.find((t) => t.id === id);
  while (next && !out.includes(next)) {
    out.unshift(next);
    const parent = next.parentId;
    next = trees.find((t) => t.id === parent);
  }
  return out;
}
