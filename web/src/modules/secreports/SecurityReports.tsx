// Security Reports (docs/SECURITY-REPORTS.md), Security analytics phase
// SA5: the security digest over the last 7 or 30 days, from what
// Detections, Cases, the firewall's exposure findings, Vulnerabilities,
// Secret Scanning, File Integrity and Assessments keep, on the Servers the
// reader may read; downloads, and sending it to the Alerters by hand or
// every week (administrators).
import { useEffect, useState } from "react";
import { Download, Send } from "lucide-react";
import { api, apiRead, message, type User } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList, useRead, type Read } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { Elapsed, ListState } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Field, SectionTitle } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import BarChart from "../../components/BarChart";
import { confirmAction } from "../../components/ConfirmDialog";
import { severityLabel, severityTone } from "../detections/model";
import {
  burnSummary,
  change,
  delta,
  duration,
  scheduleText,
  settingsProblems,
  weekdays,
  type ReportDelivery,
  type ReportSettings,
  type SecurityDigest,
} from "./model";
import "./secreports.css";
import { SettingScope } from "../../components/SettingsSection";

type TabId = "digest" | "deliveries" | "schedule";

function tabFromHash(): TabId {
  const t = new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab");
  return t === "deliveries" || t === "schedule" ? t : "digest";
}

function setHash(tab: TabId) {
  history.replaceState(
    null,
    "",
    "#Security Reports" + (tab === "digest" ? "" : "?tab=" + tab),
  );
}

