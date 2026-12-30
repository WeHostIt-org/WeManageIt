// Widgets for a home page: one person's AI use and work, what the estate
// costs, what is open, and what ran or runs next.
import { Workflow } from "lucide-react";
import type { ReactNode } from "react";
import { Ago, Status, type Tone } from "../../components/workspace";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useSharedHealth } from "../../lib/healthpoll";
import { usd, type Me } from "../ai/model";
import type { Policy } from "../backups/Policies";
import { formatMoney, type CostSummary } from "../costs/model";
import {
  incidentHash,
  severityWord,
  stateTone,
  stateWord,
  type IncidentPage,
  type Schedule as OnCallSchedule,
} from "../incidents/model";
import { toLocation } from "../jobs/filters";
import { stateWords, toneOf, type Job } from "../jobs/model";
import type { TimelineEntry } from "../schedules/Schedules";
import { issueHash, type IssueRow } from "../work/model";
import { spending, type EnvRow, estateRows, policyRows } from "./homefigures";
import { num, plural, read, State, type Context } from "./widgetkit";

const pageLink = (page: string) => "#" + encodeURIComponent(page);

// More names what a list leaves out and links to the page with all of it.
function More({
  left,
  page,
  children,
}: {
  left: number;
  page: string;
  children: ReactNode;
}) {
  return left > 0 ? (
    <p className="dg-note">
      <a href={page}>
        {left} more in {children}
      </a>
    </p>
  ) : null;
}

export function AIUsage(ctx: Context) {
  const r = read<Me>(ctx, "/api/ai/me");
  const s = r.data ? spending(r.data, num(ctx.config.limit, 3)) : null;
  return (
    <State r={r}>
      {s && (
        <div className="dg-spend">
          <p>
            <strong>{usd(s.cost)}</strong>
            <span>
              {s.cap === null
                ? "This month, no limit set"
                : `This month, of a ${usd(s.cap)} limit`}
            </span>
          </p>
          {s.cap !== null && (
            <div
              className="dg-bar"
              role="meter"
              aria-label="Share of your limit"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={s.used}
            >
              <i
                className={s.used >= 100 ? "bad" : s.used >= 80 ? "warn" : ""}
                style={{ width: Math.min(100, s.used) + "%" }}
              />
            </div>
          )}
          {s.models.length === 0 ? (
            <p>
              <span>Nothing used yet this month.</span>
            </p>
          ) : (
            <dl>
              {s.models.map((m) => (
                <div key={m.name}>
                  <dt>{m.name}</dt>
                  <dd>{m.priced ? usd(m.cost) : "No price"}</dd>
                  <dd>{plural(m.calls, "call")}</dd>
                </div>
              ))}
            </dl>
          )}
          <a href={pageLink("My AI")}>Open My AI</a>
        </div>
      )}
    </State>
  );
}

export function Costs(ctx: Context) {
  const r = read<CostSummary>(ctx, "/api/costs/summary");
  const d = r.data;
  return (
    <State r={r}>
      {d && (
        <div className="dg-spend">
          <p>
            <strong>{formatMoney(d.spend)}</strong>
            <span>
              This month so far. Forecast {formatMoney(d.forecast)}, last month{" "}
              {formatMoney(d.lastMonth)}.
            </span>
          </p>
          <p>
            {d.budgets.exceeded ? (
              <Status tone="bad">
                {plural(d.budgets.exceeded, "budget")} exceeded
              </Status>
            ) : d.budgets.warning ? (
              <Status tone="warn">
                {plural(d.budgets.warning, "budget")} close to the limit
              </Status>
            ) : d.budgets.total ? (
              <Status tone="good">All budgets within their limits</Status>
            ) : (
              <span>No budgets set</span>
            )}
          </p>
          {d.topServers.length > 0 && (
            <dl aria-label="Servers that cost most">
              {d.topServers.slice(0, num(ctx.config.limit, 3)).map((x) => (
                <div key={x.key}>
                  <dt>{x.label}</dt>
                  <dd>{formatMoney(x.spend)}</dd>
                </div>
              ))}
            </dl>
          )}
          <a href={pageLink("Cost")}>Open Cost</a>
        </div>
      )}
    </State>
  );
}

