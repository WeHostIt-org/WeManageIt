// Readiness (#readiness): how ready the services of the inventory are for
// production. The overview shows teams by tier, the most common gaps and
// what slipped this week; #readiness/<id> is one service (Scorecard.tsx);
// levels, checks and rules are in Manage.tsx.
import { Fragment, useEffect, useState } from "react";
import { Download, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { download } from "../inventory/shared";
import { Empty, ErrorBox, Field } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import ScoreBasis, { plural } from "../../components/ScoreBasis";
import { formatDateTime } from "../../lib/datetime";
import { ListState, ReadStatus } from "../../components/ListState";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { endExemption, ExemptionTable, Scorecard, Trend } from "./Scorecard";
import { ChecksView, RulesView, SettingsView } from "./Manage";
import {
  changeWords,
  isReadiness,
  missing,
  noFilters,
  queryOf,
  rankAt,
  routeFrom,
  serviceHref,
  teamWords,
  tierLabel,
  tierWords,
  toneOf,
  viewHref,
  withQuery,
  type Card,
  type Catalog,
  type Cell,
  type Exemption,
  type Filters,
  type Level,
  type Overview,
  type View,
} from "./model";
import "./readiness.css";

export default function Readiness({ admin }: { admin: boolean }) {
  const [route, setRoute] = useState(() => routeFrom(location.hash));
  useEffect(() => {
    const follow = () => {
      if (isReadiness(location.hash)) setRoute(routeFrom(location.hash));
    };
    addEventListener("hashchange", follow);
    return () => removeEventListener("hashchange", follow);
  }, []);
  // Replaced rather than pushed, so typing does not fill the history.
  const filter = (filters: Filters) => {
    history.replaceState(null, "", viewHref("services", filters));
    setRoute({ ...route, filters });
  };
  return (
    <div className="workspace-page">
      {route.service ? (
        <Scorecard key={route.service} id={route.service} />
      ) : (
        <Fleet
          admin={admin}
          view={route.view}
          filters={route.filters}
          onFilter={filter}
        />
      )}
    </div>
  );
}

const allViews: [View, string][] = [
  ["overview", "Overview"],
  ["services", "Services"],
  ["exemptions", "Exemptions"],
  ["rules", "Rules"],
  ["checks", "Custom Checks"],
  ["settings", "Levels and Weights"],
];

function Fleet({
  admin,
  view,
  filters,
  onFilter,
}: {
  admin: boolean;
  view: View;
  filters: Filters;
  onFilter: (f: Filters) => void;
}) {
  const overview = useList<Overview>("/readiness/overview", {
    maxAge: 60_000,
    isEmpty: (o) => o.services === 0,
  });
  const read = useList<Catalog>("/readiness/checks", { isEmpty: () => false });
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const catalog = read.data ?? null;
  const manage = !!catalog?.manage;
  const act = (what: string, run: () => Promise<unknown>) => {
    setBusy(what);
    setError("");
    run()
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(""));
  };
  const tabs = manage ? allViews : allViews.slice(0, 3);
  const active = tabs.some(([id]) => id === view) ? view : "overview";
  const at = overview.data?.collectedAt;
  return (
    <>
      <ResourceHeader
        crumbs={[{ label: "Infrastructure" }, { label: "Readiness" }]}
        title="Readiness"
        meta={
          at ? (
            <>
              Evaluated <Ago at={at} />
            </>
          ) : undefined
        }
        actions={
          <>
            <button
              type="button"
              disabled={!!busy || !overview.data?.services}
              onClick={() =>
                act("export", () =>
                  download(
                    withQuery(
                      "/readiness/export",
                      queryOf(active === "services" ? filters : {}),
                    ),
                    "readiness.csv",
                  ),
                )
              }
            >
              <Download size={16} aria-hidden="true" /> Export
            </button>
            {manage && (
              <button
                type="button"
                disabled={!!busy}
                onClick={() =>
                  act("evaluate", async () => {
                    await api("/readiness/evaluate", "POST");
                    await overview.retry();
                  })
                }
              >
                <RefreshCw size={16} aria-hidden="true" />{" "}
                {busy === "evaluate" ? "Evaluating…" : "Evaluate Now"}
              </button>
            )}
          </>
        }
      />
      <HelpTip className="help-text" doc="readiness">
        A scorecard rates each service of the inventory with checks such as an
        owner, monitoring and a tested backup.
      </HelpTip>
      <ErrorBox error={error} />
      <Tabs
        label="Readiness views"
        tabs={tabs.map(([id, label]) => ({ id, label }))}
        active={active}
        onChange={(id) => (location.hash = viewHref(id as View))}
      >
        {active === "overview" && (
          <>
            <ReadStatus read={overview} />
            <ListState
              read={overview}
              status={false}
              loading="Loading readiness…"
              empty={<NoServices />}
            >
              {overview.data && <OverviewPanels o={overview.data} />}
            </ListState>
          </>
        )}
        {active === "services" && (
          <ServicesView
            filters={filters}
            onFilter={onFilter}
            teams={overview.data?.teams ?? []}
            catalog={catalog}
          />
        )}
        {active === "exemptions" && <ExemptionsView manage={manage} />}
        {catalog && active === "rules" && <RulesView levels={catalog.levels} />}
        {catalog && active === "checks" && (
          <ChecksView
            catalog={catalog}
            admin={admin}
            onChanged={() => void read.retry()}
          />
        )}
        {catalog && active === "settings" && (
          <SettingsView
            checks={catalog.checks}
            onSaved={() => {
              void read.retry();
              void overview.retry();
            }}
          />
        )}
      </Tabs>
    </>
  );
}

