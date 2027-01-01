// The Alerts page's list (docs/ALERTS.md#triage): filters, exact counts by
// severity, and alerts grouped by rule and resource, critical first.
import { useEffect, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useGrouping } from "../../lib/grouping";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { routeEvent } from "../../lib/workroute";
import {
  areaIds,
  areaOfHash,
  areaTitle,
  type WorkspaceArea,
} from "../../lib/workspaces";
import {
  GroupSwitch,
  GroupToggle,
  many,
  toggled,
} from "../../components/Grouped";
import { HelpTip } from "../../components/HelpTip";
import { WorkspaceCell, WorkspaceScope } from "../../components/WorkspaceScope";
import { ListState, ReadStatus } from "../../components/ListState";
import { Badge, Empty, ErrorBox, TableWrap } from "../../components/ui";
import { Status } from "../../components/workspace";
import { AIHelpButton, AIHelperButton } from "../ai/assistant/AIHelp";
import { WhatChangedToggle } from "../changes/WhatChanged";
import { alertObject } from "../changes/timeline";
import { Pager } from "../resources/Resources";
import type { Alert } from "./types";
import {
  alertsHref,
  countIn,
  filtersFrom,
  groupPath,
  levelChoices,
  narrowed,
  noFilters,
  onlyLevel,
  triagePath,
  type AlertCounts,
  type AlertFilters,
  type AlertGroup,
  type AlertTriage,
} from "./triageModel";

const tones = { info: "neutral", warning: "warn", critical: "bad" } as const;
// Raised alerts signal the inbox, not this list, so it reads again by age.
const maxAge = 15_000;
const isEmpty = (p: AlertTriage) => p.total === 0;

function since(from: string, to: string | null) {
  const ms = new Date(to ?? Date.now()).getTime() - new Date(from).getTime();
  const m = Math.round(ms / 60000);
  if (m < 1) return "under a minute";
  if (m < 60) return m + " min";
  if (m < 1440) return Math.round(m / 60) + " h";
  return Math.round(m / 1440) + " d";
}

const here = () => (typeof location === "undefined" ? "" : location.hash);

/** area: the workspace whose own tab this is; its alerts come first, and All
 * Workspaces shows the rest. */
