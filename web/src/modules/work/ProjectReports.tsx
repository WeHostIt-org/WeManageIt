// Reports that belong to a project, not to a board: the time people logged,
// and how changes are delivered.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import BarChart from "../../components/BarChart";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { duration, type Project } from "./model";
import { usePreferences } from "./store";
import { addDays, dayOf, timeColumns, timePeriod } from "./time";
import { IssueKey, usePeople } from "./ui";

export const projectReports: Record<string, string> = {
  time: "Time Logged",
  delivery: "Delivery",
};

type TimeReport = {
  from: string;
  to: string;
  minutes: number;
  people: {
    id: string;
    name: string;
    minutes: number;
    days: Record<string, number>;
  }[];
  projects: { key: string; name: string; minutes: number }[];
  issues: {
    key: string;
    summary: string;
    minutes: number;
    estimate: number | null;
    spent: number;
    remaining: number | null;
  }[];
  cut: boolean;
};

/** TimeLogged totals work logs by person and day, and by issue against its
 * estimate. */
export function TimeLogged({ project }: { project: Project }) {
  usePreferences(); // the working day durations are written in
  const people = usePeople(project.key);
  const [every, setEvery] = useState(false);
  const [person, setPerson] = useState("");
  const [period, setPeriod] = useState("week");
  const [range, setRange] = useState(() => timePeriod("week", dayOf()));
  const [report, setReport] = useState<TimeReport | null>(null);
  const [error, setError] = useState("");
  const query = new URLSearchParams({
    from: range.from,
    to: range.to,
    ...(every ? {} : { project: project.key }),
    ...(person ? { person } : {}),
  }).toString();
  const valid = range.from && range.to && range.from <= range.to;
  useEffect(() => {
    if (!valid) return;
    setReport(null);
    let live = true;
    api<TimeReport>("/work/time?" + query)
      .then((r) => {
        if (!live) return;
        setReport(r);
        setError("");
      })
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [query]);
  const columns = report ? timeColumns(report.from, report.to) : [];
  return (
    <>
      <div className="work-toolbar">
        <Field label="Projects">
          <select
            value={every ? "all" : ""}
            onChange={(e) => setEvery(e.target.value === "all")}
          >
            <option value="">This Project</option>
            <option value="all">All Projects</option>
          </select>
        </Field>
        <Field label="Person">
          <select value={person} onChange={(e) => setPerson(e.target.value)}>
            <option value="">Everyone</option>
            <option value="me">Me</option>
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Period">
          <select
            value={period}
            onChange={(e) => {
              setPeriod(e.target.value);
              if (e.target.value !== "custom")
                setRange(timePeriod(e.target.value, dayOf()));
            }}
          >
            <option value="week">This Week</option>
            <option value="lastWeek">Last Week</option>
            <option value="month">This Month</option>
            <option value="lastMonth">Last Month</option>
            <option value="custom">Choose Dates</option>
          </select>
        </Field>
        {period === "custom" && (
          <>
            <Field label="From">
              <input
                type="date"
                value={range.from}
                onChange={(e) => setRange({ ...range, from: e.target.value })}
              />
            </Field>
            <Field label="To">
              <input
                type="date"
                value={range.to}
                onChange={(e) => setRange({ ...range, to: e.target.value })}
              />
            </Field>
          </>
        )}
        {valid && (
          <div className="work-actions">
            <a
              className="button"
              href={`/api/work/time?${query}&format=csv`}
              download
            >
              Export CSV
            </a>
          </div>
        )}
      </div>
      <ErrorBox error={error} />
      {!report ? (
        !error && valid && <LoadingPlaceholder label="Loading the report" />
      ) : report.people.length === 0 ? (
        <Panel title="Time Logged">
          <Empty title="No Time Logged">
            Nobody logged work on issues you may see in this period. Log time on
            an issue's Work Log tab.
          </Empty>
        </Panel>
      ) : (
        <>
          <Panel title="Timesheet" meta={duration(report.minutes)} flush>
            <TableWrap label="Timesheet">
              <table className="work-table">
                <thead>
                  <tr>
                    <th scope="col">Person</th>
                    {columns.map((c) => (
                      <th key={c.from} scope="col">
                        {c.label}
                      </th>
                    ))}
                    <th scope="col">Total</th>
                  </tr>
                </thead>
                <tbody>
                  {report.people.map((p) => (
                    <tr key={p.id}>
                      <th scope="row">{p.name}</th>
                      {columns.map((c) => {
                        let n = 0;
                        for (let d = c.from; d <= c.to; d = addDays(d, 1))
                          n += p.days[d] ?? 0;
                        return <td key={c.from}>{n ? duration(n) : ""}</td>;
                      })}
                      <td>
                        <strong>{duration(p.minutes)}</strong>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
          {every && report.projects.length > 1 && (
            <Panel title="By Project" flush>
              <TableWrap label="Time by Project">
                <table className="work-table">
                  <thead>
                    <tr>
                      <th scope="col">Project</th>
                      <th scope="col">Logged</th>
                    </tr>
                  </thead>
                  <tbody>
                    {report.projects.map((p) => (
                      <tr key={p.key}>
                        <th scope="row">{p.name}</th>
                        <td>{duration(p.minutes)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </Panel>
          )}
          <Panel title="By Issue" flush>
            <TableWrap label="Time by Issue">
              <table className="work-table">
                <thead>
                  <tr>
                    <th scope="col">Issue</th>
                    <th scope="col">Summary</th>
                    <th scope="col">In This Period</th>
                    <th scope="col">Logged Overall</th>
                    <th scope="col">Estimate</th>
                    <th scope="col">Remaining</th>
                  </tr>
                </thead>
                <tbody>
                  {report.issues.map((i) => (
                    <tr key={i.key}>
                      <td>
                        <IssueKey issueKey={i.key} />
                      </td>
                      <td className="work-summary">{i.summary}</td>
                      <td>{duration(i.minutes)}</td>
                      <td>{duration(i.spent)}</td>
                      <td>
                        {i.estimate === null ? "None" : duration(i.estimate)}
                        {i.estimate !== null && i.spent > i.estimate && (
                          <small className="work-sub">
                            Over by {duration(i.spent - i.estimate)}
                          </small>
                        )}
                      </td>
                      <td>{duration(i.remaining)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
          {report.cut && (
            <p className="work-note">
              This period holds more work logs than a report reads. Choose a
              shorter one.
            </p>
          )}
        </>
      )}
    </>
  );
}

type DeliveryReport = {
  days: number;
  environments: string[];
  deployments: number;
  failed: number;
  perWeek: number;
  leadHours: number | null;
  restoreHours: number | null;
  weeks: { start: string; succeeded: number; failed: number }[];
};

const hours = (h: number | null) =>
  h === null
    ? "None yet"
    : h < 48
      ? `${h} hours`
      : `${Math.round((h / 24) * 10) / 10} days`;

/** Delivery shows how often a project deploys, how long changes take to get
 * there and how often deployments fail. */
export function Delivery({ project }: { project: Project }) {
  const [environment, setEnvironment] = useState("");
  const [days, setDays] = useState(90);
  const [report, setReport] = useState<DeliveryReport | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    api<DeliveryReport>(
      `/work/projects/${encodeURIComponent(project.key)}/delivery?` +
        new URLSearchParams({ days: String(days), environment }).toString(),
    )
      .then((r) => {
        if (!live) return;
        setReport(r);
        setError("");
      })
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [project.key, days, environment]);
  return (
    <>
      <div className="work-toolbar">
        <Field label="Environment">
          <select
            value={environment}
            onChange={(e) => setEnvironment(e.target.value)}
          >
            <option value="">All Environments</option>
            {(report?.environments ?? []).map((e) => (
              <option key={e} value={e}>
                {e}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Period">
          <select
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          >
            {[30, 90, 180, 365].map((d) => (
              <option key={d} value={d}>
                Last {d} Days
              </option>
            ))}
          </select>
        </Field>
      </div>
      <ErrorBox error={error} />
      <Panel title="Delivery">
        {!report ? (
          !error && <LoadingPlaceholder label="Loading the report" />
        ) : report.deployments === 0 ? (
          <Empty title="No Deployments">
            Deployments show here once a Git webhook in Project Settings,
            Integrations sends them.
          </Empty>
        ) : (
          <>
            <dl className="work-totals">
              {[
                ["Deployments a Week", String(report.perWeek)],
                ["Lead Time for Changes", hours(report.leadHours)],
                [
                  "Change Failure Rate",
                  `${Math.round((report.failed / report.deployments) * 100)}%`,
                ],
                ["Time to Restore", hours(report.restoreHours)],
              ].map(([l, v]) => (
                <div key={l}>
                  <dt>{l}</dt>
                  <dd>{v}</dd>
                </div>
              ))}
            </dl>
            <BarChart
              label="Deployments by Week"
              categories={report.weeks.map((w) => w.start)}
              series={[
                {
                  label: "Succeeded",
                  values: report.weeks.map((w) => w.succeeded),
                },
                { label: "Failed", values: report.weeks.map((w) => w.failed) },
              ]}
            />
            <p className="help-text">
              Lead time is the median from an issue's first branch, commit or
              merge request to its deployment. Restoring is from a failed
              deployment to the next that succeeded.
            </p>
          </>
        )}
      </Panel>
    </>
  );
}
