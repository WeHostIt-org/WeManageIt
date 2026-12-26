// Secret Scanning (docs/SECRET-SCANNING.md): the types the API returns and
// the pure helpers the page uses, kept apart so they can be tested.
import type { Tone } from "../../components/workspace";

export type SecretStatus = "open" | "resolved" | "false_positive";

export type SecretKindCount = { kind: string; label: string; open: number };

export type SecretOverview = {
  enabled: boolean;
  maskAtIngest: boolean;
  inventory: boolean;
  available: boolean;
  open: number;
  new24h: number;
  resolved: number;
  falsePositives: number;
  byKind: SecretKindCount[];
  kinds: SecretKindCount[];
  scan: {
    lastRunAt?: string;
    lines: number;
    found: number;
    tookMs: number;
    note: string;
  };
  canTriage: boolean;
  canSettings: boolean;
};

export type SecretFinding = {
  id: number;
  environmentId?: string;
  server?: string;
  kind: string;
  kindLabel: string;
  origin: string;
  excerpt: string;
  firstAt: string;
  lastAt: string;
  count: number;
  status: SecretStatus;
  note: string;
  statusBy?: string;
  statusAt?: string;
  alerted: boolean;
  truncated: boolean;
};

export type SecretSettings = {
  enabled: boolean;
  maskAtIngest: boolean;
  inventory: boolean;
  alertsPerDay: number;
  version: number;
};

/** criticalKinds raise critical alerts: keys that open systems on their
 * own. The server decides; this only words the list. */
export const criticalKinds = [
  "private_key",
  "cloud_key",
  "git_token",
  "payment_key",
  "platform_token",
  "api_key",
  "inventory",
];

/** statusText says a finding's state in words, with a tone that only
 * repeats it. */
export function statusText(s: SecretStatus): { text: string; tone: Tone } {
  switch (s) {
    case "resolved":
      return { text: "Resolved", tone: "good" };
    case "false_positive":
      return { text: "False Positive", tone: "neutral" };
    default:
      return { text: "Open", tone: "bad" };
  }
}

/** kindTone marks the kinds that open systems on their own. */
export function kindTone(kind: string): Tone {
  return criticalKinds.includes(kind) ? "bad" : "warn";
}

/** scannerState says whether the scanner runs, and why not. */
export function scannerState(o: SecretOverview): { text: string; tone: Tone } {
  if (!o.available)
    return { text: "Not available: no Observe logs here", tone: "unknown" };
  if (!o.enabled && !o.inventory) return { text: "Off", tone: "neutral" };
  if (o.scan.note.startsWith("Reading logs failed"))
    return { text: "Failing", tone: "bad" };
  return { text: "On", tone: "good" };
}

/** settingsProblems lists what keeps the settings from saving. */
export function settingsProblems(s: SecretSettings): string[] {
  const p: string[] = [];
  if (
    !Number.isInteger(s.alertsPerDay) ||
    s.alertsPerDay < 0 ||
    s.alertsPerDay > 200
  )
    p.push("New findings raise 0 to 200 alerts a day.");
  return p;
}

/** settingsChanges says what saving changes, for the confirmation. */
export function settingsChanges(
  a: SecretSettings,
  b: SecretSettings,
): string[] {
  const out: string[] = [];
  if (a.enabled !== b.enabled)
    out.push(
      b.enabled
        ? "The scanner starts reading Observe's logs every minute"
        : "The scanner stops; findings already recorded stay",
    );
  if (a.inventory !== b.inventory)
    out.push(
      b.inventory
        ? "The scan also looks for the secrets of the inventory"
        : "The scan no longer looks for the secrets of the inventory",
    );
  if (a.maskAtIngest !== b.maskAtIngest)
    out.push(
      b.maskAtIngest
        ? "Secrets in every log line Core stores from now on are masked; lines already stored are not changed"
        : "Log lines are stored as they arrive again",
    );
  if (a.alertsPerDay !== b.alertsPerDay)
    out.push(`New findings raise at most ${b.alertsPerDay} alerts a day`);
  return out;
}

/** statusFilters are the lists the page offers. */
export const statusFilters: { value: SecretStatus | "all"; label: string }[] = [
  { value: "open", label: "Open" },
  { value: "resolved", label: "Resolved" },
  { value: "false_positive", label: "False Positives" },
  { value: "all", label: "All" },
];
