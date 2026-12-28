// The Valkey (and Redis) live view's tabs: Overview, Commands, Clients and
// Slow Log (docs/DATABASES.md). They draw what the shared sampler read;
// nothing here changes the server.
import { useState } from "react";
import { Empty, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  Status,
  bytes,
} from "../../components/workspace";
import LineChart from "../../components/LineChart";
import {
  byteRate,
  count,
  duration,
  groupClients,
  kbps,
  micros,
  percent,
  persistence,
  rate,
  series,
  sortCommands,
  valkeyMemory,
  type CommandSort,
  type Sample,
  type ValkeyClient,
} from "./model";

const MiB = 1024 * 1024;

const perMinute = (r: number | null | undefined) =>
  r === null || r === undefined ? r : r * 60;
const total = (n: number | undefined) =>
  n === undefined ? "unknown" : bytes(n);

/** Overview: memory first (a full noeviction server refuses writes),
 * then operations and traffic, hits and evictions, persistence,
 * replication, pub/sub and latency. */
export function ValkeyOverview({
  sample: s,
  samples,
}: {
  sample: Sample;
  samples: Sample[];
}) {
  const g = s.gauges ?? {},
    r = s.rates ?? {},
    info = s.info ?? {},
    d = s.valkey;
  const mem = valkeyMemory(g.used_memory, g.maxmemory);
  const policy = info.maxmemory_policy;
  const noeviction = policy === "noeviction";
  const refused = r.oom_rejections ?? null;
  const saved = persistence(info);
  const lastSave = g.rdb_last_save_time
    ? new Date(g.rdb_last_save_time * 1000).toISOString()
    : undefined;
  return (
    <>
      <Panel title="Memory">
        {mem.state && mem.tone !== "neutral" && (
          <p className="notice" role="note">
            {noeviction
              ? "Memory is filling up. With the noeviction policy a full server refuses writes instead of evicting keys."
              : "Memory is filling up. The server evicts keys by its policy once it is full."}
          </p>
        )}
        <MetricStrip
          label="Memory against maxmemory"
          items={[
            {
              label: "Used Memory",
              value:
                g.used_memory === undefined
                  ? "Unknown"
                  : g.maxmemory
                    ? `${bytes(g.used_memory)} of ${bytes(g.maxmemory)}`
                    : bytes(g.used_memory),
              detail: (
                <>
                  {mem.state && <Status tone={mem.tone}>{mem.state}</Status>}{" "}
                  {g.maxmemory ? mem.text : null}
                </>
              ),
            },
            { label: "Eviction Policy", value: policy || "Unknown" },
            {
              label: "Rejected Writes",
              value: rate(perMinute(refused), "/min"),
              detail:
                refused !== null && refused > 0 ? (
                  <Status tone="bad">Refusing Writes</Status>
                ) : undefined,
            },
            {
              label: "Evicted Keys",
              value: rate(perMinute(r.evicted_keys), "/min"),
              detail:
                noeviction && (r.evicted_keys ?? 0) > 0 ? (
                  <Status tone="warn">Unexpected</Status>
                ) : undefined,
            },
            {
              label: "Fragmentation",
              value:
                g.mem_fragmentation_ratio === undefined
                  ? "Unknown"
                  : g.mem_fragmentation_ratio.toFixed(2),
              detail:
                g.used_memory_rss !== undefined
                  ? `${bytes(g.used_memory_rss)} resident`
                  : undefined,
            },
            {
              label: "Peak",
              value:
                g.used_memory_peak === undefined
                  ? "Unknown"
                  : bytes(g.used_memory_peak),
            },
          ]}
        />
        {/* In MiB: raw bytes give axis labels (268.4M) wider than the chart's
            label margin. */}
        <LineChart
          label="Used memory, recent samples"
          unit=" MiB"
          max={g.maxmemory ? g.maxmemory / MiB : 0}
          series={[
            {
              label: "Used Memory",
              points: series(samples, (x) =>
                x.gauges?.used_memory === undefined
                  ? undefined
                  : x.gauges.used_memory / MiB,
              ),
            },
          ]}
        />
      </Panel>
      <Panel title="Operations and Traffic">
        <MetricStrip
          label="Operations and network traffic"
          items={[
            {
              label: "Operations",
              value: rate(g.instantaneous_ops_per_sec),
              detail: `${rate(r.total_commands_processed)} over the interval`,
            },
            {
              label: "Network In",
              value: kbps(g.instantaneous_input_kbps),
              detail: `${byteRate(r.total_net_input_bytes)} over the interval, ${total(g.total_net_input_bytes)} in all`,
            },
            {
              label: "Network Out",
              value: kbps(g.instantaneous_output_kbps),
              detail: `${byteRate(r.total_net_output_bytes)} over the interval, ${total(g.total_net_output_bytes)} in all`,
            },
            {
              label: "Clients",
              value: count(g.connected_clients),
              detail: g.maxclients
                ? `of ${count(g.maxclients)} allowed`
                : undefined,
            },
            {
              label: "Blocked Clients",
              value: count(g.blocked_clients),
              detail: g.blocked_clients ? (
                <Status tone="warn">Waiting</Status>
              ) : undefined,
            },
            {
              label: "Rejected Connections",
              value: rate(perMinute(r.rejected_connections), "/min"),
              detail:
                (r.rejected_connections ?? 0) > 0 ? (
                  <Status tone="bad">Refusing Clients</Status>
                ) : undefined,
            },
          ]}
        />
        <LineChart
          label="Operations per second, recent samples"
          unit="/s"
          max={0}
          series={[
            {
              label: "Operations",
              points: series(
                samples,
                (x) => x.gauges?.instantaneous_ops_per_sec,
              ),
            },
          ]}
        />
        <LineChart
          label="Network bytes in and out per second, recent samples"
          unit="B/s"
          max={0}
          series={[
            {
              label: "Network In",
              points: series(samples, (x) => x.rates?.total_net_input_bytes),
            },
            {
              label: "Network Out",
              points: series(samples, (x) => x.rates?.total_net_output_bytes),
            },
          ]}
        />
        <p className="help-text">
          The values beside the charts are the server&apos;s own instant
          figures; the charts and &quot;over the interval&quot; are worked out
          by WeManageIt from the running totals between samples.
        </p>
      </Panel>
      <Panel title="Keys and Hits">
        <MetricStrip
          label="Keys, hits and expiry"
          items={[
            { label: "Keys", value: count(g.keys) },
            { label: "Keys with Expiry", value: count(g.keys_with_expiry) },
            { label: "Hit Ratio", value: percent(r.hit_ratio) },
            { label: "Hits", value: rate(r.keyspace_hits) },
            { label: "Misses", value: rate(r.keyspace_misses) },
            {
              label: "Expired Keys",
              value: rate(perMinute(r.expired_keys), "/min"),
            },
          ]}
        />
      </Panel>
      <div className="workspace-columns">
        <Panel title="Persistence">
          <Facts
            items={[
              [
                "Keeps Data In",
                <>
                  {saved.text}
                  {saved.state && (
                    <>
                      {" "}
                      <Status tone={saved.tone}>{saved.state}</Status>
                    </>
                  )}
                </>,
              ],
              ["Last Snapshot", lastSave ? <Ago at={lastSave} /> : "Unknown"],
              ["Changes Since", count(g.rdb_changes_since_last_save)],
              [
                "Saving Now",
                g.rdb_bgsave_in_progress || g.aof_rewrite_in_progress
                  ? "Yes"
                  : "No",
              ],
            ]}
          />
        </Panel>
        <Panel title="Replication">
          {s.role === "slave" || s.role === "replica" ? (
            <Facts
              items={[
                ["Role", "Replica"],
                [
                  "Link to Primary",
                  info.master_link_status === "up" ? (
                    <Status tone="good">Up</Status>
                  ) : (
                    <Status tone="bad">Down</Status>
                  ),
                ],
                ["Last Contact", duration(g.master_last_io_seconds_ago)],
                [
                  "Down For",
                  g.master_link_down_since_seconds
                    ? duration(g.master_link_down_since_seconds)
                    : undefined,
                ],
              ]}
            />
          ) : !d ? (
            <p className="muted">Waiting for a live reading.</p>
          ) : d.replicas.length === 0 ? (
            <p className="muted">No replicas are connected.</p>
          ) : (
            <TableWrap label="Replicas">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Replica</th>
                    <th scope="col">Address</th>
                    <th scope="col">State</th>
                    <th scope="col">Behind</th>
                    <th scope="col">Last Contact</th>
                  </tr>
                </thead>
                <tbody>
                  {d.replicas.map((x) => (
                    <tr key={x.name}>
                      <th scope="row">{x.name}</th>
                      <td>{x.addrHidden ? "Hidden" : x.addr || "—"}</td>
                      <td>{x.state}</td>
                      <td>{x.lagBytes === null ? "—" : bytes(x.lagBytes)}</td>
                      <td>{duration(x.lagSeconds)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </Panel>
      </div>
      <div className="workspace-columns">
        <Panel title="Pub/Sub">
          <MetricStrip
            label="Publish and subscribe"
            items={[
              { label: "Channels", value: count(g.pubsub_channels) },
              { label: "Patterns", value: count(g.pubsub_patterns) },
            ]}
          />
          {d?.pubsub.problem && <p className="muted">{d.pubsub.problem}</p>}
          {d?.pubsub.namesHidden ? (
            <p className="muted">
              Channel names are hidden: they can hold people&apos;s names or
              IDs.
            </p>
          ) : (
            d &&
            d.pubsub.top.length > 0 && (
              <TableWrap label="Channels by subscribers">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Channel</th>
                      <th scope="col">Subscribers</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.pubsub.top.map((c) => (
                      <tr key={c.channel}>
                        <th scope="row">
                          <code>{c.channel}</code>
                        </th>
                        <td>{count(c.subscribers)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )
          )}
          <p className="help-text">
            WeManageIt uses pub/sub on its own Valkey for change signals between
            Cores.
          </p>
        </Panel>
        <Panel title="Latency">
          {!d ? (
            <p className="muted">Waiting for a live reading.</p>
          ) : d.latencyProblem ? (
            <p className="muted">{d.latencyProblem}</p>
          ) : d.latency.length === 0 ? (
            <p className="muted">
              No latency events. Latency monitoring may be off
              (latency-monitor-threshold 0).
            </p>
          ) : (
            <TableWrap label="Latency events">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Event</th>
                    <th scope="col">Latest</th>
                    <th scope="col">Highest</th>
                    <th scope="col">When</th>
                  </tr>
                </thead>
                <tbody>
                  {d.latency.map((e) => (
                    <tr key={e.event}>
                      <th scope="row">{e.event}</th>
                      <td>{e.latestMs} ms</td>
                      <td>{e.maxMs} ms</td>
                      <td>
                        <Ago at={e.at} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </Panel>
      </div>
    </>
  );
}

/** Commands: commandstats as a sortable table with the change since the
 * previous sample. */
export function ValkeyCommands({ sample: s }: { sample: Sample }) {
  const [by, setBy] = useState<CommandSort>("time");
  const d = s.valkey;
  if (!d) return <p className="muted">Waiting for a live reading.</p>;
  const items = sortCommands(d.commands, by);
  return (
    <Panel
      title="Commands"
      meta={`${items.length}`}
      action={
        <label className="db-interval">
          <span>Sort By</span>
          <select
            value={by}
            onChange={(e) => setBy(e.target.value as CommandSort)}
          >
            <option value="time">Total Time</option>
            <option value="calls">Calls</option>
            <option value="perCall">Time per Call</option>
            <option value="rate">Calls per Second</option>
          </select>
        </label>
      }
    >
      <p className="help-text">
        From INFO commandstats, since the server started or its statistics were
        reset. Per second is the change since the previous sample.
      </p>
      {items.length === 0 ? (
        <Empty title="No Commands Yet">
          The server has not counted any commands.
        </Empty>
      ) : (
        <TableWrap label="Commands" grid>
          <table className="db-statements">
            <thead>
              <tr>
                <th scope="col">Command</th>
                <th scope="col">Calls</th>
                <th scope="col">Calls per Second</th>
                <th scope="col">Total Time</th>
                <th scope="col">Time per Call</th>
                <th scope="col">Failed</th>
                <th scope="col">Rejected</th>
              </tr>
            </thead>
            <tbody>
              {items.map((c) => (
                <tr key={c.name}>
                  <th scope="row">
                    <code>{c.name}</code>
                  </th>
                  <td>{count(c.calls)}</td>
                  <td>{rate(c.callsPerSecond)}</td>
                  <td>{micros(c.usec)}</td>
                  <td>{micros(c.usecPerCall)}</td>
                  <td>{count(c.failedCalls)}</td>
                  <td>{count(c.rejectedCalls)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

/** Clients: CLIENT LIST, grouped by client name on request. */
export function ValkeyClients({
  sample: s,
  sensitive,
  masked,
  onMask,
}: {
  sample: Sample;
  sensitive: boolean;
  masked: boolean;
  onMask: (masked: boolean) => void;
}) {
  const [grouped, setGrouped] = useState(true);
  const d = s.valkey;
  if (!d) return <p className="muted">Waiting for a live reading.</p>;
  const groups = grouped
    ? groupClients(d.clients)
    : [{ name: "", weManageIt: false, clients: d.clients }];
  return (
    <Panel
      title="Clients"
      meta={
        d.clientsTotal > d.clients.length
          ? `First ${d.clients.length} of ${d.clientsTotal}`
          : `${d.clients.length}`
      }
    >
      <div className="toolbar">
        <label className="check">
          <input
            type="checkbox"
            checked={grouped}
            onChange={(e) => setGrouped(e.target.checked)}
          />
          Group by Client Name
        </label>
        {sensitive && (
          <label className="check">
            <input
              type="checkbox"
              checked={masked}
              onChange={(e) => onMask(e.target.checked)}
            />
            Mask Arguments and Addresses
          </label>
        )}
      </div>
      {d.clientsProblem && (
        <p className="notice" role="note">
          {d.clientsProblem}
        </p>
      )}
      {!sensitive && <p className="help-text">Client addresses are hidden.</p>}
      {d.clients.length === 0 ? (
        !d.clientsProblem && (
          <Empty title="No Clients">
            Nothing is connected besides WeManageIt&apos;s own reading.
          </Empty>
        )
      ) : (
        <TableWrap label="Clients" grid>
          <table className="db-sessions">
            <thead>
              <tr>
                <th scope="col">ID</th>
                <th scope="col">Name</th>
                <th scope="col">Address</th>
                <th scope="col">Last Command</th>
                <th scope="col">Age</th>
                <th scope="col">Idle</th>
                <th scope="col">Database</th>
                <th scope="col">Buffers</th>
                <th scope="col">Subscriptions</th>
              </tr>
            </thead>
            {groups.map((g) => (
              <tbody key={g.name || "all"}>
                {grouped && (
                  <tr className="db-group">
                    <th scope="colgroup" colSpan={9}>
                      {g.name}
                      {g.weManageIt && " (WeManageIt)"} · {g.clients.length}
                    </th>
                  </tr>
                )}
                {g.clients.map((c) => (
                  <ClientRow key={c.id} c={c} />
                ))}
              </tbody>
            ))}
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

function ClientRow({ c }: { c: ValkeyClient }) {
  return (
    <tr>
      <th scope="row">{c.id}</th>
      <td>
        {c.name || "—"}
        {c.weManageIt && <small className="muted"> WeManageIt</small>}
      </td>
      <td>{c.addrHidden ? "Hidden" : c.addr || "—"}</td>
      <td>
        <code>{c.command || "—"}</code>
      </td>
      <td>{duration(c.ageSeconds)}</td>
      <td>{duration(c.idleSeconds)}</td>
      <td>{c.db}</td>
      <td>
        {bytes(c.queryBuffer)} in, {bytes(c.outputMemory)} out
        <small className="muted"> {bytes(c.totalMemory)} total</small>
      </td>
      <td>{c.subscriptions ? count(c.subscriptions) : "—"}</td>
    </tr>
  );
}

/** Slow Log: the recent slow commands. Their arguments hold key names and
 * values, so they are masked for people without the sensitive right. */
export function ValkeySlowLog({
  sample: s,
  sensitive,
}: {
  sample: Sample;
  sensitive: boolean;
}) {
  const d = s.valkey;
  if (!d) return <p className="muted">Waiting for a live reading.</p>;
  const log = d.slowLog;
  return (
    <Panel
      title="Slow Log"
      meta={log.length ? `${log.entries.length} of ${log.length}` : undefined}
    >
      <p className="help-text">
        Commands slower than the server&apos;s slowlog-log-slower-than setting
        (10 ms unless changed). The read-only login cannot read the setting
        itself.
        {!sensitive && " Arguments and client addresses are masked."}
      </p>
      {log.problem ? (
        <p className="notice" role="note">
          {log.problem}
        </p>
      ) : log.entries.length === 0 ? (
        <Empty title="No Slow Commands">
          No command has been slower than the threshold since the log was last
          reset.
        </Empty>
      ) : (
        <TableWrap label="Slow commands" grid>
          <table className="db-statements">
            <thead>
              <tr>
                <th scope="col">Command</th>
                <th scope="col">Took</th>
                <th scope="col">When</th>
                <th scope="col">Client</th>
              </tr>
            </thead>
            <tbody>
              {log.entries.map((e) => (
                <tr key={e.id}>
                  <th scope="row">
                    <code className="db-query" title={e.args.join(" ")}>
                      {[e.command, ...e.args].join(" ")}
                    </code>
                    {e.argsMasked && (
                      <small className="muted"> Arguments masked</small>
                    )}
                  </th>
                  <td>{micros(e.durationMicros)}</td>
                  <td>
                    <Ago at={e.at} />
                  </td>
                  <td>
                    {e.clientName || "—"}
                    <small className="muted">
                      {" "}
                      {e.clientHidden ? "Hidden" : e.client}
                    </small>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}
