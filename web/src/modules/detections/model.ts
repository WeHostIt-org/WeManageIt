// Detections (docs/DETECTIONS.md): the types the API returns and the pure
// helpers the page uses, kept apart so they can be tested.
import { formatTime } from "../../lib/datetime";
import type { Tone } from "../../components/workspace";

export type Severity = "informational" | "low" | "medium" | "high" | "critical";
export type Kind = "match" | "threshold" | "new_value";
export type RuleStatus = "draft" | "enabled" | "disabled";
export type RuleState = RuleStatus | "tuned";
export type Source = "events" | "flows" | "audit" | "logs" | "fim";

export const severities: Severity[] = [
  "critical",
  "high",
  "medium",
  "low",
  "informational",
];
export const sources: Source[] = ["events", "flows", "audit", "logs", "fim"];
export const kinds: Kind[] = ["match", "threshold", "new_value"];

export type Threshold = { where: string; min: number; distinct?: string };

export type Definition = {
  source: Source;
  where: string;
  kind: Kind;
  groupBy: string[];
  windowMinutes: number;
  thresholds: Threshold[];
  newFields: string[];
  baselineDays: number;
};

export type CaseMode = "none" | "open" | "append";

export const caseModes: [CaseMode, string][] = [
  ["none", "No Case"],
  ["open", "Open a Case per Hit"],
  ["append", "Add to the Open Case"],
];

export type RuleInput = {
  name: string;
  description: string;
  severity: Severity;
  status: RuleStatus;
  tags: string[];
  references: string[];
  definition: Definition;
  alert: boolean;
  /** case opens a security Case per hit, or adds hits to the rule's open
   * Case for the Server (docs/CASES.md). */
  case?: CaseMode;
  origin?: "native" | "sigma" | "starter";
  sigmaId?: string;
  author?: string;
  license?: string;
  originText?: string;
  version?: number;
};

export type Rule = RuleInput & {
  id: string;
  state: RuleState;
  mitre: string[];
  createdAt: string;
  createdBy: string;
  updatedAt: string;
  updatedBy: string;
  lastRunAt?: string;
  lastTookMs: number;
  lastError: string;
  lastHitAt?: string;
  hits24h: number;
  hits7d: number;
  falsePositives: number;
  suppressions: number;
  available: boolean;
};

export type Detection = {
  id: number;
  ruleId: string;
  ruleName: string;
  ruleVersion: number;
  source: Source;
  severity: Severity;
  mitre: string[];
  environmentId?: string;
  server?: string;
  group: Record<string, string>;
  firstAt: string;
  lastAt: string;
  detectedAt: string;
  count: number;
  open: boolean;
  truncated: boolean;
  falsePositive: boolean;
  falsePositiveNote?: string;
  falsePositiveBy?: string;
  falsePositiveAt?: string;
  samples?: Record<string, string>[];
};

export type SourceAvailability = {
  name: Source;
  available: boolean;
  records: number;
  note?: string;
};

export type Overview = {
  rules: {
    enabled: number;
    tuned: number;
    draft: number;
    disabled: number;
    failing: number;
  };
  hits24h: number;
  open: number;
  falsePositives7d: number;
  bySeverity: { severity: Severity; hits: number }[];
  hourly: { at: string; hits: number }[];
  topRules: { id: string; name: string; severity: Severity; hits: number }[];
  recent: Detection[];
  engine: {
    lastRunAt?: string;
    tookMs: number;
    rules: number;
    sources: SourceAvailability[];
    enabled: boolean;
    intervalSeconds: number;
  };
  generatedAt: string;
  canManage: boolean;
  canAudit: boolean;
};

export type Suppression = {
  id: string;
  ruleId: string;
  condition: string;
  reason: string;
  expiresAt: string;
  endedAt?: string;
  endedBy?: string;
  hits: number;
  createdAt: string;
  createdBy: string;
  active: boolean;
};

