import { useEffect, useState, type ReactNode } from "react";
import { ArrowRight, BadgeCheck, ExternalLink, Pencil } from "lucide-react";
import { message, type Summary, type User } from "../../lib/api";
import { shownVisits } from "../../lib/recent";
import {
  Ago,
  MetricStrip,
  Status,
  tabKeys,
  type Tone,
} from "../../components/workspace";
import { Markdown } from "../actions/ResultView";
import BeatBar from "../status/BeatBar";
import {
  ms,
  percent,
  statusTone,
  statusWord,
  type Beat,
  type MonitorStatus,
} from "../status/model";
import {
  byBudget,
  share as sloShare,
  sloHref,
  stateOf,
  states as sloStates,
  type SLO,
} from "../observe/pages/slo";
import {
  missing,
  serviceHref,
  toneOf,
  type Card as ReadinessCard,
} from "../readiness/model";
import type { AttentionItem } from "../resources/Overview";
import type { Data, Result, Widget } from "./model";
import { poll } from "../../lib/poll";
import {
  deliveryItems,
  type Overview as Delivery,
} from "../deliverymetrics/model";
import {
  items as visitItems,
  type Report as Visits,
} from "../webanalytics/model";
import {
  capital,
  count,
  levelTone as errorTone,
  routeHash as errorHref,
  type IssueList,
} from "../errors/model";
import { serves, type Edition } from "../../lib/edition";
import { formatDateTime, formatFields } from "../../lib/datetime";
import { oldestRead } from "../../components/ScoreBasis";
import { visible, type SectionView } from "../../lib/sections";

// Context is what a widget is given: its own settings, the reads it
// uses, and ways to act.
export type Context = {
  widget: Widget;
  config: Record<string, unknown>;
  data: Data | null;
  user: User;
  editing: boolean;
  canEdit: boolean;
  // setConfig saves new settings straight away (Notes).
  setConfig: (config: Record<string, unknown>) => Promise<void>;
  // render draws another widget (Group).
  render: (w: Widget) => ReactNode;
};

type Read<T> = { data?: T; error?: string; loading: boolean };

// read finds a widget's read by its path.
function read<T>(ctx: Context, path: string): Read<T> {
  // A group's widgets share the group's reads.
  const key = (
    ctx.data?.widgets[ctx.widget.id] ?? Object.keys(ctx.data?.keys ?? {})
  ).find((k) => k === path || k.startsWith(path + "?"));
  const r: Result | undefined = key ? ctx.data?.keys[key] : undefined;
  if (!r) return { loading: !ctx.data };
  if (r.status >= 400 || r.error)
    return {
      loading: false,
      error:
        r.status === 403
          ? "Not available to you"
          : r.error || "Could not be read",
    };
  return { loading: false, data: r.data as T };
}

const num = (v: unknown, fallback: number) =>
  typeof v === "number" && Number.isFinite(v) ? v : fallback;
const list = (v: unknown) =>
  Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
const plural = (n: number, one: string, many = one + "s") =>
  `${n} ${n === 1 ? one : many}`;

// State shows loading, errors and empty lists in words.
function State({
  r,
  empty,
  children,
}: {
  r: Read<unknown>;
  empty?: boolean;
  children: ReactNode;
}) {
  if (r.error)
    return (
      <p className="dg-note">
        <Status tone="unknown">{r.error}</Status>
      </p>
    );
  if (r.loading) return <p className="dg-note">Loading…</p>;
  if (empty === true) return null;
  return <>{children}</>;
}

const open = (hash: string) => {
  location.hash = hash;
};

