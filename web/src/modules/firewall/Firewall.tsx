// Firewall Management (docs/FIREWALL.md), phases FW1 to FW8: read-only, but
// for the external scan (Exposure), which only connects, and rule sets
// (Managed.tsx), which write WeManageIt's own nftables table, active
// response (Response.tsx), which bans through CrowdSec's and Fail2ban's
// guarded paths, and Cloudflare changes (CloudflareChanges.tsx). Overview
// of every Server's firewall, blocked addresses merged across sources, a
// Server's engines and rules, traffic, proxies (Pangolin and Traefik),
// exposure, Cloudflare and the settings. Live views are read again every 1 to 5
// seconds while the tab is visible and not paused.
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState } from "react";
import { api, message, type Environment, type User } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, SectionTitle } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import BarChart from "../../components/BarChart";
import { HelpTip } from "../../components/HelpTip";
import {
  actionTone,
  engineLabel,
  engineStateText,
  eventAction,
  filterRules,
  freshness,
  hourBars,
  ruleMatch,
  sourceLabel,
  sourceLabels,
  stateText,
  storedInterval,
  storeInterval,
  type BlocksView,
  type FirewallSettings,
  type HostView,
  type Overview,
  type SecurityEvent,
  type SettingsView,
} from "./model";
import { CloudflareTab, ProxyTab } from "./Proxy";
import { TrafficTab } from "./Traffic";
import { ExposureTab } from "./Exposure";
import { PathsTab } from "./Paths";
import { ManagedPanel, RuleChangesSettings, RuleSetsTab } from "./Managed";
import { LiveBar, useLiveRead, useNow } from "./live";
import { ThreatIntelTab } from "./ThreatIntel";
import { ResponseSettings, ResponseTab } from "./Response";
import { IDSSettings, IDSTab } from "./IDS";
import { AlertsTab, InvestigateTab, LogsTab, ReportsTab } from "./Investigate";
import { DevicesTab } from "./Devices";
import { LogInputsTab } from "./LogInputs";
import { EngineCatalog, PosturePanel } from "./Posture";
import { capabilityText, scoreTone } from "./insight";
import { SettingScope } from "../../components/SettingsSection";
import "./firewall.css";

type TabId =
  | "overview"
  | "blocks"
  | "rules"
  | "traffic"
  | "proxy"
  | "exposure"
  | "paths"
  | "rulesets"
  | "devices"
  | "loginputs"
  | "threat"
  | "response"
  | "ids"
  | "investigate"
  | "logs"
  | "reports"
  | "alerts"
  | "cloudflare"
  | "settings";

function tabFromHash(): TabId {
  const t = new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab");
  return t === "blocks" ||
    t === "rules" ||
    t === "traffic" ||
    t === "proxy" ||
    t === "exposure" ||
    t === "paths" ||
    t === "rulesets" ||
    t === "devices" ||
    t === "loginputs" ||
    t === "threat" ||
    t === "response" ||
    t === "ids" ||
    t === "investigate" ||
    t === "logs" ||
    t === "reports" ||
    t === "alerts" ||
    t === "cloudflare" ||
    t === "settings"
    ? t
    : "overview";
}

const adminTabs: TabId[] = ["settings", "cloudflare", "devices", "loginputs"];

function addressFromHash(): string {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("address") ?? ""
  );
}

function serverFromHash(): string {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("server") ?? ""
  );
}

function setHash(tab: TabId, server = "") {
  const q = new URLSearchParams();
  if (tab !== "overview") q.set("tab", tab);
  if (server) q.set("server", server);
  const s = q.toString();
  history.replaceState(null, "", "#Firewall" + (s ? "?" + s : ""));
}

