// Hunt (docs/HUNTING.md): the types the API returns and the pure helpers
// the page uses, kept apart so they can be tested.
import type { RuleInput, Source, SourceFields } from "../detections/model";
import { emptyDefinition, emptyRule } from "../detections/model";

export type HuntRun = {
  source: Source;
  where: string;
  hours: number;
  server: string;
  limit?: number;
  facets: string[];
  compare: boolean;
};

export type EvidenceRecord = {
  key: string;
  at: string;
  environmentId?: string;
  server?: string;
  title: string;
  fields: Record<string, string>;
};

export type HuntBucket = { at: string; count: number; previous: number };
export type FacetValue = { value: string; count: number };
export type HuntFacet = {
  field: string;
  type: string;
  values: FacetValue[];
  others: number;
};

export type HuntResult = {
  from: string;
  to: string;
  scanned: number;
  matched: number;
  more: boolean;
  records: EvidenceRecord[];
  buckets: HuntBucket[];
  compared: boolean;
  previousMatched: number;
  previousMore: boolean;
  facets: HuntFacet[];
  tookMs: number;
  note?: string;
};

export type HuntQueryInput = {
  name: string;
  description: string;
  source: Source;
  where: string;
  hours: number;
  server: string;
  facets: string[];
  shared: boolean;
  version?: number;
};

export type HuntQuery = HuntQueryInput & {
  id: string;
  owner: string;
  mine: boolean;
  canEdit: boolean;
  createdAt: string;
  updatedAt: string;
  lastRunAt?: string;
};

/** hourChoices are the periods a hunt looks back over. */
export const hourChoices: { hours: number; label: string }[] = [
  { hours: 1, label: "Last hour" },
  { hours: 6, label: "Last 6 hours" },
  { hours: 24, label: "Last 24 hours" },
  { hours: 72, label: "Last 3 days" },
  { hours: 168, label: "Last 7 days" },
];

/** emptyHunt is a new hunt over a source. */
export function emptyHunt(source: Source = "events"): HuntRun {
  return {
    source,
    where: "",
    hours: 24,
    server: "",
    facets: [],
    compare: false,
  };
}

/** quote writes a value as a string in the condition language. */
export function quote(v: string): string {
  return '"' + v.replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';
}

/** andWhere narrows a condition with one more test. */
export function andWhere(where: string, test: string): string {
  const w = where.trim();
  if (!w) return test;
  return /\s(or)\s/i.test(w) ? `(${w}) and ${test}` : `${w} and ${test}`;
}

/** Kinds of value a pivot follows from one source to another. */
export type PivotKind = "address" | "user" | "server" | "process";

/** pivotFields says which field holds each kind of value in each source. */
export const pivotFields: Record<
  PivotKind,
  Partial<Record<Source, string[]>>
> = {
  address: {
    events: ["srcIp", "dstIp"],
    flows: ["remote"],
    audit: ["address"],
    logs: ["bodyIp"],
  },
  user: { audit: ["actor"] },
  server: {
    events: ["server"],
    flows: ["server"],
    logs: ["server"],
    fim: ["server"],
  },
  process: { flows: ["process", "container"] },
};

export type Pivot = {
  kind: PivotKind;
  field: string;
  value: string;
  /** Hunts of the same value in other sources (the first field there). */
  elsewhere: { source: Source; where: string }[];
};

/** pivotsOf lists the values of a record a hunt can follow: addresses,
 * people, Servers, processes and containers. A truncated address (a
 * network, after the full-address period) is followed as written. */
export function pivotsOf(
  source: Source,
  fields: Record<string, string>,
  canAudit: boolean,
): Pivot[] {
  const out: Pivot[] = [];
  for (const kind of Object.keys(pivotFields) as PivotKind[]) {
    for (const field of pivotFields[kind][source] ?? []) {
      const value = fields[field];
      if (!value) continue;
      const elsewhere: Pivot["elsewhere"] = [];
      for (const [other, names] of Object.entries(pivotFields[kind]) as [
        Source,
        string[],
      ][]) {
        if (other === source || (other === "audit" && !canAudit)) continue;
        elsewhere.push({
          source: other,
          where: `${names[0]} = ${quote(value)}`,
        });
      }
      out.push({ kind, field, value, elsewhere });
    }
  }
  return out;
}

/** huntProblems lists what keeps a hunt from running, in the page's words;
 * the server checks the condition itself. */
export function huntProblems(h: HuntRun, fields: SourceFields[]): string[] {
  const p: string[] = [];
  if (!(h.hours >= 1 && h.hours <= 168)) p.push("Hunt over 1 to 168 hours.");
  if (h.facets.length > 3) p.push("Count at most 3 fields.");
  if (h.where.length > 4096) p.push("A condition is at most 4 KiB.");
  const src = fields.find((f) => f.source === h.source);
  if (src && !src.available)
    p.push("This source is not kept on this installation.");
  return p;
}

/** comparison says how the period went against the one before. */
export function comparison(r: HuntResult): string {
  if (!r.compared) return "";
  const a = r.matched,
    b = r.previousMatched;
  const more =
    r.more || r.previousMore ? " (counts are of the records read)" : "";
  if (a === b) return `The same as the period before: ${a}${more}.`;
  if (b === 0) return `${a} matches; none the period before${more}.`;
  const pct = Math.round(((a - b) / b) * 100);
  return `${a} matches against ${b} the period before, ${pct > 0 ? "up" : "down"} ${Math.abs(pct)}%${more}.`;
}

/** queryToRule makes a draft rule from a hunt, for the Detections editor:
 * a match rule over the same source and condition, grouped by the first
 * counted field. */
export function queryToRule(h: HuntRun, name: string): RuleInput {
  const r = emptyRule();
  const d = emptyDefinition(h.source);
  d.where = h.where.trim();
  d.groupBy = h.facets.filter((f) => f !== "server").slice(0, 1);
  return {
    ...r,
    name: name.trim() || "Hunt: " + (h.where.trim().slice(0, 80) || h.source),
    description: "Made from a hunt.",
    status: "draft",
    definition: d,
  };
}

/** draftKey is where a hunt leaves a draft rule for Detections to open. */
export const draftKey = "wmi.detections.draft";

/** bucketLabel names a slice of the timeline for screen readers. */
export function bucketLabel(b: HuntBucket, compared: boolean): string {
  const at = new Date(b.at);
  const when = isNaN(at.getTime())
    ? b.at
    : at.toISOString().slice(0, 16).replace("T", " ");
  return compared
    ? `${when}: ${b.count} (before: ${b.previous})`
    : `${when}: ${b.count}`;
}

/** columns picks the fields a result table shows: the ones most records
 * have, up to max, with the time and Server first. */
export function columns(records: EvidenceRecord[], max = 6): string[] {
  const n = new Map<string, number>();
  for (const r of records)
    for (const k of Object.keys(r.fields))
      if (k !== "at" && k !== "server" && k !== "environment")
        n.set(k, (n.get(k) ?? 0) + 1);
  return [...n.entries()]
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .slice(0, max)
    .map(([k]) => k);
}

/** queryInput is a saved query's input from a hunt. */
export function queryInput(
  h: HuntRun,
  name: string,
  description: string,
  shared: boolean,
  version?: number,
): HuntQueryInput {
  return {
    name: name.trim(),
    description: description.trim(),
    source: h.source,
    where: h.where.trim(),
    hours: h.hours,
    server: h.server,
    facets: h.facets,
    shared,
    ...(version !== undefined ? { version } : {}),
  };
}
