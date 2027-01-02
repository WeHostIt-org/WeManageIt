// Work workspace (docs/WORK.md): the shapes Core's /api/work answers.
import type { WorkTab } from "../../lib/workroute";
import { api } from "../../lib/api";
import { formatFields } from "../../lib/datetime";

export type Permission =
  | "browse"
  | "create"
  | "edit"
  | "assign"
  | "transition"
  | "comment"
  | "delete"
  | "watchers"
  | "sprints"
  | "edit_fields"
  | "schedule"
  | "link"
  | "attach"
  | "log_work"
  | "add_comments"
  | "edit_own_comments"
  | "delete_own_comments"
  | "edit_all_comments"
  | "delete_all_comments"
  | "delete_all_files"
  | "edit_all_work"
  | "change_reporter"
  | "components"
  | "versions"
  | "boards"
  | "forms"
  | "administer";

/** RulesPreview is what a person could do under a set of rules. */
export type RulesPreview = {
  name: string;
  rights: { permission: Permission; allowed: boolean; why: string }[];
};
export const permissionLabels: Record<Permission, string> = {
  browse: "Browse",
  create: "Create Issues",
  edit: "Edit Issues",
  assign: "Assign",
  transition: "Change Status",
  comment: "Comment",
  delete: "Delete Issues",
  watchers: "Manage Watchers",
  sprints: "Manage Sprints",
  edit_fields: "Edit Fields",
  schedule: "Schedule Issues",
  link: "Link Issues",
  attach: "Attach Files",
  log_work: "Log Work",
  add_comments: "Add Comments",
  edit_own_comments: "Edit Own Comments",
  delete_own_comments: "Delete Own Comments",
  edit_all_comments: "Edit All Comments",
  delete_all_comments: "Delete All Comments",
  delete_all_files: "Delete All Files",
  edit_all_work: "Edit All Work Logs",
  change_reporter: "Change Reporter",
  components: "Manage Components",
  versions: "Manage Versions",
  boards: "Manage Boards",
  forms: "Manage Forms",
  administer: "Administer",
};

/** permissionGroups is the order rights are offered in. */
export const permissionGroups: { label: string; rights: Permission[] }[] = [
  {
    label: "Issues",
    rights: [
      "browse",
      "create",
      "edit",
      "assign",
      "transition",
      "change_reporter",
      "delete",
    ],
  },
  {
    label: "Comments, Files and Time",
    rights: [
      "comment",
      "edit_all_comments",
      "delete_all_comments",
      "delete_all_files",
      "edit_all_work",
      "watchers",
    ],
  },
  {
    label: "Project",
    rights: [
      "sprints",
      "boards",
      "components",
      "versions",
      "forms",
      "administer",
    ],
  },
];

/** Presets offered when adding a rule; each is a plain permission list. */
export const presets: Record<string, Permission[]> = {
  Viewer: ["browse"],
  Commenter: ["browse", "comment"],
  Member: ["browse", "create", "edit", "assign", "transition", "comment"],
  Admin: ["browse", "administer"],
};

/** Plugins granted each Work extension (plugin API 16). */
export type PluginGrants = {
  fieldTypes: string[];
  cardBadges: string[];
  gadgets: string[];
  requestForms: string[];
  /** Plugin API 24. */
  customerContext: string[];
};

export const grantKinds: {
  key: keyof PluginGrants;
  label: string;
  hint: string;
}[] = [
  {
    key: "fieldTypes",
    label: "Plugins with Field Types",
    hint: "Custom fields of type Plugin check their values with these plugins. A check reads the value, the field name and the project key.",
  },
  {
    key: "cardBadges",
    label: "Plugins with Card Badges",
    hint: "Board cards show these plugins' badges. A badge reads issue keys, summaries, types, statuses and labels.",
  },
  {
    key: "gadgets",
    label: "Plugins with Dashboard Gadgets",
    hint: "Dashboards may show these plugins' gadgets. A gadget reads the project key.",
  },
  {
    key: "requestForms",
    label: "Plugins with Request Forms",
    hint: "Service desk request types may add these plugins' forms on the support portal. A check reads the answers and the request type.",
  },
  {
    key: "customerContext",
    label: "Plugins with Customer Context",
    hint: "Service desk requests show agents what these plugins know about the customer, and new requests get the inventory assets they name. A plugin reads the customer's name, email address and organisation, and the request's summary.",
  },
];

/** grantsOf reads the grants as space-separated text for a form. */
export function grantsText(
  g: PluginGrants | undefined,
): Record<keyof PluginGrants, string> {
  return {
    fieldTypes: (g?.fieldTypes ?? []).join(" "),
    cardBadges: (g?.cardBadges ?? []).join(" "),
    gadgets: (g?.gadgets ?? []).join(" "),
    requestForms: (g?.requestForms ?? []).join(" "),
    customerContext: (g?.customerContext ?? []).join(" "),
  };
}

/** grantsFrom turns a form's text back into grants. */
export function grantsFrom(
  t: Record<keyof PluginGrants, string>,
): PluginGrants {
  const list = (s: string) =>
    s
      .toLowerCase()
      .split(/[\s,]+/)
      .filter(Boolean);
  return {
    fieldTypes: list(t.fieldTypes),
    cardBadges: list(t.cardBadges),
    gadgets: list(t.gadgets),
    requestForms: list(t.requestForms),
    customerContext: list(t.customerContext),
  };
}

/** A plugin's badge on a board card (plugin API 16). */
export type CardBadge = {
  plugin: string;
  text: string;
  tone: "neutral" | "info" | "success" | "warning" | "danger";
};

export type WorkSettings = {
  createRole: "viewer" | "operator" | "admin";
  maxAttachmentMb: number;
  attachmentTypes: string[];
  maxLevel: number;
  absenceVisibility: "team" | "everyone";
  importKeepDays: number;
  hoursPerDay: number;
  daysPerWeek: number;
  panelPlugins: string[] | null;
  pluginGrants?: PluginGrants;
  aiInternalComments: boolean;
  version: number;
  updatedBy: string;
  updatedAt: string;
  canCreateProjects: boolean;
  canAdminister: boolean;
};

export type IssueType = {
  id: string;
  name: string;
  description: string;
  icon: string;
  level: number;
  position: number;
  archived: boolean;
};

export type Status = {
  id: string;
  name: string;
  category: "todo" | "in_progress" | "done";
  position: number;
  archived: boolean;
  /** The project it belongs to; empty when it is shared. */
  ownerProjectId: string;
};

export type LinkType = {
  id: string;
  name: string;
  outward: string;
  inward: string;
  archived: boolean;
};

export type Principal = { id: string; name: string };
export type Principals = {
  people: Principal[];
  groups: Principal[];
  roles: Principal[];
};

export type Project = {
  id: string;
  key: string;
  name: string;
  description: string;
  template: string;
  category: string;
  icon: string;
  leadId: string;
  leadName: string;
  issueTypeIds: string[];
  version: number;
  createdAt: string;
  updatedAt: string;
  archivedAt: string | null;
  can: Permission[];
  open: number;
  total: number;
  /** desk marks a service project: one whose service desk is on. */
  desk: boolean;
  /** freeMoves says that its workflows' limits are off. */
  freeMoves: boolean;
  /** view is the tab a new project opens on; templateName what its template
   * is called. */
  view: WorkTab;
  templateName: string;
  /** The person's own star, and when they last opened the project. */
  starred: boolean;
  viewedAt: string | null;
  /** The ids of the workspaces its issues also show in. */
  workspaces?: string[];
};

/** What a new project can start from: built in, or saved from a project. */
export type ProjectTemplate = {
  id: string;
  name: string;
  group: string;
  description: string;
  issueTypes: { name: string; icon: string }[];
  statuses: { name: string; category: Status["category"] }[];
  fields: string[];
  requests: string[];
  board: "scrum" | "kanban";
  view: string;
  desk: boolean;
  savedBy?: string;
  savedAt?: string;
  canRemove: boolean;
};

/** One bar of a project summary's breakdown; id is what an issue filter
 * takes, empty for nobody. */
export type SummaryPart = {
  id: string;
  name: string;
  category: Status["category"] | "";
  icon: string;
  count: number;
};

export type ProjectOverview = {
  open: number;
  total: number;
  unassigned: number;
  overdue: number;
  /** The days created, done, updated and dueSoon count. */
  days: number;
  created: number;
  done: number;
  updated: number;
  dueSoon: number;
  statuses: SummaryPart[];
  priorities: SummaryPart[];
  types: SummaryPart[];
  people: SummaryPart[];
  due: IssueRow[];
  activity: {
    key: string;
    summary: string;
    field: string;
    to: string;
    actorName: string;
    at: string;
  }[];
};