export type RuleVersion = {
  version: number;
  rule: RuleInput;
  savedAt: string;
  savedBy: string;
};

export type Field = {
  name: string;
  type: "text" | "number" | "address";
  label: string;
};
export type SourceFields = {
  source: Source;
  available: boolean;
  fields: Field[];
};

export type TestHit = {
  environmentId?: string;
  server?: string;
  group: Record<string, string>;
  first: string;
  last: string;
  count: number;
  samples: Record<string, string>[];
};

export type TestResult = {
  from: string;
  to: string;
  scanned: number;
  matched: number;
  hits: TestHit[];
  totalHits: number;
  truncated: boolean;
  suppressed: number;
  tookMs: number;
  note?: string;
};

export type SigmaResult = { rule: RuleInput; warnings: string[] };

export type Settings = {
  enabled: boolean;
  intervalSeconds: number;
  maxHitsPerRun: number;
  version: number;
};

/** Retention is how long Security analytics keeps each kind of data, in
 * days (docs/DETECTIONS.md#retention). 0 for the first three follows the
 * firewall's event store. */
export type Retention = {
  detectionDays: number;
  fileChangeDays: number;
  secretFindingDays: number;
  assessmentHistoryDays: number;
  reportDays: number;
  version: number;
};

/** RetentionView is the retention with what it follows, read only. */
export type RetentionView = Retention & {
  eventDays: number;
  fullAddressDays: number;
  caseKeepClosedDays: number;
};

export type RetentionKey = Exclude<keyof Retention, "version">;

/** retentionKinds are the kinds the Retention tab lists, with their bounds;
 * follows says 0 means "as long as security events". */
export const retentionKinds: {
  key: RetentionKey;
  label: string;
  min: number;
  max: number;
  follows: boolean;
}[] = [
  {
    key: "detectionDays",
    label: "Closed Detection Hits",
    min: 7,
    max: 730,
    follows: true,
  },
  {
    key: "fileChangeDays",
    label: "File Changes",
    min: 7,
    max: 730,
    follows: true,
  },
  {
    key: "secretFindingDays",
    label: "Closed Secret Findings",
    min: 7,
    max: 730,
    follows: true,
  },
  {
    key: "assessmentHistoryDays",
    label: "Daily Assessment Scores",
    min: 30,
    max: 1095,
    follows: false,
  },
  {
    key: "reportDays",
    label: "Sent Security Reports",
    min: 30,
    max: 1095,
    follows: false,
  },
];

/** retentionProblems lists what is out of bounds, as the server checks it. */
export function retentionProblems(r: Retention): string[] {
  const out: string[] = [];
  for (const k of retentionKinds) {
    const v = r[k.key];
    if (!Number.isInteger(v)) {
      out.push(`${k.label}: a whole number of days`);
      continue;
    }
    if (k.follows && v === 0) continue;
    if (v < k.min || v > k.max)
      out.push(
        `${k.label}: ${k.min.toLocaleString("en")} to ${k.max.toLocaleString("en")} days` +
          (k.follows ? ", or as long as security events" : ""),
      );
  }
  return out;
}

/** retentionText words a kind's period. */
export function retentionText(
  days: number,
  follows: boolean,
  eventDays: number,
): string {
  if (follows && days === 0)
    return `As long as security events (${eventDays.toLocaleString("en")} days)`;
  return `${days.toLocaleString("en")} days`;
}

/** severityLabel is a severity in Title Case. */
export function severityLabel(s: Severity): string {
  return s === "informational"
    ? "Informational"
    : s[0].toUpperCase() + s.slice(1);
}

/** severityTone gives a severity a tone; the label always goes with it, so
 * colour never carries it alone. */
export function severityTone(s: Severity): Tone {
  if (s === "critical" || s === "high") return "bad";
  if (s === "medium") return "warn";
  return "neutral";
}