export function Incidents(ctx: Context) {
  const r = read<IncidentPage>(ctx, "/api/incidents");
  const s = read<OnCallSchedule[]>(ctx, "/api/oncall/schedules");
  const people = (s.data ?? []).filter((x) => x.onCall);
  const items = r.data?.items ?? [];
  return (
    <State r={r}>
      {items.length === 0 ? (
        <p className="dg-note">
          <Status tone="good">No open incidents</Status>
        </p>
      ) : (
        <ul className="dg-rows">
          {items.map((i) => (
            <li key={i.id}>
              <div>
                <a href={incidentHash(i.number)}>
                  <strong>
                    #{i.number} {i.title}
                  </strong>
                </a>
                <span>
                  {severityWord[i.severity]} ·{" "}
                  <Ago at={i.triggeredAt} prefix="opened " />
                </span>
              </div>
              <Status tone={stateTone[i.state]}>{stateWord[i.state]}</Status>
            </li>
          ))}
        </ul>
      )}
      {ctx.config.onCall !== false && !s.loading && (
        <p className="dg-note">
          {s.error
            ? "On call: " + s.error.toLowerCase()
            : people.length
              ? "On call: " +
                people.map((x) => `${x.onCall!.name} (${x.name})`).join(", ")
              : "Nobody is on call now."}
        </p>
      )}
    </State>
  );
}

// day names a due date: Today, Tomorrow, how late it is, or the date.
function due(date: string) {
  const at = new Date(date + "T00:00:00");
  const days = Math.round(
    (at.getTime() - new Date().setHours(0, 0, 0, 0)) / 864e5,
  );
  if (days < 0) return `${plural(-days, "day")} overdue`;
  if (days === 0) return "Due today";
  if (days === 1) return "Due tomorrow";
  return "Due " + formatDate(at, { month: "short", day: "numeric" });
}