export type Rule = {
  id?: string;
  principalKind:
    "everyone" | "group" | "user" | "role" | "reporter" | "assignee";
  principalId: string;
  principalName?: string;
  permissions: Permission[];
  deny: boolean;
};
export type Rules = {
  rules: Rule[];
  fingerprint: string;
  permissions: Permission[];
  /** The narrower rights a wide one includes. */
  parts: Partial<Record<Permission, Permission[]>>;
  /** What a rule for the reporter or the assignee can give. */
  onIssues: Permission[];
};

/** A project role: one name for every project, its own people in each. */
export type Role = {
  id: string;
  name: string;
  description: string;
  projects: number;
};
export type RoleMember = { kind: "user" | "group"; id: string; name: string };
export type ProjectRole = Role & { members: RoleMember[] };

export type Component = {
  id: string;
  projectId: string;
  name: string;
  description: string;
  leadId: string;
  leadName: string;
  teamId?: string;
  /** New issues nobody was chosen for go to the lead. */
  assignLead?: boolean;
  archived: boolean;
};

export type Version = {
  id: string;
  projectId: string;
  name: string;
  description: string;
  startDate: string | null;
  releaseDate: string | null;
  released: boolean;
  archived: boolean;
};

export type Option = {
  id: string;
  value: string;
  disabled?: boolean;
  children?: Option[];
};

export type FieldType =
  | "text"
  | "longtext"
  | "number"
  | "date"
  | "datetime"
  | "select"
  | "multiselect"
  | "cascading"
  | "user"
  | "group"
  | "label"
  | "checkbox"
  | "url"
  | "version"
  | "asset"
  | "alert"
  | "runbook"
  | "money"
  | "duration"
  | "plugin"
  | "calculated";

export const fieldTypeLabels: Record<FieldType, string> = {
  text: "Short Text",
  longtext: "Long Text",
  number: "Number",
  date: "Date",
  datetime: "Date and Time",
  select: "Select List",
  multiselect: "Multi-Select List",
  cascading: "Cascading Select",
  user: "Person",
  group: "Group",
  label: "Labels",
  checkbox: "Checkboxes",
  url: "Web Address",
  version: "Version",
  asset: "Inventory Asset",
  alert: "Alert",
  runbook: "Runbook",
  money: "Money",
  duration: "Duration",
  calculated: "Calculated",
  plugin: "Plugin Field Type",
};

/** What a formula can read of an issue itself, besides custom fields. */
export const formulaFields = [
  "Story Points",
  "Original Estimate",
  "Remaining Estimate",
  "Time Spent",
  "Votes",
  "Start Date",
  "Due Date",
  "Created",
  "Updated",
  "Resolved",
];

export type Field = {
  id: string;
  name: string;
  description: string;
  type: FieldType;
  options: Option[] | null;
  projectIds: string[] | null;
  typeIds: string[] | null;
  default?: unknown;
  required: boolean;
  validation: { min?: number; max?: number; maxLength?: number };
  /** The project it belongs to; empty when it is shared. */
  ownerProjectId: string;
  viewAccess: "browse" | "administer";
  editAccess: "edit" | "administer";
  position: number;
  archived: boolean;
  version: number;
  /** pluginType names a plugin field type (plugin/type). */
  pluginType?: string;
  /** A calculated field's formula, with fields' names in braces. */
  formula?: string;
};

export type Screen = {
  projectId: string;
  typeId: string;
  kind: "create" | "edit" | "view" | "transition";
  fields: string[];
  explicit: boolean;
};

export type IssueRow = {
  id: string;
  key: string;
  projectId: string;
  summary: string;
  typeId: string;
  typeName: string;
  typeIcon: string;
  typeLevel: number;
  statusId: string;
  statusName: string;
  statusCategory: Status["category"];
  resolution: string;
  priority: Priority;
  assigneeId: string;
  assigneeName: string;
  labels: string[];
  dueDate: string | null;
  startDate?: string;
  parentId: string;
  storyPoints?: number | null;
  size?: string;
  sprintId?: string;
  rank?: string;
  flagged?: boolean;
  revision: number;
  createdAt: string;
  updatedAt: string;
  deletedAt?: string | null;
  /** Columns a list asked for that are not above, and custom field values by
   * field ID. */
  extra?: Record<string, string>;
  custom?: Record<string, unknown>;
};

export type Issue = IssueRow & {
  projectKey: string;
  /** requestTypeId is set on requests raised on the support portal. */
  requestTypeId?: string;
  description: string;
  reporterId: string;
  reporterName: string;
  reporterCustomer?: boolean;
  componentIds: string[] | null;
  fixVersionIds: string[] | null;
  affectedVersionIds: string[] | null;
  sprintName?: string;
  originalEstimate: number | null;
  remainingEstimate: number | null;
  timeSpent: number;
  votes: number;
  revision: number;
  resolvedAt: string | null;
  fields: Record<string, unknown> | null;
  parent: IssueRow | null;
  children: IssueRow[] | null;
  can: Permission[];
  watching: boolean;
  voted: boolean;
  archived: boolean;
  /** Why a flagged issue is stuck. */
  flagNote?: string;
  /** archivedAt is set when the issue itself is archived; archived is true
   * in an archived project too. */
  archivedAt?: string | null;
  /** The issue's security level, empty for none. */
  securityId?: string;
  securityName?: string;
  /** hidden: a change took the issue out of the person's sight. */
  hidden?: boolean;
};

/** Mark is a board, filter or dashboard the person starred or opened. */
export type Mark = {
  kind: "board" | "filter" | "dashboard";
  id: string;
  name: string;
  projectKey: string;
  starred: boolean;
  viewedAt: string | null;
};

/** MovePlan is what moving an issue to another project would do. */
export type MovePlan = {
  projectId: string;
  typeId: string;
  statusId: string;
  types: IssueType[];
  statuses: Status[];
  lost: string[];
  required: Field[];
  securityNeeded: boolean;
  levels: SecurityLevel[];
  subTasks: number;
};

export type SecurityMember = {
  kind: "user" | "group";
  id: string;
  name: string;
};

/** A project's security level; members only for administrators. */
export type SecurityLevel = {
  id: string;
  projectId: string;
  name: string;
  description: string;
  members: SecurityMember[];
  default: boolean;
  archived: boolean;
  usable: boolean;
  issues: number;
  version: number;
};

export type IssuePage = {
  items: IssueRow[];
  total: number;
  offset: number;
  limit: number;
};

export type Change = {
  field: string;
  from: string;
  to: string;
  actorId: string;
  actorName: string;
  at: string;
};

export type MyWork = {
  assigned: IssueRow[];
  watching: IssueRow[];
  recent: IssueRow[];
};

export type Reaction = { emoji: string; count: number; mine: boolean };
export type Comment = {
  id: string;
  issueId: string;
  body: string;
  visibility: "internal" | "public";
  authorId: string;
  authorName: string;
  customer?: boolean;
  createdAt: string;
  editedAt: string | null;
  reactions: Reaction[];
  canEdit: boolean;
  canDelete: boolean;
  limit: CommentLimit;
};

/** Who alone reads an internal comment; an empty kind is no limit. */
export type CommentLimit = {
  kind: "" | "group" | "permission";
  id: string;
  name: string;
};

export type IssueTemplate = {
  id: string;
  projectId: string;
  name: string;
  /** Empty offers the template for every type. */
  typeId: string;
  content: {
    summary: string;
    description: string;
    priority: string;
    labels: string[];
    fields: Record<string, unknown>;
  };
  archived: boolean;
  version: number;
};

export const emojis: Record<string, string> = {
  "thumbs-up": "👍",
  "thumbs-down": "👎",
  heart: "❤️",
  party: "🎉",
  eyes: "👀",
  check: "✅",
};
export const emojiNames: Record<string, string> = {
  "thumbs-up": "Thumbs up",
  "thumbs-down": "Thumbs down",
  heart: "Heart",
  party: "Party",
  eyes: "Eyes",
  check: "Check",
};

export type Worklog = {
  id: string;
  issueId: string;
  userId: string;
  userName: string;
  minutes: number;
  startedAt: string;
  note: string;
  createdAt: string;
  canEdit?: boolean;
};

export type Attachment = {
  id: string;
  issueId: string;
  name: string;
  contentType: string;
  size: number;
  sha256: string;
  createdBy: string;
  createdByName: string;
  createdAt: string;
  /** portal files are shown to the request's customers. */
  portal?: boolean;
  /** commentId is the comment the file was pasted into. */
  commentId?: string;
  canDelete?: boolean;
};

export type Link = {
  id: string;
  typeId: string;
  direction: "outward" | "inward";
  label: string;
  issue: IssueRow;
};

export type Watcher = { userId: string; name: string };

export type Ref = {
  kind: string;
  ref: string;
  title: string;
  url: string;
  createdBy: string;
  createdAt: string;
  available: boolean;
};

