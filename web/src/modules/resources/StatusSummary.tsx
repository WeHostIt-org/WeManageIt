import { useEffect, useState } from "react";
import {
  AlertTriangle,
  BellRing,
  CalendarClock,
  CheckCircle2,
  DatabaseBackup,
  History,
  KeyRound,
  Repeat,
  Server,
} from "lucide-react";
import { api, type Summary } from "../../lib/api";

type Tone = "good" | "warn" | "bad" | "neutral";
type Card = {
  label: string;
  value: string;
  detail: string;
  tone: Tone;
  page: string;
  icon: typeof Server;
};

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

// cards turns the summary into status cards: each says what needs attention
// and opens the page where it can be handled.
function cards(s: Summary): Card[] {
  const out: Card[] = [];
  const { servers, alerts } = s;
  if (servers.total)
    out.push({
      label: "Servers",
      value: `${servers.online}/${servers.total - servers.revoked}`,
      detail:
        [
          servers.offline ? `${servers.offline} offline` : "",
          servers.asleep ? `${servers.asleep} asleep` : "",
        ]
          .filter(Boolean)
          .join(" · ") || "All online",
      tone: servers.offline ? "bad" : "good",
      page: "Servers",
      icon: Server,
    });
  out.push({
    label: "Alerts",
    value: String(alerts.open),
    detail: alerts.open
      ? alerts.critical
        ? `${alerts.critical} critical`
        : "Warnings only"
      : "Nothing above thresholds",
    tone: alerts.critical ? "bad" : alerts.open ? "warn" : "good",
    page: "Monitoring",
    icon: alerts.open ? AlertTriangle : CheckCircle2,
  });
  out.push({
    label: "Image updates",
    value: String(s.imageUpdates.images),
    detail: s.imageUpdates.images
      ? `${plural(s.imageUpdates.containers, "container")} on older images`
      : "Checked images are current",
    tone: s.imageUpdates.images ? "warn" : "good",
    page: "Image updates",
    icon: BellRing,
  });
  if (s.backups?.policies)
    out.push({
      label: "Backups",
      value: String(s.backups.attention),
      detail: s.backups.failing
        ? `${s.backups.failing} failing`
        : s.backups.attention
          ? "need attention"
          : "All recent backups succeeded",
      tone: s.backups.failing ? "bad" : s.backups.attention ? "warn" : "good",
      page: "Backups",
      icon: DatabaseBackup,
    });
  if (s.executions)
    out.push({
      label: "Executions · 24h",
      value: String(s.executions.failed),
      detail:
        `failed · ${s.executions.succeeded} succeeded` +
        (s.executions.running + s.executions.queued
          ? ` · ${s.executions.running + s.executions.queued} active`
          : ""),
      tone: s.executions.failed ? "bad" : "good",
      page: "Executions",
      icon: History,
    });
  if (s.automation?.total)
    out.push({
      label: "GitOps automation",
      value: String(s.automation.failing),
      detail:
        "failing" +
        (s.automation.waiting
          ? ` · ${s.automation.waiting} waiting for a window`
          : ` of ${s.automation.total}`),
      tone: s.automation.failing ? "bad" : "good",
      page: "GitOps automation",
      icon: Repeat,
    });
  if (s.schedules?.enabled || s.schedules?.failed)
    out.push({
      label: "Schedules",
      value: String(s.schedules.enabled),
      detail: s.schedules.failed
        ? `enabled · ${plural(s.schedules.failed, "failed run")} in 24h`
        : "enabled · no failed runs in 24h",
      tone: s.schedules.failed ? "warn" : "good",
      page: "Schedules",
      icon: CalendarClock,
    });
  if (s.certificates?.expiring)
    out.push({
      label: "Certificates",
      value: String(s.certificates.expiring),
      detail: "server certificates expire within 14 days",
      tone: "warn",
      page: "Servers",
      icon: KeyRound,
    });
  return out;
}

const toneLabel: Record<Tone, string> = {
  good: "Healthy",
  warn: "Needs a look",
  bad: "Needs attention",
  neutral: "",
};

export default function StatusSummary({
  refreshSeconds,
  onOpen,
}: {
  refreshSeconds: number;
  onOpen: (page: string) => void;
}) {
  const [summary, setSummary] = useState<Summary | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    const load = () =>
      api<Summary>("/summary")
        .then((s) => {
          setSummary(s);
          setError("");
        })
        .catch((e) => setError(e instanceof Error ? e.message : String(e)));
    void load();
    const timer = setInterval(load, refreshSeconds * 1000);
    return () => clearInterval(timer);
  }, [refreshSeconds]);
  if (error)
    return (
      <p className="notice" role="status">
        Workspace status is unavailable: {error}
      </p>
    );
  if (!summary) return null;
  return (
    <section className="status-summary" aria-label="Workspace status">
      {cards(summary).map((c) => (
        <button
          key={c.label}
          className={"status-card " + c.tone}
          onClick={() => onOpen(c.page)}
        >
          <span className="status-label">
            <c.icon size={17} />
            {c.label}
          </span>
          <strong>{c.value}</strong>
          <small>{c.detail}</small>
          <span className="status-tone">{toneLabel[c.tone]}</span>
        </button>
      ))}
    </section>
  );
}
