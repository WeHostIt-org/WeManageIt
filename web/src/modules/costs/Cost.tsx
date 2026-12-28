import { LoadingPlaceholder } from "../../components/Skeleton";
// The Cost view: what the fleet costs by Server, Stack, provider, tag and
// Environment, with budgets, manual costs and settings (docs/COST.md).
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Download,
  Plus,
  RefreshCw,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import BarChart from "../../components/BarChart";
import {
  allocations,
  amount,
  basisText,
  budgetScopes,
  cadenceText,
  categories,
  changeText,
  forbidden,
  formatMoney,
  isAmount,
  isMonth,
  levelText,
  levelTone,
  manualTargets,
  monthName,
  optionsOf,
  ratesNote,
  shiftMonth,
  sourceState,
  trendBars,
  breakdownTitle,
  unattachedRef,
  type Breakdown,
  type Budget,
  type BudgetList,
  type BudgetState,
  type CostItem,
  type CostOptions,
  type CostPart,
  type CostRow,
  type CostSettings,
  type CostSummary,
  type ManualCost,
  type Money,
  type RateOverride,
  type ServerCost,
  type StackCost,
  type TrendMonth,
} from "./model";
import { HelpTip } from "../../components/HelpTip";
import { AIHelperButton } from "../ai/assistant/AIHelp";
import { NotSetUp, NothingFound } from "../../components/SetupChecklist";
import { costSteps } from "../../lib/setupsteps";
import CostBasis, { sourceCounts } from "./CostBasis";
import { SettingScope } from "../../components/SettingsSection";
import { titleCase } from "../../lib/workspaces";

const noAccess =
  "You need the View Costs right to see costs. An administrator can grant it under Access.";

function thisMonth() {
  const d = new Date();
  return `${d.getUTCFullYear()}-${String(d.getUTCMonth() + 1).padStart(2, "0")}`;
}

// dimensions are the breakdown tabs and what they are called.
const dimensions: Record<string, [string, string]> = {
  servers: ["server", "Server"],
  stacks: ["stack", "Stack"],
  providers: ["provider", "Provider"],
  tags: ["tag", "Tag"],
  environments: ["environment", "Environment"],
  unattached: ["unattached", "Cost"],
};

