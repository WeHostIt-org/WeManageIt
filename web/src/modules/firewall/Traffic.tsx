// Firewall Management, phase FW3 (docs/FIREWALL.md#traffic): the Traffic
// tab. Each Server whose collection has traffic on is sampled by its agent
// from the connection tracking and socket tables; this tab shows who talks
// to whom, over which ports, from which process or container, and new
// destinations. It changes nothing on any Server.
import { useCallback, useEffect, useState } from "react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { api, message } from "../../lib/api";
import { formatDateTime, formatTime } from "../../lib/datetime";
import { Empty, ErrorBox } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  bytes,
} from "../../components/workspace";
import BarChart from "../../components/BarChart";
import { HelpTip } from "../../components/HelpTip";
import {
  directionLabel,
  freshness,
  maxScrub,
  remoteLabel,
  scrubEnd,
  trafficSources,
  trafficStateText,
  type TrafficFlowRecord,
  type TrafficHost,
  type TrafficKey,
  type TrafficView,
} from "./model";
import { CollectDialog } from "./Proxy";
import { TrafficViews } from "./TrafficViews";
import { LiveBar, useLiveRead, useNow } from "./live";

function KeyTable({
  title,
  label,
  keyLabel,
  list,
  empty,
  showServer,
  egress,
}: {
  title: string;
  label: string;
  keyLabel: string;
  list: TrafficKey[];
  empty: string;
  showServer?: boolean;
  egress?: boolean;
}) {
  return (
    <Panel title={title} flush>
      {list.length ? (
        <div className="table-scroll">
          <table aria-label={label}>
            <thead>
              <tr>
                <th>{keyLabel}</th>
                {showServer && <th>Server</th>}
                <th>{egress ? "SENT" : "RECEIVED"}</th>
                <th>{egress ? "RECEIVED" : "SENT"}</th>
                <th>Remotes</th>
              </tr>
            </thead>
            <tbody>
              {list.map((k) => (
                <tr key={[k.key, k.server, k.proto, k.direction].join("|")}>
                  <td className="wrap-anywhere">
                    {k.proto ? (
                      <code>
                        {k.key}/{k.proto}
                      </code>
                    ) : (
                      k.key
                    )}
                    {k.direction && (
                      <div className="muted">{directionLabel(k.direction)}</div>
                    )}
                  </td>
                  {showServer && <td>{k.server}</td>}
                  <td>{bytes(egress ? k.bytesOut : k.bytesIn)}</td>
                  <td>{bytes(egress ? k.bytesIn : k.bytesOut)}</td>
                  <td>{k.remotes.toLocaleString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="panel-note">{empty}</p>
      )}
    </Panel>
  );
}

/** Find narrows the flows. */
type Find = { q: string; port: string; proc: string };

/** Flows is the flow explorer: records over the window, narrowed by an
 * address or range, a port and a process. */
function Flows({
  hours,
  end,
  server,
  direction,
  version,
  find,
  onFind,
}: {
  hours: number;
  end: string;
  server: string;
  direction: string;
  version: string;
  find: Find;
  onFind: (f: Find) => void;
}) {
  const { q, port, proc } = find;
  const [list, setList] = useState<TrafficFlowRecord[] | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    const p = new URLSearchParams({ hours: String(hours), limit: "100" });
    if (end) p.set("end", end);
    if (server) p.set("server", server);
    if (direction) p.set("direction", direction);
    if (q.trim()) p.set("q", q.trim());
    if (/^\d+$/.test(port.trim())) p.set("port", port.trim());
    if (proc.trim()) p.set("process", proc.trim());
    try {
      setList(
        await api<TrafficFlowRecord[]>(
          "/firewall/traffic/flows?" + p.toString(),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [hours, end, server, direction, q, port, proc]);
  useEffect(() => {
    const t = setTimeout(() => void load(), 300);
    return () => clearTimeout(t);
    // version reloads the list with the view.
  }, [load, version]);
  return (
    <Panel title="Flows" meta="Largest first" flush>
      <div className="toolbar" role="group" aria-label="Narrow the flows">
        <label className="inline-field">
          Address or Range{" "}
          <input
            value={q}
            placeholder="203.0.113.0/24"
            onChange={(e) => onFind({ ...find, q: e.target.value })}
          />
        </label>
        <label className="inline-field">
          Port{" "}
          <input
            value={port}
            inputMode="numeric"
            size={6}
            onChange={(e) => onFind({ ...find, port: e.target.value })}
          />
        </label>
        <label className="inline-field">
          Process{" "}
          <input
            value={proc}
            size={12}
            onChange={(e) => onFind({ ...find, proc: e.target.value })}
          />
        </label>
      </div>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading the flows…" />
      ) : list.length ? (
        <div className="table-scroll">
          <table aria-label="Flows in this period">
            <thead>
              <tr>
                <th>Server</th>
                <th>Direction</th>
                <th>Remote</th>
                <th>Port</th>
                <th>Process or Container</th>
                <th>Received</th>
                <th>Sent</th>
                <th>Connections</th>
                <th>Last</th>
              </tr>
            </thead>
            <tbody>
              {list.map((f) => (
                <tr
                  key={[
                    f.environmentId,
                    f.direction,
                    f.proto,
                    f.remote,
                    f.port,
                    f.process,
                    f.container,
                  ].join("|")}
                >
                  <td>{f.server}</td>
                  <td>{directionLabel(f.direction)}</td>
                  <td className="nowrap">
                    <code>{f.remote}</code>
                    {f.truncated && <span className="muted"> network</span>}
                    {f.names.length > 0 && (
                      <div className="muted">{f.names.join(", ")}</div>
                    )}
                    {(f.geo || f.asOrg) && (
                      <div className="muted">
                        {[f.geo, f.asOrg].filter(Boolean).join(" · ")}
                      </div>
                    )}
                  </td>
                  <td>
                    {f.port ? `${f.port}/${f.proto}` : f.proto.toUpperCase()}
                  </td>
                  <td className="wrap-anywhere">
                    {f.container || f.process || "-"}
                    {f.container && f.process && (
                      <div className="muted">{f.process}</div>
                    )}
                  </td>
                  <td>{bytes(f.bytesIn)}</td>
                  <td>{bytes(f.bytesOut)}</td>
                  <td>{f.connections.toLocaleString()}</td>
                  <td>
                    <Ago at={f.last} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="panel-note">No flows match.</p>
      )}
    </Panel>
  );
}

export function TrafficTab({
  admin,
  server,
  onServer,
  interval,
  paused,
  onInterval,
  onPause,
}: {
  admin: boolean;
  server: string;
  onServer: (id: string) => void;
  interval: number;
  paused: boolean;
  onInterval: (n: number) => void;
  onPause: () => void;
}) {
  const [view, setView] = useState<TrafficView | null>(null),
    [hours, setHours] = useState(1),
    [back, setBack] = useState(0),
    [direction, setDirection] = useState(""),
    [find, setFind] = useState<Find>({ q: "", port: "", proc: "" }),
    [error, setError] = useState(""),
    [editing, setEditing] = useState<TrafficHost | null>(null);
  const now = useNow();
  const [anchor, setAnchor] = useState(() => Date.now());
  const end = back > 0 ? scrubEnd(anchor, hours, back) : "";
  const load = useCallback(async () => {
    const q = new URLSearchParams({ hours: String(hours) });
    if (end) q.set("end", end);
    else {
      q.set("live", "1");
      q.set("max", String(interval));
    }
    if (server) q.set("server", server);
    if (direction) q.set("direction", direction);
    try {
      setView(await api<TrafficView>("/firewall/traffic?" + q.toString()));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [hours, end, server, direction, interval]);
  useEffect(() => {
    void load();
  }, [load]);
  useLiveRead(load, interval, paused || back > 0 || !view?.live.on);
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the traffic…" kind="overview" />
    );
  const sampling = view.servers.filter(
    (s) => s.collect.traffic && s.state === "ok",
  );
  const oldest =
    sampling
      .map((s) => s.checkedAt)
      .filter((c): c is string => !!c)
      .sort()[0] ?? null;
  const reason = sampling.find((s) => s.staleReason)?.staleReason ?? "";
  const one = server
    ? view.servers.find((s) => s.environmentId === server)
    : undefined;
  const t = view.totals;
  const kib = (n: number) => Math.round(n / 1024);
  const scrub = maxScrub(hours);
  return (
    <>
      <ErrorBox error={error} />
      <TrafficViews
        admin={admin}
        query={{
          hours,
          server,
          direction,
          address: find.q,
          port: Number(find.port) || 0,
          process: find.proc,
        }}
        onApply={(q) => {
          setHours(q.hours);
          setBack(0);
          setDirection(q.direction ?? "");
          setFind({
            q: q.address ?? "",
            port: q.port ? String(q.port) : "",
            proc: q.process ?? "",
          });
          if ((q.server ?? "") !== server) onServer(q.server ?? "");
        }}
      />
      <div className="toolbar" role="group" aria-label="Traffic view">
        <label className="inline-field">
          Period{" "}
          <select
            value={hours}
            onChange={(e) => {
              setHours(Number(e.target.value));
              setBack(0);
            }}
          >
            <option value={1}>Hour</option>
            <option value={24}>24 hours</option>
            <option value={168}>7 days</option>
          </select>
        </label>
        <label className="inline-field">
          Server{" "}
          <select value={server} onChange={(e) => onServer(e.target.value)}>
            <option value="">All</option>
            {view.servers.map((s) => (
              <option key={s.environmentId} value={s.environmentId}>
                {s.name}
              </option>
            ))}
          </select>
        </label>
        <label className="inline-field">
          Direction{" "}
          <select
            value={direction}
            onChange={(e) => setDirection(e.target.value)}
          >
            <option value="">All</option>
            <option value="out">Outgoing</option>
            <option value="in">Incoming</option>
            <option value="local">Local</option>
            <option value="forward">Forwarded</option>
          </select>
        </label>
        <label className="inline-field">
          Window Ends{" "}
          <input
            type="range"
            min={0}
            max={scrub}
            step={1}
            value={scrub - back}
            aria-valuetext={
              back === 0 ? "Now" : formatDateTime(new Date(end || now))
            }
            onChange={(e) => {
              const b = scrub - Number(e.target.value);
              if (back === 0 && b > 0) setAnchor(Date.now());
              setBack(b);
            }}
          />{" "}
          <span>{back === 0 ? "Now" : formatDateTime(new Date(end))}</span>
        </label>
        {back > 0 && (
          <button type="button" onClick={() => setBack(0)}>
            Back to Now
          </button>
        )}
      </div>
      {back === 0 && sampling.length > 0 && (
        <LiveBar
          checkedAt={oldest}
          reason={reason}
          on={view.live.on}
          interval={interval}
          paused={paused}
          onInterval={onInterval}
          onPause={onPause}
        />
      )}
      {back > 0 && (
        <p className="panel-note" role="status">
          <Status tone="neutral">Not live</Status> Showing{" "}
          {formatDateTime(new Date(view.start))} to{" "}
          {formatDateTime(new Date(view.end))}.
        </p>
      )}
      {view.sampled && (
        <div className="notice warning" role="status">
          A sample in this period hit its limits and left small records or
          connections out; totals may be lower than the real traffic.
        </div>
      )}
      {!view.servers.length ? (
        <Empty title="No Servers to Sample">
          WeManageIt samples traffic on agent-managed Servers with host
          management turned on.{" "}
          <HelpTip as="span" doc="firewall">
            Turn traffic on per Server with Collection.
          </HelpTip>
        </Empty>
      ) : (
        <>
          <MetricStrip
            label="Traffic across the fleet"
            items={[
              {
                label: "Servers Sampled",
                value: sampling.length,
                detail: `of ${view.servers.length}`,
              },
              { label: "Received", value: bytes(t.bytesIn) },
              { label: "Sent", value: bytes(t.bytesOut) },
              {
                label: "New Connections",
                value: t.connections.toLocaleString(),
              },
              {
                label: "Remote Addresses",
                value: view.remotes.toLocaleString(),
              },
            ]}
          />
          <Panel title="Servers" flush>
            <div className="table-scroll">
              <table aria-label="Servers and their traffic sampling">
                <thead>
                  <tr>
                    <th>Server</th>
                    <th>State</th>
                    <th>Reads</th>
                    <th>Last Sample</th>
                    <th>Received</th>
                    <th>Sent</th>
                    <th>Freshness</th>
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {view.servers.map((s) => {
                    const st = trafficStateText(s);
                    const f = freshness(s.checkedAt, now, 5, s.staleReason);
                    return (
                      <tr key={s.environmentId}>
                        <td>{s.name}</td>
                        <td>
                          <Status tone={st.tone}>{st.text}</Status>
                          {s.state !== "ok" &&
                            s.state !== "off" &&
                            s.message && (
                              <div className="muted">{s.message}</div>
                            )}
                          {s.state === "ok" && !s.accounting && (
                            <div className="muted">
                              Byte counters are off; connections only
                            </div>
                          )}
                          {s.dns && s.dns !== "on" && (
                            <div className="muted">{s.dns}</div>
                          )}
                        </td>
                        <td>{s.state === "ok" ? trafficSources(s) : "-"}</td>
                        <td>
                          {s.state === "ok" ? (
                            <>
                              {s.tookMillis} ms
                              <div className="muted">
                                {s.cpuMillis} ms CPU, {bytes(s.memoryBytes)}{" "}
                                kept
                              </div>
                            </>
                          ) : (
                            "-"
                          )}
                        </td>
                        <td>{bytes(s.totals.bytesIn)}</td>
                        <td>{bytes(s.totals.bytesOut)}</td>
                        <td>
                          {s.collect.traffic && s.checkedAt ? (
                            <>
                              <Status tone={f.fresh ? "good" : "warn"}>
                                {f.fresh ? "Current" : "Stale"}
                              </Status>
                              <div className="muted">{f.text}</div>
                            </>
                          ) : (
                            <span className="muted">{s.staleReason}</span>
                          )}
                        </td>
                        <td>
                          <div className="row-actions">
                            {s.collect.traffic &&
                              s.environmentId !== server && (
                                <button
                                  type="button"
                                  onClick={() => onServer(s.environmentId)}
                                  aria-label={`What ${s.name} talks to`}
                                >
                                  Talks To
                                </button>
                              )}
                            {s.mayCollect && (
                              <button
                                type="button"
                                onClick={() => setEditing(s)}
                                aria-label={`Change collection on ${s.name}`}
                              >
                                Collection
                              </button>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </Panel>
          {!view.servers.some((s) => s.collect.traffic) ? (
            <Empty title="Traffic Is Not Sampled Yet">
              Traffic sampling is off on every Server. Choose Collection on a
              Server to turn it on.
            </Empty>
          ) : (
            <>
              <Panel
                title="Traffic"
                meta={view.step === "minute" ? "Per minute" : "Per hour"}
              >
                {view.series.some((p) => p.bytesIn + p.bytesOut > 0) ? (
                  <BarChart
                    label={`Traffic ${view.step === "minute" ? "per minute" : "per hour"} in KiB, received and sent`}
                    unit=" KiB"
                    at={view.generatedAt}
                    categories={view.series.map((p) =>
                      formatTime(
                        p.at,
                        view.hours > 24
                          ? { weekday: "short", hour: "2-digit" }
                          : { hour: "2-digit", minute: "2-digit" },
                      ),
                    )}
                    series={[
                      {
                        label: "Received",
                        values: view.series.map((p) => kib(p.bytesIn)),
                      },
                      {
                        label: "Sent",
                        values: view.series.map((p) => kib(p.bytesOut)),
                      },
                    ]}
                  />
                ) : (
                  <p className="panel-text">No traffic in this period.</p>
                )}
              </Panel>
              <Panel
                title={one ? `What ${one.name} Talks To` : "Top Talkers"}
                meta="Most bytes first"
                flush
              >
                {view.talkers.length ? (
                  <div className="table-scroll">
                    <table aria-label="Remote addresses with the most traffic">
                      <thead>
                        <tr>
                          <th>Remote</th>
                          <th>Where</th>
                          <th>Ports</th>
                          <th>Received</th>
                          <th>Sent</th>
                          <th>Connections</th>
                          <th>Servers</th>
                        </tr>
                      </thead>
                      <tbody>
                        {view.talkers.map((r) => (
                          <tr key={r.address}>
                            <td className="wrap-anywhere">
                              {r.names.length > 0 ? (
                                <>
                                  {r.names[0]}
                                  <div className="muted">
                                    <code>{r.address}</code>
                                  </div>
                                </>
                              ) : (
                                <code title={remoteLabel(r)}>{r.address}</code>
                              )}
                              {r.truncated && (
                                <div className="muted">Network, truncated</div>
                              )}
                            </td>
                            <td>
                              {[r.geo, r.asn ? `AS${r.asn}` : "", r.asOrg]
                                .filter(Boolean)
                                .join(" · ") || "-"}
                            </td>
                            <td>{r.ports.join(", ") || "-"}</td>
                            <td>{bytes(r.bytesIn)}</td>
                            <td>{bytes(r.bytesOut)}</td>
                            <td>{r.connections.toLocaleString()}</td>
                            <td>{r.servers}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : (
                  <p className="panel-note">No traffic in this period.</p>
                )}
              </Panel>
              <div className="workspace-columns">
                <KeyTable
                  title="Ports"
                  label="Ports with the most traffic"
                  keyLabel="Port"
                  list={view.ports}
                  empty="No ports in this period."
                />
                <KeyTable
                  title="Processes"
                  label="Processes with the most traffic"
                  keyLabel="Process"
                  list={view.processes}
                  showServer
                  empty="No process was named in this period."
                />
              </div>
              <KeyTable
                title="Container Egress"
                label="Containers by bytes sent"
                keyLabel="Container"
                list={view.containers}
                showServer
                egress
                empty="No container traffic in this period."
              />
              <div className="workspace-columns">
                <KeyTable
                  title="Countries"
                  label="Traffic by country"
                  keyLabel="Country"
                  list={view.countries}
                  empty={
                    view.geoip
                      ? "No public addresses in this period."
                      : "Turn on GeoIP in Settings to see countries."
                  }
                />
                <KeyTable
                  title="Networks"
                  label="Traffic by network (AS)"
                  keyLabel="Network"
                  list={view.networks}
                  empty={
                    view.geoip
                      ? "No public addresses in this period."
                      : "Turn on GeoIP in Settings to see networks."
                  }
                />
              </div>
              <Panel title="New Destinations" meta="After the first day" flush>
                {view.newDestinations.length ? (
                  <div className="table-scroll">
                    <table aria-label="New destinations">
                      <thead>
                        <tr>
                          <th>When</th>
                          <th>Destination</th>
                          <th>Port</th>
                          <th>From</th>
                          <th>Server</th>
                        </tr>
                      </thead>
                      <tbody>
                        {view.newDestinations.map((e) => (
                          <tr key={e.id}>
                            <td>
                              <Ago at={e.at} />
                            </td>
                            <td>
                              <code>{e.dstIp}</code>
                              {(e.geo || e.asOrg) && (
                                <div className="muted">
                                  {[e.geo, e.asOrg].filter(Boolean).join(" · ")}
                                </div>
                              )}
                            </td>
                            <td>{e.port ? `${e.port}/${e.proto}` : "-"}</td>
                            <td>{e.rule || "-"}</td>
                            <td>{e.server || "-"}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : (
                  <p className="panel-note">
                    No new destinations in this period.
                  </p>
                )}
              </Panel>
              <Flows
                hours={hours}
                end={end}
                server={server}
                direction={direction}
                version={view.generatedAt}
                find={find}
                onFind={setFind}
              />
            </>
          )}
        </>
      )}
      {editing && (
        <CollectDialog
          host={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </>
  );
}
