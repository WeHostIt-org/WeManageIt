// Automation workspaces: content namespaces for Actions, Procedures and
// Schedules with members, folders, a trash and search. Not to be confused
// with the product areas in lib/workspaces.ts.

export type WorkspaceRole = "owner" | "admin" | "viewer";
export type Workspace = {
  id: string;
  name: string;
  description: string;
  color: string;
  trashDays: number;
  version: number;
  default: boolean;
  createdAt: string;
  createdBy: string;
  // owner for administrators, otherwise the member's role.
  role: WorkspaceRole;
  items: number;
  members: number;
};
export type Invitation = {
  id: string;
  workspaceId: string;
  workspace: string;
  userId: string;
  username: string;
  role: "admin" | "viewer";
  invitedBy: string;
  createdAt: string;
  expiresAt: string;
};
export type Member = {
  userId: string;
  username: string;
  role: "admin" | "viewer";
  addedBy: string;
  addedAt: string;
};
export type Folder = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  owners: { id: string; username: string }[];
  version: number;
  items: number;
  createdAt: string;
  createdBy: string;
  canManage: boolean;
};
export type ItemKind = "action" | "flow" | "app" | "procedure" | "schedule";
export type RunSummary = {
  id: string;
  state: "pending" | "running" | "succeeded" | "failed" | "cancelled";
  actor: string;
  at: string;
};
export type Item = {
  kind: ItemKind;
  id: string;
  name: string;
  description: string;
  detail: string;
  folderId: string | null;
  folder: string;
  tags: string[];
  updatedAt: string;
  updatedBy: string;
  lastRun: RunSummary | null;
};
export type Step = {
  action: string;
  targets: string[];
  tags: string[];
  image?: string;
};
export type ItemDetail = Item & {
  version: number;
  script?: string;
  arguments?: Record<string, unknown>;
  stages?: { name: string; steps: Step[] }[];
  // flow is a Flow's OpenFlow definition.
  flow?: import("../flows/model").OpenFlow;
  webhook?: boolean;
  schedule?: {
    procedureId: string;
    procedure: string;
    flowId: string;
    flow: string;
    expression: string;
    timezone: string;
    missedPolicy: string;
    enabled: boolean;
    nextRun: string;
    owner: string;
  };
  runs: RunSummary[];
};
export type TrashEntry = {
  id: string;
  kind: ItemKind;
  itemId: string;
  name: string;
  folder: string;
  deletedBy: string;
  deletedAt: string;
  purgeAt: string;
};
export type SearchResult = {
  workspaceId: string;
  workspace: string;
  kind: ItemKind;
  id: string;
  name: string;
  folder: string;
  tags: string[];
  matches: { field: string; line?: number; snippet: string }[];
};

export const kinds: Record<ItemKind, string> = {
  action: "Action",
  flow: "Flow",
  app: "App",
  procedure: "Procedure",
  schedule: "Schedule",
};
// The page where administrators edit each kind.
export const editors: Record<
  ItemKind,
  "Actions" | "Flows" | "Apps" | "Procedures" | "Schedules"
> = {
  action: "Actions",
  flow: "Flows",
  app: "Apps",
  procedure: "Procedures",
  schedule: "Schedules",
};
export const colors = [
  "",
  "cyan",
  "magenta",
  "green",
  "amber",
  "blue",
  "violet",
  "red",
  "gray",
];
export const roles: Record<WorkspaceRole, string> = {
  owner: "Administrator",
  admin: "Workspace admin",
  viewer: "Viewer",
};
// Workspace admins organize: members, invitations, settings and folders.
export const canManage = (w: Workspace) =>
  w.role === "owner" || w.role === "admin";
// Only administrators change items: create, edit, run, move, restore.
export const canEdit = (w: Workspace) => w.role === "owner";
export const stateTone = (state?: string) =>
  state === "succeeded"
    ? "good"
    : state === "failed"
      ? "bad"
      : state === "running" || state === "pending"
        ? "warn"
        : "neutral";
export const when = (iso: string) => new Date(iso).toLocaleString();