function EstateSummary(ctx: Context) {
  const s = read<Summary>(ctx, "/api/summary");
  const a = read<{ items: AttentionItem[] }>(ctx, "/api/attention");
  const cells = list(ctx.config.cells);
  const d = s.data;
  const all = d
    ? [
        {
          id: "environments",
          label: "Environments",
          value: String(d.environments.total),
          detail: `${d.environments.docker} Docker · ${d.environments.kubernetes} Kubernetes`,
        },
        {
          id: "servers",
          label: "Servers",
          value: String(d.servers.total),
          detail: d.servers.offline
            ? `${d.servers.offline} offline`
            : d.servers.total
              ? "All online"
              : "No agent-managed Servers",
        },
        {
          id: "alerts",
          label: "Open Alerts",
          value: String(d.alerts.open),
          detail: d.alerts.critical
            ? `${d.alerts.critical} critical`
            : "None critical",
        },
        {
          id: "updates",
          label: "Image Updates",
          value: String(d.imageUpdates.images),
          detail: plural(d.imageUpdates.containers, "container") + " affected",
        },
        {
          id: "attention",
          label: "Needs Attention",
          value: a.data ? String(a.data.items.length) : "Unknown",
          detail: a.data
            ? `${a.data.items.filter((i) => i.level === "critical").length} critical`
            : (a.error ?? "Loading"),
        },
        ...(d.executions
          ? [
              {
                id: "executions",
                label: "Executions",
                value: String(d.executions.running + d.executions.queued),
                detail: `running or queued · ${d.executions.failed} failed in 24 h`,
              },
            ]
          : []),
        ...(d.schedules
          ? [
              {
                id: "schedules",
                label: "Schedules",
                value: String(d.schedules.enabled),
                detail: d.schedules.failed
                  ? `${d.schedules.failed} failed`
                  : "None failed",
              },
            ]
          : []),
        ...(d.certificates
          ? [
              {
                id: "certificates",
                label: "Certificates",
                value: String(d.certificates.expiring),
                detail: "expiring within 14 days",
              },
            ]
          : []),
        ...(d.backups
          ? [
              {
                id: "backups",
                label: "Backups",
                value: plural(d.backups.policies, "policy", "policies"),
                detail: d.backups.attention
                  ? `${d.backups.attention} need attention`
                  : "None need attention",
              },
            ]
          : []),
      ]
    : [];
  const shown = cells.length ? all.filter((c) => cells.includes(c.id)) : all;
  return (
    <State r={s}>
      <MetricStrip label={ctx.widget.title || "Estate Summary"} items={shown} />
    </State>
  );
}

function AttentionList(ctx: Context) {
  const r = read<{ items: AttentionItem[]; unavailable: string[] }>(
    ctx,
    "/api/attention",
  );
  const limit = num(ctx.config.limit, 12);
  const items = (r.data?.items ?? []).filter(
    (i) => ctx.config.level !== "critical" || i.level === "critical",
  );
  return (
    <State r={r}>
      {items.length === 0 ? (
        <p className="dg-note">
          <Status tone="good">Nothing needs attention</Status>
        </p>
      ) : (
        <ul className="attention-list">
          {items.slice(0, limit).map((i) => (
            <li key={i.id}>
              <div>
                <strong>{i.title}</strong>
                <span>
                  {[i.resourceName, i.detail].filter(Boolean).join(" · ")}
                </span>
                <small>
                  <Status tone={i.level === "critical" ? "bad" : "warn"}>
                    {i.reason}
                  </Status>
                  <Ago at={i.at} />
                </small>
              </div>
              <button
                type="button"
                aria-label={`Review: ${i.title}`}
                onClick={() => open(i.page)}
              >
                Review <ArrowRight size={15} aria-hidden="true" />
              </button>
            </li>
          ))}
        </ul>
      )}
      {items.length > limit && (
        <p className="dg-note">{items.length - limit} more on their pages.</p>
      )}
      {r.data && r.data.unavailable.length > 0 && (
        <p className="dg-note">
          <Status tone="unknown">
            Not checked: {r.data.unavailable.join(", ")}
          </Status>
        </p>
      )}
    </State>
  );
}

function Verdict(ctx: Context) {
  const s = read<Summary>(ctx, "/api/summary");
  const a = read<{ items: AttentionItem[] }>(ctx, "/api/attention");
  const u = read<{ counts: Record<string, number> }>(
    ctx,
    "/api/uptime/overview",
  );
  if (s.loading || a.loading) return <p className="dg-note">Loading…</p>;
  const problems: string[] = [];
  const critical =
    a.data?.items.filter((i) => i.level === "critical").length ?? 0;
  if (critical) problems.push(plural(critical, "critical issue"));
  if (s.data?.servers.offline)
    problems.push(plural(s.data.servers.offline, "Server") + " offline");
  const down = u.data?.counts?.down ?? 0;
  if (down) problems.push(plural(down, "monitor") + " down");
  const warnings = (a.data?.items.length ?? 0) - critical;
  if (warnings > 0) problems.push(plural(warnings, "warning"));
  const unknown = [
    s.error && "the summary",
    a.error && "the attention queue",
    u.error && "uptime",
  ].filter(Boolean);
  const tone: Tone =
    critical || down || s.data?.servers.offline
      ? "bad"
      : warnings
        ? "warn"
        : unknown.length
          ? "unknown"
          : "good";
  return (
    <p className="dg-verdict" role="status">
      <Status tone={tone}>
        {problems.length
          ? problems.join(", ")
          : unknown.length
            ? `Could not check ${unknown.join(" and ")}`
            : "All systems normal"}
      </Status>
      {problems.length > 0 && unknown.length > 0 && (
        <span className="dg-detail">Not checked: {unknown.join(", ")}</span>
      )}
    </p>
  );
}