export type Infrastructure = {
  assets: {
    id: string;
    key: string;
    name: string;
    kind: string;
    state: string;
    health: string;
    location: string;
    available: boolean;
  }[];
  alerts: {
    id: number;
    title: string;
    level: string;
    resourceName: string;
    startedAt: string;
    resolvedAt: string | null;
  }[];
  runbooks: Ref[];
  actions: Ref[];
  deployments: Ref[];
  development: Ref[];
};

import type { Priority } from "./choices";
export {
  offered,
  priorities,
  priorityLabels,
  resolutionLabels,
  resolutions,
  usualPriority,
  type Priority,
} from "./choices";

export const categoryLabels: Record<Status["category"], string> = {
  todo: "To Do",
  in_progress: "In Progress",
  done: "Done",
};

export const statusTone = (c: Status["category"]) =>
  c === "done" ? "good" : "neutral";

export const levelLabel = (level: number) =>
  level < 0
    ? "Sub-task"
    : level === 0
      ? "Standard"
      : level === 1
        ? "Epic level"
        : `Level ${level}`;

/** duration writes minutes as 1d 2h 30m (a day is 8 hours of work). */
export function duration(minutes: number | null | undefined) {
  if (minutes === null || minutes === undefined) return "";
  if (minutes === 0) return "0m";
  const day = workday.hours * 60,
    d = Math.floor(minutes / day),
    h = Math.floor((minutes % day) / 60),
    m = minutes % 60;
  return [d && `${d}d`, h && `${h}h`, m && `${m}m`].filter(Boolean).join(" ");
}

export type Workday = { hours: number; days: number };
let workday: Workday = { hours: 8, days: 5 };

/** setWorkday says how long a day and a week of an estimate are. */
export const setWorkday = (w: Workday) => {
  workday = w;
};

/** parseDuration reads 1w 1d 2h 30m, 90m or 1.5h into minutes; NaN if it
 * cannot. */
export function parseDuration(text: string) {
  const s = text.trim().toLowerCase();
  if (!s) return NaN;
  if (/^\d+$/.test(s)) return Number(s);
  let total = 0;
  const re = /(\d+(?:\.\d+)?)\s*([wdhm])/g;
  let rest = s;
  for (const m of s.matchAll(re)) {
    const n = Number(m[1]);
    const day = workday.hours * 60;
    total +=
      n * { w: day * workday.days, d: day, h: 60, m: 1 }[m[2] as "w" | "d"]!;
    rest = rest.replace(m[0], "");
  }
  return rest.trim() ? NaN : Math.round(total);
}

export const can = (
  p: { can: Permission[] } | null | undefined,
  x: Permission,
) => !!p?.can.includes(x);

/** issueHash is the link of an issue. */
export const issueHash = (key: string) => "#work/" + encodeURIComponent(key);

/** A Git repository branches for issues can be made in. */
export type BranchRepository = { id: string; name: string; branch: string };

/** branchName is a branch for an issue: its key, then its summary in plain
 * lower-case words that need no quoting. */
export function branchName(key: string, summary: string) {
  const words = summary
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .slice(0, 50)
    .replace(/^-+|-+$/g, "");
  return words ? `${key}-${words}` : key;
}

/** openIssue shows an issue over its project. */
export function openIssue(key: string) {
  location.hash = issueHash(key);
}

/** issueFromHash is the issue key a #work/<KEY> address names. */
export function issueFromHash(hash = location.hash) {
  if (!hash.startsWith("#work/")) return "";
  const key = decodeURIComponent(hash.slice("#work/".length).split(/[/?]/)[0]);
  return /^[A-Z][A-Z0-9]{1,9}-\d+$/.test(key) ? key : "";
}

/** usable keeps what is shared or a project's own; all of it without one. */
export const usable = <T extends { ownerProjectId?: string }>(
  list: T[],
  project: string,
) =>
  list.filter(
    (x) => !project || !x.ownerProjectId || x.ownerProjectId === project,
  );

export const workApi = {
  branchRepositories: (issue: string) =>
    api<BranchRepository[]>(
      `/work/issues/${encodeURIComponent(issue)}/branches`,
    ),
  createBranch: (issue: string, body: { repository: string; name: string }) =>
    api<{ name: string; url: string }>(
      `/work/issues/${encodeURIComponent(issue)}/branches`,
      "POST",
      body,
    ),
  schedule: (key: string, startDate: string, dueDate: string) =>
    api<{ key: string; startDate: string; dueDate: string }>(
      `/work/issues/${encodeURIComponent(key)}/schedule`,
      "PUT",
      { startDate, dueDate },
    ),
  settings: () => api<WorkSettings>("/work/settings"),
  types: () => api<IssueType[]>("/work/issue-types"),
  /** Every status there is or, with a project's ID, the ones it can use. */
  statuses: (project = "") =>
    api<Status[]>("/work/statuses").then((l) => usable(l, project)),
  linkTypes: () => api<LinkType[]>("/work/link-types"),
  fields: (project = "") =>
    api<Field[]>("/work/fields").then((l) => usable(l, project)),
  projects: (archived = false) =>
    api<Project[]>("/work/projects" + (archived ? "?archived=true" : "")),
  project: (key: string) =>
    api<Project>("/work/projects/" + encodeURIComponent(key)),
  overview: (key: string) =>
    api<ProjectOverview>(`/work/projects/${encodeURIComponent(key)}/summary`),
  roles: () => api<Role[]>("/work/roles"),
  principals: (q = "", project = "") => {
    const p = new URLSearchParams();
    if (q) p.set("q", q);
    if (project) p.set("project", project);
    const s = p.toString();
    return api<Principals>("/work/principals" + (s ? "?" + s : ""));
  },
};

/** A condition, validator or action of a transition (see docs/WORK.md). */
export type Step = {
  type: string;
  roles?: string[];
  groups?: string[];
  permissions?: string[];
  field?: string;
  op?: string;
  value?: string;
  fields?: string[];
  linkTypeId?: string;
  direction?: string;
  category?: string;
  class?: string;
  to?: string;
  recipients?: string[];
  text?: string;
  visibility?: string;
  typeId?: string;
  url?: string;
  flowId?: string;
  relation?: string;
  statusId?: string;
};

export type TransitionApproval = {
  roles: string[];
  groups: string[];
  allowSelf: boolean;
  hours: number;
};

export type WorkflowTransition = {
  id: string;
  name: string;
  from: string[];
  global: boolean;
  to: string;
  conditions: Step[];
  validators: Step[];
  actions: Step[];
  approval?: TransitionApproval | null;
};

export type Definition = {
  initial: string;
  statuses: string[];
  transitions: WorkflowTransition[];
  /** reviewBySomeoneElse refuses a post-implementation review by the assignee. */
  reviewBySomeoneElse?: boolean;
};

export type WorkflowVersion = {
  number: number;
  note: string;
  moved: number;
  publishedBy: string;
  publishedAt: string;
};

export type Workflow = {
  id: string;
  name: string;
  description: string;
  builtin: string;
  published: number;
  definition: Definition;
  draft: Definition | null;
  draftBy: string;
  draftAt: string | null;
  version: number;
  archived: boolean;
  /** The project it belongs to; empty when it is shared. */
  ownerProjectId: string;
  updatedAt: string;
  projects: number;
  issues: number;
  versions?: WorkflowVersion[];
  counts?: Record<string, number>;
};

export type AvailableTransition = {
  id: string;
  name: string;
  toId: string;
  toName: string;
  toCategory: string;
  approval: boolean;
  missing: string[];
};

export type PendingTransition = {
  id: string;
  transition: string;
  transitionName: string;
  toId: string;
  state: string;
  message: string;
  approvalId: string;
  requestedBy: string;
  requestedName: string;
  decidedBy: string;
  createdAt: string;
  decidedAt: string | null;
};

export type Transitions = {
  transitions: AvailableTransition[];
  pending: PendingTransition[];
};

export type ProjectWorkflows = {
  default: string;
  types: { typeId: string; workflowId: string }[];
  /** free turns the workflows' limits off. */
  free?: boolean;
};

export type SimulatedStep = {
  from: string;
  to: string;
  ok: boolean;
  transition: string;
  notes: string[];
};

/** Names of system fields a validator may need. */
export const systemFieldLabels: Record<string, string> = {
  priority: "Priority",
  assignee: "Assignee",
  reporter: "Reporter",
  labels: "Labels",
  components: "Components",
  fixVersions: "Fix Versions",
  affectedVersions: "Affected Versions",
  dueDate: "Due Date",
  startDate: "Start Date",
  description: "Description",
  resolution: "Resolution",
  originalEstimate: "Original Estimate",
  remainingEstimate: "Remaining Estimate",
};

