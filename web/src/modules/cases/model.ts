// Security Cases (docs/CASES.md): the shapes Core answers with and the
// small pure helpers the page uses, kept here so they can be tested.
import type { Tone } from "../../components/workspace";
import type { Severity } from "../detections/model";

export type CaseStatus = "new" | "investigating" | "contained" | "closed";

export type Closure =
  "resolved" | "false_positive" | "benign" | "duplicate" | "other";

export type CasePerson = { id: string; name: string };

export type CaseItem = {
  id: number;
  kind:
    | "detection"
    | "alert"
    | "record"
    | "indicator"
    | "note"
    | "task"
    | "link"
    | "upload"
    | "response"
    | "incident"
    | "activity";
  source?: string;
  ref?: string;
  environmentId?: string;
  server?: string;
  title: string;
  body?: string;
  data: Record<string, string>;
  samples?: Record<string, string>[];
  observedAt?: string;
  done?: boolean;
  fileName?: string;
  fileSize?: number;
  fileType?: string;
  truncated?: boolean;
  createdAt: string;
  createdBy: string;
  state?: string;
};

export type Case = {
  id: string;
  number: number;
  title: string;
  summary: string;
  severity: Severity;
  status: CaseStatus;
  assigneeId: string;
  assigneeName: string;
  servers: { id: string; name: string }[];
  sharedWith: CasePerson[];
  tags: string[];
  mitre: string[];
  incident?: { id: string; number: number; title: string; state: string };
  incidentHidden?: boolean;
  mergedInto?: number;
  ruleId?: string;
  ruleName?: string;
  respondBy?: string;
  resolveBy?: string;
  respondedAt?: string;
  closedAt?: string;
  overdue: "" | "respond" | "resolve";
  closure: "" | Closure;
  lessons: string;
  createdAt: string;
  createdBy: string;
  updatedAt: string;
  updatedBy: string;
  version: number;
  evidence: number;
  tasks: number;
  openTasks: number;
  can: string[];
  items?: CaseItem[];
};

export type SLA = { respondHours: number; resolveHours: number };

export type CaseSettings = {
  responses: boolean;
  keepClosedDays: number;
  sla: Record<string, SLA>;
  version: number;
};

export type EvidenceRecord = {
  key: string;
  at: string;
  environmentId?: string;
  server?: string;
  title: string;
  fields: Record<string, string>;
};

export type EvidenceResult = { records: EvidenceRecord[]; more: boolean };

export const statuses: CaseStatus[] = [
  "new",
  "investigating",
  "contained",
  "closed",
];

const statusWords: Record<CaseStatus, string> = {
  new: "New",
  investigating: "Investigating",
  contained: "Contained",
  closed: "Closed",
};

export const statusLabel = (s: CaseStatus) => statusWords[s] ?? s;

const statusTones: Record<CaseStatus, Tone> = {
  new: "warn",
  investigating: "warn",
  contained: "good",
  closed: "unknown",
};

export const statusTone = (s: CaseStatus): Tone => statusTones[s] ?? "unknown";

export const closures: [Closure, string][] = [
  ["resolved", "Resolved"],
  ["false_positive", "False Positive"],
  ["benign", "Benign"],
  ["duplicate", "Duplicate"],
  ["other", "Other"],
];

export function closureLabel(c: string): string {
  return closures.find(([v]) => v === c)?.[1] ?? c;
}

const kindWords: Record<CaseItem["kind"], string> = {
  detection: "Detection Hit",
  alert: "Alert",
  record: "Record",
  indicator: "Indicator",
  note: "Note",
  task: "Task",
  link: "Link",
  upload: "File",
  response: "Response",
  incident: "Incident",
  activity: "Activity",
};

export const kindLabel = (k: CaseItem["kind"]) => kindWords[k] ?? k;

export const indicatorTypes: [string, string][] = [
  ["ip", "Address"],
  ["host", "Host Name"],
  ["user", "User"],
  ["server", "Server"],
];

/** caseRef is a Case's short reference, as people say it. */
export const caseRef = (n: number) => "CASE-" + n;

/** isOpen says a Case is not closed. */
export const isOpen = (c: Pick<Case, "status">) => c.status !== "closed";

/** targetText says which target a Case has missed, or "" when none. */
export function targetText(c: Pick<Case, "overdue" | "status">): string {
  if (c.status === "closed") return "";
  if (c.overdue === "respond") return "Response Overdue";
  if (c.overdue === "resolve") return "Resolution Overdue";
  return "";
}

/** caseMetrics counts a list of Cases for the strip above it. */
export function caseMetrics(list: Case[], me: string) {
  const open = list.filter(isOpen);
  return {
    open: open.length,
    overdue: open.filter((c) => c.overdue !== "").length,
    unassigned: open.filter((c) => !c.assigneeId).length,
    mine: open.filter((c) => c.assigneeId === me).length,
  };
}

export type CasesHash = {
  tab: "cases" | "settings";
  number?: number;
  from?: "detection" | "alert";
  id?: number;
  add?: boolean;
};

/** parseHash reads #Cases?case=12, ?tab=settings and the links other
 * pages use to open a Case from a hit or an alert
 * (?from=detection&id=5&add=1). */
export function parseHash(hash: string): CasesHash {
  const q = new URLSearchParams(hash.split("?")[1] ?? "");
  const out: CasesHash = {
    tab: q.get("tab") === "settings" ? "settings" : "cases",
  };
  const n = Number(q.get("case"));
  if (Number.isInteger(n) && n > 0) out.number = n;
  const from = q.get("from");
  const id = Number(q.get("id"));
  if ((from === "detection" || from === "alert") && id > 0) {
    out.from = from;
    out.id = id;
    out.add = q.get("add") === "1";
  }
  return out;
}

/** caseHash is the address of a Case, or of the list. */
export const caseHash = (n?: number) => "#Cases" + (n ? "?case=" + n : "");

/** itemFacts lists an entry's copied fields for display, in a stable
 * order, leaving out those shown elsewhere. */
export function itemFacts(data: Record<string, string>): [string, string][] {
  return Object.entries(data ?? {})
    .filter(([k, v]) => v !== "" && k !== "type" && k !== "value")
    .sort(([a], [b]) => a.localeCompare(b));
}

/** linkOK says a link may be added: https or an in-app page. */
export function linkOK(url: string): boolean {
  const u = url.trim();
  if (u.startsWith("#")) return u.length > 1;
  try {
    return new URL(u).protocol === "https:";
  } catch {
    return false;
  }
}

/** fileSize writes a byte count for people. */
export function fileSize(n: number): string {
  if (n < 1024) return n + " B";
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + " KB";
  return (n / 1024 / 1024).toFixed(1) + " MB";
}

export const maxUploadBytes = 10 << 20;

/** addresses lists the address indicators of a Case, for ban actions. */
export function addresses(c: Pick<Case, "items">): string[] {
  const out = new Set<string>();
  for (const it of c.items ?? [])
    if (it.kind === "indicator" && it.data?.type === "ip" && !it.truncated)
      out.add(it.data.value);
  return [...out];
}

/** incidentSeverity maps a Case's severity to an Incident's (1 is the
 * most severe, 4 the least). */
export function incidentSeverity(s: Severity): number {
  return s === "critical" ? 1 : s === "high" ? 2 : s === "medium" ? 3 : 4;
}

/** hoursText writes a target in hours as people say it. */
export function hoursText(h: number): string {
  if (!h) return "None";
  if (h % 24 === 0) return h / 24 + (h === 24 ? " day" : " days");
  return h + (h === 1 ? " hour" : " hours");
}
