// The Postgres live view's tabs: Overview, Activity and Statements
// (docs/DATABASES.md). They draw what the shared sampler read; nothing
// here changes the database.
import { useState } from "react";
import { Empty, TableWrap } from "../../components/ui";
import {
  Facts,
  MetricStrip,
  Panel,
  Status,
  bytes,
} from "../../components/workspace";
import LineChart from "../../components/LineChart";
import CopyRow from "./CopyRow";
import {
  blockingTree,
  byteRate,
  connectionUse,
  count,
  duration,
  filterSessions,
  groupSessions,
  milliseconds,
  percent,
  rate,
  series,
  sessionState,
  sortStatements,
  xidUse,
  type BlockNode,
  type Sample,
  type Session,
  type SessionFilter,
  type StatementSort,
} from "./model";

const perMinute = (r: number | null | undefined) =>
  r === null || r === undefined ? r : r * 60;

/** Overview: the server's state, throughput, caches, checkpoints, I/O,
 * vacuum, replication and container traffic. */
export function PostgresOverview({
  sample: s,
  samples,
}: {
  sample: Sample;
  samples: Sample[];
}) {
  const g = s.gauges ?? {},
    r = s.rates ?? {},
    d = s.postgres;
  const use = connectionUse(g.connections, g.max_connections);
  const xid = xidUse(g.xid_age, g.xid_wraparound_limit);
  const sum = (x: Sample, keys: string[]) => {
    const v = keys.map((k) => x.rates?.[k]);
    return v.some((n) => n === null || n === undefined)
      ? null
      : (v as number[]).reduce((a, b) => a + b, 0);
  };
  const io = d?.io ?? [];
  const traffic = s.traffic;
  return (
    <>
      <Panel title="Connections">
        <MetricStrip
          label="Connections by state"
          items={[
            {
              label: "In Use",
              value: use.text,
              detail: use.state ? (
                <Status tone={use.tone}>{use.state}</Status>
              ) : undefined,
            },
            { label: "Active", value: count(g.active) },
            { label: "Idle", value: count(g.idle) },
            {
              label: "Idle In Transaction",
              value: count(g.idle_in_transaction),
            },
            {
              label: "Not Readable",
              value: count(g.state_hidden),
              detail: g.state_hidden ? "Missing permission" : undefined,
            },
          ]}
        />
      </Panel>
      <Panel title="Throughput">
        <MetricStrip
          label="Rows per second"
          items={[
            { label: "Transactions", value: rate(r.transactions) },
            { label: "Rows Returned", value: rate(r.tup_returned) },
            { label: "Rows Fetched", value: rate(r.tup_fetched) },
            { label: "Rows Inserted", value: rate(r.tup_inserted) },
            { label: "Rows Updated", value: rate(r.tup_updated) },
            { label: "Rows Deleted", value: rate(r.tup_deleted) },
          ]}
        />
        <LineChart
          label="Transactions and rows written per second, recent samples"
          unit="/s"
          max={0}
          series={[
            {
              label: "Transactions",
              points: series(samples, (x) => x.rates?.transactions),
            },
            {
              label: "Rows Written",
              points: series(samples, (x) =>
                sum(x, ["tup_inserted", "tup_updated", "tup_deleted"]),
              ),
            },
          ]}
        />
      </Panel>
      <Panel title="Container Traffic">
        {traffic && !traffic.problem ? (
          <>
            <MetricStrip
              label="Container network traffic"
              items={[
                {
                  label: "Container Network In",
                  value: byteRate(traffic.inBytesPerSecond),
                },
                {
                  label: "Container Network Out",
                  value: byteRate(traffic.outBytesPerSecond),
                },
                { label: "Container", value: traffic.container || "—" },
              ]}
            />
            <p className="help-text">
              PostgreSQL has no network counters: this is the container's
              traffic from the agent's container metrics, averaged over two
              minutes.
            </p>
          </>
        ) : (
          <p className="muted">
            {traffic?.problem ?? "Not available for this database."}
          </p>
        )}
      </Panel>
      <Panel title="Cache And Conflicts">
        <MetricStrip
          label="Cache, temp files, deadlocks and conflicts"
          items={[
            { label: "Cache Hit Ratio", value: percent(r.cache_hit_ratio) },
            {
              label: "Temp Files",
              value: rate(perMinute(r.temp_files), "/min"),
            },
            { label: "Temp Bytes", value: byteRate(r.temp_bytes) },
            { label: "Deadlocks", value: rate(perMinute(r.deadlocks), "/min") },
            { label: "Conflicts", value: rate(perMinute(r.conflicts), "/min") },
            {
              label: "Database Size",
              value:
                g.database_size_bytes === undefined
                  ? "Unknown"
                  : bytes(g.database_size_bytes),
              detail: s.info?.database_size_partial
                ? "Databases the login may not connect to are left out"
                : undefined,
            },
          ]}
        />
      </Panel>
      <Panel title="Checkpoints And WAL">
        <MetricStrip
          label="Checkpoints, background writer and WAL"
          items={[
            {
              label: "Timed Checkpoints",
              value: rate(perMinute(r.checkpoints_timed), "/min"),
            },
            {
              label: "Requested Checkpoints",
              value: rate(perMinute(r.checkpoints_requested), "/min"),
              detail:
                (r.checkpoints_requested ?? 0) > (r.checkpoints_timed ?? 0) &&
                (r.checkpoints_requested ?? 0) > 0 ? (
                  <Status tone="warn">More Than Timed</Status>
                ) : undefined,
            },
            {
              label: "Checkpoint Writes",
              value: rate(r.buffers_checkpoint, "buffers/s"),
            },
            {
              label: "Background Writer",
              value: rate(r.buffers_clean, "buffers/s"),
            },
            {
              label: "WAL Generated",
              value:
                s.rates && "wal_bytes" in s.rates
                  ? byteRate(r.wal_bytes)
                  : "Unknown",
            },
            {
              label: "Full Page Images",
              value: rate(r.wal_fpi),
            },
          ]}
        />
      </Panel>
      <Panel title="Vacuum And Wraparound">
        <MetricStrip
          label="Autovacuum and transaction ID age"
          items={[
            {
              label: "Autovacuum Workers",
              value:
                g.autovacuum_workers === undefined
                  ? "Unknown"
                  : `${count(g.autovacuum_workers)} of ${count(g.autovacuum_max_workers)}`,
            },
            {
              label: "Oldest Transaction ID Age",
              value: count(g.xid_age),
              detail: (
                <>
                  {xid.state && <Status tone={xid.tone}>{xid.state}</Status>}{" "}
                  {xid.text}
                </>
              ),
            },
            {
              label: "Freeze Max Age",
              value: count(g.autovacuum_freeze_max_age),
            },
          ]}
        />
      </Panel>
      <Panel title="Replication">
        {s.role === "standby" ? (
          <Facts
            items={[
              ["Role", "Standby"],
              ["Receiver", d?.receiver?.status ?? "Unknown"],
              [
                "Replay Delay",
                duration(d?.receiver?.replayDelaySeconds ?? null),
              ],
              [
                "Replay Behind Receive",
                d?.receiver?.replayLagBytes === null ||
                d?.receiver?.replayLagBytes === undefined
                  ? "—"
                  : bytes(d.receiver.replayLagBytes),
              ],
            ]}
          />
        ) : !d ? (
          <p className="muted">Waiting for a live reading.</p>
        ) : d.standbys.length === 0 ? (
          <p className="muted">No standbys are connected.</p>
        ) : (
          <TableWrap label="Standbys">
            <table>
              <thead>
                <tr>
                  <th scope="col">Standby</th>
                  <th scope="col">Client</th>
                  <th scope="col">State</th>
                  <th scope="col">Sync</th>
                  <th scope="col">Replay Behind</th>
                  <th scope="col">Replay Lag</th>
                </tr>
              </thead>
              <tbody>
                {d.standbys.map((x) => (
                  <tr key={x.pid}>
                    <th scope="row">{x.application || `PID ${x.pid}`}</th>
                    <td>{x.clientHidden ? "Hidden" : x.client || "Local"}</td>
                    <td>{x.state}</td>
                    <td>{x.syncState}</td>
                    <td>{x.lagBytes === null ? "—" : bytes(x.lagBytes)}</td>
                    <td>{duration(x.replayLagSeconds)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      <Panel title="I/O By Backend">
        {!d ? (
          <p className="muted">Waiting for a live reading.</p>
        ) : io.length === 0 ? (
          <p className="muted">
            {d.io === undefined || d.io === null
              ? "Needs PostgreSQL 16 or later."
              : "No I/O recorded yet."}
          </p>
        ) : (
          <TableWrap label="I/O by backend and context, per second" grid>
            <table>
              <thead>
                <tr>
                  <th scope="col">Backend</th>
                  <th scope="col">Context</th>
                  <th scope="col">Reads</th>
                  <th scope="col">Hits</th>
                  <th scope="col">Writes</th>
                  <th scope="col">Extends</th>
                  <th scope="col">Evictions</th>
                </tr>
              </thead>
              <tbody>
                {io.map((x) => (
                  <tr key={x.backendType + x.context}>
                    <th scope="row">{x.backendType}</th>
                    <td>{x.context}</td>
                    <td>{rate(x.reads)}</td>
                    <td>{rate(x.hits)}</td>
                    <td>{rate(x.writes)}</td>
                    <td>{rate(x.extends)}</td>
                    <td>{rate(x.evictions)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
    </>
  );
}

/** Activity: sessions, who blocks whom, grouped by application. */
export function PostgresActivity({
  sample: s,
  sensitive,
  masked,
  onMask,
  longQuerySeconds,
  idleTransactionSeconds,
}: {
  sample: Sample;
  sensitive: boolean;
  masked: boolean;
  onMask: (masked: boolean) => void;
  longQuerySeconds: number;
  idleTransactionSeconds: number;
}) {
  const [filter, setFilter] = useState<SessionFilter>("all"),
    [grouped, setGrouped] = useState(false);
  const d = s.postgres;
  if (!d)
    return (
      <p className="muted">
        Waiting for a live reading with the list of sessions.
      </p>
    );
  const tree = blockingTree(d.sessions);
  const shown = filterSessions(d.sessions, filter);
  const groups = grouped
    ? groupSessions(shown)
    : [{ name: "", weManageIt: false, sessions: shown }];
  return (
    <>
      {!d.readsAllSessions && (
        <p className="notice" role="note">
          The login cannot read other users&apos; sessions: their state, waits
          and query text are missing. Missing Permissions above has the grant.
        </p>
      )}
      {tree.length > 0 && (
        <Panel title="Blocking">
          <ul className="db-tree" aria-label="Sessions blocking others">
            {tree.map((n) => (
              <BlockItem key={n.pid} node={n} />
            ))}
          </ul>
        </Panel>
      )}
      <Panel
        title="Sessions"
        meta={
          d.sessionsTotal > d.sessions.length
            ? `First ${d.sessions.length} of ${d.sessionsTotal}`
            : `${d.sessions.length}`
        }
      >
        <div className="toolbar">
          <label className="db-interval">
            <span>Show</span>
            <select
              value={filter}
              onChange={(e) => setFilter(e.target.value as SessionFilter)}
            >
              <option value="all">All Sessions</option>
              <option value="active">Active</option>
              <option value="idle-tx">Idle In Transaction</option>
              <option value="waiting">Waiting</option>
              <option value="flagged">Over A Threshold</option>
            </select>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={grouped}
              onChange={(e) => setGrouped(e.target.checked)}
            />
            Group By Application
          </label>
          {sensitive && (
            <label className="check">
              <input
                type="checkbox"
                checked={masked}
                onChange={(e) => onMask(e.target.checked)}
              />
              Mask Query Text And Addresses
            </label>
          )}
        </div>
        <p className="help-text">
          Long Running marks active queries from {duration(longQuerySeconds)};
          Idle In Transaction Too Long marks open transactions idle from{" "}
          {duration(idleTransactionSeconds)}. Administrators change both in
          Settings.
          {!sensitive &&
            " Query text is shown with its values masked and client addresses are hidden."}
        </p>
        {shown.length === 0 ? (
          <Empty title="No Sessions">
            {filter === "all"
              ? "Nothing is connected besides WeManageIt's own reading."
              : "No session matches this filter."}
          </Empty>
        ) : (
          <TableWrap label="Sessions" grid>
            <table className="db-sessions">
              <thead>
                <tr>
                  <th scope="col">PID</th>
                  <th scope="col">State</th>
                  <th scope="col">Application</th>
                  <th scope="col">Query</th>
                  <th scope="col">Waiting For</th>
                  <th scope="col">Query Time</th>
                  <th scope="col">Transaction Time</th>
                  <th scope="col">User And Database</th>
                  <th scope="col">Client</th>
                </tr>
              </thead>
              {groups.map((g) => (
                <tbody key={g.name || "all"}>
                  {grouped && (
                    <tr className="db-group">
                      <th scope="colgroup" colSpan={9}>
                        {g.name}
                        {g.weManageIt && " (WeManageIt)"} · {g.sessions.length}
                      </th>
                    </tr>
                  )}
                  {g.sessions.map((x) => (
                    <SessionRow key={x.pid} s={x} />
                  ))}
                </tbody>
              ))}
            </table>
          </TableWrap>
        )}
      </Panel>
    </>
  );
}

function SessionRow({ s }: { s: Session }) {
  const [words, tone] = sessionState(s);
  const wait = s.blockedBy?.length
    ? `${s.waiting || "A lock"}, held by ${s.blockedBy.map((p) => "PID " + p).join(", ")}`
    : s.waitEventType
      ? `${s.waitEventType}: ${s.waitEvent}`
      : "—";
  return (
    <tr>
      <th scope="row">{s.pid}</th>
      <td>
        <Status tone={tone}>{words}</Status>
      </td>
      <td>
        {s.application || "—"}
        {s.weManageIt && <small className="muted"> WeManageIt</small>}
      </td>
      <td>
        {s.query ? (
          <code className="db-query" title={s.query}>
            {s.query}
          </code>
        ) : (
          "—"
        )}
        {s.queryMasked && <small className="muted"> Values masked</small>}
      </td>
      <td>{wait}</td>
      <td>{duration(s.querySeconds)}</td>
      <td>{duration(s.transactionSeconds)}</td>
      <td>
        {s.user || "—"}
        <small className="muted"> on {s.database || "no database"}</small>
      </td>
      <td>
        {s.clientHidden
          ? "Hidden"
          : s.client || (s.state === "" ? "Not Readable" : "Local")}
      </td>
    </tr>
  );
}

function BlockItem({ node }: { node: BlockNode }) {
  const s = node.session;
  const who = s
    ? `PID ${node.pid}, ${s.user || "unknown user"}${s.application ? ", " + s.application : ""}`
    : `PID ${node.pid} (not in the list)`;
  const what = s
    ? s.blockedBy?.length
      ? `waits ${duration(s.stateSeconds)} for ${s.waiting || "a lock"}`
      : `${sessionState(s)[0].toLowerCase()}, transaction open ${duration(s.transactionSeconds)}`
    : "";
  return (
    <li>
      <span>
        <strong>{who}</strong>
        {what && <span className="muted"> {what}</span>}
        {node.children.length > 0 && (
          <span>
            {" "}
            blocks {node.children.length}{" "}
            {node.children.length === 1 ? "session" : "sessions"}
          </span>
        )}
      </span>
      {node.children.length > 0 && (
        <ul>
          {node.children.map((c) => (
            <BlockItem key={c.pid} node={c} />
          ))}
        </ul>
      )}
    </li>
  );
}

/** Statements: pg_stat_statements' top statements, or how to set it up. */
export function PostgresStatements({ sample: s }: { sample: Sample }) {
  const [by, setBy] = useState<StatementSort>("total");
  const st = s.postgres?.statements;
  if (!st)
    return <p className="muted">Waiting for a live reading of statements.</p>;
  if (!st.installed)
    return (
      <Panel title="Statements Not Available">
        <p className="notice" role="note">
          {st.problem}
        </p>
        {st.setup && st.setup.length > 0 && (
          <>
            <p>
              WeManageIt never changes a database setting. To turn statements
              on:
            </p>
            <ol className="db-steps">
              {st.setup.map((step, i) => (
                <li key={i}>
                  {step.includes("CREATE EXTENSION") ? (
                    <CopyRow
                      label={step.split(":")[0].trim() || `Step ${i + 1}`}
                      text="CREATE EXTENSION IF NOT EXISTS pg_stat_statements;"
                    />
                  ) : (
                    step
                  )}
                </li>
              ))}
            </ol>
          </>
        )}
      </Panel>
    );
  const items = sortStatements(st.items, by);
  return (
    <Panel
      title="Top Statements"
      meta={`${items.length}`}
      action={
        <label className="db-interval">
          <span>Sort By</span>
          <select
            value={by}
            onChange={(e) => setBy(e.target.value as StatementSort)}
          >
            <option value="total">Total Time</option>
            <option value="mean">Mean Time</option>
            <option value="calls">Calls</option>
          </select>
        </label>
      }
    >
      <p className="help-text">
        From pg_stat_statements, read every 10 seconds: the top statements by
        total time, mean time and calls since its statistics were last reset.
        Per second is the change since the previous reading.
      </p>
      {items.length === 0 ? (
        <Empty title="No Statements Yet">
          pg_stat_statements has not recorded any statements since it was last
          reset.
        </Empty>
      ) : (
        <TableWrap label="Top statements" grid>
          <table className="db-statements">
            <thead>
              <tr>
                <th scope="col">Query</th>
                <th scope="col">Database</th>
                <th scope="col">User</th>
                <th scope="col">Calls</th>
                <th scope="col">Calls Per Second</th>
                <th scope="col">Total Time</th>
                <th scope="col">Time Per Second</th>
                <th scope="col">Mean Time</th>
                <th scope="col">Rows</th>
              </tr>
            </thead>
            <tbody>
              {items.map((x) => (
                <tr key={x.id}>
                  <th scope="row">
                    <code className="db-query" title={x.query}>
                      {x.query || "—"}
                    </code>
                    {x.queryMasked && (
                      <small className="muted"> Values masked</small>
                    )}
                  </th>
                  <td>{x.database || "—"}</td>
                  <td>{x.user || "—"}</td>
                  <td>{count(x.calls)}</td>
                  <td>{rate(x.callsPerSecond)}</td>
                  <td>{milliseconds(x.totalMs)}</td>
                  <td>{rate(x.timeMsPerSecond, "ms/s")}</td>
                  <td>{milliseconds(x.meanMs)}</td>
                  <td>{count(x.rows)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}