/** T-shirt sizes, smallest first, and what they count for in totals. */
export const sizeLabels: Record<string, string> = {
  xs: "XS",
  s: "S",
  m: "M",
  l: "L",
  xl: "XL",
  xxl: "XXL",
};

export type BoardColumn = {
  name: string;
  statusIds: string[];
  min: number;
  max: number;
  /** One of cardColourLabels, or empty for none. */
  colour?: string;
};

export type QuickFilter = { name: string; field: string; value: string };

export type BoardConfig = {
  columns: BoardColumn[];
  swimlane: "none" | "assignee" | "epic" | "priority" | "query";
  quickFilters: QuickFilter[];
  cardFields: string[];
  estimation: "points" | "time" | "size" | "count";
  doneDays: number;
  typeIds: string[];
  /** WQL the cards must also match, run for whoever looks. */
  filter?: string;
  /** Query swimlanes: a card goes in the first whose WQL it matches. */
  lanes?: QueryLane[];
  /** More projects whose issues a kanban board shows, by ID. */
  projectIds?: string[];
  /** Statuses a kanban board keeps in its backlog, off the board. */
  backlog?: string[];
  /** A scrum board runs more than one sprint at once. */
  parallelSprints?: boolean;
  /** Colours for the cards their WQL matches, the first match winning. */
  colours?: CardColour[];
};

export type CardColour = { name: string; wql: string; colour: string };
export const cardColourLabels: Record<string, string> = {
  red: "Red",
  amber: "Amber",
  green: "Green",
  blue: "Blue",
  violet: "Violet",
  grey: "Grey",
};

export type QueryLane = { name: string; wql: string };

export type Board = {
  id: string;
  projectId: string;
  projectKey: string;
  name: string;
  kind: "kanban" | "scrum";
  config: BoardConfig;
  archived: boolean;
  version: number;
  updatedAt: string;
  canEdit: boolean;
  canPlan: boolean;
};

export type Card = {
  id: string;
  /** The query swimlane it is in (lanes.length for Everything Else). */
  lane?: number;
  /** The board's card colour it matches (a position), or -1. */
  colour?: number;
  key: string;
  summary: string;
  typeId: string;
  typeName: string;
  typeIcon: string;
  statusId: string;
  statusCategory: Status["category"];
  priority: Priority;
  assigneeId: string;
  assigneeName: string;
  labels: string[];
  componentIds: string[];
  dueDate: string | null;
  storyPoints: number | null;
  size: string;
  originalEstimate: number | null;
  epicId: string;
  epicKey: string;
  epicSummary: string;
  rank: string;
  revision: number;
  updatedAt: string;
  flagged?: boolean;
  /** The card's child issues, and how many of them are done. */
  children: number;
  childrenDone: number;
};

export type ColumnView = BoardColumn & {
  count: number;
  over: boolean;
  under: boolean;
};

export type BoardView = {
  board: Board;
  sprint: Sprint | null;
  /** The active sprints, when the board runs several. */
  sprints?: Sprint[];
  columns: ColumnView[];
  cards: Card[];
  /** The epics that group the cards, in rank order. */
  epics: Epic[];
  truncated: boolean;
  me: string;
  /** A board filter or lane query that no longer works (administrators only). */
  broken: string[];
};

export type SprintReportIssue = {
  key: string;
  summary: string;
  estimate: number;
  done: boolean;
  added: boolean;
  removed: boolean;
};

/** When an epic or version finishes at the pace of the last weeks. */
export type Forecast = {
  total: number;
  done: number;
  remaining: number;
  perWeek: number;
  unestimated: number;
  date: string;
  early: string;
  late: string;
  target: string;
};

export type SprintReport = {
  unit: string;
  committed: number;
  added: number;
  removed: number;
  completed: number;
  notCompleted: number;
  issues: SprintReportIssue[];
  carriedTo?: string;
};

export type Retro = {
  wentWell: string;
  toImprove: string;
  actions: string;
  updatedBy: string;
  updatedAt: string | null;
};

export type Sprint = {
  id: string;
  boardId: string;
  projectId: string;
  name: string;
  goal: string;
  state: "future" | "active" | "closed";
  startsOn: string | null;
  endsOn: string | null;
  capacity: number | null;
  startedAt: string | null;
  completedAt: string | null;
  report: SprintReport | null;
  retro: Retro;
  version: number;
  issues: number;
  estimate: number;
  done: number;
};

export type Epic = {
  id: string;
  key: string;
  summary: string;
  open: number;
  done: number;
  estimate: number;
};

/** OutlineItem is an initiative or epic beside a project's board. */
export type OutlineItem = {
  id: string;
  key: string;
  projectId: string;
  projectKey: string;
  summary: string;
  typeName: string;
  typeIcon: string;
  /** 1 is an epic, 2 an initiative. */
  level: number;
  statusName: string;
  statusCategory: Status["category"];
  parentId: string;
  revision: number;
  /** Its child issues the person may see. */
  open: number;
  done: number;
  canEdit: boolean;
};
export type Outline = { items: OutlineItem[]; truncated: boolean };

export type Backlog = {
  sprints: (Sprint & { items: IssueRow[] })[];
  backlog: IssuePage;
  epics: Epic[];
  versions: BacklogVersion[];
  unit: string;
};

export type BacklogVersion = {
  id: string;
  name: string;
  releaseDate: string | null;
  open: number;
  done: number;
  estimate: number;
};

export type ReportSeries = {
  label: string;
  points: { at: string; value: number }[];
};

export type WorkReport = {
  kind: string;
  unit: string;
  series: ReportSeries[];
  categories: string[];
  bars: { label: string; values: number[] }[];
  sprint?: SprintReport;
  sprintId?: string;
  forecast?: Forecast;
  note?: string;
};

export const estimationLabels: Record<BoardConfig["estimation"], string> = {
  points: "Story Points",
  time: "Time (Hours)",
  size: "T-Shirt Sizes",
  count: "Issue Count",
};

export const reportLabels: Record<string, string> = {
  burndown: "Sprint Burndown",
  burnup: "Sprint Burnup",
  velocity: "Velocity",
  sprint: "Sprint Report",
  "cumulative-flow": "Cumulative Flow",
  control: "Control Chart",
  "created-resolved": "Created vs Resolved",
  age: "Average Age",
  "time-in-status": "Time in Status",
  workload: "Workload by Assignee",
  "release-burndown": "Release Burndown",
  epic: "Epic Report",
  version: "Version Report",
};

/** A card's estimate in its board's unit, as text. */
export function cardEstimate(c: Card, unit: BoardConfig["estimation"]) {
  if (unit === "time") return duration(c.originalEstimate);
  if (unit === "size") return c.size ? (sizeLabels[c.size] ?? c.size) : "";
  if (unit === "count") return "";
  return c.storyPoints == null ? "" : String(c.storyPoints);
}

const q = (o: Record<string, string | number | undefined>) => {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(o))
    if (v !== undefined && v !== "") p.set(k, String(v));
  const s = p.toString();
  return s ? "?" + s : "";
};

export const boardApi = {
  list: (project = "") => api<Board[]>("/work/boards" + q({ project })),
  /** at is a level above the issues: initiatives, none or an issue's key. */
  cards: (id: string, sprint = "", at = "") =>
    api<BoardView>(
      `/work/boards/${encodeURIComponent(id)}/cards` + q({ sprint, in: at }),
    ),
  outline: (project: string) =>
    api<Outline>(`/work/projects/${encodeURIComponent(project)}/outline`),
  move: (
    id: string,
    body: {
      issue: string;
      column: number;
      before?: string;
      after?: string;
      revision: number;
      /** in is what the board shows, when not its own issues. */
      in?: string;
    },
  ) => api<void>(`/work/boards/${encodeURIComponent(id)}/move`, "POST", body),
  sprints: (id: string, state = "") =>
    api<Sprint[]>(
      `/work/boards/${encodeURIComponent(id)}/sprints` + q({ state }),
    ),
  backlog: (
    id: string,
    o: {
      offset?: number;
      limit?: number;
      epic?: string;
      version?: string;
      q?: string;
    } = {},
  ) =>
    api<Backlog>(
      `/work/boards/${encodeURIComponent(id)}/backlog` +
        q({
          offset: o.offset,
          limit: o.limit,
          epic: o.epic,
          version: o.version,
          q: o.q,
        }),
    ),
  report: (
    id: string,
    kind: string,
    o: { sprint?: string; version?: string; epic?: string; days?: number } = {},
  ) =>
    api<WorkReport>(
      `/work/boards/${encodeURIComponent(id)}/reports/${encodeURIComponent(kind)}` +
        q({ sprint: o.sprint, version: o.version, epic: o.epic, days: o.days }),
    ),
  rank: (key: string, body: { before?: string; after?: string }) =>
    api<void>(`/work/issues/${encodeURIComponent(key)}/rank`, "POST", body),
  sprintIssues: (id: string, body: { add?: string[]; remove?: string[] }) =>
    api<Sprint>(`/work/sprints/${encodeURIComponent(id)}/issues`, "POST", body),
};