function Recent(ctx: Context) {
  const visits = shownVisits(ctx.user.id).slice(0, num(ctx.config.limit, 6));
  return visits.length === 0 ? (
    <p className="dg-note">Nothing opened yet.</p>
  ) : (
    <ul className="recent-list">
      {visits.map((v) => (
        <li key={v.hash}>
          <button type="button" onClick={() => open(v.hash)}>
            <strong>{v.title}</strong>
            <span>
              {[v.kind, v.context].filter(Boolean).join(" · ")} ·{" "}
              <Ago at={v.at} />
            </span>
          </button>
        </li>
      ))}
    </ul>
  );
}

type Approval = {
  id: string;
  title: string;
  sourceName: string;
  state: string;
  startedBy: string;
  createdAt: string;
  expiresAt: string;
  canRespond: boolean;
  why?: string;
};

function Approvals(ctx: Context) {
  const r = read<Approval[]>(ctx, "/api/approvals");
  const items = (r.data ?? [])
    .filter((a) => !ctx.config.mine || a.canRespond)
    .slice(0, num(ctx.config.limit, 8));
  return (
    <State r={r}>
      {items.length === 0 ? (
        <p className="dg-note">
          <Status tone="good">No approvals are waiting</Status>
        </p>
      ) : (
        <ul className="dg-rows">
          {items.map((a) => (
            <li key={a.id}>
              <BadgeCheck size={18} aria-hidden="true" />
              <div>
                <strong>{a.title}</strong>
                <span>
                  {a.sourceName} · started by {a.startedBy || "Unknown"} ·{" "}
                  <Ago at={a.createdAt} />
                </span>
                {!a.canRespond && a.why && <small>{a.why}</small>}
              </div>
              <button type="button" onClick={() => open("Approvals")}>
                {a.canRespond ? "Answer" : "View"}{" "}
                <ArrowRight size={15} aria-hidden="true" />
              </button>
            </li>
          ))}
        </ul>
      )}
    </State>
  );
}

type Env = {
  id: string;
  name: string;
  kind: string;
  endpoint: string;
  tags: string[];
};
type Agent = {
  id: string;
  name: string;
  online: boolean;
  revoked: boolean;
  asleep: boolean;
  lastSeen: string;
};
type Monitored = {
  environmentId: string;
  supported: boolean;
  latest: {
    at: string;
    cpu: number;
    memoryUsed: number;
    memoryTotal: number;
    diskUsed: number;
    diskTotal: number;
  } | null;
};

const share = (used?: number, total?: number) =>
  used !== undefined && total
    ? Math.round((used / total) * 100) + "%"
    : "Unknown";