export function AlertList({
  user,
  area,
}: {
  user: User;
  area?: WorkspaceArea;
}) {
  const [filters, setFilters] = useState(() => filtersFrom(here())),
    // The workspace an address named, if not the one it is read in.
    [named, setNamed] = useState(() => areaOfHash(here())),
    [text, setText] = useState(filters.q),
    [offset, setOffset] = useState(0),
    [grouped, setGrouped] = useGrouping("alerts", user.id),
    [open, setOpen] = useState<Set<string>>(new Set()),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const read = useList<AlertTriage>(triagePath(filters, grouped, offset), {
    keep: "alerts:" + grouped,
    maxAge,
    isEmpty,
  });
  // The address carries the filters, so a filtered list can be shared.
  function apply(next: AlertFilters) {
    setFilters(next);
    setText(next.q);
    setOffset(0);
    if (here() !== alertsHref(next))
      history.replaceState(null, "", alertsHref(next));
  }
  useEffect(() => {
    const on = () => {
      if (!/^#Alerts(\?|$)/.test(here())) return;
      const next = filtersFrom(here());
      setFilters(next);
      setText(next.q);
      setNamed(areaOfHash(here()));
      setOffset(0);
    };
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    window.addEventListener(routeEvent, on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
      window.removeEventListener(routeEvent, on);
    };
  }, []);
  // The search applies once typing pauses.
  useEffect(() => {
    if (text.trim() === filters.q.trim()) return;
    const t = setTimeout(() => {
      const next = { ...filters, q: text };
      setFilters(next);
      setOffset(0);
      history.replaceState(null, "", alertsHref(next));
    }, 300);
    return () => clearTimeout(t);
  }, [text, filters]);
  const page = read.data;
  // The last page may empty as alerts resolve: go back to one with rows.
  useEffect(() => {
    if (page && !read.kept && offset > 0 && offset >= page.total)
      setOffset(
        Math.max(0, Math.ceil(page.total / page.limit) - 1) * page.limit,
      );
  }, [page, read.kept, offset]);
  async function resolve(a: Alert) {
    setBusy(true);
    setNotice("");
    try {
      await api(`/alerts/${a.id}/resolve`, "POST");
      setNotice(
        "Alert resolved. It opens again if the problem is still there at the next check.",
      );
      setError("");
      invalidateCached("/alerts");
      await read.reload();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const own = named ?? area,
    ownId = own && areaIds[own],
    everywhere = !!own && !filters.workspace;
  const scope = (all: boolean) =>
    apply({ ...filters, q: text, workspace: all ? "" : ownId! });
  const row = {
    everywhere,
    operator: user.role !== "viewer",
    busy,
    onResolve: resolve,
  };
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {own && (
        <WorkspaceScope
          area={own}
          all={everywhere}
          counts={page && [countIn(page, ownId), countIn(page)]}
          onChange={scope}
        />
      )}
      <TriageFilters
        filters={filters}
        text={text}
        page={page}
        grouped={grouped}
        onText={setText}
        onFilters={apply}
        onGrouped={(on) => {
          setGrouped(on);
          setOffset(0);
        }}
      />
      {page && (
        <div className="triage-counts">
          <LevelCounts
            counts={page.counts}
            filters={filters}
            onFilters={apply}
          />
          <span className="muted" role="status">
            {page.total > 0 &&
              many(page.matching, "alert") +
                (page.grouped ? ` in ${many(page.total, "group")}` : "")}
          </span>
        </div>
      )}
      <ListState
        read={read}
        loading="Loading alerts…"
        empty={
          narrowed(filters) ? (
            <Empty
              title="No Alerts Match"
              action={
                <button
                  type="button"
                  onClick={() =>
                    apply({
                      ...noFilters,
                      state: filters.state,
                      workspace: filters.workspace,
                    })
                  }
                >
                  Clear Filters
                </button>
              }
            >
              No {filters.state === "open" ? "open " : ""}alert matches these
              filters.
            </Empty>
          ) : own && filters.workspace ? (
            <Empty
              title={`No ${filters.state === "open" ? "Open " : ""}Alerts in ${areaTitle(own)}`}
              action={
                <button type="button" onClick={() => scope(true)}>
                  Show All Workspaces
                </button>
              }
            >
              {page && countIn(page) > 0
                ? `Other workspaces have ${many(countIn(page), filters.state === "open" ? "open alert" : "alert")}.`
                : "Other workspaces have none either."}
            </Empty>
          ) : (
            <Empty
              title={filters.state === "open" ? "All Clear" : "No Alerts Yet"}
            >
              <HelpTip as="span" doc="alerts">
                Alerts open when a Server goes offline, a container stops or a
                Stack becomes unhealthy.
              </HelpTip>
            </Empty>
          )
        }
      >
        {page && (
          <>
            <TableWrap>
              <div className="ai-helpers">
                <AIHelperButton helper="alert_dedupe" node="overview/alerts" />
              </div>
              <table className="grouped-table" aria-label="Alerts">
                <thead>
                  <tr>
                    <th>Alert</th>
                    <th>Level</th>
                    {everywhere && <th>Workspace</th>}
                    <th>When</th>
                    <th>Notified</th>
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                {page.grouped ? (
                  page.groups.map((g) => (
                    <AlertGroupRows
                      key={g.key}
                      group={g}
                      filters={filters}
                      open={open.has(g.key)}
                      onToggle={() => setOpen(toggled(open, g.key))}
                      {...row}
                    />
                  ))
                ) : (
                  <tbody>
                    {page.alerts.map((a) => (
                      <AlertRow key={a.id} alert={a} {...row} />
                    ))}
                  </tbody>
                )}
              </table>
            </TableWrap>
            <Pager
              offset={page.offset}
              limit={page.limit}
              total={page.total}
              label={page.grouped ? "Alert groups" : "Alerts"}
              onChange={setOffset}
            />
          </>
        )}
      </ListState>
    </>
  );
}

/** TriageFilters is the row of filters above the list. The Servers and
 * resources to choose from are those that have alerts. */
export function TriageFilters({
  filters: f,
  text,
  page,
  grouped,
  onText,
  onFilters,
  onGrouped,
}: {
  filters: AlertFilters;
  text: string;
  page: AlertTriage | undefined;
  grouped: boolean;
  onText: (text: string) => void;
  onFilters: (f: AlertFilters) => void;
  onGrouped: (on: boolean) => void;
}) {
  // A choice keeps what is typed, though the search has not applied yet.
  const choose = (patch: Partial<AlertFilters>) =>
    onFilters({ ...f, q: text, ...patch });
  const servers = page?.servers ?? [],
    resources = (page?.resources ?? []).map((r) => ({
      id: r.kind + ":" + r.id,
      name:
        `${r.name} (${r.kind.replace(/[_-]/g, " ")}` +
        (r.environment ? ` on ${r.environment})` : ")"),
    }));
  return (
    <div className="triage-filters" role="search" aria-label="Filter alerts">
      <label>
        Search
        <input
          type="search"
          maxLength={200}
          placeholder="Title, message or resource"
          value={text}
          onChange={(e) => onText(e.target.value)}
        />
      </label>
      <label>
        Severity
        <select
          value={f.level}
          onChange={(e) => choose({ level: e.target.value })}
        >
          {levelChoices.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
          {!levelChoices.some(([v]) => v === f.level) && (
            <option value={f.level}>{f.level.replace(/,/g, ", ")}</option>
          )}
        </select>
      </label>
      <label>
        Server
        <select
          value={f.environment}
          onChange={(e) => choose({ environment: e.target.value })}
        >
          <option value="">All</option>
          {servers.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
          {/* A filter from an address whose alerts are gone stays visible. */}
          {f.environment && !servers.some((s) => s.id === f.environment) && (
            <option value={f.environment}>Without Alerts</option>
          )}
        </select>
      </label>
      <label>
        Resource or Service
        <select
          value={f.resource}
          onChange={(e) => choose({ resource: e.target.value })}
        >
          <option value="">All</option>
          {resources.map((r) => (
            <option key={r.id} value={r.id}>
              {r.name}
            </option>
          ))}
          {f.resource && !resources.some((r) => r.id === f.resource) && (
            <option value={f.resource}>Without Alerts</option>
          )}
        </select>
      </label>
      <label>
        Show
        <select
          aria-label="Alerts to show"
          value={f.state}
          onChange={(e) =>
            choose({ state: e.target.value as AlertFilters["state"] })
          }
        >
          <option value="open">Open alerts</option>
          <option value="all">Open and recent</option>
        </select>
      </label>
      <GroupSwitch on={grouped} onChange={onGrouped} />
    </div>
  );
}

/** LevelCounts are the open alerts by severity under the filters. Each is a
 * button that lists exactly the alerts it counts; pressing it again lists
 * every severity. */
export function LevelCounts({
  counts,
  filters,
  onFilters,
}: {
  counts: AlertCounts;
  filters: AlertFilters;
  onFilters: (f: AlertFilters) => void;
}) {
  return (
    <>
      <strong>{counts.open.toLocaleString()} open</strong>
      {(["critical", "warning", "info"] as const).map((level) => {
        const on = filters.state === "open" && filters.level === level;
        if (!counts[level] && !on) return null;
        return (
          <button
            key={level}
            type="button"
            aria-pressed={on}
            onClick={() => onFilters(onlyLevel(filters, on ? "" : level))}
          >
            <Status tone={tones[level]}>
              {counts[level].toLocaleString()} {level}
            </Status>
          </button>
        );
      })}
    </>
  );
}

type RowActions = {
  /** everywhere: a column names each alert's workspace. */
  everywhere?: boolean;
  operator: boolean;
  busy: boolean;
  onResolve: (a: Alert) => void;
};

/** AlertGroupRows is a group's row and, once opened, its alerts. An alert
 * that never repeated is a plain row. */
export function AlertGroupRows({
  group: g,
  filters,
  open,
  onToggle,
  ...row
}: {
  group: AlertGroup;
  filters: AlertFilters;
  open: boolean;
  onToggle: () => void;
} & RowActions) {
  const a = g.alert;
  if (g.count + g.earlier < 2)
    return (
      <tbody>
        <AlertRow alert={a} {...row} />
      </tbody>
    );
  return (
    <tbody>
      <tr>
        <td>
          <GroupToggle
            open={open}
            onToggle={onToggle}
            count={
              many(g.count, "alert") +
              (g.earlier ? `, ${g.earlier.toLocaleString()} earlier` : "")
            }
          >
            {a.title}
          </GroupToggle>
          {a.message && <small>{a.message}</small>}
        </td>
        <td>
          <AlertLevel alert={a} />
        </td>
        {row.everywhere && <WorkspaceCell id={a.workspace} />}
        <td>
          {g.count > 1 ? (
            <>
              Last {formatDateTime(g.lastAt)}
              <small>First {formatDateTime(g.firstAt)}</small>
            </>
          ) : (
            <AlertWhen alert={a} />
          )}
        </td>
        <td>
          <AlertDeliveries alert={a} />
        </td>
        <td>
          {/* With several open, each is resolved in the opened group. */}
          {g.open === 1 ? (
            <AlertActions alert={a} {...row} />
          ) : (
            <OpenCase alert={a} />
          )}
        </td>
      </tr>
      {open && <GroupAlerts group={g} filters={filters} {...row} />}
    </tbody>
  );
}

function GroupAlerts({
  group,
  filters,
  ...row
}: { group: AlertGroup; filters: AlertFilters } & RowActions) {
  const [offset, setOffset] = useState(0);
  const read = useList<AlertTriage>(groupPath(filters, group.key, offset), {
    keep: "alert-group:" + group.key,
    maxAge,
    isEmpty,
  });
  const page = read.data;
  return (
    <>
      {(!page || !!read.error) && (
        <tr className="group-row">
          <td colSpan={row.everywhere ? 6 : 5}>
            {read.error ? <ReadStatus read={read} /> : "Loading…"}
          </td>
        </tr>
      )}
      {page?.alerts.map((a) => (
        <AlertRow key={a.id} alert={a} inGroup {...row} />
      ))}
      {page && page.total > page.limit && (
        <tr className="group-row">
          <td colSpan={row.everywhere ? 6 : 5}>
            <Pager
              offset={page.offset}
              limit={page.limit}
              total={page.total}
              label={group.alert.title}
              onChange={setOffset}
            />
          </td>
        </tr>
      )}
    </>
  );
}

function AlertRow({
  alert: a,
  inGroup = false,
  ...row
}: { alert: Alert; inGroup?: boolean } & RowActions) {
  return (
    <tr className={inGroup ? "group-row" : undefined}>
      <td>
        <strong>{a.title}</strong>
        {a.message && <small>{a.message}</small>}
        {!a.resolvedAt && a.level !== "info" && (
          <AIHelpButton
            kind="error"
            node="overview/alerts"
            title={a.title}
            item={{ kind: "alert", id: String(a.id), name: a.title }}
            error={[a.title, a.message].filter(Boolean).join("\n")}
            details={a.details}
          />
        )}
        {a.details && Object.keys(a.details).length > 0 && (
          <small aria-label={"Details of " + a.title}>
            {Object.entries(a.details)
              .sort(([x], [y]) => x.localeCompare(y))
              .map(([k, v]) => `${k}: ${v}`)
              .join(" · ")}
          </small>
        )}
        <WhatChangedToggle
          object={alertObject(a)}
          at={a.startedAt}
          title={a.title}
        />
      </td>
      <td>
        <AlertLevel alert={a} />
      </td>
      {row.everywhere && <WorkspaceCell id={a.workspace} />}
      <td>
        <AlertWhen alert={a} />
      </td>
      <td>
        <AlertDeliveries alert={a} />
      </td>
      <td>
        <AlertActions alert={a} {...row} />
      </td>
    </tr>
  );
}

function AlertLevel({ alert: a }: { alert: Alert }) {
  return (
    <Badge tone={a.resolvedAt ? "good" : tones[a.level]}>
      {a.resolvedAt
        ? a.type === "image_update"
          ? "notice"
          : "resolved"
        : a.level}
    </Badge>
  );
}

function AlertWhen({ alert: a }: { alert: Alert }) {
  return (
    <>
      {formatDateTime(a.startedAt)}
      <small>
        {a.resolvedAt
          ? a.type === "image_update"
            ? "One-time event"
            : "Lasted " + since(a.startedAt, a.resolvedAt)
          : "Open for " + since(a.startedAt, null)}
      </small>
    </>
  );
}

function AlertDeliveries({ alert: a }: { alert: Alert }) {
  if (a.deliveries.length === 0)
    return <small className="muted">No Channel selected it</small>;
  return (
    <>
      {a.deliveries.map((d, i) => (
        <span
          key={i}
          className={"update-chip" + (d.state === "sent" ? "" : " outdated")}
          title={
            d.error
              ? `${d.error} (${d.attempts} attempts)`
              : `${d.event} · ${d.state}`
          }
        >
          {d.alerter}
          {d.event === "resolve" ? " ✓" : ""}
          {d.state !== "sent" ? " · " + d.state : ""}
        </span>
      ))}
    </>
  );
}

function OpenCase({ alert: a }: { alert: Alert }) {
  if (!/^(security_detection|fail2ban|crowdsec_)/.test(a.type)) return null;
  return (
    <a className="button" href={`#Cases?from=alert&id=${a.id}`}>
      Open Case
    </a>
  );
}

function AlertActions({
  alert: a,
  operator,
  busy,
  onResolve,
}: { alert: Alert } & RowActions) {
  return (
    <div className="alert-actions">
      {operator && !a.resolvedAt && (
        <button disabled={busy} onClick={() => onResolve(a)}>
          Resolve
        </button>
      )}
      <OpenCase alert={a} />
    </div>
  );
}
