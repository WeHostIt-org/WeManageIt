import { Enlargeable } from "../../components/DiagramViewer";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState } from "react";
import { Megaphone, Pause, Play, RefreshCw } from "lucide-react";
import LineChart from "../../components/LineChart";
import RowMenu from "../../components/RowMenu";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import {
  allows,
  api,
  message,
  type Environment,
  type Role,
} from "../../lib/api";
import WhatChanged from "../changes/WhatChanged";
import BeatBar from "./BeatBar";
import { NewIncident } from "./Incidents";
import MonitorEditor from "./MonitorEditor";
import MonitorChecks from "./MonitorChecks";
import JourneyRuns from "./JourneyRuns";
import { isJourney } from "./journey";
import {
  beatStatus,
  every,
  ms,
  percent,
  statusTone,
  statusWord,
  target,
  typeLabel,
  type Beat,
  type History,
  type Monitor,
  type Tag,
} from "./model";
import { poll } from "../../lib/poll";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

const ranges = ["1h", "6h", "24h", "7d", "30d", "1y"] as const;
const rangeWords: Record<string, string> = {
  "1h": "1 hour",
  "6h": "6 hours",
  "24h": "24 hours",
  "7d": "7 days",
  "30d": "30 days",
  "1y": "1 year",
};
const rangeMs: Record<string, number> = {
  "1h": 3600_000,
  "6h": 6 * 3600_000,
  "24h": 24 * 3600_000,
  "7d": 7 * 86400_000,
  "30d": 30 * 86400_000,
  "1y": 365 * 86400_000,
};

function certificate(m: Monitor) {
  const c = m.state.cert;
  if (!c) return { value: "None", detail: undefined as string | undefined };
  const days = Math.floor(
    (new Date(c.chainNotAfter || c.notAfter).getTime() - Date.now()) / 86400000,
  );
  return {
    value: days < 0 ? "Expired" : `${days} days`,
    detail: c.valid
      ? `Valid · ${c.issuer}`
      : `Not trusted · ${c.error ?? c.issuer}`,
  };
}