function Events({ list, label }: { list: SecurityEvent[]; label: string }) {
  if (!list.length) return <p className="panel-note">No events yet.</p>;
  return (
    <div className="table-scroll">
      <table aria-label={label}>
        <thead>
          <tr>
            <th>When</th>
            <th>What</th>
            <th>Source</th>
            <th>From</th>
            <th>Port</th>
            <th>Server</th>
          </tr>
        </thead>
        <tbody>
          {list.map((e) => (
            <tr key={e.id}>
              <td>
                <Ago at={e.at} />
              </td>
              <td>
                <Status
                  tone={
                    e.action === "block" || e.action === "ban"
                      ? "bad"
                      : "neutral"
                  }
                >
                  {eventAction(e.action)}
                </Status>
                {e.weight > 1 && <span className="muted"> ×{e.weight}</span>}
                {e.rule && <div className="muted">{e.rule}</div>}
              </td>
              <td>{sourceLabel(e.source)}</td>
              <td>
                {e.srcIp ? <code>{e.srcIp}</code> : "-"}
                {e.geo && <span className="muted"> {e.geo}</span>}
              </td>
              <td>{e.port ? `${e.port}/${e.proto.toLowerCase()}` : "-"}</td>
              <td>{e.server || "-"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function OverviewTab({
  data,
  onOpen,
}: {
  data: Overview;
  onOpen: (id: string) => void;
}) {
  const now = useNow();
  if (!data.servers.length)
    return (
      <Empty title="No Firewalls Read Yet">
        WeManageIt reads the firewall of agent-managed Servers with host
        management turned on.{" "}
        <HelpTip as="span" doc="firewall">
          The agent needs the host's network namespace and -host-root.
        </HelpTip>
      </Empty>
    );
  const bars = hourBars(data.hourly);
  return (
    <>
      <MetricStrip
        label="Firewalls across the fleet"
        items={[
          {
            label: "Servers Read",
            value: data.reading,
            detail: `of ${data.servers.length}`,
          },
          { label: "Cannot Be Read", value: data.unavailable },
          { label: "With Conflicts", value: data.conflicts },
          { label: "Blocked Addresses", value: data.blocked },
          { label: "Blocked in 24 Hours", value: data.blocked24h },
        ]}
      />
      <PosturePanel posture={data.posture} onOpen={onOpen} />
      <Panel title="Servers" flush>
        <div className="table-scroll">
          <table aria-label="Servers and their firewalls">
            <thead>
              <tr>
                <th>Server</th>
                <th>Score</th>
                <th>State</th>
                <th>Controlling</th>
                <th>Engines</th>
                <th>Rules</th>
                <th>Freshness</th>
              </tr>
            </thead>
            <tbody>
              {data.servers.map((s) => {
                const st = stateText(s.state);
                const f = freshness(s.checkedAt, now, 5, s.staleReason);
                const score = data.posture.servers.find(
                  (p) => p.environmentId === s.environmentId,
                )?.score;
                return (
                  <tr key={s.environmentId}>
                    <td>
                      <button
                        type="button"
                        className="link-button row-link"
                        onClick={() => onOpen(s.environmentId)}
                      >
                        {s.name}
                      </button>
                    </td>
                    <td>
                      {score === undefined ? (
                        <span className="muted">Not scored</span>
                      ) : (
                        <Status tone={scoreTone(score)}>{score}</Status>
                      )}
                    </td>
                    <td>
                      <Status tone={st.tone}>{st.text}</Status>
                      {s.state !== "ok" && s.message && (
                        <div className="muted">{s.message}</div>
                      )}
                      {s.conflicts.length > 0 && (
                        <div>
                          <Status tone="warn">
                            {s.conflicts.length === 1
                              ? "1 conflict"
                              : `${s.conflicts.length} conflicts`}
                          </Status>
                        </div>
                      )}
                    </td>
                    <td>{s.controlling ? engineLabel(s.controlling) : "-"}</td>
                    <td>
                      {s.engines
                        .filter((e) => e.state === "ok")
                        .map((e) => engineLabel(e.id))
                        .join(", ") || "-"}
                    </td>
                    <td>{s.rules}</td>
                    <td>
                      <Status tone={f.fresh ? "good" : "warn"}>
                        {f.fresh ? f.text : "Stale"}
                      </Status>
                      {!f.fresh && <div className="muted">{f.text}</div>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </Panel>
      <div className="workspace-columns">
        <Panel title="Blocked and Allowed" meta="Last 24 hours">
          {bars.blocked.some((v) => v > 0) ||
          bars.allowed.some((v) => v > 0) ? (
            <BarChart
              label="Blocked and allowed events per hour, last 24 hours"
              at={data.generatedAt}
              categories={bars.categories}
              series={[
                { label: "Blocked", values: bars.blocked },
                { label: "Allowed", values: bars.allowed },
              ]}
            />
          ) : (
            <p className="panel-text">
              No firewall events in the last 24 hours.
            </p>
          )}
        </Panel>
        <Panel title="Engines">
          {data.engines.length ? (
            <ul className="plain-list">
              {data.engines.map((e) => (
                <li key={e.id}>
                  <strong>{engineLabel(e.id)}</strong>: {e.active} active
                  {e.inactive > 0 && `, ${e.inactive} inactive`}
                  {e.problems > 0 && (
                    <>
                      , <Status tone="bad">{e.problems} with problems</Status>
                    </>
                  )}
                </li>
              ))}
            </ul>
          ) : (
            <p className="panel-text">No engine found yet.</p>
          )}
        </Panel>
      </div>
      <div className="workspace-columns">
        <Panel title="Top Blocked Sources" meta="Last 24 hours" flush>
          {data.topSources.length ? (
            <div className="table-scroll">
              <table aria-label="Top blocked sources">
                <thead>
                  <tr>
                    <th>Address</th>
                    <th>Country</th>
                    <th>Network</th>
                    <th>Events</th>
                  </tr>
                </thead>
                <tbody>
                  {data.topSources.map((t) => (
                    <tr key={t.address}>
                      <td>
                        <code>{t.address}</code>
                      </td>
                      <td>{t.geo || "-"}</td>
                      <td>{t.asn ? `AS${t.asn} ${t.asOrg ?? ""}` : "-"}</td>
                      <td>{t.events}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="panel-note">Nothing blocked in 24 hours.</p>
          )}
        </Panel>
        <Panel title="Top Blocked Ports" meta="Last 24 hours" flush>
          {data.topPorts.length ? (
            <div className="table-scroll">
              <table aria-label="Top blocked ports">
                <thead>
                  <tr>
                    <th>Port</th>
                    <th>Events</th>
                  </tr>
                </thead>
                <tbody>
                  {data.topPorts.map((t) => (
                    <tr key={`${t.port}/${t.proto}`}>
                      <td>
                        {t.port}/{(t.proto ?? "").toLowerCase()}
                      </td>
                      <td>{t.events}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="panel-note">Nothing blocked in 24 hours.</p>
          )}
        </Panel>
      </div>
      <Panel title="Recent Events" flush>
        <Events list={data.recent} label="Recent security events" />
      </Panel>
    </>
  );
}

function BlocksTab() {
  const [view, setView] = useState<BlocksView | null>(null),
    [query, setQuery] = useState(""),
    [search, setSearch] = useState(""),
    [source, setSource] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const q = new URLSearchParams();
      if (search) q.set("q", search);
      if (source) q.set("source", source);
      setView(await api<BlocksView>("/firewall/blocks?" + q.toString()));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [search, source]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall"], load);
  return (
    <>
      <ErrorBox error={error} />
      {view?.sources
        .filter((s) => !s.ok)
        .map((s) => (
          <div className="notice warning" role="status" key={s.name}>
            {sourceLabel(s.name)} did not answer; its blocks are missing below.
          </div>
        ))}
      <Panel title="Blocked Addresses" meta="Most widely blocked first" flush>
        <form
          className="toolbar"
          onSubmit={(e) => {
            e.preventDefault();
            setSearch(query.trim());
          }}
        >
          <input
            aria-label="Search for an address or range"
            placeholder="Address or range, such as 203.0.113.0/24"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <button type="submit">Search</button>
          <label className="inline-field">
            Source{" "}
            <select value={source} onChange={(e) => setSource(e.target.value)}>
              <option value="">All</option>
              {(view?.sources ?? []).map((s) => (
                <option key={s.name} value={s.name}>
                  {sourceLabel(s.name)}
                </option>
              ))}
            </select>
          </label>
        </form>
        {!view ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : view.blocks.length === 0 ? (
          <p className="panel-note">
            {search || source
              ? "No blocked address matches."
              : "Nothing is blocked by any source."}
          </p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Blocked addresses across sources">
              <thead>
                <tr>
                  <th>Address</th>
                  <th>Sources</th>
                  <th>Servers</th>
                  <th>Where</th>
                  <th>Country</th>
                  <th>Since</th>
                </tr>
              </thead>
              <tbody>
                {view.blocks.map((b) => (
                  <tr key={b.address}>
                    <td>
                      <code>{b.address}</code>
                    </td>
                    <td>{b.sources.map(sourceLabel).join(", ")}</td>
                    <td>{b.servers}</td>
                    <td>
                      {b.places
                        .slice(0, 3)
                        .map((p) => `${p.server}: ${p.detail}`)
                        .join("; ")}
                      {b.places.length > 3 &&
                        ` and ${b.places.length - 3} more`}
                    </td>
                    <td>{b.geo || "-"}</td>
                    <td>{b.since ? <Ago at={b.since} /> : "-"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {view?.more && (
          <p className="panel-note">
            Showing the first 2,000. Search to narrow the list.
          </p>
        )}
      </Panel>
    </>
  );
}

function RulesTab({
  overview,
  server,
  onServer,
  interval,
  paused,
  onInterval,
  onPause,
}: {
  overview: Overview | null;
  server: string;
  onServer: (id: string) => void;
  interval: number;
  paused: boolean;
  onInterval: (n: number) => void;
  onPause: () => void;
}) {
  const [view, setView] = useState<HostView | null>(null),
    [query, setQuery] = useState(""),
    [engine, setEngine] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const servers = overview?.servers ?? [];
  // Without a choice, the first Server that can be read.
  const chosen =
    server ||
    (servers.find((s) => s.state === "ok") ?? servers[0])?.environmentId ||
    "";
  const load = useCallback(async () => {
    if (!chosen) return;
    try {
      setView(
        await api<HostView>(
          `/environments/${chosen}/firewall?live=1&max=${interval}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [chosen, interval]);
  useEffect(() => {
    setView(null);
    void load();
  }, [load]);
  useLiveRead(load, interval, paused || !view?.live.on);
  // The agent sends what changes while the page is open.
  useLive(
    paused || !chosen ? [] : [`api:/environments/${chosen}/firewall`],
    load,
  );
  async function refresh() {
    setBusy(true);
    try {
      setView(
        await api<HostView>(`/environments/${chosen}/firewall/refresh`, "POST"),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (overview && !servers.length)
    return (
      <Empty title="No Firewalls Read Yet">
        Turn on host management for an agent-managed Server to read its
        firewall.
      </Empty>
    );
  const rules = view ? filterRules(view.ruleList, query, engine) : [];
  const st = view ? stateText(view.state, view.message) : null;
  return (
    <>
      <div className="toolbar">
        <label className="inline-field">
          Server{" "}
          <select value={chosen} onChange={(e) => onServer(e.target.value)}>
            {servers.map((s) => (
              <option key={s.environmentId} value={s.environmentId}>
                {s.name}
              </option>
            ))}
          </select>
        </label>
      </div>
      <ErrorBox error={error} />
      {!view ? (
        <LoadingPlaceholder label="Loading the firewall…" kind="overview" />
      ) : (
        <>
          <LiveBar
            checkedAt={view.checkedAt}
            reason={view.staleReason}
            on={view.live.on}
            interval={interval}
            paused={paused}
            onInterval={onInterval}
            onPause={onPause}
            onRefresh={() => void refresh()}
            busy={busy}
          />
          {st && view.state !== "ok" && (
            <div className="notice warning" role="status">
              <Status tone={st.tone}>{st.text}</Status>
              {view.ruleList.length > 0 &&
                " The rules below are from the last good read."}
            </div>
          )}
          {view.conflicts.map((c) => (
            <div className="notice warning" role="status" key={c}>
              {c}
            </div>
          ))}
          <ManagedPanel environmentId={chosen} />
          <Panel title="Engines" flush>
            {view.engineDetails.length === 0 ? (
              <p className="panel-note">No engine read.</p>
            ) : (
              <div className="table-scroll">
                <table aria-label="Firewall engines on this Server">
                  <thead>
                    <tr>
                      <th>Engine</th>
                      <th>State</th>
                      <th>Version</th>
                      <th>Default Policy</th>
                      <th>Rules</th>
                      <th>WeManageIt Can</th>
                    </tr>
                  </thead>
                  <tbody>
                    {view.engineDetails.map((e) => {
                      const es = engineStateText(e.state);
                      return (
                        <tr key={e.id}>
                          <td>
                            {engineLabel(e.id)}
                            {view.controlling === e.id && (
                              <div className="muted">Controlling</div>
                            )}
                          </td>
                          <td>
                            <Status tone={es.tone}>{es.text}</Status>
                            {e.message && (
                              <div className="muted">{e.message}</div>
                            )}
                          </td>
                          <td>
                            {e.version || "-"}
                            {e.backend && (
                              <div className="muted">{e.backend}</div>
                            )}
                          </td>
                          <td>
                            {(e.policies ?? [])
                              .map(
                                (p) => `${p.direction || p.scope}: ${p.policy}`,
                              )
                              .join(", ") || "-"}
                          </td>
                          <td>{e.rules}</td>
                          <td>{capabilityText(e.capabilities ?? [])}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
            <EngineCatalog />
          </Panel>
          <Panel
            title="Rules"
            meta={
              view.truncated
                ? `First ${view.ruleList.length}; more exist`
                : `${view.ruleList.length} rules, in evaluation order`
            }
            flush
          >
            <div className="toolbar">
              <input
                aria-label="Search rules"
                placeholder="Search rules"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
              <label className="inline-field">
                Engine{" "}
                <select
                  value={engine}
                  onChange={(e) => setEngine(e.target.value)}
                >
                  <option value="">All</option>
                  {[...new Set(view.ruleList.map((r) => r.engine))].map(
                    (id) => (
                      <option key={id} value={id}>
                        {engineLabel(id)}
                      </option>
                    ),
                  )}
                </select>
              </label>
            </div>
            {rules.length === 0 ? (
              <p className="panel-note">
                {view.ruleList.length ? "No rule matches." : "No rules read."}
              </p>
            ) : (
              <div className="table-scroll">
                <table aria-label="Firewall rules">
                  <thead>
                    <tr>
                      <th>Engine</th>
                      <th>Chain</th>
                      <th>Action</th>
                      <th>Matches</th>
                      <th>Packets</th>
                      <th>Native</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rules.map((r, i) => (
                      <tr key={i}>
                        <td>{engineLabel(r.engine)}</td>
                        <td>
                          {r.chain || "-"}
                          {r.direction && (
                            <div className="muted">{r.direction}</div>
                          )}
                        </td>
                        <td>
                          <Status tone={actionTone(r.action)}>
                            {r.action || "-"}
                          </Status>
                        </td>
                        <td>
                          {ruleMatch(r)}
                          {r.comment && (
                            <div className="muted">{r.comment}</div>
                          )}
                          {!r.expressed && (
                            <div className="muted">
                              Shown natively; not fully expressed
                            </div>
                          )}
                        </td>
                        <td>{r.packets ?? "-"}</td>
                        <td>
                          {r.native ? (
                            <code className="wrap">{r.native}</code>
                          ) : (
                            "-"
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
          {view.published.length > 0 && (
            <Panel title="Ports Docker Publishes" flush>
              <div className="table-scroll">
                <table aria-label="Ports Docker publishes">
                  <thead>
                    <tr>
                      <th>Container</th>
                      <th>Host Port</th>
                      <th>Container Port</th>
                    </tr>
                  </thead>
                  <tbody>
                    {view.published.map((p) => (
                      <tr key={`${p.container}-${p.hostPort}-${p.proto}`}>
                        <td>{p.container}</td>
                        <td>
                          {p.hostIp ? `${p.hostIp}:` : ""}
                          {p.hostPort}/{p.proto}
                        </td>
                        <td>{p.port}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Panel>
          )}
          <Panel title="Recent Events" meta={view.logSource || undefined} flush>
            <Events list={view.recent} label="Recent events on this Server" />
          </Panel>
        </>
      )}
    </>
  );
}

function SettingsTab() {
  const [s, setS] = useState<SettingsView | null>(null),
    [vantages, setVantages] = useState<{ id: string; name: string }[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    try {
      setS(await api<SettingsView>("/firewall/settings"));
      const envs = await api<Environment[]>("/environments");
      setVantages(
        envs
          .filter((e) => e.endpoint.startsWith("agent://"))
          .map((e) => ({ id: e.id, name: e.name })),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  if (!s)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading…" kind="card" />
    );
  const set = (p: Partial<FirewallSettings>) => setS({ ...s, ...p });
  async function save() {
    if (!s) return;
    setBusy(true);
    setNotice("");
    try {
      const { geoipDatabases, ...body } = s;
      const saved = await api<FirewallSettings>(
        "/firewall/settings",
        "PUT",
        body,
      );
      setS({ ...saved, geoipDatabases });
      setNotice("Settings saved.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function updateGeo() {
    setBusy(true);
    setNotice("");
    try {
      const dbs = await api<SettingsView["geoipDatabases"]>(
        "/firewall/geoip/update",
        "POST",
      );
      setS((cur) => (cur ? { ...cur, geoipDatabases: dbs } : cur));
      setNotice("GeoIP databases updated.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const num = (v: string) => Math.round(Number(v) || 0);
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
      <Panel title="Reading">
        <div className="form-grid">
          <label className="check">
            <input
              type="checkbox"
              checked={s.live}
              onChange={(e) => set({ live: e.target.checked })}
            />{" "}
            Live Reads
            <small className="help-text">
              Read a Server again while someone watches it, so views stay within
              5 seconds.
            </small>
          </label>
          <Field label="Background Interval (Seconds)" hint="30 to 3,600.">
            <input
              type="number"
              min={30}
              max={3600}
              value={s.backgroundSeconds}
              onChange={(e) => set({ backgroundSeconds: num(e.target.value) })}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={s.readLogs}
              onChange={(e) => set({ readLogs: e.target.checked })}
            />{" "}
            Read Firewall Logs
          </label>
        </div>
      </Panel>
      <Panel title="Events and Privacy">
        <div className="form-grid">
          <Field label="Keep Events (Days)" hint="7 to 365.">
            <input
              type="number"
              min={7}
              max={365}
              value={s.eventDays}
              onChange={(e) => set({ eventDays: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Keep Hourly Summaries (Days)"
            hint="30 to 730. Hourly counts without addresses, for long reports."
          >
            <input
              type="number"
              min={30}
              max={730}
              value={s.summaryDays}
              onChange={(e) => set({ summaryDays: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Keep Full Addresses (Days)"
            hint="1 to 30. After this, addresses are stored as their /24 or /48 network."
            keepHint
          >
            <input
              type="number"
              min={1}
              max={30}
              value={s.fullIpDays}
              onChange={(e) => set({ fullIpDays: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Events per Minute per Source"
            hint="100 to 100,000. Beyond it, events are sampled."
          >
            <input
              type="number"
              min={100}
              max={100000}
              value={s.eventsPerMinute}
              onChange={(e) => set({ eventsPerMinute: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Keep Per-Minute Counts (Days)"
            hint="1 to 30. Per-minute proxy counts, top paths, agents and clients, and per-minute traffic. Hourly traffic is kept as long as events."
          >
            <input
              type="number"
              min={1}
              max={30}
              value={s.countDays}
              onChange={(e) => set({ countDays: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Read Cloudflare Every (Seconds)"
            hint="60 to 3,600. Cloudflare limits how often its API may be asked."
          >
            <input
              type="number"
              min={60}
              max={3600}
              value={s.cloudflareSeconds}
              onChange={(e) => set({ cloudflareSeconds: num(e.target.value) })}
            />
          </Field>
        </div>
        <fieldset>
          <legend>Event Sources</legend>
          {Object.keys(sourceLabels).map((id) => (
            <label className="check" key={id}>
              <input
                type="checkbox"
                checked={s.sources[id] ?? true}
                onChange={(e) =>
                  set({ sources: { ...s.sources, [id]: e.target.checked } })
                }
              />{" "}
              {sourceLabel(id)}
            </label>
          ))}
        </fieldset>
      </Panel>
      <Panel title="Exposure">
        <div className="form-grid">
          <Field
            label="Read Listening Ports Every (Seconds)"
            hint="60 to 3,600."
          >
            <input
              type="number"
              min={60}
              max={3600}
              value={s.exposureSeconds}
              onChange={(e) => set({ exposureSeconds: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Certificate Warning (Days)"
            hint="1 to 90 days before a certificate the scan read expires."
          >
            <input
              type="number"
              min={1}
              max={90}
              value={s.certDays}
              onChange={(e) => set({ certDays: num(e.target.value) })}
            />
          </Field>
        </div>
        <fieldset>
          <legend>External Scans</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={s.exposureScans}
              onChange={(e) => set({ exposureScans: e.target.checked })}
            />{" "}
            Allow External Scans
            <small className="help-text">
              Turning this off stops every waiting and running scan at once.
            </small>
          </label>
          <Field
            label="Vantage Point"
            hint="The Server whose agent scans. Its agent must run with -exposure-scanner. Choose one outside your Servers' networks, such as a small server at another provider."
            keepHint
          >
            <select
              value={s.scanVantage}
              onChange={(e) => set({ scanVantage: e.target.value })}
            >
              <option value="">None</option>
              {vantages.map((v) => (
                <option key={v.id} value={v.id}>
                  {v.name}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-grid">
            <Field label="Connections per Second" hint="1 to 20.">
              <input
                type="number"
                min={1}
                max={20}
                value={s.scanRate}
                onChange={(e) => set({ scanRate: num(e.target.value) })}
              />
            </Field>
            <Field label="Connections at Once" hint="1 to 8.">
              <input
                type="number"
                min={1}
                max={8}
                value={s.scanConcurrency}
                onChange={(e) => set({ scanConcurrency: num(e.target.value) })}
              />
            </Field>
            <Field
              label="Scans Need Approval"
              hint="Broad means more than one Server or more than 100 ports. A scan of an address proven one way only, by its interface or by the agent's connection, always waits."
              keepHint
            >
              <select
                value={s.scanApproval}
                onChange={(e) =>
                  set({
                    scanApproval: e.target
                      .value as FirewallSettings["scanApproval"],
                  })
                }
              >
                <option value="broad">When Broad</option>
                <option value="always">Always</option>
                <option value="never">Never</option>
              </select>
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={s.scanSelfApproval}
              onChange={(e) => set({ scanSelfApproval: e.target.checked })}
            />{" "}
            Whoever Started a Scan May Approve It
          </label>
          {s.exposureScans && !s.scanVantage && (
            <p className="notice warning" role="note">
              Choose the vantage point before saving with scans allowed.
            </p>
          )}
        </fieldset>
      </Panel>
      <RuleChangesSettings s={s} set={set} />
      <ResponseSettings s={s} set={set} />
      <IDSSettings s={s} set={set} />
      <Panel title="Investigations">
        <label className="check">
          <input
            type="checkbox"
            checked={s.reverseDns}
            onChange={(e) => set({ reverseDns: e.target.checked })}
          />{" "}
          Allow Reverse DNS Lookups
          <small className="help-text">
            Holders of Firewall Investigations may ask Core's resolver for an
            address's names, at most 30 an hour each. The address's DNS servers
            see the question.
          </small>
        </label>
      </Panel>
      <Panel title="GeoIP">
        <div className="form-grid">
          <label className="check">
            <input
              type="checkbox"
              checked={s.geoip}
              onChange={(e) => set({ geoip: e.target.checked })}
            />{" "}
            Look Up Country and Network
            <small className="help-text">
              Downloads DB-IP's free databases monthly.
            </small>
          </label>
          <Field
            label="Mirror"
            hint="Optional HTTPS address holding the same files."
          >
            <input
              type="url"
              value={s.geoipMirror}
              placeholder="https://download.db-ip.com/free/"
              onChange={(e) => set({ geoipMirror: e.target.value })}
            />
          </Field>
        </div>
        {s.geoipDatabases.length > 0 && (
          <ul className="plain-list">
            {s.geoipDatabases.map((d) => (
              <li key={d.kind}>
                {d.kind === "asn" ? "Network (ASN)" : "Country"}: {d.release},{" "}
                {d.ranges.toLocaleString()} ranges,{" "}
                <Ago at={d.fetchedAt} prefix="downloaded " />
              </li>
            ))}
          </ul>
        )}
        <p className="panel-note">
          <a href="https://db-ip.com" target="_blank" rel="noreferrer">
            IP Geolocation by DB-IP
          </a>{" "}
          (CC BY 4.0).
        </p>
        <button
          type="button"
          onClick={() => void updateGeo()}
          disabled={busy || !s.geoip}
        >
          Update GeoIP Now
        </button>
      </Panel>
      <div className="form-actions">
        <button type="submit" className="primary" disabled={busy}>
          Save Settings
        </button>
      </div>
    </form>
  );
}

export default function FirewallPage({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [tab, setTab] = useState<TabId>(() => {
    const t = tabFromHash();
    return adminTabs.includes(t) && !admin ? "overview" : t;
  });
  const [server, setServer] = useState(serverFromHash);
  const [address, setAddress] = useState(addressFromHash);
  const [overview, setOverview] = useState<Overview | null>(null),
    [error, setError] = useState(""),
    [interval, setIntervalState] = useState(() => storedInterval()),
    [paused, setPaused] = useState(false);
  const load = useCallback(async () => {
    try {
      setOverview(await api<Overview>(`/firewall?live=1&max=${interval}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [interval]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall"], load);
  useLiveRead(
    load,
    interval,
    paused || tab !== "overview" || !overview?.live.on,
  );
  const choose = (t: string) => {
    setTab(t as TabId);
    setHash(t as TabId, t === "rules" || t === "traffic" ? server : "");
  };
  const onInterval = (n: number) => {
    storeInterval(n);
    setIntervalState(n);
  };
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "blocks", label: "Blocks", group: "Rules" },
    { id: "rules", label: "Rules", group: "Rules" },
    { id: "rulesets", label: "Rule Sets", group: "Rules" },
    ...(admin ? [{ id: "devices", label: "Devices", group: "Rules" }] : []),
    { id: "traffic", label: "Traffic", group: "Traffic" },
    { id: "proxy", label: "Pangolin and Proxy", group: "Traffic" },
    ...(admin
      ? [{ id: "cloudflare", label: "Cloudflare", group: "Traffic" }]
      : []),
    { id: "exposure", label: "Exposure", group: "Traffic" },
    { id: "paths", label: "Network Paths", group: "Traffic" },
    { id: "threat", label: "Threat Intel", group: "Threats" },
    { id: "response", label: "Active Response", group: "Threats" },
    { id: "ids", label: "Intrusion Detection", group: "Threats" },
    { id: "investigate", label: "Investigate", group: "Threats" },
    { id: "logs", label: "Logs", group: "Records" },
    { id: "reports", label: "Reports", group: "Records" },
    { id: "alerts", label: "Alerts", group: "Records" },
    ...(admin
      ? [
          { id: "loginputs", label: "Log Inputs", group: "Setup" },
          { id: "settings", label: "Settings", group: "Setup" },
        ]
      : []),
  ];
  // The bar speaks for the Servers that can be read; the others say why
  // in their own row.
  const readable = overview?.servers.filter((s) => s.state === "ok") ?? [];
  const oldest =
    readable
      .map((s) => s.checkedAt)
      .filter((c): c is string => !!c)
      .sort()[0] ?? null;
  const staleReason = readable.find((s) => s.staleReason)?.staleReason ?? "";
  return (
    <>
      <SectionTitle
        helpDoc="firewall"
        eyebrow="SECURITY"
        title="Firewall"
        description="Host firewalls, blocked addresses, traffic, proxy refusals, exposure, intrusion detection, threat intel and Cloudflare events across your Servers, rule sets for WeManageIt's own firewall table, and active response."
      />
      <ErrorBox error={error} />
      <Tabs label="Firewall" tabs={tabs} active={tab} onChange={choose}>
        {tab === "overview" &&
          (!overview ? (
            !error && (
              <LoadingPlaceholder
                label="Loading the firewall…"
                kind="overview"
              />
            )
          ) : (
            <>
              {readable.length > 0 && (
                <LiveBar
                  checkedAt={oldest}
                  reason={staleReason}
                  on={overview.live.on}
                  interval={interval}
                  paused={paused}
                  onInterval={onInterval}
                  onPause={() => setPaused((p) => !p)}
                />
              )}
              <OverviewTab
                data={overview}
                onOpen={(id) => {
                  setServer(id);
                  setTab("rules");
                  setHash("rules", id);
                }}
              />
            </>
          ))}
        {tab === "blocks" && <BlocksTab />}
        {tab === "rules" && (
          <RulesTab
            overview={overview}
            server={server}
            onServer={(id) => {
              setServer(id);
              setHash("rules", id);
            }}
            interval={interval}
            paused={paused}
            onInterval={onInterval}
            onPause={() => setPaused((p) => !p)}
          />
        )}
        {tab === "traffic" && (
          <TrafficTab
            admin={admin}
            server={server}
            onServer={(id) => {
              setServer(id);
              setHash("traffic", id);
            }}
            interval={interval}
            paused={paused}
            onInterval={onInterval}
            onPause={() => setPaused((p) => !p)}
          />
        )}
        {tab === "proxy" && <ProxyTab />}
        {tab === "threat" && <ThreatIntelTab admin={admin} />}
        {tab === "response" && <ResponseTab admin={admin} />}
        {tab === "ids" && <IDSTab />}
        {tab === "investigate" && (
          <InvestigateTab
            admin={admin}
            initial={address}
            onLogs={(a) => {
              setAddress(a);
              setTab("logs");
              setHash("logs");
            }}
          />
        )}
        {tab === "logs" && <LogsTab admin={admin} initialAddress={address} />}
        {tab === "reports" && <ReportsTab admin={admin} />}
        {tab === "alerts" && <AlertsTab />}
        {tab === "exposure" && <ExposureTab user={user} />}
        {tab === "paths" && <PathsTab user={user} />}
        {tab === "rulesets" && (
          <RuleSetsTab
            admin={admin}
            onDevices={() => choose("devices")}
            onOpenServer={(id) => {
              setServer(id);
              setTab("rules");
              setHash("rules", id);
            }}
          />
        )}
        {tab === "cloudflare" && admin && <CloudflareTab />}
        {tab === "devices" && admin && <DevicesTab />}
        {tab === "loginputs" && admin && <LogInputsTab />}
        {tab === "settings" && admin && <SettingsTab />}
      </Tabs>
    </>
  );
}