const NoServices = () => (
  <Empty title="No Services Yet" action={<a href="#Inventory">Inventory</a>}>
    Add a service in the inventory and connect what it is made of. Its scorecard
    shows here after the next evaluation.
  </Empty>
);

const count = (n: number) => `${n} ${n === 1 ? "service" : "services"}`;

export function OverviewPanels({ o }: { o: Overview }) {
  return (
    <>
      <MetricStrip
        label="Readiness of all services"
        items={[
          {
            label: "Average Score",
            value: `${o.score} of 100`,
            detail: count(o.services),
          },
          ...o.levels.map((l) => ({
            label: l.name,
            value: String(l.services),
            detail: `From a score of ${l.score}`,
          })),
          {
            label: "Below a Rule",
            value: String(o.below),
            ...(o.below
              ? {
                  level: "critical" as const,
                  note: "Rules not met",
                  link: {
                    href: viewHref("services", { below: true }),
                    label: "Show Services",
                  },
                }
              : {}),
          },
        ]}
      />
      <ScoreBasis
        basis={{
          source: "The inventory, and what WeManageIt knows of each service",
          counted: `${count(o.services)} you can see`,
          leftOut: "Checks that do not apply, and exempt checks",
          period: o.collectedAt
            ? `The evaluation of ${formatDateTime(o.collectedAt)}`
            : "Not evaluated yet",
          how: "Each service scores the weight of the checks it meets out of those that apply, and this is the average of the services. A check that is unknown counts as not met.",
        }}
        links={[
          { label: "Show Services", href: viewHref("services") },
          ...(o.below > 0
            ? [
                {
                  label: `Show ${plural(o.below, "Service")} Below a Rule`,
                  href: viewHref("services", { below: true }),
                },
              ]
            : []),
        ]}
      />
      <Panel title="Average Score by Team and Tier" flush>
        <Heatmap o={o} />
      </Panel>
      <div className="rd-columns">
        <Panel title="Top Gaps">
          {o.gaps.length ? (
            <ol className="rd-gaps">
              {o.gaps.map((g) => (
                <li key={g.check}>
                  <a href={viewHref("services", { check: g.check })}>
                    {g.name}
                  </a>
                  <span className="rd-detail">
                    Not met by {g.services} of {count(g.applies)}
                  </span>
                  <span className="rd-bar" aria-hidden="true">
                    <span
                      style={{
                        width: `${(100 * g.services) / (g.applies || 1)}%`,
                      }}
                    />
                  </span>
                </li>
              ))}
            </ol>
          ) : (
            <p className="muted">Every check that applies is met.</p>
          )}
        </Panel>
        <Panel title="Slipped This Week">
          {o.slipped.length ? (
            <ul className="rd-gaps">
              {o.slipped.map((s) => (
                <li key={s.id}>
                  <a href={serviceHref(s.id)}>{s.name}</a>
                  <span>
                    Score {s.from} to {s.to}
                    {s.fromLevel !== s.toLevel &&
                      `, ${s.fromLevel || "no level"} to ${s.toLevel || "no level"}`}
                  </span>
                  {s.lost.length > 0 && (
                    <span className="rd-detail">Lost: {s.lost.join(", ")}</span>
                  )}
                </li>
              ))}
            </ul>
          ) : (
            <p className="muted">No service is worse than a week ago.</p>
          )}
        </Panel>
      </div>
      <Panel title="Average Score Over Time">
        <Trend points={o.trend} label="The average score" />
      </Panel>
    </>
  );
}