/** stateText says what a rule's state means. */
export function stateText(r: Pick<Rule, "state" | "lastError" | "available">): {
  text: string;
  tone: Tone;
} {
  if (r.state !== "draft" && r.state !== "disabled" && !r.available)
    return { text: "Waiting for Its Source", tone: "warn" };
  if ((r.state === "enabled" || r.state === "tuned") && r.lastError)
    return { text: "Failing", tone: "bad" };
  switch (r.state) {
    case "enabled":
      return { text: "Enabled", tone: "good" };
    case "tuned":
      return { text: "Enabled, Tuned", tone: "good" };
    case "draft":
      return { text: "Draft", tone: "neutral" };
    default:
      return { text: "Disabled", tone: "unknown" };
  }
}

export function sourceLabel(s: Source): string {
  return (
    {
      events: "Security events",
      flows: "Traffic",
      audit: "Audit trail",
      logs: "Logs",
      fim: "File integrity",
    } as const
  )[s];
}

export function kindLabel(k: Kind): string {
  return (
    { match: "Match", threshold: "Threshold", new_value: "New value" } as const
  )[k];
}

/** kindHelp explains a rule kind in one sentence. */
export function kindHelp(k: Kind): string {
  switch (k) {
    case "threshold":
      return "A hit when the counts below are reached within the window, per Server and group.";
    case "new_value":
      return "A hit when a Server shows a combination of the chosen fields not seen in the baseline.";
    default:
      return "A hit for every matching record, gathered per Server and group while it keeps matching.";
  }
}

/** groupText writes a hit's group as "field value, field value". */
export function groupText(g: Record<string, string>): string {
  const parts = Object.keys(g)
    .sort()
    .map((k) => `${k} ${g[k]}`);
  return parts.join(", ");
}

/** hourBars turns hourly hits into a bar chart's categories and values. */
export function hourBars(points: Overview["hourly"]) {
  return {
    categories: points.map((p) =>
      formatTime(p.at, { hour: "2-digit", minute: "2-digit" }),
    ),
    hits: points.map((p) => p.hits),
  };
}

/** splitList reads a comma or newline separated list, trimmed, without
 * empty or repeated entries. */
export function splitList(s: string): string[] {
  const out: string[] = [];
  for (const part of s.split(/[,\n]/)) {
    const v = part.trim();
    if (v && !out.includes(v)) out.push(v);
  }
  return out;
}

/** emptyDefinition is a new rule's definition. */
export function emptyDefinition(source: Source = "events"): Definition {
  return {
    source,
    where: "",
    kind: "match",
    groupBy: [],
    windowMinutes: 15,
    thresholds: [{ where: "", min: 10 }],
    newFields: [],
    baselineDays: 30,
  };
}

/** emptyRule is a new rule. */
export function emptyRule(): RuleInput {
  return {
    name: "",
    description: "",
    severity: "medium",
    status: "draft",
    tags: [],
    references: [],
    definition: emptyDefinition(),
    alert: true,
    case: "none",
  };
}

/** cleanDefinition keeps only what the rule's kind uses, so the saved
 * definition says what runs. */
export function cleanDefinition(d: Definition): Definition {
  return {
    ...d,
    where: d.where.trim(),
    thresholds:
      d.kind === "threshold"
        ? d.thresholds.map((t) => ({
            where: t.where.trim(),
            min: t.min,
            ...(t.distinct ? { distinct: t.distinct } : {}),
          }))
        : [],
    newFields: d.kind === "new_value" ? d.newFields : [],
  };
}

/** ruleProblems lists what keeps a rule from saving, in the editor's words;
 * the server checks the condition itself. */