export default function MonitorPage({
  id,
  tab,
  role,
  environments,
  monitors,
  tags,
  onTab,
  onOpen,
  onClose,
  onChanged,
}: {
  id: string;
  tab: string;
  role: Role;
  environments: Environment[];
  monitors: Monitor[];
  tags: Tag[];
  onTab: (tab: string) => void;
  onOpen: (id: string, tab?: string) => void;
  onClose: () => void;
  onChanged: () => void;
}) {
  const creating = id === "new";
  const [m, setM] = useState<Monitor | null>(null);
  const [error, setError] = useState("");
  const [range, setRange] = useState<string>("24h");
  const [history, setHistory] = useState<History | null>(null);
  const [events, setEvents] = useState<Beat[] | null>(null);
  const [token, setToken] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [incident, setIncident] = useState(false);
  const admin = allows(role, "admin"),
    operator = allows(role, "operator");

  const load = useCallback(() => {
    if (creating) return;
    api<Monitor>("/uptime/monitors/" + id)
      .then((x) => {
        setM(x);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [id, creating]);
  useEffect(() => {
    load();
    return poll(load, 15000);
  }, [load]);
  useEffect(() => {
    if (creating || tab !== "overview") return;
    api<History>(`/uptime/monitors/${id}/stats?range=${range}`)
      .then(setHistory)
      .catch((e) => setError(message(e)));
  }, [id, range, tab, creating, m?.state.lastCheck]);
  useEffect(() => {
    if (creating || tab !== "events") return;
    api<Beat[]>(`/uptime/monitors/${id}/events`)
      .then(setEvents)
      .catch((e) => setError(message(e)));
  }, [id, tab, creating, m?.state.lastChange]);

  const crumbs = [
    { label: "Status" },
    { label: "Monitors", onClick: onClose },
    { label: creating ? "New monitor" : (m?.name ?? "Monitor") },
  ];
  if (creating)
    return (
      <div className="workspace-page st-page">
        <ResourceHeader crumbs={crumbs} title="New Monitor" />
        <MonitorEditor
          monitor={null}
          role={role}
          environments={environments}
          monitors={monitors}
          tags={tags}
          onCancel={onClose}
          onSaved={(saved) => {
            onChanged();
            if (saved.pushToken)
              sessionStorage.setItem("wmi-push-" + saved.id, saved.pushToken);
            onOpen(saved.id);
          }}
        />
      </div>
    );
  if (!m)
    return (
      <div className="workspace-page st-page">
        <ResourceHeader crumbs={crumbs} title="Monitor" />
        <ErrorBox error={error} />
      </div>
    );

  async function act(action: string, body?: unknown) {
    setBusy(true);
    try {
      const out = await api<Monitor>(
        `/uptime/monitors/${id}/${action}`,
        "POST",
        body,
      );
      if (action === "clone") {
        onChanged();
        return onOpen(out.id, "settings");
      }
      if (out.pushToken) setToken(out.pushToken);
      setM(out);
      onChanged();
      if (action === "check") setTimeout(load, 2500);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    if (
      !(await confirmAction({
        title: `Delete Monitor “${m!.name}” and Its History?`,
        body: "This cannot be undone.",
        confirmLabel: "Delete Monitor",
        danger: true,
      }))
    )
      return;
    try {
      await api("/uptime/monitors/" + id, "DELETE");
      onChanged();
      onClose();
    } catch (e) {
      setError(message(e));
    }
  }
  const stored = sessionStorage.getItem("wmi-push-" + id);
  const pushToken = token || stored || "";
  const cert = certificate(m);
  const parent = monitors.find((x) => x.id === m.parentId);
  const children = monitors.filter((x) => x.parentId === m.id);
  const chartSeries = history
    ? [
        {
          label: "Average response",
          points: history.buckets.map((b) => ({
            at: b.at,
            value: b.avgLatency === null ? null : Math.round(b.avgLatency),
          })),
        },
        {
          label: "Slowest response",
          points: history.buckets.map((b) => ({
            at: b.at,
            value: b.maxLatency === null ? null : Math.round(b.maxLatency),
          })),
        },
      ]
    : [];
  const menu = [
    ...(admin ? [{ label: "Clone", onSelect: () => act("clone") }] : []),
    ...(admin && m.type === "push"
      ? [{ label: "Replace push token", onSelect: () => act("push-token") }]
      : []),
    ...(admin ? [{ label: "Delete", danger: true, onSelect: remove }] : []),
  ];
  return (
    <div className="workspace-page st-page">
      <ResourceHeader
        crumbs={crumbs}
        title={m.name}
        kind={typeLabel(m.type)}
        meta={
          <>
            {[target(m), "every " + every(m.intervalSeconds)]
              .filter(Boolean)
              .join(" · ")}
            {m.state.lastCheck && (
              <>
                {" · "}
                <Ago at={m.state.lastCheck} prefix="checked " />
              </>
            )}
          </>
        }
        actions={
          <>
            {operator &&
              m.active &&
              m.type !== "manual" &&
              m.type !== "push" && (
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => act("check")}
                >
                  <RefreshCw size={16} aria-hidden="true" /> Check Now
                </button>
              )}
            {operator && (
              <button
                type="button"
                disabled={busy}
                onClick={() => act(m.active ? "pause" : "resume")}
              >
                {m.active ? (
                  <Pause size={16} aria-hidden="true" />
                ) : (
                  <Play size={16} aria-hidden="true" />
                )}
                {m.active ? "Pause" : "Resume"}
              </button>
            )}
            {menu.length > 0 && (
              <RowMenu label={"More for " + m.name} actions={menu} />
            )}
          </>
        }
      />
      <ErrorBox error={error} />
      <MetricStrip
        label="Monitor state"
        items={[
          {
            label: "State",
            value: (
              <Status tone={statusTone[m.state.status]}>
                {statusWord[m.state.status]}
              </Status>
            ),
            detail: m.state.lastChange ? (
              <Ago at={m.state.lastChange} prefix="since " />
            ) : undefined,
          },
          { label: "Uptime 24 h", value: percent(m.state.uptime24h) },
          { label: "Uptime 30 days", value: percent(m.state.uptime30d) },
          { label: "Uptime 1 year", value: percent(m.state.uptime1y) },
          {
            label: "Average response",
            value: ms(m.state.avgLatency24h),
            detail: "over 24 hours",
          },
          ...(m.state.cert
            ? [{ label: "Certificate", value: cert.value, detail: cert.detail }]
            : []),
        ]}
      />
      <Tabs
        label="Monitor"
        active={tab}
        onChange={onTab}
        tabs={[
          { id: "overview", label: "Overview" },
          ...(isJourney(m.type) ? [{ id: "runs", label: "Runs" }] : []),
          { id: "checks", label: "Checks" },
          { id: "events", label: "Events" },
          {
            id: "settings",
            label: admin ? "Settings" : "Settings (Read Only)",
          },
        ]}
      >
        {tab === "overview" && (
          <div className="workspace-columns">
            <div className="workspace-stack">
              <Panel
                title="Recent Checks"
                meta={
                  m.state.recent ? `${m.state.recent.length} shown` : undefined
                }
              >
                <BeatBar
                  beats={m.state.recent ?? []}
                  slots={100}
                  label={m.name}
                  large
                />
                <p className="st-latest">
                  {m.state.message ? (
                    <>
                      <span className="sr-only">Latest result: </span>
                      {m.state.message}
                    </>
                  ) : (
                    // A check without a message still ran.
                    !m.state.recent?.length && "No check has run yet."
                  )}
                </p>
                {operator && m.state.status === "down" && (
                  <p className="st-latest">
                    <button type="button" onClick={() => setIncident(true)}>
                      <Megaphone size={16} aria-hidden="true" /> Open an
                      Incident
                    </button>
                  </p>
                )}
                {incident && (
                  <NewIncident
                    monitorId={m.id}
                    monitors={monitors}
                    onClose={() => setIncident(false)}
                    onSaved={() => {
                      setIncident(false);
                      window.history.pushState(null, "", "#Incidents");
                      dispatchEvent(new PopStateEvent("popstate"));
                    }}
                  />
                )}
                {m.type === "manual" && operator && (
                  <form
                    className="st-manual"
                    onSubmit={(e) => e.preventDefault()}
                    aria-label="Set the state by hand"
                  >
                    <label>
                      <span>Note shown with the change</span>
                      <input
                        value={note}
                        maxLength={500}
                        onChange={(e) => setNote(e.target.value)}
                        placeholder="Card provider outage"
                      />
                    </label>
                    <div className="button-row">
                      {(["up", "down", "maintenance"] as const).map((s) => (
                        <button
                          key={s}
                          type="button"
                          disabled={busy}
                          onClick={() =>
                            void act("status", {
                              status: s,
                              message: note.trim(),
                            }).then(() => setNote(""))
                          }
                        >
                          Mark {statusWord[s].toLowerCase()}
                        </button>
                      ))}
                    </div>
                  </form>
                )}
              </Panel>
              <Panel
                title="Response Time"
                meta={
                  history
                    ? `Uptime ${percent(history.uptime)} over ${rangeWords[range]}`
                    : undefined
                }
                action={
                  <div className="st-range" role="group" aria-label="Range">
                    {ranges.map((r) => (
                      <button
                        key={r}
                        type="button"
                        aria-pressed={r === range}
                        onClick={() => setRange(r)}
                      >
                        {r}
                      </button>
                    ))}
                  </div>
                }
              >
                {history ? (
                  // The axis is the whole range, so a new monitor's first
                  // checks sit at the right edge.
                  <LineChart
                    series={chartSeries}
                    unit=" ms"
                    max={0}
                    label={`Response time over ${rangeWords[range]}`}
                    from={Math.min(
                      Date.now() - (rangeMs[range] ?? 86400_000),
                      ...history.buckets.map((b) => new Date(b.at).getTime()),
                    )}
                    to={Date.now()}
                  />
                ) : (
                  <p className="chart-empty">Loading…</p>
                )}
              </Panel>
              {m.type === "push" && (
                <Panel title="Push URL">
                  {pushToken ? (
                    <>
                      <p className="st-quiet">
                        Have the service request this address at least every{" "}
                        {every(m.intervalSeconds)}. Copy it now: the token is
                        shown only once.{" "}
                        <HelpTip as="span" doc="status">
                          Add <code>?status=down&amp;msg=…</code> to report a
                          failure, and <code>&amp;ping=</code> with milliseconds
                          to record a response time.
                        </HelpTip>
                      </p>
                      <pre className="st-code">
                        {location.origin}/api/push/{pushToken}
                        ?status=up&amp;msg=OK&amp;ping=
                      </pre>
                    </>
                  ) : (
                    <p className="st-quiet">
                      The token was shown when the monitor was created. Replace
                      it from the menu to get a new address; the old one stops
                      working.
                    </p>
                  )}
                </Panel>
              )}
              {m.type === "real-browser" && m.spec.screenshot === true && (
                <Panel title="Last Screenshot">
                  <Enlargeable
                    className="st-shot"
                    loading="lazy"
                    decoding="async"
                    src={`/api/uptime/monitors/${m.id}/screenshot?v=${m.state.lastCheck ?? ""}`}
                    alt={`The page ${target(m)} as the last check saw it`}
                  />
                </Panel>
              )}
              <WhatChanged
                objects={["uptime-monitor:" + m.id]}
                at={m.state.lastChange ?? ""}
              />
            </div>
            <Panel title="Details">
              <Facts
                items={[
                  ["Type", typeLabel(m.type)],
                  ["Checks", target(m) || undefined],
                  ["Interval", every(m.intervalSeconds)],
                  [
                    "Retries",
                    m.maxRetries
                      ? `${m.maxRetries}, every ${every(m.retryIntervalSeconds)}`
                      : "None: the first failure is down",
                  ],
                  [
                    "Group",
                    parent ? (
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onOpen(parent.id)}
                      >
                        {parent.name}
                      </button>
                    ) : (
                      "—"
                    ),
                  ],
                  ...(children.length
                    ? [
                        ["Members", `${children.length} monitors`] as [
                          string,
                          string,
                        ],
                      ]
                    : []),
                  [
                    "Tags",
                    m.tags.length
                      ? m.tags
                          .map((t) => t.name + (t.value ? `: ${t.value}` : ""))
                          .join(", ")
                      : "—",
                  ],
                  [
                    "Upside down",
                    m.spec.upsideDown
                      ? "Yes: up when the check fails"
                      : undefined,
                  ],
                  [
                    "Certificate",
                    m.state.cert
                      ? `${m.state.cert.subject}, expires ${formatDate(m.state.cert.notAfter)}`
                      : undefined,
                  ],
                  ["Created", formatDateTime(m.createdAt)],
                  ["Description", m.description || undefined],
                ]}
              />
            </Panel>
          </div>
        )}
        {tab === "runs" && isJourney(m.type) && (
          <JourneyRuns id={m.id} admin={admin} lastCheck={m.state.lastCheck} />
        )}
        {tab === "checks" && (
          <MonitorChecks id={m.id} lastCheck={m.state.lastCheck} />
        )}
        {tab === "events" && (
          <Panel
            title="Events"
            meta={
              <HelpTip as="span" doc="status">
                Changes of state, newest first
              </HelpTip>
            }
            flush
          >
            <div className="table-scroll">
              <table className="st-table">
                <thead>
                  <tr>
                    <th scope="col">When</th>
                    <th scope="col">State</th>
                    <th scope="col">Message</th>
                    <th scope="col" className="num">
                      Response
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {!events && (
                    <tr>
                      <td colSpan={4} className="st-quiet">
                        <LoadingPlaceholder
                          label="Loading…"
                          rows={3}
                          columns={4}
                          inset
                        />
                      </td>
                    </tr>
                  )}
                  {events?.length === 0 && (
                    <tr>
                      <td colSpan={4} className="st-quiet">
                        No changes recorded yet.
                      </td>
                    </tr>
                  )}
                  {events?.map((e) => (
                    <tr key={e.at}>
                      <th scope="row">
                        <time dateTime={e.at}>{formatDateTime(e.at)}</time>
                      </th>
                      <td>
                        <Status tone={statusTone[beatStatus(e.status)]}>
                          {statusWord[beatStatus(e.status)]}
                        </Status>
                      </td>
                      <td className="st-message">{e.message || "—"}</td>
                      <td className="num">{ms(e.latencyMs)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
        )}
        {tab === "settings" && (
          <MonitorEditor
            key={m.version}
            monitor={m}
            role={role}
            environments={environments}
            monitors={monitors}
            tags={tags}
            readOnly={!admin}
            onCancel={() => onTab("overview")}
            onSaved={(saved) => {
              setM(saved);
              onChanged();
              onTab("overview");
            }}
          />
        )}
      </Tabs>
    </div>
  );
}