/** Heatmap is a table of average scores, teams down and tiers across. Each
 * cell opens its services. */
export function Heatmap({ o }: { o: Overview }) {
  const cell = (c: Cell | undefined, f: Partial<Filters>, what: string) =>
    c ? (
      <td
        className={
          "rd-heat " + toneOf(rankAt(c.score, o.levels), o.levels.length)
        }
      >
        <a href={viewHref("services", f)}>
          <strong>{c.score}</strong>
          <span className="rd-detail">
            {count(c.services)}
            {c.below > 0 && `, ${c.below} below a rule`}
          </span>
          <span className="sr-only">, {what}</span>
        </a>
      </td>
    ) : (
      <td className="muted">—</td>
    );
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Average score by team and tier"
    >
      <table className="rd-table">
        <thead>
          <tr>
            <th scope="col">Team</th>
            {o.tiers.map((t) => (
              <th scope="col" key={t.tier}>
                {tierLabel(t.tier)}
              </th>
            ))}
            <th scope="col">All Tiers</th>
          </tr>
        </thead>
        <tbody>
          {o.teams.map((team) => {
            const owner = team.ownerId || "none";
            const name = teamWords(team);
            return (
              <tr key={owner}>
                <th scope="row">{name}</th>
                {o.tiers.map((t) => (
                  <Fragment key={t.tier}>
                    {cell(
                      o.heatmap.find(
                        (c) => c.ownerId === team.ownerId && c.tier === t.tier,
                      ),
                      { owner, tier: String(t.tier) },
                      `${name}, ${tierWords(t.tier)}`,
                    )}
                  </Fragment>
                ))}
                {cell(team, { owner }, `${name}, all tiers`)}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function ServicesView({
  filters: f,
  onFilter,
  teams,
  catalog,
}: {
  filters: Filters;
  onFilter: (f: Filters) => void;
  teams: Cell[];
  catalog: Catalog | null;
}) {
  const read = useList<Card[]>(
    withQuery("/readiness/services", queryOf({ ...f, q: "" })),
    { keep: "readiness-services" },
  );
  const q = f.q.trim().toLowerCase();
  const shown = (read.data ?? []).filter((c) =>
    c.name.toLowerCase().includes(q),
  );
  const none = (
    <Empty
      title="No Services Match"
      action={
        <button type="button" onClick={() => onFilter(noFilters)}>
          Clear Filters
        </button>
      }
    >
      No service matches these filters.
    </Empty>
  );
  return (
    <>
      <ServiceFilters
        filters={f}
        teams={teams}
        catalog={catalog}
        onChange={onFilter}
      />
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading scorecards…"
        empty={queryOf(f).toString() ? none : <NoServices />}
      >
        <Panel title="Services" meta={String(shown.length)} flush>
          {shown.length ? (
            <CardTable cards={shown} levels={catalog?.levels ?? []} />
          ) : (
            none
          )}
        </Panel>
      </ListState>
    </>
  );
}

export function ServiceFilters({
  filters: f,
  teams,
  catalog,
  onChange,
}: {
  filters: Filters;
  teams: Cell[];
  catalog: Catalog | null;
  onChange: (f: Filters) => void;
}) {
  const pick = (
    label: string,
    key: "owner" | "tier" | "level" | "check",
    any: string,
    options: [string, string][],
  ) => (
    <Field label={label}>
      <select
        value={f[key]}
        onChange={(e) => onChange({ ...f, [key]: e.target.value })}
      >
        <option value="">{any}</option>
        {options.map(([id, name]) => (
          <option key={id} value={id}>
            {name}
          </option>
        ))}
      </select>
    </Field>
  );
  const levels = (catalog?.levels ?? []).map((l): [string, string] => [
    l.id,
    l.name,
  ]);
  const checks = (catalog?.checks ?? []).filter((c) => c.weight > 0);
  return (
    <div className="rd-filters" role="search" aria-label="Filter services">
      <Field label="Search">
        <input
          type="search"
          value={f.q}
          onChange={(e) => onChange({ ...f, q: e.target.value })}
        />
      </Field>
      {pick(
        "Team",
        "owner",
        "All Teams",
        teams.map((t) => [t.ownerId || "none", teamWords(t)]),
      )}
      {pick(
        "Tier",
        "tier",
        "All Tiers",
        [1, 2, 3, 4, 0].map((t) => [String(t), tierLabel(t)]),
      )}
      {pick("Level", "level", "All Levels", [...levels, ["none", "No Level"]])}
      {pick(
        "Does Not Meet",
        "check",
        "Any Check",
        checks.map((c) => [c.key, c.name]),
      )}
      <label className="check">
        <input
          type="checkbox"
          checked={f.below}
          onChange={(e) => onChange({ ...f, below: e.target.checked })}
        />
        Below a rule only
      </label>
    </div>
  );
}

export function CardTable({
  cards,
  levels,
}: {
  cards: Card[];
  levels: Level[];
}) {
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Services and their scores"
    >
      <table className="rd-table">
        <thead>
          <tr>
            <th scope="col">Service</th>
            <th scope="col">Team</th>
            <th scope="col">Tier</th>
            <th scope="col" className="num">
              Score
            </th>
            <th scope="col">Level</th>
            <th scope="col">Missing</th>
          </tr>
        </thead>
        <tbody>
          {cards.map((c) => (
            <CardRow key={c.id} card={c} levels={levels.length} />
          ))}
        </tbody>
      </table>
    </div>
  );
}

function CardRow({ card: c, levels }: { card: Card; levels: number }) {
  const gaps = missing(c);
  const more = gaps.length > 3 ? ` and ${gaps.length - 3} more` : "";
  return (
    <tr>
      <th scope="row">
        <a href={serviceHref(c.id)}>{c.name}</a>
        {c.shortfalls.length > 0 && (
          <span className="rd-detail">
            <Status tone="bad">
              Below {c.shortfalls[0].level}
              {c.shortfalls.some((x) => x.blocks) && ", deployments blocked"}
            </Status>
          </span>
        )}
      </th>
      <td>{teamWords(c)}</td>
      <td>{tierWords(c.tier)}</td>
      <td className="num">
        {c.score}
        {!!c.change && (
          <span className="rd-detail">{changeWords(c.change)}</span>
        )}
      </td>
      <td>
        <Status tone={toneOf(c.rank, levels)}>
          {c.level?.name ?? "No Level"}
        </Status>
      </td>
      <td>
        {gaps
          .slice(0, 3)
          .map((g) => g.name)
          .join(", ") + more || "Nothing"}
      </td>
    </tr>
  );
}

function ExemptionsView({ manage }: { manage: boolean }) {
  const [state, setState] = useState("active");
  const [error, setError] = useState("");
  const read = useList<Exemption[]>(
    "/readiness/exemptions" + (state ? `?state=${state}` : ""),
    { keep: "readiness-exemptions" },
  );
  const end = (e: Exemption) =>
    endExemption(e, e.service || "the service")
      .then((done) => {
        setError("");
        if (done) void read.retry();
      })
      .catch((x) => setError(message(x)));
  const list = read.data ?? [];
  return (
    <>
      <div className="rd-filters">
        <Field label="State">
          <select value={state} onChange={(e) => setState(e.target.value)}>
            <option value="active">In Force</option>
            <option value="expired">Expired</option>
            <option value="ended">Ended</option>
            <option value="">All</option>
          </select>
        </Field>
      </div>
      <ErrorBox error={error} />
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading exemptions…"
        empty={
          <Empty title="No Exemptions">
            People who manage readiness can exempt a service from a check on its
            scorecard.
          </Empty>
        }
      >
        <Panel title="Exemptions" meta={String(list.length)} flush>
          <ExemptionTable
            list={list}
            service={(e) => (
              <a href={serviceHref(e.serviceId)}>{e.service || "Service"}</a>
            )}
            onEnd={manage ? (e) => void end(e) : undefined}
          />
        </Panel>
      </ListState>
    </>
  );
}