function Servers(ctx: Context) {
  const envs = read<Env[]>(ctx, "/api/environments");
  const mon = read<Monitored[]>(ctx, "/api/monitoring");
  const agents = read<Agent[]>(ctx, "/api/agents");
  const tags = list(ctx.config.tags);
  const rows = (envs.data ?? [])
    .filter((e) => !tags.length || e.tags.some((t) => tags.includes(t)))
    .map((e) => {
      const agent = agents.data?.find(
        (a) => a.id === e.id || a.name === e.name,
      );
      const m = mon.data?.find((x) => x.environmentId === e.id);
      const [tone, state]: [Tone, string] =
        e.kind === "kubernetes"
          ? ["neutral", "Kubernetes cluster"]
          : agent
            ? agent.revoked
              ? ["bad", "Revoked"]
              : agent.asleep
                ? ["neutral", "Asleep"]
                : agent.online
                  ? ["good", "Online"]
                  : ["bad", "Offline"]
            : ["neutral", "Docker engine"];
      return { e, agent, m, tone, state };
    })
    .filter((r) => !ctx.config.problems || r.tone === "bad")
    .slice(0, num(ctx.config.limit, 50));
  return (
    <State r={envs}>
      {rows.length === 0 ? (
        <p className="dg-note">
          {ctx.config.problems ? (
            <Status tone="good">No Server has a problem</Status>
          ) : (
            "No Servers to show."
          )}
        </p>
      ) : (
        <div
          className="table-scroll"
          tabIndex={0}
          aria-label={ctx.widget.title || "Servers"}
        >
          <table>
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">State</th>
                <th scope="col">CPU</th>
                <th scope="col">Memory</th>
                <th scope="col">Disk</th>
                <th scope="col">Last Seen</th>
              </tr>
            </thead>
            <tbody>
              {rows.map(({ e, agent, m, tone, state }) => (
                <tr key={e.id}>
                  <th scope="row">
                    <a
                      className="row-link"
                      href={"#server/" + encodeURIComponent(e.id) + "/overview"}
                    >
                      {e.name}
                    </a>
                    {e.tags.length > 0 && (
                      <small className="row-detail">{e.tags.join(", ")}</small>
                    )}
                  </th>
                  <td>
                    <Status tone={tone}>{state}</Status>
                  </td>
                  <td>
                    {m?.latest ? Math.round(m.latest.cpu) + "%" : "Unknown"}
                  </td>
                  <td>
                    {share(m?.latest?.memoryUsed, m?.latest?.memoryTotal)}
                  </td>
                  <td>{share(m?.latest?.diskUsed, m?.latest?.diskTotal)}</td>
                  <td>{agent?.lastSeen ? <Ago at={agent.lastSeen} /> : "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {(mon.error || agents.error) && (
        <p className="dg-note">
          <Status tone="unknown">
            {mon.error ? "Usage not available" : "Agent states not available"}
          </Status>
        </p>
      )}
    </State>
  );
}

type Alert = {
  id: number;
  level: string;
  title: string;
  message: string;
  environment: string;
  resourceName: string;
  startedAt: string;
};
const levelTone: Record<string, Tone> = {
  critical: "bad",
  warning: "warn",
  info: "neutral",
};

function Alerts(ctx: Context) {
  const r = read<Alert[]>(ctx, "/api/alerts");
  const levels = list(ctx.config.levels);
  const items = (r.data ?? []).filter(
    (a) => !levels.length || levels.includes(a.level),
  );
  return (
    <State r={r}>
      {items.length === 0 ? (
        <p className="dg-note">
          <Status tone="good">No open alerts</Status>
        </p>
      ) : (
        <ul className="dg-rows">
          {items.map((a) => (
            <li key={a.id}>
              <div>
                <strong>{a.title}</strong>
                <span>
                  {[a.resourceName, a.environment]
                    .filter(Boolean)
                    .join(" · ") || a.message}
                </span>
                <small>
                  <Status tone={levelTone[a.level] ?? "neutral"}>
                    {a.level[0]?.toUpperCase() + a.level.slice(1)}
                  </Status>
                  <Ago at={a.startedAt} />
                </small>
              </div>
            </li>
          ))}
        </ul>
      )}
      <p className="dg-note">
        <a className="row-link" href="#Alerts">
          All alerts
        </a>
      </p>
    </State>
  );
}

type Monitor = {
  id: string;
  name: string;
  state: {
    status: MonitorStatus;
    latencyMs: number | null;
    uptime24h: number | null;
    recent?: Beat[];
  };
};

function Monitors(ctx: Context) {
  const r = read<Monitor[]>(ctx, "/api/uptime/monitors");
  const states = list(ctx.config.states);
  const items = (r.data ?? [])
    .filter((m) => !states.length || states.includes(m.state.status))
    .slice(0, num(ctx.config.limit, 25));
  return (
    <State r={r}>
      {items.length === 0 ? (
        <p className="dg-note">No monitors to show.</p>
      ) : (
        <ul className="dg-rows dg-monitors">
          {items.map((m) => (
            <li key={m.id}>
              <div>
                <a
                  className="row-link"
                  href={"#monitor/" + encodeURIComponent(m.id)}
                >
                  {m.name}
                </a>
                <small>
                  <Status tone={statusTone[m.state.status] ?? "unknown"}>
                    {statusWord[m.state.status] ?? "Unknown"}
                  </Status>
                  <span>{percent(m.state.uptime24h)} in 24 h</span>
                  <span>{ms(m.state.latencyMs)}</span>
                </small>
              </div>
              {ctx.config.beats !== false && (
                <BeatBar
                  beats={m.state.recent ?? []}
                  slots={30}
                  label={m.name}
                />
              )}
            </li>
          ))}
        </ul>
      )}
    </State>
  );
}

function SLOBudgets(ctx: Context) {
  const r = read<SLO[]>(ctx, "/api/observe/slos");
  const wanted = list(ctx.config.states);
  const items = [...(r.data ?? [])]
    .filter((s) => !wanted.length || wanted.includes(stateOf(s)))
    .sort(byBudget)
    .slice(0, num(ctx.config.limit, 10));
  return (
    <State r={r}>
      {items.length === 0 ? (
        <p className="dg-note">No SLOs to show.</p>
      ) : (
        <ul className="dg-rows">
          {items.map((s) => {
            const [tone, word] = sloStates[stateOf(s)];
            const left = s.standing?.budgetRemaining;
            return (
              <li key={s.id}>
                <div>
                  <a className="row-link" href={sloHref(s.id)}>
                    {s.name}
                  </a>
                  <small>
                    <Status tone={tone}>
                      {left === null || left === undefined
                        ? word
                        : `${sloShare(left, 1)} left · ${word}`}
                    </Status>
                    <span>
                      {sloShare(s.standing?.achieved)} of {sloShare(s.target)}
                    </span>
                  </small>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </State>
  );
}

function ReadinessScores(ctx: Context) {
  const r = read<ReadinessCard[]>(ctx, "/api/readiness/services");
  const items = [...(r.data ?? [])]
    .sort((a, b) => a.score - b.score || a.name.localeCompare(b.name))
    .slice(0, num(ctx.config.limit, 10));
  const evaluated = oldestRead(items.map((c) => c.collectedAt));
  return (
    <State r={r}>
      {items.length === 0 ? (
        <p className="dg-note">No services to show.</p>
      ) : (
        <ul className="dg-rows">
          {items.map((c) => {
            const gaps = missing(c);
            return (
              <li key={c.id}>
                <div>
                  <a className="row-link" href={serviceHref(c.id)}>
                    {c.name}
                  </a>
                  <small>
                    <Status tone={toneOf(c.rank, c.next ? c.rank + 1 : c.rank)}>
                      {c.score} of 100 · {c.level?.name ?? "No level"}
                    </Status>
                    <span>
                      {gaps.length
                        ? `${gaps.length} missing, first ${gaps[0].name}`
                        : "Nothing missing"}
                    </span>
                  </small>
                </div>
              </li>
            );
          })}
          <li className="dg-note">
            Scores are the weight of the checks each service meets, out of those
            that apply
            {evaluated && `, evaluated ${formatDateTime(evaluated)}`}.
          </li>
        </ul>
      )}
    </State>
  );
}

function Clock(ctx: Context) {
  const [now, setNow] = useState(() => new Date());
  const seconds = ctx.config.seconds === true;
  useEffect(() => {
    return poll(() => setNow(new Date()), seconds ? 1000 : 15000);
  }, [seconds]);
  const zones = list(ctx.config.zones);
  const fmt = (zone?: string) =>
    formatFields(now, {
      hour: "2-digit",
      minute: "2-digit",
      ...(seconds ? { second: "2-digit" } : {}),
      hour12:
        ctx.config.hour12 === true
          ? true
          : ctx.config.hour12 === false
            ? false
            : undefined,
      timeZone: zone,
    });
  const date = (zone?: string) =>
    formatFields(now, {
      weekday: "long",
      day: "numeric",
      month: "long",
      timeZone: zone,
    });
  return (
    <div className="dg-clock">
      <time dateTime={now.toISOString()} className="dg-time">
        {fmt()}
      </time>
      {ctx.config.date !== false && <span className="dg-detail">{date()}</span>}
      {zones.length > 0 && (
        <dl className="dg-zones">
          {zones.map((z) => (
            <div key={z}>
              <dt>{z.split("/").pop()?.replace(/_/g, " ")}</dt>
              <dd>{fmt(z)}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  );
}

function Text(ctx: Context) {
  const text = String(ctx.config.text ?? "");
  return text.trim() ? (
    <div className="dg-markdown">
      <Markdown source={text} />
    </div>
  ) : (
    <p className="dg-note">No text yet. Edit the widget to write some.</p>
  );
}

function Notes(ctx: Context) {
  const [draft, setDraft] = useState<string | null>(null),
    [saving, setSaving] = useState(false),
    [error, setError] = useState("");
  const text = String(ctx.config.text ?? "");
  if (draft !== null)
    return (
      <form
        className="dg-notes-edit"
        onSubmit={(e) => {
          e.preventDefault();
          setSaving(true);
          ctx
            .setConfig({ ...ctx.config, text: draft })
            .then(() => setDraft(null))
            .catch((err) => setError(message(err)))
            .finally(() => setSaving(false));
        }}
      >
        <textarea
          aria-label="Notes, in Markdown"
          value={draft}
          maxLength={20000}
          autoFocus
          onChange={(e) => setDraft(e.target.value)}
        />
        {error && <p className="inline-error">{error}</p>}
        <div className="dg-actions">
          <button type="submit" disabled={saving}>
            Save Notes
          </button>
          <button type="button" onClick={() => setDraft(null)}>
            Cancel
          </button>
        </div>
      </form>
    );
  return (
    <div className="dg-notes">
      {text.trim() ? (
        <Markdown source={text} />
      ) : (
        <p className="dg-note">No notes yet.</p>
      )}
      {ctx.canEdit && !ctx.editing && (
        <button type="button" onClick={() => setDraft(text)}>
          <Pencil size={15} aria-hidden="true" /> Edit Notes
        </button>
      )}
    </div>
  );
}

type Folder = {
  name?: string;
  links?: { title?: string; url: string; description?: string }[];
};

function Bookmarks(ctx: Context) {
  const folders = (
    Array.isArray(ctx.config.folders) ? ctx.config.folders : []
  ) as Folder[];
  const newTab = ctx.config.newTab !== false;
  if (!folders.some((f) => f.links?.length))
    return (
      <p className="dg-note">No bookmarks yet. Edit the widget to add some.</p>
    );
  return (
    <div className="dg-bookmarks">
      {folders.map((f, i) => (
        <section key={i} aria-label={f.name || "Bookmarks"}>
          {f.name && <h3>{f.name}</h3>}
          <ul>
            {(f.links ?? []).map((l, j) => {
              let host = "";
              try {
                host = new URL(l.url).hostname;
              } catch {
                /* Saved links are checked on the server. */
              }
              const title = l.title || host;
              return (
                <li key={j}>
                  <a
                    href={l.url}
                    {...(newTab
                      ? { target: "_blank", rel: "noreferrer noopener" }
                      : { rel: "noreferrer" })}
                  >
                    <span className="dg-monogram" aria-hidden="true">
                      {title.slice(0, 2)}
                    </span>
                    <span>
                      <strong>{title}</strong>
                      {l.description && <small>{l.description}</small>}
                    </span>
                    {newTab && (
                      <ExternalLink size={14} aria-label="opens in a new tab" />
                    )}
                  </a>
                </li>
              );
            })}
          </ul>
        </section>
      ))}
    </div>
  );
}

function Heading(ctx: Context) {
  const H = ctx.config.level === 3 ? "h3" : "h2";
  return (
    <div className="dg-heading">
      <H>{String(ctx.config.text || ctx.widget.title || "Section")}</H>
      {typeof ctx.config.note === "string" && ctx.config.note && (
        <p>{ctx.config.note}</p>
      )}
    </div>
  );
}

function Group(ctx: Context) {
  const children = (
    Array.isArray(ctx.config.children) ? ctx.config.children : []
  ) as Widget[];
  const [active, setActive] = useState(0);
  if (!children.length)
    return (
      <p className="dg-note">This group is empty. Edit it to add widgets.</p>
    );
  if (ctx.config.mode === "stack")
    return (
      <div className="dg-stack">
        {children.map((c) => (
          <details key={c.id} open>
            <summary>{c.title || c.type}</summary>
            {ctx.render(c)}
          </details>
        ))}
      </div>
    );
  const current = children[Math.min(active, children.length - 1)];
  return (
    <div className="dg-group">
      <div
        role="tablist"
        aria-label={ctx.widget.title || "Group"}
        className="dg-tabs"
      >
        {children.map((c, i) => (
          <button
            key={c.id}
            type="button"
            role="tab"
            aria-selected={c.id === current.id}
            tabIndex={c.id === current.id ? 0 : -1}
            onClick={() => setActive(i)}
            onKeyDown={tabKeys}
          >
            {c.title || c.type}
          </button>
        ))}
      </div>
      <div role="tabpanel">{ctx.render(current)}</div>
    </div>
  );
}

function DeliveryNumbers(ctx: Context) {
  const r = read<Delivery>(ctx, "/api/delivery-metrics");
  return (
    <State r={r}>
      {r.data && (
        <MetricStrip
          label={`Delivery metrics, last ${plural(num(ctx.config.days, 30), "day")}`}
          items={deliveryItems(r.data.summary)}
        />
      )}
    </State>
  );
}

function WebVisits(ctx: Context) {
  const site = String(ctx.config.site ?? "");
  const r = read<Visits>(ctx, `/api/web-analytics/sites/${site}/report`);
  if (!site)
    return (
      <p className="muted">Choose a site in this widget&apos;s settings.</p>
    );
  return (
    <State r={r}>
      {r.data && (
        <MetricStrip
          label={`Visits of ${r.data.site}, last ${plural(num(ctx.config.days, 30), "day")}`}
          items={visitItems(r.data)}
        />
      )}
    </State>
  );
}

// ErrorIssues lists what an application's users run into now.
function ErrorIssues(ctx: Context) {
  const project = String(ctx.config.project ?? "");
  const r = read<IssueList>(ctx, "/api/errors/issues");
  return (
    <State r={r}>
      {r.data?.items.length === 0 ? (
        <p className="dg-note">
          <Status tone="good">No unresolved errors</Status>
        </p>
      ) : (
        <ul className="dg-rows">
          {r.data?.items.map((i) => (
            <li key={i.id}>
              <div>
                <a className="row-link" href={errorHref({ issue: i.id })}>
                  {i.title}
                </a>
                <span>
                  {[i.culprit, !project && i.project]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
                <small>
                  <Status tone={errorTone(i.level) as Tone}>
                    {capital(i.level)}
                  </Status>
                  <span>
                    {plural(i.events, "event")}
                    {i.regressedAt && " · Back"} · <Ago at={i.lastAt} />
                  </span>
                </small>
              </div>
            </li>
          ))}
        </ul>
      )}
      <p className="dg-note">
        <a className="row-link" href={errorHref({ project })}>
          All errors
        </a>
      </p>
    </State>
  );
}

// views draws each widget type; framed false draws it without a panel.
export const views: Record<
  string,
  { view: (ctx: Context) => ReactNode; framed?: boolean }
> = {
  "estate-summary": { view: EstateSummary },
  attention: { view: AttentionList },
  verdict: { view: Verdict, framed: false },
  recent: { view: Recent },
  approvals: { view: Approvals },
  delivery: { view: DeliveryNumbers },
  webanalytics: { view: WebVisits },
  errors: { view: ErrorIssues },
  servers: { view: Servers },
  alerts: { view: Alerts },
  monitors: { view: Monitors },
  slos: { view: SLOBudgets },
  readiness: { view: ReadinessScores },
  clock: { view: Clock },
  markdown: { view: Text },
  notes: { view: Notes },
  bookmarks: { view: Bookmarks },
  heading: { view: Heading, framed: false },
  group: { view: Group },
};

// The modules beyond the platform whose data a widget reads, as Core's
// widget catalog says (internal/modules/dashboards/widgets.go). A standalone
// app such as WeObserveIt does not offer these widgets; one already on a
// dashboard shows that it is not included.
export const widgetModules: Record<string, string[]> = {
  verdict: ["uptime"],
  monitors: ["uptime"],
  slos: ["observability"],
  readiness: ["readiness"],
  approvals: ["approvals"],
  delivery: ["deliverymetrics"],
  webanalytics: ["webanalytics"],
  errors: ["errortracking"],
  servers: ["environments", "monitoring", "agents"],
};

/** widgetServed reports whether the edition shows a widget type. */
export const widgetServed = (e: Edition, type: string) =>
  (widgetModules[type] ?? []).every((m) => serves(e, m));

// The section a widget's data comes from (lib/sections.ts): someone who
// hid it sees a note in the widget's place instead of its data.
export const widgetSections: Record<string, string> = {
  verdict: "status",
  monitors: "status/monitors",
  slos: "observe/slos",
  readiness: "infrastructure/readiness",
  approvals: "automation/approvals",
  delivery: "automation/delivery-metrics",
  webanalytics: "observe/web-analytics",
  errors: "observe/errors",
  servers: "infrastructure/environments",
};

/** widgetHidden reports whether the person hid a widget type's section. */
export const widgetHidden = (view: SectionView, type: string) =>
  !!widgetSections[type] && !visible(view, widgetSections[type]);
