// Automation workspaces: content namespaces for Actions, Procedures and
// Schedules with members, folders, a trash and search. Not to be confused
// with the product areas in lib/workspaces.ts.

import { formatDateTime } from "../../lib/datetime";
export type MemberRole = "admin" | "developer" | "operator" | "viewer";
export type WorkspaceRole = "owner" | MemberRole;
// Member roles, highest first, with what each may do.
export const memberRoles: { role: MemberRole; label: string; hint: string }[] =
  [
    {
      role: "admin",
      label: "Workspace admin",
      hint: "Manages members, folders, permissions and every item",
    },
    {
      role: "developer",
      label: "Developer",
      hint: "Creates, edits, tests, deploys and runs items",
    },
    {
      role: "operator",
      label: "Operator",
      hint: "Runs items and reads their runs",
    },
    { role: "viewer", label: "Viewer", hint: "Reads items and runs" },
  ];
export const roleLabel = (role: string) =>
  memberRoles.find((r) => r.role === role)?.label ?? role;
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
  role: MemberRole;
  invitedBy: string;
  createdAt: string;
  expiresAt: string;
};
export type Member = {
  userId: string;
  username: string;
  role: MemberRole;
  addedBy: string;
  addedAt: string;
};
export type Folder = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  owners: { id: string; username: string }[];
  // restricted hides its items from members not named in its permissions.
  restricted: boolean;
  version: number;
  items: number;
  createdAt: string;
  createdBy: string;
  canManage: boolean;
};
export type ItemKind =
  | "action"
  | "flow"
  | "app"
  | "procedure"
  | "schedule"
  | "resource"
  | "pipeline";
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
  // flow is an Outline Flow's OpenFlow definition.
  flow?: import("../flows/model").OpenFlow;
  // graph is a Builder Flow's graph.
  graph?: import("../flows/builder/graph").Graph;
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
  resource: "Resource",
  pipeline: "Pipeline",
};
// The page where administrators edit each kind.
export const editors: Record<
  ItemKind,
  | "Actions"
  | "Flows"
  | "Apps"
  | "Procedures"
  | "Schedules"
  | "Connections"
  | "Pipelines"
> = {
  action: "Actions",
  flow: "Flows",
  app: "Apps",
  procedure: "Procedures",
  schedule: "Schedules",
  resource: "Connections",
  pipeline: "Pipelines",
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
  developer: "Developer",
  operator: "Operator",
  viewer: "Viewer",
};
// Workspace admins organize: members, invitations, settings and folders.
export const canManage = (w: Workspace) =>
  w.role === "owner" || w.role === "admin";
// Administrators move items between workspaces, tag them and restore them.
export const canEdit = (w: Workspace) => w.role === "owner";
// Workspace admins and developers edit items (folder permissions can add
// more; the server decides).
export const canDevelop = (w: Workspace) =>
  w.role === "owner" || w.role === "admin" || w.role === "developer";
export const stateTone = (state?: string) =>
  state === "succeeded"
    ? "good"
    : state === "failed"
      ? "bad"
      : state === "running" || state === "pending"
        ? "warn"
        : "neutral";
export const when = (iso: string) => formatDateTime(iso);
