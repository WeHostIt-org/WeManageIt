// What the Security overview says about each part of the instance's
// security, worked out from the answers the pages themselves read. A part
// is only good when its page says so: one that is off is "unknown", never
// good.
import type { Page } from "../../lib/workspaces";
import type { Tone } from "../../components/workspace";
import { plural } from "../../components/ScoreBasis";

export type Reading = { tone: Tone; text: string };
export type Part = {
  page: Page;
  title: string;
  path: string;
  // Read by administrators only.
  admin?: boolean;
  // What the link opens, when not the page itself.
  query?: string;
  read: (answer: never) => Reading;
};

const count = (open: Record<string, number> | null | undefined, k: string) =>
  open?.[k] ?? 0;
/** severities words what is open by severity, and how bad that is. */
function severities(
  open: Record<string, number> | null | undefined,
  none: string,
): Reading {
  const critical = count(open, "critical"),
    high = count(open, "high"),
    all = Object.values(open ?? {}).reduce((n, x) => n + x, 0);
  if (!all) return { tone: "good", text: none };
  return {
    tone: critical ? "bad" : high ? "warn" : "neutral",
    text: `${plural(all, "open finding")}: ${critical} critical, ${high} high`,
  };
}

const part = <T>(p: Omit<Part, "read"> & { read: (a: T) => Reading }): Part =>
  p as unknown as Part;

export const parts: Part[] = [
  part<{ findings: string[] | null }>({
    page: "Identity & access",
    title: "Sign-In and People",
    path: "/authentication/security-summary",
    query: "tab=policy",
    admin: true,
    read: ({ findings }) =>
      findings?.length
        ? {
            tone: "warn",
            text:
              findings[0] +
              (findings.length > 1 ? `, and ${findings.length - 1} more` : ""),
          }
        : { tone: "good", text: "Nothing needs attention" },
  }),
  part<{
    open: Record<string, number> | null;
    exploited: number;
    overdue: number;
    artifacts: unknown[] | null;
  }>({
    page: "Vulnerabilities",
    title: "Vulnerabilities",
    path: "/vulnerabilities",
    read: (v) => {
      if (!v.artifacts?.length)
        return { tone: "unknown", text: "Nothing has been scanned yet" };
      const r = severities(v.open, "No open findings");
      if (v.exploited)
        return {
          tone: "bad",
          text: `${r.text}, ${v.exploited} known to be exploited`,
        };
      return v.overdue
        ? {
            tone: r.tone === "bad" ? "bad" : "warn",
            text: `${r.text}, ${v.overdue} overdue`,
          }
        : r;
    },
  }),
  part<{
    open: Record<string, number> | null;
    score: { effective: number | null };
  }>({
    page: "Compliance",
    title: "Compliance",
    path: "/compliance/overview",
    read: (c) => {
      if (c.score.effective === null)
        return { tone: "unknown", text: "Nothing has been assessed yet" };
      const r = severities(c.open, "no open findings");
      return {
        tone: r.tone,
        text: `Score ${Math.round(c.score.effective)}%, ${r.text}`,
      };
    },
  }),
  part<{
    open: number;
    hits24h: number;
    engine: { enabled: boolean };
    rules: { enabled: number };
  }>({
    page: "Detections",
    title: "Detections",
    path: "/detections",
    read: (d) =>
      !d.engine.enabled || !d.rules.enabled
        ? { tone: "unknown", text: "No detection rule is running" }
        : d.open
          ? {
              tone: "warn",
              text: `${plural(d.open, "open hit")}, ${d.hits24h} in 24 hours`,
            }
          : { tone: "good", text: "No open hits" },
  }),
  part<{ status: string; severity: string; overdue: string }[]>({
    page: "Cases",
    title: "Cases",
    path: "/cases?status=open&limit=200",
    read: (all) => {
      const late = all.filter((c) => c.overdue).length;
      const many = all.length >= 200 ? "200 or more" : String(all.length);
      if (!all.length) return { tone: "good", text: "No open Cases" };
      return {
        tone: late ? "bad" : "warn",
        text:
          `${many} open ${all.length === 1 ? "Case" : "Cases"}` +
          (late ? `, ${late} past a target` : ""),
      };
    },
  }),
  part<{ reading: number; unavailable: number; conflicts: number }>({
    page: "Firewall",
    title: "Firewall",
    path: "/firewall",
    read: (f) => {
      if (!f.reading && !f.unavailable)
        return { tone: "unknown", text: "No server's firewall is read" };
      const read = `Read on ${plural(f.reading, "server")}`;
      const trouble = [
        f.conflicts && plural(f.conflicts, "conflict"),
        f.unavailable && `${f.unavailable} unavailable`,
      ].filter(Boolean);
      return trouble.length
        ? { tone: "warn", text: `${read}, ${trouble.join(", ")}` }
        : { tone: "good", text: read };
    },
  }),
  part<{
    servers: { enabled: boolean }[] | null;
    changes24h: number;
    stopped: boolean;
  }>({
    page: "File Integrity",
    title: "File Integrity",
    path: "/fim",
    read: (f) => {
      const on = (f.servers ?? []).filter((s) => s.enabled).length;
      if (f.stopped) return { tone: "warn", text: "Stopped for every server" };
      if (!on) return { tone: "unknown", text: "Not on for any server" };
      return {
        tone: f.changes24h ? "warn" : "good",
        text: `On for ${plural(on, "server")}, ${plural(f.changes24h, "change")} in 24 hours`,
      };
    },
  }),
  part<{ enabled: boolean; available: boolean; open: number }>({
    page: "Secret Scanning",
    title: "Secret Scanning",
    path: "/secret-scanning",
    read: (s) =>
      !s.available || !s.enabled
        ? { tone: "unknown", text: "Logs are not scanned" }
        : s.open
          ? { tone: "bad", text: `${plural(s.open, "secret")} found in logs` }
          : { tone: "good", text: "No secrets found in logs" },
  }),
  part<{ items: { findings: { level: string }[] | null }[] | null }>({
    page: "Secrets",
    title: "Secrets",
    path: "/secrets",
    admin: true,
    read: ({ items }) => {
      const all = items ?? [];
      const bad = all.filter((s) =>
        s.findings?.some((f) => f.level !== "info"),
      ).length;
      if (!all.length) return { tone: "neutral", text: "No secrets kept" };
      return bad
        ? { tone: "warn", text: `${bad} of ${all.length} need attention` }
        : {
            tone: "good",
            text: `${plural(all.length, "secret")}, none need attention`,
          };
    },
  }),
];

/** summary is the line above the parts. known is how many have answered. */
export function summary(tones: (Tone | undefined)[]): Reading {
  const known = tones.filter((t) => t !== undefined),
    bad = known.filter((t) => t === "bad").length,
    warn = known.filter((t) => t === "warn").length,
    off = known.filter((t) => t === "unknown").length;
  if (known.length < tones.length)
    return { tone: "neutral", text: "Reading the state of each part…" };
  if (bad + warn)
    return {
      tone: bad ? "bad" : "warn",
      text:
        `${bad + warn} of ${tones.length} parts need attention` +
        (off ? `, ${off} not known` : ""),
    };
  return off
    ? {
        tone: "neutral",
        text: `Nothing needs attention, but ${off} of ${tones.length} parts are not known`,
      }
    : { tone: "good", text: "Nothing needs attention" };
}