export function MyWork(ctx: Context) {
  const r = read<{ assigned: IssueRow[] }>(ctx, "/api/work/my-work");
  const all = r.data?.assigned ?? [];
  const limit = num(ctx.config.limit, 6);
  return (
    <State r={r}>
      {all.length === 0 ? (
        <p className="dg-note">
          <Status tone="good">Nothing is assigned to you</Status>
        </p>
      ) : (
        <ul className="dg-rows">
          {all.slice(0, limit).map((i) => (
            <li key={i.id}>
              <div>
                <a href={issueHash(i.key)}>
                  <strong>
                    {i.key} {i.summary}
                  </strong>
                </a>
                <span>
                  {[i.statusName, i.dueDate && due(i.dueDate)]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </div>
            </li>
          ))}
        </ul>
      )}
      <More left={all.length - limit} page={pageLink("Your work")}>
        Your Work
      </More>
    </State>
  );
}

export function FlowRuns(ctx: Context) {
  const r = read<{ items: Job[] }>(ctx, "/api/jobs");
  const items = (r.data?.items ?? []).slice(0, num(ctx.config.limit, 6));
  return (
    <State r={r}>
      {items.length === 0 ? (
        <p className="dg-note">
          {ctx.config.failed ? (
            <Status tone="good">No Flow run failed</Status>
          ) : (
            "No Flow has run yet."
          )}
        </p>
      ) : (
        <ul className="dg-rows">
          {items.map((j) => (
            <li key={j.id}>
              <Workflow size={18} aria-hidden="true" />
              <div>
                <a href={toLocation("", j.id)}>
                  <strong>{j.label.replace(/^Flow: /, "")}</strong>
                </a>
                <span>
                  {j.actor ? j.actor + " · " : ""}
                  <Ago at={j.finishedAt ?? j.startedAt ?? j.createdAt} />
                </span>
              </div>
              <Status tone={toneOf(j)}>{stateWords(j)}</Status>
            </li>
          ))}
        </ul>
      )}
    </State>
  );
}

export function Upcoming(ctx: Context) {
  const r = read<TimelineEntry[]>(ctx, "/api/schedules/timeline");
  const all = (r.data ?? []).filter((e) => e.upcoming);
  const limit = num(ctx.config.limit, 6);
  const hours = num(ctx.config.hours, 24);
  return (
    <State r={r}>
      {all.length === 0 ? (
        <p className="dg-note">
          Nothing is due in the next {plural(hours, "hour")}.
        </p>
      ) : (
        <ul className="dg-rows">
          {all.slice(0, limit).map((e) => (
            <li key={e.scheduleId + e.at}>
              <div>
                <strong>{e.name}</strong>
                <span>
                  {formatDateTime(e.at, {
                    weekday: "short",
                    hour: "numeric",
                    minute: "2-digit",
                  })}
                </span>
              </div>
            </li>
          ))}
        </ul>
      )}
      <More left={all.length - limit} page={pageLink("Schedules")}>
        Schedules
      </More>
    </State>
  );
}

export function Backups(ctx: Context) {
  const r = read<Policy[]>(ctx, "/api/backup-policies");
  const all = policyRows(r.data ?? [], !!ctx.config.problems);
  const limit = num(ctx.config.limit, 8);
  return (
    <State r={r}>
      {all.length === 0 ? (
        <p className="dg-note">
          {ctx.config.problems && r.data?.length ? (
            <Status tone="good">No backup has a problem</Status>
          ) : (
            "No backup policies yet."
          )}
        </p>
      ) : (
        <ul className="dg-rows">
          {all.slice(0, limit).map(({ policy: p, tone, state }) => (
            <li key={p.id}>
              <div>
                <strong>{p.name}</strong>
                <span>
                  {p.server}
                  {p.lastRun && (
                    <>
                      {" · "}
                      <Ago
                        at={p.lastRun.finishedAt ?? p.lastRun.startedAt}
                        prefix="last run "
                      />
                    </>
                  )}
                  {p.enabled && p.nextRun && (
                    <>
                      {" · next "}
                      {formatDateTime(p.nextRun, {
                        weekday: "short",
                        hour: "numeric",
                        minute: "2-digit",
                      })}
                    </>
                  )}
                </span>
              </div>
              <Status tone={tone}>{state}</Status>
            </li>
          ))}
        </ul>
      )}
      <More left={all.length - limit} page={pageLink("Backups")}>
        Backups
      </More>
    </State>
  );
}

const estateWords: Record<EnvRow["state"], [Tone, string]> = {
  cluster: ["neutral", "See cluster"],
  connected: ["good", "Connected"],
  unreachable: ["bad", "Unreachable"],
  checking: ["unknown", "Checking"],
};

export function EstateHealth(ctx: Context) {
  const r = read<{ id: string; name: string; kind: string }[]>(
    ctx,
    "/api/environments",
  );
  const checks = useSharedHealth();
  const all = estateRows(r.data ?? [], checks, !!ctx.config.problems);
  const limit = num(ctx.config.limit, 50);
  return (
    <State r={r}>
      {all.length === 0 ? (
        <p className="dg-note">
          {ctx.config.problems && r.data?.length ? (
            <Status tone="good">Every environment answers</Status>
          ) : (
            "No environments yet."
          )}
        </p>
      ) : (
        <div
          className="table-scroll"
          tabIndex={0}
          aria-label={ctx.widget.title || "Estate Health"}
        >
          <table>
            <thead>
              <tr>
                <th scope="col">Environment</th>
                <th scope="col">State</th>
                <th scope="col">Workloads</th>
              </tr>
            </thead>
            <tbody>
              {all.slice(0, limit).map((e) => (
                <tr key={e.id}>
                  <th scope="row">
                    <a
                      className="row-link"
                      href={"#server/" + encodeURIComponent(e.id) + "/overview"}
                    >
                      {e.name}
                    </a>
                  </th>
                  <td>
                    <Status tone={estateWords[e.state][0]}>
                      {estateWords[e.state][1]}
                    </Status>
                  </td>
                  <td>
                    {e.total === undefined
                      ? "Unknown"
                      : `${e.running} of ${e.total} running`}
                    {e.stale && e.at && (
                      <small className="row-detail">
                        <Ago at={e.at} prefix="as of " />
                      </small>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <More left={all.length - limit} page={pageLink("Environments")}>
        Environments
      </More>
    </State>
  );
}