/** CostPage is the fleet's Cost view. */
export default function CostPage({
  onOpenServer,
  onOpenStack,
}: {
  onOpenServer: (id: string) => void;
  onOpenStack: (id: string) => void;
}) {
  const [tab, setTab] = useState("overview"),
    [month, setMonth] = useState(thisMonth()),
    [summary, setSummary] = useState<CostSummary | null>(null),
    [trend, setTrend] = useState<TrendMonth[]>([]),
    [error, setError] = useState(""),
    [editing, setEditing] = useState(false);
  const load = useCallback(async () => {
    try {
      const [s, t] = await Promise.all([
        api<CostSummary>(`/costs/summary?month=${month}`),
        api<TrendMonth[]>("/costs/trend?months=13"),
      ]);
      setSummary(s);
      setTrend(t);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [month]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/costs"], load, { dirty: () => editing });
  if (error && forbidden(error))
    return (
      <>
        <SectionTitle
          helpDoc="costs"
          eyebrow="OVERVIEW"
          title="Cost"
          description="What your Servers, Stacks and providers cost."
        />
        <Empty title="No Access to Costs">{noAccess}</Empty>
      </>
    );
  const manage = summary?.canManage ?? false;
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "servers", label: "Servers" },
    { id: "stacks", label: "Stacks" },
    ...(manage
      ? [
          { id: "providers", label: "Providers" },
          { id: "tags", label: "Tags" },
          { id: "environments", label: "Environments" },
          { id: "unattached", label: "Unattached" },
        ]
      : []),
    {
      id: "budgets",
      label: "Budgets",
      badge:
        summary && summary.budgets.exceeded + summary.budgets.warning > 0
          ? summary.budgets.exceeded + summary.budgets.warning
          : undefined,
    },
    ...(manage
      ? [
          { id: "manual", label: "Manual Costs" },
          { id: "settings", label: "Settings" },
        ]
      : []),
  ];
  const current = month === thisMonth();
  return (
    <>
      <SectionTitle
        helpDoc="costs"
        eyebrow="OVERVIEW"
        title="Cost"
        description="What your Servers, Stacks and providers cost, from provider plugins and manual costs, excluding tax."
        action={
          <span className="inv-actions">
            <button
              type="button"
              aria-label="Previous month"
              onClick={() => setMonth(shiftMonth(month, -1))}
            >
              <ChevronLeft size={16} aria-hidden="true" />
            </button>
            <span aria-live="polite">{monthName(month)}</span>
            <button
              type="button"
              aria-label="Next month"
              disabled={current}
              onClick={() => setMonth(shiftMonth(month, 1))}
            >
              <ChevronRight size={16} aria-hidden="true" />
            </button>
            {manage && (
              <a
                className="button"
                href={`/api/costs/lines?month=${month}&format=csv`}
                download
              >
                <Download size={16} aria-hidden="true" /> Export CSV
              </a>
            )}
            <AIHelperButton helper="cost_spike" node="overview/cost" />
          </span>
        }
      />
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {summary && (
        <>
          <MetricStrip
            label={`Costs for ${monthName(month)}`}
            items={[
              {
                label: current ? "Month to Date" : "Spend",
                value: formatMoney(summary.spend),
              },
              {
                label: "Forecast",
                value: formatMoney(summary.forecast),
                detail: current ? "For the whole month" : "Final",
              },
              { label: "Last Month", value: formatMoney(summary.lastMonth) },
              ...(summary.restricted
                ? []
                : [
                    {
                      label: "Unattached",
                      value: formatMoney(summary.unattached),
                      detail: "Not tied to a Server",
                    },
                  ]),
            ]}
          />
          {summary.rates && (
            <p className="muted small">{ratesNote(summary.rates)}</p>
          )}
          {summary.missing.length > 0 && (
            <div className="notice" role="status">
              No exchange rate for {summary.missing.join(", ")}: those costs are
              left out of the totals. Add a rate override under Settings.
            </div>
          )}
          {summary.restricted && (
            <p className="muted">
              You see the costs of the Servers and Stacks you can open; shared
              and account costs are left out.
            </p>
          )}
        </>
      )}
      <Tabs label="Cost views" tabs={tabs} active={tab} onChange={setTab}>
        {tab === "overview" && summary && (
          <Overview
            summary={summary}
            trend={trend}
            onOpenServer={onOpenServer}
            onOpenStack={onOpenStack}
            onChanged={load}
            onTab={setTab}
          />
        )}
        {dimensions[tab] && (
          <BreakdownTab
            by={dimensions[tab][0]}
            noun={dimensions[tab][1]}
            month={month}
            manage={manage}
            onOpenServer={onOpenServer}
            onOpenStack={onOpenStack}
            onEditing={setEditing}
          />
        )}
        {tab === "budgets" && <Budgets onEditing={setEditing} />}
        {tab === "manual" && manage && <ManualCosts onEditing={setEditing} />}
        {tab === "settings" && manage && <SettingsTab onEditing={setEditing} />}
      </Tabs>
    </>
  );
}

function Overview({
  summary,
  trend,
  onOpenServer,
  onOpenStack,
  onChanged,
  onTab,
}: {
  summary: CostSummary;
  trend: TrendMonth[];
  onTab: (tab: string) => void;
  onOpenServer: (id: string) => void;
  onOpenStack: (id: string) => void;
  onChanged: () => void;
}) {
  const chart = trendBars(trend);
  if (amount(summary.spend) === 0 && amount(summary.lastMonth) === 0) {
    const { plugins } = sourceCounts(summary.sources),
      manual = summary.sources
        .filter((s) => s.kind === "manual")
        .reduce((n, s) => n + s.lines, 0);
    if (!summary.canManage)
      return (
        <Empty title="No Costs Yet">
          <HelpTip as="span" doc="costs">
            Costs come from provider plugins that report them and from manual
            costs an administrator adds.
          </HelpTip>
        </Empty>
      );
    return plugins + manual === 0 ? (
      <NotSetUp
        title="No Source of Costs Yet"
        steps={costSteps(
          { plugins, manual, currency: summary.currency },
          { manual: () => onTab("manual"), settings: () => onTab("settings") },
        )}
      >
        Costs come from provider plugins that report them and from manual costs
        you add.
      </NotSetUp>
    ) : (
      <>
        <NothingFound title="No Costs in These Months">
          The sources are set up and reported nothing for{" "}
          {monthName(summary.month)} or the month before.
        </NothingFound>
        <CostBasis summary={summary} onTab={onTab} />
      </>
    );
  }
  return (
    <div className="workspace-columns">
      <CostBasis summary={summary} onTab={onTab} />
      <Panel title="Trend" meta="Last 13 months">
        <BarChart
          categories={chart.categories}
          series={chart.series}
          unit={summary.currency}
          label="Monthly spend"
        />
      </Panel>
      <RowsPanel
        title="Top Servers"
        rows={summary.topServers}
        noun="Server"
        onOpen={(r) => r.serverId && onOpenServer(r.serverId)}
      />
      <RowsPanel
        title="Top Stacks"
        rows={summary.topStacks}
        noun="Stack"
        onOpen={(r) => r.stackId && onOpenStack(r.stackId)}
      />
      <RowsPanel
        title="Biggest Changes"
        rows={summary.changes}
        noun="Cost"
        meta="Forecast against last month"
      />
      {!summary.restricted && (
        <Sources summary={summary} onChanged={onChanged} />
      )}
    </div>
  );
}

function RowsPanel({
  title,
  rows,
  noun,
  meta,
  onOpen,
}: {
  title: string;
  rows: CostRow[];
  noun: string;
  meta?: string;
  onOpen?: (r: CostRow) => void;
}) {
  return (
    <Panel title={title} meta={meta} flush>
      {rows.length === 0 ? (
        <p className="panel-text">Nothing this month.</p>
      ) : (
        <TableWrap>
          <table aria-label={title}>
            <thead>
              <tr>
                <th>{titleCase(noun)}</th>
                <th>Spend</th>
                <th>Forecast</th>
                <th>Change</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.key}>
                  <td>
                    <RowName row={r} onOpen={onOpen} />
                  </td>
                  <td>{formatMoney(r.spend)}</td>
                  <td>{formatMoney(r.forecast)}</td>
                  <td>{changeText(r.change, r.lastMonth)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

function RowName({
  row,
  onOpen,
}: {
  row: CostRow;
  onOpen?: (r: CostRow) => void;
}) {
  const label =
    row.server && row.stackId ? `${row.label} on ${row.server}` : row.label;
  return onOpen && (row.serverId || row.stackId) ? (
    <button type="button" className="link-button" onClick={() => onOpen(row)}>
      {label}
    </button>
  ) : (
    <>
      {label}
      {row.account && <small className="muted"> · account</small>}
    </>
  );
}

function Sources({
  summary,
  onChanged,
}: {
  summary: CostSummary;
  onChanged: () => void;
}) {
  const [busy, setBusy] = useState(""),
    [error, setError] = useState("");
  async function refresh(id: string) {
    setBusy(id);
    try {
      await api(`/costs/sources/${encodeURIComponent(id)}/refresh`, "POST");
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <Panel title="Sources" meta="Plugins are read every few hours" flush>
      <ErrorBox error={error} />
      <TableWrap>
        <table aria-label="Cost sources">
          <thead>
            <tr>
              <th>Source</th>
              <th>State</th>
              <th>Lines</th>
              <th>Last Read</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {summary.sources.map((s) => {
              const [tone, text] = sourceState(s);
              return (
                <tr key={s.id}>
                  <td>{s.label}</td>
                  <td>
                    <Status tone={tone}>{text}</Status>
                    {s.error && <small className="muted"> {s.error}</small>}
                    {s.invalid > 0 && (
                      <small className="muted">
                        {" "}
                        · {s.invalid} lines refused
                      </small>
                    )}
                  </td>
                  <td>{s.lines}</td>
                  <td>
                    {s.lastOk ? (
                      <Ago at={s.lastOk} />
                    ) : s.kind === "manual" ? (
                      "—"
                    ) : (
                      "Never"
                    )}
                  </td>
                  <td>
                    {summary.canManage &&
                      s.kind === "plugin" &&
                      s.state !== "removed" && (
                        <button
                          type="button"
                          disabled={busy === s.id}
                          onClick={() => void refresh(s.id)}
                        >
                          <RefreshCw size={16} aria-hidden="true" />{" "}
                          {busy === s.id ? "Reading…" : "Refresh"}
                        </button>
                      )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

function BreakdownTab({
  by,
  noun,
  month,
  manage,
  onOpenServer,
  onOpenStack,
  onEditing,
}: {
  by: string;
  noun: string;
  month: string;
  manage: boolean;
  onOpenServer: (id: string) => void;
  onOpenStack: (id: string) => void;
  onEditing: (v: boolean) => void;
}) {
  const [data, setData] = useState<Breakdown | null>(null),
    [error, setError] = useState(""),
    [query, setQuery] = useState(""),
    [assign, setAssign] = useState<CostRow | null>(null);
  const load = useCallback(async () => {
    try {
      setData(await api<Breakdown>(`/costs/breakdown?by=${by}&month=${month}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [by, month]);
  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => onEditing(!!assign), [assign, onEditing]);
  const { stale } = useLive(["api:/costs"], load, { dirty: () => !!assign });
  const rows = useMemo(() => {
    const q = query.trim().toLowerCase();
    return (data?.rows ?? []).filter(
      (r) => !q || (r.label + " " + (r.server ?? "")).toLowerCase().includes(q),
    );
  }, [data, query]);
  const open = (r: CostRow) =>
    r.stackId ? onOpenStack(r.stackId) : r.serverId && onOpenServer(r.serverId);
  const unattached = by === "unattached";
  return (
    <>
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {unattached && (
        <HelpTip doc="costs" className="muted">
          Costs WeManageIt could not tie to a Server. Assign to Server ties a
          resource's costs to a Server from now on.
        </HelpTip>
      )}
      {data && data.rows.length === 0 ? (
        <Empty title={`No ${breakdownTitle(by, noun)}`}>
          Nothing was spent in {monthName(month)} here.
        </Empty>
      ) : (
        data && (
          <Panel title={breakdownTitle(by, noun)} meta={monthName(month)} flush>
            <div className="toolbar">
              <input
                aria-label={`Filter by ${noun.toLowerCase()}`}
                placeholder="Filter"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>
            <TableWrap>
              <table aria-label={breakdownTitle(by, noun)}>
                <thead>
                  <tr>
                    <th>{titleCase(noun)}</th>
                    {unattached && <th>Source</th>}
                    <th>Spend</th>
                    <th>Forecast</th>
                    <th>Last Month</th>
                    <th>Change</th>
                    {unattached && manage && <th />}
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r) => (
                    <tr key={r.key}>
                      <td>
                        <RowName row={r} onOpen={open} />
                      </td>
                      {unattached && <td>{r.source}</td>}
                      <td>{formatMoney(r.spend)}</td>
                      <td>{formatMoney(r.forecast)}</td>
                      <td>{formatMoney(r.lastMonth)}</td>
                      <td>{changeText(r.change, r.lastMonth)}</td>
                      {unattached && manage && (
                        <td>
                          {unattachedRef(r.key) && (
                            <button type="button" onClick={() => setAssign(r)}>
                              Assign to Server
                            </button>
                          )}
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
        )
      )}
      {assign && (
        <AssignDialog
          row={assign}
          onClose={() => setAssign(null)}
          onDone={() => {
            setAssign(null);
            void load();
          }}
        />
      )}
    </>
  );
}

function useOptions() {
  const [options, setOptions] = useState<CostOptions | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<CostOptions>("/costs/options")
      .then(setOptions)
      .catch((e) => setError(message(e)));
  }, []);
  return { options, error };
}

function AssignDialog({
  row,
  onClose,
  onDone,
}: {
  row: CostRow;
  onClose: () => void;
  onDone: () => void;
}) {
  const { options, error: optionsError } = useOptions();
  const [server, setServer] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const ref = unattachedRef(row.key);
  async function submit() {
    setBusy(true);
    try {
      await api("/costs/assignments", "POST", { ref, serverId: server });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Assign to Server" onClose={onClose}>
      <p>
        Costs of <code>{ref}</code> are counted on the Server you choose, in
        every month, until WeManageIt can match the resource itself.
      </p>
      <ErrorBox error={error || optionsError} />
      <Field label="Server">
        <select value={server} onChange={(e) => setServer(e.target.value)}>
          <option value="">Choose a Server</option>
          {optionsOf(options, "server").map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      </Field>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={busy || !server}
          onClick={() => void submit()}
        >
          {busy ? "Assigning…" : "Assign"}
        </button>
      </div>
    </Modal>
  );
}

function BudgetBar({ state }: { state: BudgetState }) {
  return (
    <>
      <Status tone={levelTone(state.level)}>{levelText(state.level)}</Status>
      <small className="muted">
        {" "}
        {formatMoney(state.spent)} of {formatMoney(state.limit)}
        {state.percent !== null && ` (${state.percent}%)`}
        {state.forecastPercent !== null &&
          ` · forecast ${state.forecastPercent}%`}
      </small>
    </>
  );
}

function Budgets({ onEditing }: { onEditing: (v: boolean) => void }) {
  const [data, setData] = useState<BudgetList | null>(null),
    [error, setError] = useState(""),
    [edit, setEdit] = useState<Budget | "new" | null>(null),
    [archive, setArchive] = useState<Budget | null>(null);
  const load = useCallback(async () => {
    try {
      setData(await api<BudgetList>("/costs/budgets"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => onEditing(!!edit || !!archive), [edit, archive, onEditing]);
  const { stale } = useLive(["api:/costs"], load, {
    dirty: () => !!edit || !!archive,
  });
  const done = () => {
    setEdit(null);
    setArchive(null);
    void load();
  };
  return (
    <>
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {data?.canManage && (
        <div className="toolbar">
          <button className="primary" onClick={() => setEdit("new")}>
            <Plus size={16} aria-hidden="true" /> Add Budget
          </button>
        </div>
      )}
      {data && data.budgets.length === 0 ? (
        <Empty
          title="No Budgets Yet"
          action={
            data.canManage ? (
              <button type="button" onClick={() => setEdit("new")}>
                Add Budget
              </button>
            ) : undefined
          }
        >
          <HelpTip as="span" doc="costs">
            A budget is a monthly limit that warns through your Alerters as
            spend or the forecast nears it.
          </HelpTip>
        </Empty>
      ) : (
        data && (
          <Panel title="Budgets" meta="This month" flush>
            <TableWrap>
              <table aria-label="Budgets">
                <thead>
                  <tr>
                    <th>Budget</th>
                    <th>Covers</th>
                    <th>This Month</th>
                    <th>Last Months</th>
                    {data.canManage && <th />}
                  </tr>
                </thead>
                <tbody>
                  {data.budgets.map((s) => (
                    <tr key={s.budget.id}>
                      <td>
                        {s.budget.name}
                        {!s.budget.enabled && (
                          <small className="muted"> · off</small>
                        )}
                      </td>
                      <td>{s.scopeLabel}</td>
                      <td>
                        <BudgetBar state={s} />
                      </td>
                      <td>
                        {s.history.length === 0
                          ? "—"
                          : s.history
                              .slice(0, 3)
                              .map(
                                (h) =>
                                  `${monthName(h.month, true)}: ${h.percent ?? "?"}%`,
                              )
                              .join(" · ")}
                      </td>
                      {data.canManage && (
                        <td className="row-actions">
                          <button onClick={() => setEdit(s.budget)}>
                            Edit
                          </button>
                          <button onClick={() => setArchive(s.budget)}>
                            Archive
                          </button>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
        )
      )}
      {data && data.archived.length > 0 && (
        <p className="muted small">
          {data.archived.length} archived{" "}
          {data.archived.length === 1 ? "budget is" : "budgets are"} kept with
          their history.
        </p>
      )}
      {edit && (
        <BudgetDialog
          budget={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
          onDone={done}
        />
      )}
      {archive && (
        <Modal title="Archive Budget?" onClose={() => setArchive(null)}>
          <ArchiveBody
            budget={archive}
            onClose={() => setArchive(null)}
            onDone={done}
          />
        </Modal>
      )}
    </>
  );
}

function ArchiveBody({
  budget,
  onClose,
  onDone,
}: {
  budget: Budget;
  onClose: () => void;
  onDone: () => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit() {
    setBusy(true);
    try {
      await api(`/costs/budgets/${budget.id}/archive`, "POST");
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <>
      <p>
        {budget.name} stops warning and leaves the list. Its past months are
        kept, and this month's alert is resolved.
      </p>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={busy}
          onClick={() => void submit()}
        >
          {busy ? "Archiving…" : "Archive"}
        </button>
      </div>
    </>
  );
}

function BudgetDialog({
  budget,
  onClose,
  onDone,
}: {
  budget: Budget | null;
  onClose: () => void;
  onDone: () => void;
}) {
  const { options, error: optionsError } = useOptions();
  const [b, setB] = useState<Budget>(
    budget ?? {
      id: "",
      name: "",
      scopeKind: "all",
      scope: "",
      amount: { amount: "", currency: "" },
      warnAt: 80,
      alertAt: 100,
      onForecast: true,
      enabled: true,
      archivedAt: null,
      version: 0,
    },
  );
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const currency = b.amount.currency || options?.currency || "EUR";
  const scopes = optionsOf(options, b.scopeKind);
  async function submit() {
    if (!isAmount(b.amount.amount, true))
      return setError(
        "Enter the budget as a positive amount, such as 500 or 499.99.",
      );
    if (b.alertAt < b.warnAt) return setError("Alert at is at least Warn at.");
    setBusy(true);
    try {
      const body = {
        ...b,
        amount: { amount: b.amount.amount.trim(), currency },
      };
      await api(
        budget ? `/costs/budgets/${budget.id}` : "/costs/budgets",
        budget ? "PUT" : "POST",
        body,
      );
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={budget ? "Edit Budget" : "Add Budget"} onClose={onClose}>
      <ErrorBox error={error || optionsError} />
      <div className="form-grid">
        <Field label="Name">
          <input
            value={b.name}
            autoFocus
            maxLength={100}
            onChange={(e) => setB({ ...b, name: e.target.value })}
          />
        </Field>
        <Field label="Covers">
          <select
            value={b.scopeKind}
            onChange={(e) =>
              setB({ ...b, scopeKind: e.target.value, scope: "" })
            }
          >
            {budgetScopes
              .filter(
                ([k]) =>
                  k === "all" ||
                  k === "server" ||
                  k === "stack" ||
                  optionsOf(options, k).length > 0,
              )
              .map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
          </select>
        </Field>
        {b.scopeKind !== "all" && (
          <Field
            label={
              budgetScopes.find(([k]) => k === b.scopeKind)?.[1] ?? "Scope"
            }
          >
            <select
              value={b.scope}
              onChange={(e) => setB({ ...b, scope: e.target.value })}
            >
              <option value="">Choose one</option>
              {scopes.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label={`Amount a Month (${currency})`}>
          <input
            inputMode="decimal"
            value={b.amount.amount}
            onChange={(e) =>
              setB({ ...b, amount: { ...b.amount, amount: e.target.value } })
            }
          />
        </Field>
        <Field label="Currency">
          <select
            value={currency}
            onChange={(e) =>
              setB({ ...b, amount: { ...b.amount, currency: e.target.value } })
            }
          >
            {(options?.currencies ?? ["EUR"]).map((c) => (
              <option key={c}>{c}</option>
            ))}
          </select>
        </Field>
        <Field label="Warn At (%)">
          <input
            type="number"
            min={1}
            max={1000}
            value={b.warnAt}
            onChange={(e) => setB({ ...b, warnAt: Number(e.target.value) })}
          />
        </Field>
        <Field label="Alert At (%)">
          <input
            type="number"
            min={1}
            max={1000}
            value={b.alertAt}
            onChange={(e) => setB({ ...b, alertAt: Number(e.target.value) })}
          />
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={b.onForecast}
          onChange={(e) => setB({ ...b, onForecast: e.target.checked })}
        />
        Warn early when the month's forecast reaches Alert At
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={b.enabled}
          onChange={(e) => setB({ ...b, enabled: e.target.checked })}
        />
        Raise alerts through Alerters
      </label>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={
            busy || !b.name.trim() || (b.scopeKind !== "all" && !b.scope)
          }
          onClick={() => void submit()}
        >
          {busy ? "Saving…" : budget ? "Save" : "Add Budget"}
        </button>
      </div>
    </Modal>
  );
}

function ManualCosts({ onEditing }: { onEditing: (v: boolean) => void }) {
  const [costs, setCosts] = useState<ManualCost[] | null>(null),
    [error, setError] = useState(""),
    [edit, setEdit] = useState<ManualCost | "new" | null>(null),
    [end, setEnd] = useState<ManualCost | null>(null);
  const load = useCallback(async () => {
    try {
      setCosts(await api<ManualCost[]>("/costs/manual"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => onEditing(!!edit || !!end), [edit, end, onEditing]);
  const { stale } = useLive(["api:/costs"], load, {
    dirty: () => !!edit || !!end,
  });
  const done = () => {
    setEdit(null);
    setEnd(null);
    void load();
  };
  const now = thisMonth();
  return (
    <>
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      <div className="toolbar">
        <button className="primary" onClick={() => setEdit("new")}>
          <Plus size={16} aria-hidden="true" /> Add Manual Cost
        </button>
      </div>
      {costs && costs.length === 0 ? (
        <Empty
          title="No Manual Costs Yet"
          action={
            <button type="button" onClick={() => setEdit("new")}>
              Add Manual Cost
            </button>
          }
        >
          <HelpTip as="span" doc="costs">
            Add costs no plugin reports, such as licences or a fixed monthly
            cost for a Server.
          </HelpTip>
        </Empty>
      ) : (
        costs && (
          <Panel title="Manual Costs" flush>
            <TableWrap>
              <table aria-label="Manual costs">
                <thead>
                  <tr>
                    <th>Name</th>
                    <th>Category</th>
                    <th>On</th>
                    <th>Amount</th>
                    <th>Runs</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {costs.map((c) => {
                    const ended = !!c.ends && c.ends < now;
                    return (
                      <tr key={c.id}>
                        <td>{c.name}</td>
                        <td>{c.category}</td>
                        <td>
                          {c.targetKind === "none"
                            ? "Shared"
                            : c.targetName || c.target}
                        </td>
                        <td>{cadenceText(c)}</td>
                        <td>
                          {monthName(c.starts, true)} –{" "}
                          {c.ends ? monthName(c.ends, true) : "ongoing"}
                          {ended && <small className="muted"> · ended</small>}
                        </td>
                        <td className="row-actions">
                          <button onClick={() => setEdit(c)}>Edit</button>
                          {!c.ends && (
                            <button onClick={() => setEnd(c)}>End</button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
        )
      )}
      {edit && (
        <ManualDialog
          cost={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
          onDone={done}
        />
      )}
      {end && (
        <EndDialog cost={end} onClose={() => setEnd(null)} onDone={done} />
      )}
    </>
  );
}

function EndDialog({
  cost,
  onClose,
  onDone,
}: {
  cost: ManualCost;
  onClose: () => void;
  onDone: () => void;
}) {
  const [ends, setEnds] = useState(thisMonth()),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit() {
    if (!isMonth(ends)) return setError("Enter the last month as YYYY-MM.");
    setBusy(true);
    try {
      await api(`/costs/manual/${cost.id}/end`, "POST", { ends });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="End Manual Cost?" onClose={onClose}>
      <p>
        {cost.name} stops after the month you choose. The months it ran keep it.
      </p>
      <ErrorBox error={error} />
      <Field label="Last Month" hint="YYYY-MM">
        <input
          type="month"
          value={ends}
          onChange={(e) => setEnds(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={busy}
          onClick={() => void submit()}
        >
          {busy ? "Ending…" : "End Cost"}
        </button>
      </div>
    </Modal>
  );
}

function ManualDialog({
  cost,
  onClose,
  onDone,
}: {
  cost: ManualCost | null;
  onClose: () => void;
  onDone: () => void;
}) {
  const { options, error: optionsError } = useOptions();
  const [c, setC] = useState<ManualCost>(
    cost ?? {
      id: "",
      name: "",
      category: "Licence",
      targetKind: "server",
      target: "",
      targetName: "",
      amount: { amount: "", currency: "" },
      cadence: "monthly",
      starts: thisMonth(),
      ends: null,
      split: "even",
      notes: "",
      version: 0,
      updatedAt: null,
    },
  );
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const currency = c.amount.currency || options?.currency || "EUR";
  const targets = optionsOf(options, c.targetKind);
  async function submit() {
    if (!isAmount(c.amount.amount))
      return setError("Enter the amount as a number, such as 49 or 49.90.");
    if (!isMonth(c.starts))
      return setError("Enter the first month as YYYY-MM.");
    if (c.ends && !isMonth(c.ends))
      return setError("Enter the last month as YYYY-MM, or leave it empty.");
    setBusy(true);
    try {
      const body = {
        ...c,
        ends: c.ends || null,
        amount: { amount: c.amount.amount.trim(), currency },
      };
      await api(
        cost ? `/costs/manual/${cost.id}` : "/costs/manual",
        cost ? "PUT" : "POST",
        body,
      );
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={cost ? "Edit Manual Cost" : "Add Manual Cost"}
      onClose={onClose}
    >
      <ErrorBox error={error || optionsError} />
      <div className="form-grid">
        <Field label="Name">
          <input
            value={c.name}
            autoFocus
            maxLength={120}
            onChange={(e) => setC({ ...c, name: e.target.value })}
          />
        </Field>
        <Field label="Category">
          <select
            value={c.category}
            onChange={(e) => setC({ ...c, category: e.target.value })}
          >
            {categories.map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        </Field>
        <Field label="Counted On">
          <select
            value={c.targetKind}
            onChange={(e) =>
              setC({ ...c, targetKind: e.target.value, target: "" })
            }
          >
            {manualTargets.map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        {c.targetKind !== "none" && (
          <Field
            label={
              manualTargets.find(([k]) => k === c.targetKind)?.[1] ?? "Target"
            }
          >
            <select
              value={c.target}
              onChange={(e) => setC({ ...c, target: e.target.value })}
            >
              <option value="">Choose one</option>
              {targets.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Amount">
          <input
            inputMode="decimal"
            value={c.amount.amount}
            onChange={(e) =>
              setC({ ...c, amount: { ...c.amount, amount: e.target.value } })
            }
          />
        </Field>
        <Field label="Currency">
          <select
            value={currency}
            onChange={(e) =>
              setC({ ...c, amount: { ...c.amount, currency: e.target.value } })
            }
          >
            {(options?.currencies ?? ["EUR"]).map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        </Field>
        <Field label="Cadence">
          <select
            value={c.cadence}
            onChange={(e) => setC({ ...c, cadence: e.target.value })}
          >
            <option value="monthly">Monthly</option>
            <option value="yearly">Yearly (spread over 12 months)</option>
            <option value="once">Once (in the first month)</option>
          </select>
        </Field>
        {(c.targetKind === "tag" || c.targetKind === "proxmox-node") && (
          <Field label="Split Over Servers">
            <select
              value={c.split}
              onChange={(e) => setC({ ...c, split: e.target.value })}
            >
              <option value="even">Evenly</option>
              <option value="cpu">By CPU cores</option>
              <option value="memory">By memory</option>
            </select>
          </Field>
        )}
        <Field label="First Month">
          <input
            type="month"
            value={c.starts}
            onChange={(e) => setC({ ...c, starts: e.target.value })}
          />
        </Field>
        <Field label="Last Month" hint="Empty while it is ongoing.">
          <input
            type="month"
            value={c.ends ?? ""}
            onChange={(e) => setC({ ...c, ends: e.target.value || null })}
          />
        </Field>
      </div>
      <Field label="Notes">
        <textarea
          value={c.notes}
          maxLength={2000}
          onChange={(e) => setC({ ...c, notes: e.target.value })}
        />
      </Field>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={
            busy || !c.name.trim() || (c.targetKind !== "none" && !c.target)
          }
          onClick={() => void submit()}
        >
          {busy ? "Saving…" : cost ? "Save" : "Add Manual Cost"}
        </button>
      </div>
    </Modal>
  );
}

function SettingsTab({ onEditing }: { onEditing: (v: boolean) => void }) {
  const [saved, setSaved] = useState<CostSettings | null>(null),
    [s, setS] = useState<CostSettings | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    try {
      const v = await api<CostSettings>("/costs/settings");
      setSaved(v);
      setS(v);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  const dirty = !!s && JSON.stringify(s) !== JSON.stringify(saved);
  useEffect(() => onEditing(dirty), [dirty, onEditing]);
  const { stale } = useLive(["api:/costs"], load, { dirty: () => dirty });
  if (!s) return <ErrorBox error={error} />;
  const setOverride = (i: number, o: Partial<RateOverride>) =>
    setS({
      ...s,
      overrides: s.overrides.map((x, j) => (j === i ? { ...x, ...o } : x)),
    });
  async function save() {
    if (!s) return;
    setBusy(true);
    try {
      const v = await api<CostSettings>("/costs/settings", "PUT", s);
      setSaved(v);
      setS(v);
      setError("");
      setNotice("Settings saved. Every figure is worked out again with them.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <SettingScope scope="instance" changed={dirty} />
      <Panel title="Reporting">
        <div className="form-grid">
          <Field
            label="Reporting Currency"
            hint="Three letters, such as EUR or USD."
          >
            <input
              value={s.currency}
              maxLength={3}
              onChange={(e) =>
                setS({ ...s, currency: e.target.value.toUpperCase() })
              }
            />
          </Field>
          <Field
            helpDoc="costs"
            label="Environment Tag"
            hint="A Server tagged env:production is in the production Environment."
          >
            <input
              value={s.environmentTag}
              maxLength={40}
              onChange={(e) => setS({ ...s, environmentTag: e.target.value })}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={s.includeTax}
            onChange={(e) => setS({ ...s, includeTax: e.target.checked })}
          />
          Include tax the providers report in totals
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.alertAmounts}
            onChange={(e) => setS({ ...s, alertAmounts: e.target.checked })}
          />
          Show amounts in budget alerts (everyone who sees alerts sees them);
          otherwise alerts give percentages only
        </label>
      </Panel>
      <Panel title="Splitting a Server's Cost">
        <div className="form-grid">
          <Field
            helpDoc="costs"
            label="Split Over Stacks By"
            hint="Uses Observe's container metrics; days without them are split evenly."
          >
            <select
              value={s.allocation}
              onChange={(e) => setS({ ...s, allocation: e.target.value })}
            >
              {allocations.map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Idle Capacity">
            <select
              value={s.idle}
              onChange={(e) => setS({ ...s, idle: e.target.value })}
            >
              <option value="spread">Spread over the Stacks</option>
              <option value="show">Show as an Idle row</option>
            </select>
          </Field>
        </div>
      </Panel>
      <Panel title="Exchange Rates">
        <label className="check">
          <input
            type="checkbox"
            checked={s.ecb}
            onChange={(e) => setS({ ...s, ecb: e.target.checked })}
          />
          Read the European Central Bank's daily reference rates
        </label>
        <HelpTip doc="costs" className="muted small">
          An override replaces the ECB's rate for a currency from its date on. A
          closed month uses the average of its days; the current month uses the
          latest rate.
        </HelpTip>
        {s.overrides.map((o, i) => (
          <div className="form-grid" key={i}>
            <Field label="Currency">
              <input
                value={o.currency}
                maxLength={3}
                onChange={(e) =>
                  setOverride(i, { currency: e.target.value.toUpperCase() })
                }
              />
            </Field>
            <Field label="Units per Euro">
              <input
                inputMode="decimal"
                value={o.perEur}
                onChange={(e) => setOverride(i, { perEur: e.target.value })}
              />
            </Field>
            <Field label="From">
              <input
                type="date"
                value={o.from}
                onChange={(e) => setOverride(i, { from: e.target.value })}
              />
            </Field>
            <button
              type="button"
              aria-label={`Remove the ${o.currency || "new"} override`}
              onClick={() =>
                setS({ ...s, overrides: s.overrides.filter((_, j) => j !== i) })
              }
            >
              Remove
            </button>
          </div>
        ))}
        <button
          type="button"
          onClick={() =>
            setS({
              ...s,
              overrides: [
                ...s.overrides,
                {
                  currency: "",
                  perEur: "",
                  from: new Date().toISOString().slice(0, 10),
                },
              ],
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Override
        </button>
      </Panel>
      <div className="form-actions">
        <button disabled={!dirty || busy} onClick={() => setS(saved)}>
          Discard Changes
        </button>
        <button
          className="primary"
          disabled={!dirty || busy}
          onClick={() => void save()}
        >
          {busy ? "Saving…" : "Save Settings"}
        </button>
      </div>
    </>
  );
}

function ItemsTable({ items, label }: { items: CostItem[]; label: string }) {
  if (!items.length) return <p className="panel-text">No costs this month.</p>;
  return (
    <TableWrap>
      <table aria-label={label}>
        <thead>
          <tr>
            <th>Cost</th>
            <th>Source</th>
            <th>Spend</th>
            <th>Forecast</th>
          </tr>
        </thead>
        <tbody>
          {items.map((it, i) => (
            <tr key={it.source + it.ref + it.label + i}>
              <td>
                {it.label || it.service || it.ref}
                {it.service && it.label && (
                  <small className="muted"> · {it.service}</small>
                )}
              </td>
              <td>{it.source}</td>
              <td>{formatMoney(it.spend)}</td>
              <td>{formatMoney(it.forecast)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

function PartsTable({
  parts,
  noun,
  onOpen,
}: {
  parts: CostPart[];
  noun: string;
  onOpen?: (p: CostPart) => void;
}) {
  if (!parts.length)
    return <p className="panel-text">Nothing to split this month.</p>;
  return (
    <TableWrap>
      <table aria-label={`Cost by ${noun}`}>
        <thead>
          <tr>
            <th>{titleCase(noun)}</th>
            <th>Share</th>
            <th>Spend</th>
            <th>Forecast</th>
          </tr>
        </thead>
        <tbody>
          {parts.map((p) => (
            <tr key={p.key}>
              <td>
                {onOpen && p.stackId ? (
                  <button
                    type="button"
                    className="link-button"
                    onClick={() => onOpen(p)}
                  >
                    {p.label}
                  </button>
                ) : (
                  p.label
                )}
              </td>
              <td>{Math.round(p.share * 1000) / 10}%</td>
              <td>{formatMoney(p.spend)}</td>
              <td>{formatMoney(p.forecast)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

function costMetrics(c: {
  current: boolean;
  spend: Money;
  forecast: Money;
  lastMonth: Money;
}) {
  return [
    {
      label: c.current ? "Month to Date" : "Spend",
      value: formatMoney(c.spend),
    },
    {
      label: "Forecast",
      value: formatMoney(c.forecast),
      detail: c.current ? "For the whole month" : "Final",
    },
    { label: "Last Month", value: formatMoney(c.lastMonth) },
  ];
}

function BudgetsPanel({ budgets }: { budgets: BudgetState[] }) {
  if (!budgets.length) return null;
  return (
    <Panel title="Budgets">
      <ul className="plain-list">
        {budgets.map((s) => (
          <li key={s.budget.id}>
            <strong>{s.budget.name}</strong> <BudgetBar state={s} />
          </li>
        ))}
      </ul>
    </Panel>
  );
}

/** ServerCostTab is a Server's Cost tab: its costs, how they split over
 * its Stacks, and its trend. */
export function ServerCostTab({
  id,
  onOpenStack,
}: {
  id: string;
  onOpenStack?: (id: string) => void;
}) {
  const [data, setData] = useState<ServerCost | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setData(await api<ServerCost>(`/costs/servers/${id}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/costs"], load);
  if (error && forbidden(error))
    return <p className="panel-text">{noAccess}</p>;
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading costs…" kind="stats" />
    );
  const chart = trendBars(data.trend);
  return (
    <div className="scoped-module">
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      <MetricStrip label={`Cost of ${data.name}`} items={costMetrics(data)} />
      {data.rates && <p className="muted small">{ratesNote(data.rates)}</p>}
      <div className="workspace-columns">
        <Panel title="Costs" meta={monthName(data.month)} flush>
          <ItemsTable items={data.items} label={`Costs of ${data.name}`} />
        </Panel>
        <Panel
          title="Split Over Stacks"
          meta={basisText(data.basis, data.estimatedDays, data.days)}
          flush
        >
          <PartsTable
            parts={data.stacks}
            noun="Stack"
            onOpen={onOpenStack && ((p) => p.stackId && onOpenStack(p.stackId))}
          />
        </Panel>
        <Panel title="Trend" meta="Last 6 months">
          <BarChart
            categories={chart.categories}
            series={chart.series}
            unit={data.currency}
            label={`Monthly cost of ${data.name}`}
          />
        </Panel>
        <BudgetsPanel budgets={data.budgets} />
      </div>
    </div>
  );
}

/** StackCostTab is a Stack's Cost tab: its share of its Server's cost and
 * how that splits over its containers. */
export function StackCostTab({ id }: { id: string }) {
  const [data, setData] = useState<StackCost | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setData(await api<StackCost>(`/costs/stacks/${id}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/costs"], load);
  if (error && forbidden(error))
    return <p className="panel-text">{noAccess}</p>;
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading costs…" kind="stats" />
    );
  const chart = trendBars(data.trend);
  return (
    <div className="scoped-module">
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      <MetricStrip
        label={`Cost of ${data.name}`}
        items={[
          ...costMetrics(data),
          {
            label: "Share of Server",
            value: `${Math.round(data.share * 1000) / 10}%`,
            detail: data.server,
          },
        ]}
      />
      <p className="muted small">
        {basisText(data.basis, data.estimatedDays, data.days)}{" "}
        {ratesNote(data.rates)}
      </p>
      <div className="workspace-columns">
        <Panel title="Costs" meta={monthName(data.month)} flush>
          <ItemsTable items={data.items} label={`Costs of ${data.name}`} />
        </Panel>
        <Panel title="Split Over Containers" meta="Half CPU, half memory" flush>
          <PartsTable parts={data.containers} noun="Container" />
        </Panel>
        <Panel title="Trend" meta="Last 6 months">
          <BarChart
            categories={chart.categories}
            series={chart.series}
            unit={data.currency}
            label={`Monthly cost of ${data.name}`}
          />
        </Panel>
        <BudgetsPanel budgets={data.budgets} />
      </div>
    </div>
  );
}