// Search, saved filters and dashboards (WK4).

export type WQLError = { message: string; pos: number; suggestions: string[] };
export type WQLSuggestion = {
  kind: "field" | "operator" | "value" | "keyword" | "order";
  from: number;
  to: number;
  items: { value: string; label: string }[];
};
export type Share = { kind: "everyone" | "group" | "user"; id: string };
export type Subscription = {
  every: "hour" | "day" | "week";
  onlyChanges: boolean;
  nextAt: string;
  lastSentAt: string | null;
};
export type SavedFilter = {
  id: string;
  name: string;
  description: string;
  wql: string;
  shares: Share[];
  ownerId: string;
  ownerName: string;
  mine: boolean;
  /** view is a project's list as it was saved with the filter. */
  view?: FilterView | null;
  subscription: Subscription | null;
  version: number;
  updatedAt: string;
};
export type FilterView = { project: string; query: string };
export type BulkResult = {
  changed: string[];
  failed: { key: string; message: string }[];
};
export const gadgetLabels: Record<string, string> = {
  stats: "Statistics",
  results: "Filter Results",
  table: "Two-Dimensional Table",
  "created-resolved": "Created vs Resolved",
  burndown: "Sprint Burndown",
  assigned: "Assigned to Me",
  activity: "Activity Stream",
  sla: "Due Dates",
  health: "Asset Health",
  "sprint-health": "Sprint Health",
  "days-remaining": "Days Remaining in Sprint",
  "time-in-status": "Time in Status",
  "resolution-time": "Resolution Time",
  workload: "Workload",
  text: "Text",
  links: "Quick Links",
  plugin: "Plugin Gadget",
};
export const gadgetFieldLabels: Record<string, string> = {
  status: "Status",
  statusCategory: "Status Category",
  priority: "Priority",
  type: "Type",
  resolution: "Resolution",
  assignee: "Assignee",
  reporter: "Reporter",
  size: "Size",
  project: "Project",
  sprint: "Sprint",
  labels: "Labels",
};
export type GadgetLink = { label: string; url: string };
/** SprintHealth is how an active sprint stands, in its board's unit. */
export type SprintHealth = {
  id: string;
  name: string;
  goal: string;
  startsOn: string;
  endsOn: string;
  unit: string;
  total: number;
  completed: number;
  added: number;
  removed: number;
  committed: number;
  flagged: number;
  /** Counts today; below zero after the end. */
  daysLeft: number;
  daysTotal: number;
};
export type Gadget = {
  id: string;
  kind: string;
  title: string;
  filterId: string;
  wql: string;
  field: string;
  yField: string;
  chart: string;
  days: number;
  boardId: string;
  limit: number;
  /** A plugin gadget's plugin/gadget and project key. */
  plugin?: string;
  project?: string;
  /** The column of the dashboard's layout it stands in, from 0. */
  column: number;
  text?: string;
  links?: GadgetLink[];
};
export type Dashboard = {
  id: string;
  name: string;
  description: string;
  shares: Share[];
  gadgets: Gadget[];
  /** A key of layouts (dashboard.ts). */
  layout: string;
  ownerId: string;
  ownerName: string;
  mine: boolean;
  version: number;
  updatedAt: string;
};
export type GadgetData = {
  kind: string;
  total: number;
  categories: string[];
  bars: { label: string; values: number[] }[];
  series: ReportSeries[];
  items: IssueRow[];
  rows: string[];
  cells: number[][];
  sprints: SprintHealth[];
  activity: {
    key: string;
    summary: string;
    field: string;
    from: string;
    to: string;
    actorName: string;
    at: string;
  }[];
  assets: {
    id: string;
    key: string;
    name: string;
    kind: string;
    state: string;
    health: string;
    open: number;
  }[];
  report?: WorkReport;
  note: string;
  caveat?: string;
};

export const searchApi = {
  search: (
    wql: string,
    offset = 0,
    limit = 50,
    sort: { field: string; desc: boolean } | null = null,
    columns = "",
    group = "",
  ) =>
    api<IssuePage>("/work/search", "POST", {
      wql,
      offset,
      limit,
      sort: sort?.field ?? "",
      dir: sort?.field ? (sort.desc ? "desc" : "asc") : "",
      columns,
      group,
    }),
  /** children are the child issues of the issues named, by parent ID. */
  children: async (keys: string[], columns = "") => {
    const parts: string[][] = [];
    for (let i = 0; i < keys.length; i += 50) parts.push(keys.slice(i, i + 50));
    const pages = await Promise.all(
      parts.map((part) =>
        searchApi.search(
          `parent in (${part.map((k) => `"${k}"`).join(", ")}) ORDER BY key`,
          0,
          200,
          null,
          columns,
        ),
      ),
    );
    const by: Record<string, IssueRow[]> = {};
    for (const row of pages.flatMap((p) => p.items))
      (by[row.parentId] ??= []).push(row);
    return by;
  },
  suggest: (text: string, pos: number) =>
    api<WQLSuggestion>("/work/wql/suggest" + q({ q: text, pos: String(pos) })),
  bulk: (body: {
    keys?: string[];
    wql?: string;
    priority?: string;
    assigneeId?: string;
    addLabels?: string[];
    removeLabels?: string[];
    startDate?: string;
    dueDate?: string;
    storyPoints?: number;
    parentId?: string;
    componentIds?: string[];
    fixVersionIds?: string[];
    fields?: Record<string, unknown>;
    statusId?: string;
    resolution?: string;
    flagged?: boolean;
    watch?: "watch" | "unwatch";
    moveTo?: string;
    end?: "archive" | "trash";
  }) => api<BulkResult>("/work/bulk", "POST", body),
  filters: () => api<SavedFilter[]>("/work/filters"),
  saveFilter: (
    body: Pick<
      SavedFilter,
      "name" | "description" | "wql" | "shares" | "view"
    > & {
      version?: number;
    },
    id = "",
  ) =>
    id
      ? api<SavedFilter>(`/work/filters/${encodeURIComponent(id)}`, "PUT", body)
      : api<SavedFilter>("/work/filters", "POST", body),
  removeFilter: (id: string) =>
    api(`/work/filters/${encodeURIComponent(id)}`, "DELETE"),
  subscribe: (id: string, every: string, onlyChanges: boolean) =>
    api<SavedFilter>(
      `/work/filters/${encodeURIComponent(id)}/subscription`,
      "PUT",
      { every, onlyChanges },
    ),
  unsubscribe: (id: string) =>
    api(`/work/filters/${encodeURIComponent(id)}/subscription`, "DELETE"),
  dashboards: () => api<Dashboard[]>("/work/dashboards"),
  saveDashboard: (
    body: Pick<
      Dashboard,
      "name" | "description" | "shares" | "gadgets" | "layout"
    > & {
      version?: number;
    },
    id = "",
  ) =>
    id
      ? api<Dashboard>(
          `/work/dashboards/${encodeURIComponent(id)}`,
          "PUT",
          body,
        )
      : api<Dashboard>("/work/dashboards", "POST", body),
  removeDashboard: (id: string) =>
    api(`/work/dashboards/${encodeURIComponent(id)}`, "DELETE"),
  gadget: (dashboard: string, gadget: string) =>
    api<GadgetData>(
      `/work/dashboards/${encodeURIComponent(dashboard)}/gadgets/${encodeURIComponent(gadget)}`,
    ),
};

