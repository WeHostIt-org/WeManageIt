// Execution filters are written as one search line of tokens, such as
// `state:failed kind:action.run person:kyle deploy`: words without a key
// search the runs' output. The line round-trips through the address, so
// a filtered view can be bookmarked, shared and restored with Back.

export const STATES = [
  "pending",
  "running",
  "succeeded",
  "failed",
  "cancelled",
] as const;

export type Filters = {
  states: string[];
  kind: string;
  person: string;
  tag: string;
  resource: string;
  /** "yes", "no" or "" for either. */
  resolved: string;
  /** after: and before:, as written: a date, a local time, "today", or an age such as 24h or 7d. */
  after: string;
  before: string;
  /** Words to find in output and labels. */
  text: string;
  /** The id of the workspace whose runs show, or "". The scope switch sets
   * it, not the line. */
  workspace: string;
};

export const none: Filters = {
  states: [],
  kind: "",
  person: "",
  tag: "",
  resource: "",
  resolved: "",
  after: "",
  before: "",
  text: "",
  workspace: "",
};

/** The keys a token may have, with what each one filters, for hints. */
export const KEYS: [string, string][] = [
  ["state", "pending, running, succeeded, failed or cancelled"],
  ["kind", "action.run, flow.run…"],
  ["person", "who started it"],
  ["tag", "worker tag"],
  ["resolved", "yes or no"],
  ["after", "a date, today, 24h or 7d"],
  ["before", "a date or time"],
  ["resource", "such as action:<id>"],
];