function Digest({ d }: { d: SecurityDigest }) {
  const v = d.vulnerabilities;
  return (
    <>
      <p className="muted">
        {formatDateTime(d.from)} to {formatDateTime(d.to)} · {d.scope}
      </p>
      <MetricStrip
        label="Security digest"
        items={[
          {
            label: "Detection Hits",
            value: d.hits.total.toLocaleString(),
            detail: change(d.hits.total, d.hits.previous),
          },
          {
            label: "Mean Time to Acknowledge",
            value: duration(d.cases.meanAcknowledgeMinutes),
            detail: `${d.cases.acknowledged} ${d.cases.acknowledged === 1 ? "Case" : "Cases"}`,
          },
          {
            label: "Exposure",
            value: `${d.exposure.openNow} open`,
            detail: `${delta(d.exposure.delta)} in the period`,
          },
          {
            label: "Vulnerabilities",
            value: v ? `${v.openNow} open` : "Not included",
            detail: v
              ? `${delta(v.openNow - v.openAtStart)} in the period`
              : undefined,
          },
        ]}
      />
      <div className="report-grid">
        <Panel title="Detections">
          <table aria-label="Hits by severity">
            <tbody>
              {d.hits.bySeverity.map((s) => (
                <tr key={s.severity}>
                  <th scope="row">
                    <Status tone={severityTone(s.severity)}>
                      {severityLabel(s.severity)}
                    </Status>
                  </th>
                  <td>{s.hits.toLocaleString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <p className="panel-text">
            {d.hits.falsePositives} marked false positives; {d.hits.openNow}{" "}
            open now.
          </p>
        </Panel>
        <Panel title="Cases">
          <ul className="plain-list">
            <li>
              Opened {d.cases.opened}, closed {d.cases.closed}
            </li>
            <li>
              Open now {d.cases.openNow}
              {d.cases.overdue > 0 && `, ${d.cases.overdue} overdue`}
            </li>
            <li>
              Mean time to resolve:{" "}
              {d.cases.meanResolveHours === null
                ? "No data"
                : duration(d.cases.meanResolveHours * 60)}
            </li>
          </ul>
          <p className="help-text">
            Acknowledging a Case is moving it out of New.
          </p>
        </Panel>
        <Panel title="Exposure">
          <ul className="plain-list">
            <li>
              Open findings: {d.exposure.openAtStart} at the start,{" "}
              {d.exposure.openNow} now ({delta(d.exposure.delta)})
            </li>
            <li>
              Opened {d.exposure.opened}, resolved {d.exposure.resolved}
            </li>
          </ul>
        </Panel>
        <Panel title="Secrets, Files and Configuration">
          <ul className="plain-list">
            <li>
              Secrets in logs: {d.other.secretsNew} new, {d.other.secretsOpen}{" "}
              open
            </li>
            <li>
              File changes: {d.other.fileChanges.toLocaleString()} (
              {d.other.fileChangesOutsideUpdates.toLocaleString()} outside
              package updates)
            </li>
            <li>
              <a href="#Assessments">Assessment score</a>:{" "}
              {d.other.scoreAtStart ?? "no data"} at the start,{" "}
              {d.other.scoreNow ?? "no data"} now, the average of{" "}
              {d.other.assessedServers}{" "}
              {d.other.assessedServers === 1 ? "Server" : "Servers"} assessed
            </li>
          </ul>
        </Panel>
      </div>
      <Panel title="Vulnerability Burn-Down">
        {v && v.days.some((p) => p.open > 0) ? (
          <>
            <p className="panel-text">{burnSummary(v)}</p>
            <BarChart
              label="Open vulnerability findings at the end of each day"
              at={d.generatedAt}
              categories={v.days.map((p) => p.day.slice(5))}
              series={[
                { label: "Open findings", values: v.days.map((p) => p.open) },
              ]}
            />
          </>
        ) : v ? (
          <p className="panel-text">{burnSummary(v)}</p>
        ) : (
          <p className="panel-text">
            Not included: there are no vulnerability findings you may see in
            Vulnerabilities.
          </p>
        )}
      </Panel>
      {d.topRules.length === 0 ? (
        <Panel title="Top Rules">
          <p className="panel-text">No rule had hits in the period.</p>
        </Panel>
      ) : (
        <Panel title="Top Rules" flush>
          <div className="table-scroll">
            <table aria-label="Rules with the most hits">
              <thead>
                <tr>
                  <th>Rule</th>
                  <th>Severity</th>
                  <th>Hits</th>
                  <th>False Positives</th>
                </tr>
              </thead>
              <tbody>
                {d.topRules.map((r) => (
                  <tr key={r.id}>
                    <td>{r.name}</td>
                    <td>
                      <Status tone={severityTone(r.severity)}>
                        {severityLabel(r.severity)}
                      </Status>
                    </td>
                    <td>{r.hits.toLocaleString()}</td>
                    <td>{r.falsePositives.toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </>
  );
}

/** DIGEST_TIMEOUT is how long the page waits for a digest before it offers
 * Retry. */
export const DIGEST_TIMEOUT = 60_000;

/** DigestView shows the digest, or how long it has been building. While
 * another period is built the one before stays, with its own dates. */
export function DigestView({
  read,
}: {
  read: Read<SecurityDigest> & { startedAt: number };
}) {
  return (
    <>
      {read.loading && (
        <p className="small muted">
          Building the digest
          {read.startedAt > 0 && (
            <>
              : <Elapsed since={read.startedAt} />
            </>
          )}
          . This page stops waiting after {DIGEST_TIMEOUT / 1000} seconds.
        </p>
      )}
      <ListState
        read={read}
        loading={
          <LoadingPlaceholder label="Building the digest…" kind="overview" />
        }
        empty={null}
      >
        {read.data && <Digest d={read.data} />}
      </ListState>
    </>
  );
}

function ScheduleTab() {
  const [s, setS] = useState<ReportSettings | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<ReportSettings>("/security-reports/settings")
      .then(setS)
      .catch((e) => setError(message(e)));
  }, []);
  if (!s)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading…" kind="card" />
    );
  const problems = settingsProblems(s);
  async function save() {
    if (!s) return;
    setBusy(true);
    setNotice("");
    try {
      setS(await api<ReportSettings>("/security-reports/settings", "PUT", s));
      setNotice("Schedule saved.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}

      <SettingScope scope="instance" value={s} />
      <Panel title="Weekly Digest">
        <label className="check">
          <input
            type="checkbox"
            checked={s.weekly}
            onChange={(e) => setS({ ...s, weekly: e.target.checked })}
          />{" "}
          Send the Digest Every Week
          <small className="help-text">
            The last 7 days over every Server, to the Alerters through the
            routing rules for the Security report alert type.
          </small>
        </label>
        <div className="form-grid">
          <Field label="Day">
            <select
              value={s.day}
              onChange={(e) => setS({ ...s, day: Number(e.target.value) })}
            >
              {weekdays.map((d, i) => (
                <option key={d} value={i}>
                  {d}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Hour" hint="0 to 23.">
            <input
              type="number"
              min={0}
              max={23}
              value={s.hour}
              onChange={(e) =>
                setS({ ...s, hour: Math.round(Number(e.target.value)) })
              }
            />
          </Field>
          <Field label="Time Zone" hint="Such as UTC or Europe/Amsterdam.">
            <input
              value={s.timezone}
              maxLength={64}
              onChange={(e) => setS({ ...s, timezone: e.target.value })}
            />
          </Field>
        </div>
        <p className="help-text">{scheduleText(s)}.</p>
      </Panel>
      {problems.length > 0 && (
        <ul className="notice warning plain-list" role="status">
          {problems.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      )}
      <div className="form-actions">
        <button
          type="submit"
          className="primary"
          disabled={busy || problems.length > 0}
        >
          Save Schedule
        </button>
      </div>
    </form>
  );
}

function DeliveriesTab() {
  const read = useList<ReportDelivery[]>("/security-reports/deliveries");
  const list = read.data ?? [];
  return (
    <ListState
      read={read}
      loading={
        <LoadingPlaceholder
          label="Loading sent reports…"
          headers={["Sent", "By", "Report"]}
        />
      }
      empty={
        <Empty title="Nothing Sent Yet">
          Reports sent to the Alerters, by hand or on the weekly schedule, are
          listed here.
        </Empty>
      }
    >
      <Panel title="Sent Reports" flush>
        <div className="table-scroll">
          <table aria-label="Security reports sent">
            <thead>
              <tr>
                <th>Sent</th>
                <th>By</th>
                <th>Report</th>
              </tr>
            </thead>
            <tbody>
              {list.map((d) => (
                <tr key={d.id}>
                  <td>
                    <Ago at={d.at} />
                  </td>
                  <td>
                    {d.actor === "schedule" ? "Weekly schedule" : d.actor}
                  </td>
                  <td>{d.summary}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
    </ListState>
  );
}

export default function SecurityReportsPage({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [tab, setTab] = useState<TabId>(() => {
    const t = tabFromHash();
    return t !== "digest" && !admin ? "digest" : t;
  });
  const [days, setDays] = useState(7),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const digestPath = `/security-reports/digest?days=${days}`;
  const digest = useRead<SecurityDigest>(
    digestPath,
    async (signal) => (await apiRead<SecurityDigest>(digestPath, signal)).data,
    { timeout: DIGEST_TIMEOUT },
  );
  const choose = (t: string) => {
    setTab(t as TabId);
    setHash(t as TabId);
  };
  async function send() {
    const ok = await confirmAction({
      title: "Send the Digest Now?",
      body: `The last ${days} days over every Server go to the Alerters as a Security report alert, through the routing rules. Readers of the alert see every Server's counts.`,
      confirmLabel: "Send Digest",
    });
    if (!ok) return;
    setBusy(true);
    try {
      await api("/security-reports/send", "POST", { days });
      setNotice("The digest was sent to the Alerters.");
      invalidateCached("/security-reports/deliveries");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const tabs = [
    { id: "digest", label: "Digest" },
    ...(admin
      ? [
          { id: "deliveries", label: "Sent" },
          { id: "schedule", label: "Schedule" },
        ]
      : []),
  ];
  return (
    <>
      <SectionTitle
        helpDoc="security-reports"
        eyebrow="SECURITY"
        title="Security Reports"
        description="The security digest: detection hits and top rules, Cases and mean time to acknowledge, exposure and vulnerability trends, secrets, file changes and assessment scores, for the Servers you can read."
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <Tabs label="Security Reports" tabs={tabs} active={tab} onChange={choose}>
        {tab === "digest" && (
          <>
            <div className="toolbar" role="group" aria-label="Digest">
              <Field label="Period">
                <select
                  value={days}
                  onChange={(e) => setDays(Number(e.target.value))}
                >
                  <option value={7}>Last 7 Days</option>
                  <option value={30}>Last 30 Days</option>
                </select>
              </Field>
              <a
                className="button"
                href={`/api/security-reports/digest?days=${days}&format=md`}
                download
              >
                <Download size={16} aria-hidden="true" /> Download Markdown
              </a>
              <a
                className="button"
                href={`/api/security-reports/digest?days=${days}&format=csv`}
                download
              >
                <Download size={16} aria-hidden="true" /> Download CSV
              </a>
              {admin && (
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void send()}
                >
                  <Send size={16} aria-hidden="true" /> Send to Alerters
                </button>
              )}
            </div>
            <DigestView read={digest} />
          </>
        )}
        {tab === "deliveries" && admin && <DeliveriesTab />}
        {tab === "schedule" && admin && <ScheduleTab />}
      </Tabs>
    </>
  );
}