// The service desk (WK6): desks, request types, queues, SLAs, canned
// responses, organisations and customers.
export type Desk = {
  enabled: boolean;
  name: string;
  intro: string;
  allCustomers: boolean;
  knowledgeSpace: string;
  csat: boolean;
  customerQuotaMb: number;
  deskQuotaMb: number;
  requestsPerMinute: number;
  hideAgentNames: boolean;
  inCalendarFeed: boolean;
  /** The address email to customers comes from; empty is WeManageIt's. */
  mailFrom?: string;
  /** onCallSchedule assigns new portal requests to whoever is on call. */
  onCallSchedule?: string;
  /** Paged for new requests of pageTypes and, with pageOnBreach, when a
   * request misses an SLA. */
  escalationPolicy?: string;
  pageTypes?: string[];
  pageOnBreach?: boolean;
  /** The portal's accent tone and footer text. */
  accent?: "default" | "calm" | "warm" | "plain";
  footer?: string;
  logo?: boolean;
  /** A notice over the portal's pages, until a day when one is set. */
  announcement?: string;
  announcementLevel?: "info" | "warning";
  announcementUntil?: string;
  /** What customers read for statuses, by status ID. */
  statusNames?: Record<string, string>;
  /** AI answers customers' questions from the knowledge base. */
  answers?: boolean;
  /** Who is on call now (read only). */
  onCallNow?: string;
};
export const portalAccents: Record<NonNullable<Desk["accent"]>, string> = {
  default: "Default",
  calm: "Calm",
  warm: "Warm",
  plain: "Plain",
};
export type ShowWhen = { fieldId: string; equals: string };
export type RequestField = {
  fieldId: string;
  label: string;
  help: string;
  required: boolean;
  hidden: boolean;
  default?: unknown;
  showWhen?: ShowWhen | null;
  /** The assets an asset field offers. */
  assets?: Option[];
};
export type RequestType = {
  id: string;
  projectId: string;
  name: string;
  description: string;
  group: string;
  icon: string;
  typeId: string;
  fields: RequestField[];
  position: number;
  hidden: boolean;
  /** A plugin request form (plugin/form) the portal adds. */
  pluginForm?: string;
};
export type DeskAccess = {
  kind: "user" | "org";
  principalId: string;
  name: string;
};
export type Queue = {
  id: string;
  projectId: string;
  name: string;
  wql: string;
  columns: string[];
  position: number;
};
export type SLA = {
  id: string;
  projectId: string;
  name: string;
  metric: "first_response" | "resolution";
  match: { requestTypeIds: string[]; priorities: string[] };
  targetMinutes: number;
  warnPercent: number;
  calendarId: string;
  pauseStatusIds: string[];
  position: number;
};
export type SLAState = {
  slaId: string;
  name: string;
  metric: string;
  targetMinutes: number;
  elapsedMinutes: number;
  remainingMinutes: number;
  state: "running" | "paused" | "met" | "breached";
  breachedAt: string | null;
};
export type SLACalendar = {
  id: string;
  name: string;
  timeZone: string;
  hours: { day: number; start: string; end: string }[];
  holidays: string[];
};
export type SLAReport = {
  days: number;
  goals: {
    slaId: string;
    name: string;
    metric: string;
    total: number;
    met: number;
    breached: number;
    open: number;
    metPercent: number;
  }[];
  csat: { count: number; average: number };
};
export type Canned = {
  id: string;
  projectId: string;
  name: string;
  body: string;
  shared: boolean;
  mine: boolean;
};
export type Org = {
  id: string;
  name: string;
  members: { userId: string; name: string }[];
};
export type Customer = {
  id: string;
  name: string;
  email: string;
  masked: boolean;
  orgs: string[];
};
export type CustomerContext = {
  id: string;
  name: string;
  customer: boolean;
  email: string;
  masked: boolean;
  org: string;
  requests: { key: string; summary: string; status: string }[];
  /** Plugins that may tell this agent more about the customer. */
  plugins?: string[];
};
export type KBFeedback = {
  pageId: string;
  title: string;
  helpful: number;
  notHelpful: number;
};

/** minutes reads a number of minutes as hours and minutes. */
export function minutesText(n: number) {
  const sign = n < 0 ? "-" : "";
  const a = Math.abs(n);
  const h = Math.floor(a / 60);
  const m = a % 60;
  return sign + (h ? `${h}h ${m}m` : `${m}m`);
}

export const slaStateLabels: Record<SLAState["state"], string> = {
  running: "Running",
  paused: "Paused",
  met: "Met",
  breached: "Breached",
};

export const deskApi = {
  desk: (p: string) =>
    api<Desk>(`/work/projects/${encodeURIComponent(p)}/desk`),
  saveDesk: (p: string, d: Desk) =>
    api<Desk>(`/work/projects/${encodeURIComponent(p)}/desk`, "PUT", d),
  access: (p: string) =>
    api<DeskAccess[]>(`/work/projects/${encodeURIComponent(p)}/desk-access`),
  saveAccess: (p: string, list: DeskAccess[]) =>
    api<DeskAccess[]>(
      `/work/projects/${encodeURIComponent(p)}/desk-access`,
      "PUT",
      list,
    ),
  requestTypes: (p: string) =>
    api<RequestType[]>(`/work/projects/${encodeURIComponent(p)}/request-types`),
  saveRequestType: (p: string, t: Partial<RequestType>) =>
    t.id
      ? api<RequestType>(
          `/work/projects/${encodeURIComponent(p)}/request-types/${t.id}`,
          "PUT",
          t,
        )
      : api<RequestType>(
          `/work/projects/${encodeURIComponent(p)}/request-types`,
          "POST",
          t,
        ),
  removeRequestType: (p: string, id: string) =>
    api(
      `/work/projects/${encodeURIComponent(p)}/request-types/${id}`,
      "DELETE",
    ),
  queues: (p: string) =>
    api<Queue[]>(`/work/projects/${encodeURIComponent(p)}/queues`),
  saveQueue: (p: string, q: Partial<Queue>) =>
    q.id
      ? api<Queue>(
          `/work/projects/${encodeURIComponent(p)}/queues/${q.id}`,
          "PUT",
          q,
        )
      : api<Queue>(`/work/projects/${encodeURIComponent(p)}/queues`, "POST", q),
  removeQueue: (p: string, id: string) =>
    api(`/work/projects/${encodeURIComponent(p)}/queues/${id}`, "DELETE"),
  slas: (p: string) =>
    api<SLA[]>(`/work/projects/${encodeURIComponent(p)}/slas`),
  saveSLA: (p: string, s: Partial<SLA>) =>
    s.id
      ? api<SLA>(
          `/work/projects/${encodeURIComponent(p)}/slas/${s.id}`,
          "PUT",
          s,
        )
      : api<SLA>(`/work/projects/${encodeURIComponent(p)}/slas`, "POST", s),
  removeSLA: (p: string, id: string) =>
    api(`/work/projects/${encodeURIComponent(p)}/slas/${id}`, "DELETE"),
  slaStatus: (p: string, keys: string[]) =>
    api<Record<string, SLAState[]>>(
      `/work/projects/${encodeURIComponent(p)}/sla-status?issues=${encodeURIComponent(keys.join(","))}`,
    ),
  report: (p: string, days = 30) =>
    api<SLAReport>(
      `/work/projects/${encodeURIComponent(p)}/sla-report?days=${days}`,
    ),
  kbFeedback: (p: string) =>
    api<KBFeedback[]>(`/work/projects/${encodeURIComponent(p)}/kb-feedback`),
  issueSLA: (key: string) =>
    api<SLAState[]>(`/work/issues/${encodeURIComponent(key)}/sla`),
  customer: (key: string) =>
    api<CustomerContext>(`/work/issues/${encodeURIComponent(key)}/customer`),
  customerPlugin: (key: string, plugin: string) =>
    api<{ blocks: unknown[] }>(
      `/work/issues/${encodeURIComponent(key)}/customer/${encodeURIComponent(plugin)}`,
      "POST",
    ),
  article: (key: string) =>
    api<{ id: string; draft: boolean }>(
      `/work/issues/${encodeURIComponent(key)}/article`,
      "POST",
    ),
  portalFile: (id: string, portal: boolean) =>
    api<Attachment>(`/work/attachments/${id}/portal`, "PUT", { portal }),
  calendars: () => api<SLACalendar[]>("/work/sla-calendars"),
  saveCalendar: (c: Partial<SLACalendar>) =>
    c.id
      ? api<SLACalendar>(`/work/sla-calendars/${c.id}`, "PUT", c)
      : api<SLACalendar>("/work/sla-calendars", "POST", c),
  canned: (project = "") =>
    api<Canned[]>(
      "/work/canned" +
        (project ? "?project=" + encodeURIComponent(project) : ""),
    ),
  saveCanned: (c: Partial<Canned>) =>
    c.id
      ? api<Canned>(`/work/canned/${c.id}`, "PUT", c)
      : api<Canned>("/work/canned", "POST", c),
  removeCanned: (id: string) => api(`/work/canned/${id}`, "DELETE"),
  orgs: () => api<Org[]>("/work/orgs"),
  createOrg: (name: string) => api<Org>("/work/orgs", "POST", { name }),
  member: (org: string, user: string, add: boolean) =>
    api(`/work/orgs/${org}/members/${user}`, add ? "PUT" : "DELETE"),
  customers: (q = "") =>
    api<Customer[]>(
      "/work/customers" + (q ? "?q=" + encodeURIComponent(q) : ""),
    ),
  createCustomer: (c: {
    username: string;
    displayName: string;
    email: string;
    orgId: string;
    sendSetup: boolean;
  }) => api<{ id: string; setupSent: boolean }>("/work/customers", "POST", c),
  resendSetup: (id: string) => api(`/work/customers/${id}/setup`, "POST"),
};