// Words, keeping quoted values together: person:"Jo Bloggs".
function words(text: string) {
  return text.match(/(?:[^\s"]+|"[^"]*")+/g) ?? [];
}
const unquote = (v: string) => v.replace(/^"|"$/g, "").replace(/"/g, "");
const quote = (v: string) => (/\s/.test(v) ? `"${v}"` : v);

/** Reads a search line into filters. Unknown keys are searched as text. */
export function parse(line: string): Filters {
  const f: Filters = { ...none, states: [] };
  const text: string[] = [];
  for (const word of words(line)) {
    const m = /^([a-z]+):(.*)$/i.exec(word);
    const key = m?.[1].toLowerCase();
    const value = m ? unquote(m[2]) : "";
    switch (m && value ? key : "") {
      case "state":
      case "is":
        for (const s of value.toLowerCase().split(",")) {
          const state = s === "waiting" || s === "queued" ? "pending" : s;
          if (
            (STATES as readonly string[]).includes(state) &&
            !f.states.includes(state)
          )
            f.states.push(state);
        }
        break;
      case "kind":
        f.kind = value;
        break;
      case "person":
      case "by":
      case "actor":
        f.person = value;
        break;
      case "tag":
        f.tag = value;
        break;
      case "resource":
        f.resource = value;
        break;
      case "resolved":
        f.resolved = /^(yes|true)$/i.test(value)
          ? "yes"
          : /^(no|false)$/i.test(value)
            ? "no"
            : "";
        break;
      case "after":
      case "from":
        f.after = value;
        break;
      case "before":
      case "to":
        f.before = value;
        break;
      default:
        text.push(unquote(word));
    }
  }
  f.text = text.join(" ");
  return f;
}

/** Writes filters back as a search line, keys first. */
export function format(f: Filters) {
  const out: string[] = [];
  if (f.states.length) out.push("state:" + f.states.join(","));
  if (f.kind) out.push("kind:" + quote(f.kind));
  if (f.person) out.push("person:" + quote(f.person));
  if (f.tag) out.push("tag:" + quote(f.tag));
  if (f.resource) out.push("resource:" + quote(f.resource));
  if (f.resolved) out.push("resolved:" + f.resolved);
  if (f.after) out.push("after:" + quote(f.after));
  if (f.before) out.push("before:" + quote(f.before));
  if (f.text) out.push(f.text);
  return out.join(" ");
}

export const empty = (f: Filters) => format(f) === "";

/** Reads after:/before: values: a date, a local time, "today",
 * "yesterday", or an age such as 30m, 24h or 7d. Undefined if unreadable. */
export function moment(value: string, now = new Date()): Date | undefined {
  if (!value) return undefined;
  const v = value.toLowerCase();
  if (v === "today" || v === "yesterday") {
    const d = new Date(now);
    d.setHours(0, 0, 0, 0);
    if (v === "yesterday") d.setDate(d.getDate() - 1);
    return d;
  }
  const age = /^(\d+)(m|h|d|w)$/.exec(v);
  if (age) {
    const unit = { m: 60e3, h: 3600e3, d: 86400e3, w: 604800e3 }[
      age[2] as "m" | "h" | "d" | "w"
    ];
    return new Date(now.getTime() - Number(age[1]) * unit);
  }
  // A bare date is local midnight, as people mean it.
  const d = new Date(/^\d{4}-\d{2}-\d{2}$/.test(v) ? v + "T00:00" : value);
  return Number.isNaN(d.getTime()) ? undefined : d;
}

/** Problems with a filter line, in words, such as an unreadable date. */
export function problems(f: Filters) {
  const out: string[] = [];
  if (f.after && !moment(f.after))
    out.push(`"after:${f.after}" is not a date, today, or an age like 24h.`);
  if (f.before && !moment(f.before))
    out.push(`"before:${f.before}" is not a date, today, or an age like 24h.`);
  return out;
}

// The filters as the history API and its groups both take them.
function params(f: Filters) {
  const q = new URLSearchParams();
  if (f.states.length) q.set("state", f.states.join(","));
  if (f.kind) q.set("kind", f.kind);
  if (f.person) q.set("actor", f.person);
  if (f.tag) q.set("tag", f.tag);
  if (f.resource) q.set("resource", f.resource);
  if (f.resolved) q.set("resolved", f.resolved === "yes" ? "true" : "false");
  const after = moment(f.after),
    before = moment(f.before);
  if (after) q.set("from", after.toISOString());
  if (before) q.set("to", before.toISOString());
  if (f.text) q.set("q", f.text);
  if (f.workspace) q.set("workspace", f.workspace);
  return q;
}

/** The history API's query for filters, from a cursor. */
export function query(f: Filters, cursor = 0) {
  const q = params(f);
  if (cursor) q.set("before", String(cursor));
  return "/jobs?" + q.toString();
}

/** The query for a page of runs grouped by job and target. */
export function groupsQuery(f: Filters, offset = 0) {
  const q = params(f);
  if (offset) q.set("offset", String(offset));
  const s = q.toString();
  return "/jobs/groups" + (s ? "?" + s : "");
}

/** The query for the runs of one group, over the time the group covers.
 * The group's name already matched the words, which would search the output
 * here. */
export function groupQuery(f: Filters, key: string, from: string, cursor = 0) {
  const q = params({ ...f, text: "" });
  q.set("group", key);
  q.set("from", from);
  if (cursor) q.set("before", String(cursor));
  return "/jobs?" + q.toString();
}

/** Quick filters: each one a part of the line that can be switched on and
 * off without disturbing the rest. */
export type Quick = {
  id: string;
  label: string;
  on: (f: Filters, me: string) => boolean;
  toggle: (f: Filters, me: string) => Filters;
};
const sameStates = (f: Filters, states: string[]) =>
  f.states.length === states.length &&
  states.every((s) => f.states.includes(s));
export const QUICK: Quick[] = [
  {
    id: "active",
    label: "Active",
    on: (f) => sameStates(f, ["pending", "running"]),
    toggle: (f) => ({
      ...f,
      states: sameStates(f, ["pending", "running"])
        ? []
        : ["running", "pending"],
      resolved: "",
    }),
  },
  {
    id: "waiting",
    label: "Waiting",
    on: (f) => sameStates(f, ["pending"]),
    toggle: (f) => ({
      ...f,
      states: sameStates(f, ["pending"]) ? [] : ["pending"],
      resolved: "",
    }),
  },
  {
    id: "failed",
    label: "Failed",
    on: (f) => sameStates(f, ["failed"]) && !f.resolved,
    toggle: (f) => ({
      ...f,
      states: sameStates(f, ["failed"]) && !f.resolved ? [] : ["failed"],
      resolved: "",
    }),
  },
  {
    id: "unresolved",
    label: "Unresolved",
    on: (f) => sameStates(f, ["failed"]) && f.resolved === "no",
    toggle: (f) =>
      sameStates(f, ["failed"]) && f.resolved === "no"
        ? { ...f, states: [], resolved: "" }
        : { ...f, states: ["failed"], resolved: "no" },
  },
  {
    id: "mine",
    label: "Mine",
    on: (f, me) => !!me && f.person === me,
    toggle: (f, me) => ({ ...f, person: f.person === me ? "" : me }),
  },
  {
    id: "today",
    label: "Today",
    on: (f) => f.after === "today" && !f.before,
    toggle: (f) =>
      f.after === "today" && !f.before
        ? { ...f, after: "" }
        : { ...f, after: "today", before: "" },
  },
];

/** Reads the filter line and open run from the address:
 * #Executions?q=state%3Afailed&run=<id>. */
export function fromLocation() {
  const hash = location.hash;
  const at = hash.indexOf("?");
  const params = new URLSearchParams(at < 0 ? "" : hash.slice(at + 1));
  return { line: params.get("q") ?? "", run: params.get("run") ?? "" };
}

/** The address for a filter line and open run, and the workspace shown. */
export function toLocation(line: string, run: string, workspace = "") {
  const params = new URLSearchParams();
  if (workspace) params.set("workspace", workspace);
  if (line) params.set("q", line);
  if (run) params.set("run", run);
  const rest = params.toString();
  return "#Executions" + (rest ? "?" + rest : "");
}

export type View = { name: string; line: string };
const VIEWS = "wmi.executions.views";

/** Saved views live in this browser only: a convenience, not shared. */
export function loadViews(): View[] {
  try {
    const raw = JSON.parse(localStorage.getItem(VIEWS) ?? "[]");
    return Array.isArray(raw)
      ? raw.filter(
          (v): v is View =>
            typeof v?.name === "string" && typeof v?.line === "string",
        )
      : [];
  } catch {
    return [];
  }
}
export function saveViews(views: View[]) {
  try {
    localStorage.setItem(VIEWS, JSON.stringify(views));
  } catch {
    /* Storage can be unavailable; views then last for this visit. */
  }
}
