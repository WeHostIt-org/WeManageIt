// Delivery Metrics (#Delivery%20metrics): how often, how fast and how safely
// services are deployed (docs/DELIVERY-METRICS.md). It measures services and
// teams, never people.
import { useEffect, useState } from "react";
import { type User } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import BarChart from "../../components/BarChart";
import { ListState, knownCount } from "../../components/ListState";
import { Empty, SectionTitle, TableWrap } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { Services, SettingsForm, Sources } from "./Manage";
import {
  deliveryItems,
  failureLabels,
  frequency,
  isRoute,
  periods,
  query,
  routeFrom,
  routeHash,
  scale,
  share,
  span,
  type Deployment,
  type Distribution,
  type Incident,
  type Overview,
  type Route,
} from "./model";
import "./deliverymetrics.css";

const maxAge = 30_000;

export default function DeliveryMetrics({ user }: { user: User }) {
  const [route, setRoute] = useState(() => routeFrom(location.hash));
  useEffect(() => {
    const on = () => {
      if (isRoute(location.hash)) setRoute(routeFrom(location.hash));
    };
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  const go = (next: Partial<Route>, push = false) => {
    const r = { ...route, ...next };
    history[push ? "pushState" : "replaceState"](null, "", routeHash(r));
    setRoute(r);
  };
  const read = useList<Overview>("/delivery-metrics" + query(route), {
    maxAge,
    isEmpty: () => false,
  });
  const o = read.data;
  const manage = o?.manage ?? user.role === "admin";
  const views: Record<string, () => React.ReactNode> = {
    overview: () => (
      <ListState read={read} loading="Loading delivery metrics…" empty={null}>
        {o && <Numbers o={o} go={go} />}
      </ListState>
    ),
    deployments: () => <Deployments route={route} go={go} />,
    incidents: () => <Incidents route={route} />,
    services: () => <Services manage={manage} />,
    sources: () => <Sources />,
    settings: () => <SettingsForm manage={manage} />,
  };
  const tab =
    views[route.tab] && (route.tab !== "sources" || manage)
      ? route.tab
      : "overview";
  const select = (
    label: string,
    key: "service" | "team" | "environment",
    all: string,
    options: [string, string][],
  ) => (
    <label>
      <span>{label}</span>
      <select
        value={route[key]}
        onChange={(e) => go({ [key]: e.target.value })}
      >
        <option value="">{all}</option>
        {route[key] && !options.some(([v]) => v === route[key]) && (
          <option value={route[key]}>
            {key === "service" ? "Chosen Service" : route[key]}
          </option>
        )}
        {options.map(([v, name]) => (
          <option key={v} value={v}>
            {name}
          </option>
        ))}
      </select>
    </label>
  );
  return (
    <>
      <SectionTitle
        helpDoc="delivery-metrics"
        eyebrow="AUTOMATION"
        title="Delivery Metrics"
        description="How often services are deployed, how long a change takes, how many deployments fail and how long restoring service takes."
      />
      {["overview", "deployments", "incidents"].includes(tab) && (
        <div className="dm-bar" role="group" aria-label="What to measure">
          <label>
            <span>Period</span>
            <select
              value={route.days}
              onChange={(e) => go({ days: e.target.value })}
            >
              {periods.map(([d, name]) => (
                <option key={d} value={d}>
                  {name}
                </option>
              ))}
            </select>
          </label>
          {select(
            "Service",
            "service",
            "All Services",
            (o?.services ?? []).map((s) => [s.id, s.name]),
          )}
          {select(
            "Team",
            "team",
            "All Teams",
            (o?.teams ?? []).map((t) => [t, t]),
          )}
          {select(
            "Environment",
            "environment",
            "Production",
            (o?.environments ?? []).map((t) => [t, t]),
          )}
          {tab === "deployments" && (
            <a
              className="button"
              href={"/api/delivery-metrics/export" + query(route)}
              download
            >
              Export CSV
            </a>
          )}
        </div>
      )}
      <Tabs
        label="Delivery Metrics"
        active={tab}
        onChange={(tab) => go({ tab })}
        tabs={[
          { id: "overview", label: "Overview" },
          {
            id: "deployments",
            label: "Deployments",
            badge: knownCount(read, o?.summary.failure.count),
          },
          {
            id: "incidents",
            label: "Incidents",
            badge: knownCount(read, o?.summary.incidents),
          },
          { id: "services", label: "Services" },
          ...(manage ? [{ id: "sources", label: "Webhook Sources" }] : []),
          { id: "settings", label: "Settings" },
        ]}
      >
        {views[tab]()}
      </Tabs>
    </>
  );
}

function Numbers({
  o,
  go,
}: {
  o: Overview;
  go: (next: Partial<Route>, push?: boolean) => void;
}) {
  const s = o.summary;
  if (!s.failure.count && !s.incidents)
    return (
      <Empty title="No Deployments In This Period">
        Deployments of stacks and GitOps syncs count on their own. Other
        pipelines report theirs through a webhook source.
      </Empty>
    );
  const show = (tab: string, metric = "") => go({ tab, metric }, true);
  const labels = o.trend.map((p) =>
    formatDate(p.start, {
      month: "short",
      day: o.unit === "month" ? undefined : "numeric",
      timeZone: o.timezone,
    }),
  );
  const [unit, size] = scale(o.trend.map((p) => p.leadP50));
  const per = { day: "Day", week: "Week", month: "Month" }[o.unit];
  return (
    <>
      <MetricStrip label="Delivery metrics" items={deliveryItems(s)} />
      <p className="muted small">
        Medians over the period, against the same length before it. Ranges are
        reference guidance, shown from five events.
      </p>
      <div className="dm-charts">
        <Panel
          title={`Deployments By ${per}`}
          action={
            <button type="button" onClick={() => show("deployments")}>
              Show Deployments
            </button>
          }
        >
          <BarChart
            label={`Deployments by ${o.unit}`}
            categories={labels}
            series={[
              {
                label: "Deployments",
                values: o.trend.map((p) => p.deployments),
              },
              {
                label: "Failed Changes",
                values: o.trend.map((p) => p.failed),
              },
            ]}
          />
        </Panel>
        <Panel
          title={`Median Lead Time By ${per}, In ${unit[0].toUpperCase()}${unit.slice(1)}`}
        >
          <BarChart
            label={`Median lead time by ${o.unit}`}
            unit={unit}
            categories={labels}
            series={[
              {
                label: "Lead Time",
                values: o.trend.map((p) =>
                  p.leadP50 === null
                    ? null
                    : Number((p.leadP50 / size).toFixed(1)),
                ),
              },
            ]}
          />
        </Panel>
        <Spread
          title="Lead Time Spread"
          d={o.lead}
          noun="Deployments"
          button="Show Deployments"
          onShow={() => show("deployments", "lead")}
        />
        <Spread
          title="Time To Restore Spread"
          d={o.restore}
          noun="Incidents"
          button="Show Incidents"
          onShow={() => show("incidents")}
        />
      </div>
      <Panel title="Services" flush>
        <TableWrap label="Services">
          <table>
            <thead>
              <tr>
                <th scope="col">Service</th>
                <th scope="col">Deployments</th>
                <th scope="col">Lead Time</th>
                <th scope="col">Failed Changes</th>
                <th scope="col">Time To Restore</th>
              </tr>
            </thead>
            <tbody>
              {o.services.map((x) => (
                <tr key={x.id}>
                  <th scope="row">
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => go({ service: x.id }, true)}
                    >
                      {x.name}
                    </button>
                    <small>
                      {[x.team, x.environment].filter(Boolean).join(", ")}
                    </small>
                  </th>
                  <td>{x.summary.deployments}</td>
                  <td>{span(x.summary.lead.value)}</td>
                  <td>
                    {x.summary.failed} of {x.summary.failure.count}
                  </td>
                  <td>{span(x.summary.restore.value)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
    </>
  );
}

function Spread({
  title,
  d,
  noun,
  button,
  onShow,
}: {
  title: string;
  d: Distribution;
  noun: string;
  button: string;
  onShow: () => void;
}) {
  return (
    <Panel
      title={title}
      action={
        <button type="button" onClick={onShow}>
          {button}
        </button>
      }
    >
      {d.count ? (
        <>
          <p>
            Half within {span(d.p50)}, three quarters within {span(d.p75)}, nine
            in ten within {span(d.p90)}. The longest took {span(d.max)}.
          </p>
          <BarChart
            label={title}
            categories={d.buckets.map((b) => b.label)}
            series={[{ label: noun, values: d.buckets.map((b) => b.count) }]}
          />
        </>
      ) : (
        <p className="chart-empty">Nothing to chart yet.</p>
      )}
    </Panel>
  );
}

const metrics: [string, string][] = [
  ["", "All"],
  ["frequency", "Succeeded"],
  ["lead", "With A Lead Time"],
  ["failed", "Failed Changes"],
];

function Deployments({
  route,
  go,
}: {
  route: Route;
  go: (next: Partial<Route>) => void;
}) {
  const read = useList<{ total: number; items: Deployment[] }>(
    "/delivery-metrics/deployments" + query(route, { metric: route.metric }),
    { maxAge, isEmpty: (l) => l.total === 0 },
  );
  const l = read.data;
  return (
    <>
      <div className="dm-bar">
        <label>
          <span>Show</span>
          <select
            value={route.metric}
            onChange={(e) => go({ metric: e.target.value })}
          >
            {metrics.map(([v, name]) => (
              <option key={v} value={v}>
                {name}
              </option>
            ))}
          </select>
        </label>
      </div>
      <ListState
        read={read}
        loading="Loading deployments…"
        empty={
          <Empty title="No Deployments Match">
            Choose a longer period or another environment.
          </Empty>
        }
      >
        {l && (
          <>
            <TableWrap label="Deployments">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Service</th>
                    <th scope="col">Finished</th>
                    <th scope="col">Result</th>
                    <th scope="col">Lead Time</th>
                    <th scope="col">Commit</th>
                    <th scope="col">Source</th>
                  </tr>
                </thead>
                <tbody>
                  {l.items.map((d) => (
                    <tr key={d.id}>
                      <th scope="row">
                        {d.service}
                        <small>
                          {[d.team, d.environment].filter(Boolean).join(", ")}
                        </small>
                      </th>
                      <td title={formatDateTime(d.at)}>
                        <Ago at={d.at} />
                      </td>
                      <td>
                        <Status
                          tone={
                            d.state === "failed"
                              ? "bad"
                              : d.failures.length
                                ? "warn"
                                : "good"
                          }
                        >
                          {d.state === "failed" ? "Failed" : "Succeeded"}
                        </Status>
                        <small>
                          {[
                            ...(d.rollback ? ["Rollback"] : []),
                            ...(d.hotfix ? ["Hotfix"] : []),
                            ...d.failures
                              .filter((f) => f !== "failed")
                              .map((f) => failureLabels[f] ?? f),
                          ].join(", ")}
                        </small>
                      </td>
                      <td>
                        {d.leadSeconds === null
                          ? d.repeat
                            ? "Same commit again"
                            : d.rollback || d.state === "failed"
                              ? "Not counted"
                              : "Not known"
                          : span(d.leadSeconds)}
                      </td>
                      <td>
                        {d.commit ? (
                          <code>{d.commit.slice(0, 8)}</code>
                        ) : (
                          "None"
                        )}
                      </td>
                      <td>
                        {d.source === "core" ? "WeManageIt" : d.source}
                        {d.url && (
                          <small>
                            <a
                              href={d.url}
                              target="_blank"
                              rel="noopener noreferrer"
                            >
                              {d.source === "core"
                                ? "Open Commit"
                                : "Open Deployment"}
                            </a>
                          </small>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
            {l.total > l.items.length && (
              <p className="muted small">
                The newest {l.items.length} of {l.total}. The export has all of
                them.
              </p>
            )}
          </>
        )}
      </ListState>
    </>
  );
}

function Incidents({ route }: { route: Route }) {
  const read = useList<{ total: number; items: Incident[] }>(
    "/delivery-metrics/incidents" + query(route, { open: "true" }),
    { maxAge, isEmpty: (l) => l.total === 0 },
  );
  return (
    <ListState
      read={read}
      loading="Loading incidents…"
      empty={
        <Empty title="No Incidents In This Period">
          Incidents count when they are restored in the period, for the service
          they name.
        </Empty>
      }
    >
      {read.data && (
        <TableWrap label="Incidents">
          <table>
            <thead>
              <tr>
                <th scope="col">Incident</th>
                <th scope="col">Service</th>
                <th scope="col">Began</th>
                <th scope="col">Time To Restore</th>
                <th scope="col">After A Deployment</th>
              </tr>
            </thead>
            <tbody>
              {read.data.items.map((i, n) => (
                <tr key={i.id || n}>
                  <th scope="row">
                    {i.id
                      ? `#${i.number} ${i.title}`
                      : "Incident you may not open"}
                    <small>Severity {i.severity}</small>
                  </th>
                  <td>{i.service || "Not known"}</td>
                  <td title={formatDateTime(i.openedAt)}>
                    <Ago at={i.openedAt} />
                  </td>
                  <td>
                    {i.restoredAt ? (
                      span(i.restoreSeconds)
                    ) : (
                      <Status tone="warn">Not Restored Yet</Status>
                    )}
                  </td>
                  <td>{i.deploymentId ? "Yes" : "No"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </ListState>
  );
}