// Planning (WK7): the timeline, teams and capacity, plans, goals and the
// calendar.
export type TimelineItem = {
  id: string;
  key: string;
  projectId: string;
  projectKey: string;
  summary: string;
  typeName: string;
  typeIcon: string;
  level: number;
  statusName: string;
  statusCategory: Status["category"];
  parentId: string;
  assigneeName: string;
  startDate: string;
  dueDate: string;
  children: number;
  childrenDone: number;
  points: number;
  estimateMinutes: number;
  progress: number;
  blockedBy: string[];
  late: boolean;
  canEdit: boolean;
  changed?: boolean;
};
export type TimelineRelease = {
  id: string;
  projectKey: string;
  name: string;
  date: string;
  released: boolean;
};
export type Timeline = {
  items: TimelineItem[];
  releases: TimelineRelease[];
  sprints: CalendarEntry[];
  note: string;
};
export type TeamMember = { userId: string; name: string; hoursPerWeek: number };
export type Team = {
  id: string;
  name: string;
  description: string;
  archived: boolean;
  members: TeamMember[];
};
export type Absence = {
  id: string;
  userId: string;
  userName: string;
  from: string;
  to: string;
  note: string;
  mine: boolean;
};
export type MemberCapacity = {
  userId: string;
  name: string;
  hoursPerWeek: number;
  workingDays: number;
  absentDays: number;
  capacityHours: number;
  assignedHours: number;
  assignedPoints: number;
  assignedIssues: number;
  overCapacity: boolean;
  unestimatedOpen: number;
};
export type TeamCapacity = {
  teamId: string;
  name: string;
  from: string;
  to: string;
  members: MemberCapacity[];
  capacityHours: number;
  assignedHours: number;
};
export type Plan = {
  id: string;
  name: string;
  description: string;
  ownerId: string;
  ownerName: string;
  projectIds: string[];
  teamIds: string[];
  shared: boolean;
  archived: boolean;
  canEdit: boolean;
  createdAt: string;
  updatedAt: string;
};
export type PlanInput = {
  name: string;
  description: string;
  projectIds: string[];
  teamIds: string[];
  shared: boolean;
  archived: boolean;
};
export type ScenarioChange = {
  issueId: string;
  startDate: string;
  dueDate: string;
};
export type Scenario = { id: string; name: string; changes: ScenarioChange[] };
export type Risk = {
  id: string;
  title: string;
  description: string;
  likelihood: number;
  impact: number;
  score: number;
  status: "open" | "mitigated" | "closed";
  issueKey: string;
  createdBy: string;
  updatedAt: string;
};
export type PlanView = {
  plan: Plan;
  scenarios: Scenario[];
  scenario: string;
  timeline: Timeline;
  rollup: {
    start: string;
    end: string;
    issues: number;
    done: number;
    points: number;
    estimateMinutes: number;
    unscheduled: number;
    late: number;
  };
  capacity: TeamCapacity[];
  risks: Risk[];
  projects: { id: string; key: string; name: string }[];
};
export type GoalStatus = "on_track" | "at_risk" | "off_track" | "done";
export const goalStatusLabels: Record<GoalStatus, string> = {
  on_track: "On Track",
  at_risk: "At Risk",
  off_track: "Off Track",
  done: "Done",
};
export type Goal = {
  id: string;
  name: string;
  description: string;
  ownerId: string;
  ownerName: string;
  targetDate: string;
  status: GoalStatus;
  archived: boolean;
  canEdit: boolean;
  progress: number;
  issues: {
    id: string;
    key: string;
    summary: string;
    statusName: string;
    statusCategory: Status["category"];
    progress: number;
  }[];
};
export type CalendarEntry = {
  kind: "due" | "start" | "sprint" | "release";
  id: string;
  title: string;
  key: string;
  projectKey: string;
  start: string;
  end: string;
  done: boolean;
};
export type WorkCalendar = {
  from: string;
  to: string;
  entries: CalendarEntry[];
  note: string;
};

const query = (q: Record<string, string | undefined>) => {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(q)) if (v) p.set(k, v);
  const s = p.toString();
  return s ? "?" + s : "";
};

// The API refuses fields it does not know: send only the input's fields.
const teamBody = (t: Partial<Team>) => ({
  name: t.name ?? "",
  description: t.description ?? "",
  archived: !!t.archived,
  members: (t.members ?? []).map((m) => ({
    userId: m.userId,
    name: m.name,
    hoursPerWeek: m.hoursPerWeek,
  })),
});
const riskBody = (r: Partial<Risk>) => ({
  title: r.title ?? "",
  description: r.description ?? "",
  likelihood: r.likelihood ?? 3,
  impact: r.impact ?? 3,
  status: r.status ?? "open",
  issueKey: r.issueKey ?? "",
});

export const planApi = {
  timeline: (q: {
    from: string;
    to: string;
    projects?: string;
    level?: string;
    order?: string;
  }) => api<Timeline>("/work/timeline" + query(q)),
  teams: (archived = false) =>
    api<Team[]>("/work/teams" + (archived ? "?archived=true" : "")),
  saveTeam: (t: Partial<Team>) =>
    t.id
      ? api<Team>(`/work/teams/${t.id}`, "PUT", teamBody(t))
      : api<Team>("/work/teams", "POST", teamBody(t)),
  capacity: (id: string, from: string, to: string) =>
    api<TeamCapacity>(`/work/teams/${id}/capacity` + query({ from, to })),
  absences: (from: string, to: string, user = "") =>
    api<Absence[]>("/work/absences" + query({ from, to, user })),
  addAbsence: (a: { userId: string; from: string; to: string; note: string }) =>
    api<Absence>("/work/absences", "POST", a),
  removeAbsence: (id: string) => api(`/work/absences/${id}`, "DELETE"),
  plans: (archived = false) =>
    api<Plan[]>("/work/plans" + (archived ? "?archived=true" : "")),
  plan: (id: string, scenario = "") =>
    api<PlanView>(`/work/plans/${id}` + query({ scenario })),
  savePlan: (id: string, p: PlanInput) =>
    id
      ? api<Plan>(`/work/plans/${id}`, "PUT", p)
      : api<Plan>("/work/plans", "POST", p),
  schedule: (plan: string, body: { name: string; start: string }) =>
    api<{ scenario: Scenario; placed: number; unplaced: string[] }>(
      `/work/plans/${plan}/schedule`,
      "POST",
      body,
    ),
  saveScenario: (plan: string, s: { id?: string; name: string }) =>
    s.id
      ? api<Scenario>(`/work/plans/${plan}/scenarios/${s.id}`, "PUT", {
          name: s.name,
        })
      : api<Scenario>(`/work/plans/${plan}/scenarios`, "POST", {
          name: s.name,
        }),
  /** moveInScenario sets one issue's dates in a scenario; empty dates
   * leave that side as the issue has it. */
  moveInScenario: (
    plan: string,
    scenario: string,
    key: string,
    startDate: string,
    dueDate: string,
  ) =>
    api<ScenarioChange>(
      `/work/plans/${plan}/scenarios/${scenario}/moves/${encodeURIComponent(key)}`,
      "PUT",
      { startDate, dueDate },
    ),
  archiveScenario: (plan: string, id: string) =>
    api(`/work/plans/${plan}/scenarios/${id}`, "DELETE"),
  applyScenario: (plan: string, id: string) =>
    api<{ applied: string[]; skipped: string[]; conflicted: string[] }>(
      `/work/plans/${plan}/scenarios/${id}/apply`,
      "POST",
      { confirm: true },
    ),
  saveRisk: (plan: string, r: Partial<Risk>) =>
    r.id
      ? api<Risk>(`/work/plans/${plan}/risks/${r.id}`, "PUT", riskBody(r))
      : api<Risk>(`/work/plans/${plan}/risks`, "POST", riskBody(r)),
  goals: (archived = false) =>
    api<Goal[]>("/work/goals" + (archived ? "?archived=true" : "")),
  saveGoal: (
    id: string,
    g: {
      name: string;
      description: string;
      targetDate: string;
      status: GoalStatus;
      archived: boolean;
      issueKeys: string[];
    },
  ) =>
    id
      ? api<Goal>(`/work/goals/${id}`, "PUT", g)
      : api<Goal>("/work/goals", "POST", g),
  calendar: (from: string, to: string, projects = "") =>
    api<WorkCalendar>("/work/calendar" + query({ from, to, projects })),
};

/** isoDate formats a date as YYYY-MM-DD in local time. */
/** dayLabel names a calendar day (YYYY-MM-DD) with the chosen fields; the
 * day is not a moment, so no time zone moves it. */
export function dayLabel(day: string, fields: Intl.DateTimeFormatOptions) {
  return formatFields(day + "T12:00:00Z", { ...fields, timeZone: "UTC" });
}