export function ruleProblems(r: RuleInput): string[] {
  const p: string[] = [];
  const d = r.definition;
  if (!r.name.trim()) p.push("Give the rule a name.");
  if (r.name.length > 200) p.push("A name is at most 200 characters.");
  if (d.windowMinutes < 1 || d.windowMinutes > 1440)
    p.push("The window is 1 to 1,440 minutes.");
  if (d.groupBy.length > 4) p.push("Group by at most 4 fields.");
  if (d.kind === "threshold") {
    if (!d.thresholds.length || d.thresholds.length > 4)
      p.push("A threshold rule has 1 to 4 counts.");
    if (d.thresholds.some((t) => !(t.min >= 1 && t.min <= 1_000_000)))
      p.push("Each count is at least 1 and at most 1,000,000.");
  }
  if (d.kind === "new_value") {
    if (!d.newFields.length || d.newFields.length > 3)
      p.push("Choose 1 to 3 fields whose new values count.");
    if (d.baselineDays < 1 || d.baselineDays > 90)
      p.push("The baseline is 1 to 90 days.");
  }
  return p;
}

/** mitreURL links an ATT&CK technique such as T1110 or T1548.003. */
export function mitreURL(t: string): string {
  const [base, sub] = t.toUpperCase().split(".");
  return `https://attack.mitre.org/techniques/${base}/${sub ? sub + "/" : ""}`;
}

/** suppressionHours are the lengths a suppression can be given. */
export const suppressionHours: { hours: number; label: string }[] = [
  { hours: 1, label: "1 hour" },
  { hours: 24, label: "1 day" },
  { hours: 168, label: "7 days" },
  { hours: 720, label: "30 days" },
  { hours: 2160, label: "90 days" },
];

/** suggestSuppression proposes a suppression condition from a hit's group,
 * quoting values the way the language reads them. */
export function suggestSuppression(g: Record<string, string>): string {
  return Object.keys(g)
    .sort()
    .filter((k) => g[k] !== "")
    .map((k) => `${k} = ${quote(g[k])}`)
    .join(" and ");
}

function quote(v: string): string {
  if (/^-?\d+(\.\d+)?$/.test(v)) return v;
  if (/^[0-9a-fA-F:.]+(\/\d+)?$/.test(v) && /[.:]/.test(v)) return v;
  return '"' + v.replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';
}

export type CoverageRule = {
  id: string;
  name: string;
  state: RuleState;
  tag: string;
  hits30d: number;
};
export type CoverageStatus = "covered" | "drafted" | "gap";
export type CoverageTechnique = {
  id: string;
  name: string;
  status: CoverageStatus;
  enabled: number;
  rules: CoverageRule[];
  hits30d: number;
};
export type CoverageTactic = {
  id: string;
  name: string;
  techniques: CoverageTechnique[];
  covered: number;
};
export type Coverage = {
  tactics: CoverageTactic[];
  other: CoverageTechnique[];
  totals: {
    techniques: number;
    covered: number;
    drafted: number;
    gaps: number;
    withHits: number;
  };
};

/** coverageText says a technique's coverage in words, so it never rests on
 * colour alone. */
export function coverageText(t: CoverageTechnique): {
  text: string;
  tone: Tone;
} {
  switch (t.status) {
    case "covered":
      return {
        text:
          t.enabled === 1
            ? "Covered by 1 rule"
            : `Covered by ${t.enabled} rules`,
        tone: "good",
      };
    case "drafted":
      return { text: "Rules not enabled", tone: "warn" };
    default:
      return { text: "Gap", tone: "bad" };
  }
}

/** coverageFilter keeps the techniques a view asks for. */
export function coverageFilter(
  c: Coverage,
  show: "all" | "gaps" | "covered" | "hits",
): CoverageTactic[] {
  return c.tactics
    .map((ta) => ({
      ...ta,
      techniques: ta.techniques.filter((t) =>
        show === "all"
          ? true
          : show === "gaps"
            ? t.status !== "covered"
            : show === "covered"
              ? t.status === "covered"
              : t.hits30d > 0,
      ),
    }))
    .filter((ta) => ta.techniques.length > 0);
}

/** coveragePercent is the share of the catalogue's techniques covered. */
export function coveragePercent(c: Coverage): number {
  return c.totals.techniques
    ? Math.round((c.totals.covered / c.totals.techniques) * 100)
    : 0;
}