export function isoDate(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** addDays moves a YYYY-MM-DD date by n days. */
export function addDays(day: string, n: number): string {
  const [y, m, d] = day.split("-").map(Number);
  return isoDate(new Date(y, m - 1, d + n));
}

/** daysBetween counts the days from a to b (YYYY-MM-DD). */
export function daysBetween(a: string, b: string): number {
  const [y1, m1, d1] = a.split("-").map(Number);
  const [y2, m2, d2] = b.split("-").map(Number);
  return Math.round(
    (Date.UTC(y2, m2 - 1, d2) - Date.UTC(y1, m1 - 1, d1)) / 86400000,
  );
}

/** Imports from other trackers (docs/WORK.md, Imports). */
export type ImportSource =
  | "gitlab"
  | "jira"
  | "jira_csv"
  | "jira_json"
  | "jira_xml"
  | "trello"
  | "linear_csv"
  | "github_json";
export const importSourceLabels: Record<ImportSource, string> = {
  gitlab: "GitLab Issues",
  jira: "Jira Site",
  jira_csv: "Jira CSV Export",
  jira_json: "Jira JSON Export",
  jira_xml: "Jira XML Export",
  trello: "Trello Board (JSON)",
  linear_csv: "Linear CSV Export",
  github_json: "GitHub Issues (JSON)",
};
export type ImportCount = {
  ref: string;
  name: string;
  email?: string;
  count: number;
  mappedTo: string;
  suggested?: string;
  suggestedName?: string;
};
export type PluginPanelsSetting = {
  mode: "default" | "on" | "off";
  effective: boolean;
};
export type ImportMapping = {
  users: Record<string, string> | null;
  statuses: Record<string, string> | null;
  types: Record<string, string> | null;
  fields: Record<string, string> | null;
  milestones: "" | "version" | "sprint" | "label" | "ignore";
  boardId: string;
  keepNumbers: boolean;
  attachments: boolean;
  /** again makes second copies of what an earlier import made. */
  again?: boolean;
};
export type ImportReport = {
  issues: number;
  comments: number;
  attachments: number;
  links: number;
  milestones: number;
  users: ImportCount[] | null;
  statuses: ImportCount[] | null;
  types: ImportCount[] | null;
  fields: ImportCount[] | null;
  keepNumbers: boolean;
  sample:
    | {
        ref: string;
        summary: string;
        key: string;
        type: string;
        status: string;
      }[]
    | null;
  problems: string[] | null;
  /** existing counts what an earlier import made that is still in Work, in
   * the projects existingIn names. */
  existing?: number;
  existingIn?: string[] | null;
  created: number;
  skipped: number;
  copied: number;
};
export type ImportJob = {
  id: string;
  projectId: string;
  projectKey: string;
  source: ImportSource;
  name: string;
  state: "fetching" | "ready" | "running" | "done" | "failed" | "cancelled";
  total: number;
  done: number;
  message: string;
  mapping: ImportMapping;
  checked: boolean;
  report: ImportReport;
  createdByName: string;
  createdAt: string;
  updatedAt: string;
  finishedAt: string | null;
};
export type ConfigImport = {
  check: boolean;
  project?: string;
  workflows: string[];
  reused: string[];
  notes: string[];
};

export const importApi = {
  list: () => api<ImportJob[]>("/work/imports"),
  get: (id: string) =>
    api<ImportJob>(`/work/imports/${encodeURIComponent(id)}`),
  upload: (source: ImportSource, project: string, file: File) =>
    api<ImportJob>(
      "/work/imports/upload" +
        query({ source, project, name: file.name.slice(0, 300) }),
      "POST",
      file,
    ),
  jira: (body: {
    projectId: string;
    baseUrl: string;
    key: string;
    email: string;
    token: string;
    allowPrivate: boolean;
  }) => api<ImportJob>("/work/imports/jira", "POST", body),
  gitlab: (
    projectId: string,
    baseUrl: string,
    path: string,
    token: string,
    allowPrivate: boolean,
  ) =>
    api<ImportJob>("/work/imports/gitlab", "POST", {
      projectId,
      baseUrl,
      path,
      token,
      allowPrivate,
    }),
  pluginPanels: (project: string) =>
    api<PluginPanelsSetting>(
      `/work/projects/${encodeURIComponent(project)}/plugin-panels`,
    ),
  setPluginPanels: (project: string, mode: PluginPanelsSetting["mode"]) =>
    api<PluginPanelsSetting>(
      `/work/projects/${encodeURIComponent(project)}/plugin-panels`,
      "PUT",
      { mode },
    ),
  issuePanels: (issue: string) =>
    api<{ plugins: string[] }>(
      `/work/issues/${encodeURIComponent(issue)}/plugin-panels`,
    ),
  check: (id: string, m: ImportMapping) =>
    api<ImportJob>(`/work/imports/${encodeURIComponent(id)}/check`, "POST", {
      users: m.users ?? {},
      statuses: m.statuses ?? {},
      types: m.types ?? {},
      fields: m.fields ?? {},
      milestones: m.milestones || "version",
      boardId: m.boardId,
      keepNumbers: m.keepNumbers,
      attachments: m.attachments,
      again: m.again ?? false,
    }),
  run: (id: string) =>
    api<ImportJob>(`/work/imports/${encodeURIComponent(id)}/run`, "POST"),
  close: (id: string) =>
    api<ImportJob>(`/work/imports/${encodeURIComponent(id)}/close`, "POST"),
  importWorkflow: (file: File, check: boolean) =>
    api<ConfigImport>(
      "/work/workflows/import" + (check ? "?check=true" : ""),
      "POST",
      file,
    ),
  importProject: (file: File, key: string, name: string, check: boolean) =>
    api<ConfigImport>(
      "/work/projects/import" +
        query({ key, name, check: check ? "true" : "" }),
      "POST",
      file,
    ),
};

export type AIHelper =
  "summary" | "suggest" | "reply" | "explain" | "breakdown";
export type AIAnswer = {
  text: string;
  provider: string;
  model: string;
  locality: "local" | "cloud" | string;
  redacted: boolean;
};
export type AIHelperResult = AIAnswer & {
  helper: AIHelper;
  assigneeId: string;
  assigneeName: string;
  componentId: string;
  componentName: string;
  internalLeftOut: boolean;
};
export type AIDraft = AIAnswer & { summary: string; description: string };
export type Duplicate = {
  key: string;
  summary: string;
  statusName: string;
  score: number;
};

export type DuplicateKind = "source" | "title" | "text";
export type DuplicateIssue = Pick<
  IssueRow,
  | "id"
  | "key"
  | "projectId"
  | "summary"
  | "typeName"
  | "typeIcon"
  | "statusName"
  | "statusCategory"
  | "assigneeId"
  | "assigneeName"
  | "updatedAt"
> & { comments: number; files: number; children: number };
export type DuplicateGroup = {
  kind: DuplicateKind;
  source?: string;
  sourceUrl?: string;
  keepId: string;
  issues: DuplicateIssue[];
};
export type Duplicates = { groups: DuplicateGroup[]; truncated: boolean };

export const duplicateApi = {
  find: (project: string) =>
    api<Duplicates>("/work/duplicates" + query({ project })),
  clean: (input: {
    keepId: string;
    extraIds: string[];
    how: "trash" | "close";
    copy: boolean;
  }) =>
    api<{
      ids: string[];
      cleaned: string[];
      failed: { key: string; message: string }[];
    }>("/work/duplicates/clean", "POST", input),
  undo: (ids: string[]) =>
    api<{ restored: string[]; problems: string[] }>(
      "/work/duplicates/undo",
      "POST",
      { ids },
    ),
  not: (issueIds: string[], undo = false) =>
    api<void>("/work/duplicates/not", "POST", { issueIds, undo }),
};

export const aiApi = {
  helpers: (issue: string) =>
    api<{ helpers: AIHelper[] }>(
      `/work/issues/${encodeURIComponent(issue)}/ai`,
    ),
  run: (issue: string, helper: AIHelper) =>
    api<AIHelperResult>(
      `/work/issues/${encodeURIComponent(issue)}/ai`,
      "POST",
      {
        helper,
      },
    ),
  duplicates: (issue: string) =>
    api<Duplicate[]>(`/work/issues/${encodeURIComponent(issue)}/duplicates`),
  askAllowed: () => api<{ helpers: string[] }>("/work/ai/search"),
  ask: (text: string) =>
    api<AIHelperResult & { wql: string; problem: string }>(
      "/work/ai/search",
      "POST",
      { text },
    ),
  threadAllowed: (project: string) =>
    api<{ helpers: string[] }>("/work/ai/thread" + query({ project })),
  thread: (project: string, text: string) =>
    api<AIDraft>("/work/ai/thread", "POST", { project, text }),
};
