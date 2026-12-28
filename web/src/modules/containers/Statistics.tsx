import { useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  bytes,
} from "../../components/workspace";
import LineChart from "../../components/LineChart";
import { poll } from "../../lib/poll";
import { formatTime } from "../../lib/datetime";

export type Stats = {
  at: string;
  cpu: number;
  memoryUsed: number;
  memoryLimit: number;
  memoryPercent: number;
  networkRx: number;
  networkTx: number;
  networks: {
    name: string;
    rxBytes: number;
    txBytes: number;
    rxPackets: number;
    txPackets: number;
    rxErrors: number;
    txErrors: number;
    rxDropped: number;
    txDropped: number;
  }[];
  blockRead: number;
  blockWrite: number;
  pids: number;
};

const rate = (n: number | null) =>
  n === null ? "Unknown" : bytes(Math.max(0, n)) + "/s";

// rates turns two cumulative samples into bytes per second.
function rates(prev: Stats | undefined, next: Stats) {
  if (!prev) return null;
  const seconds =
    (new Date(next.at).getTime() - new Date(prev.at).getTime()) / 1000;
  if (!(seconds > 0)) return null;
  return {
    rx: (next.networkRx - prev.networkRx) / seconds,
    tx: (next.networkTx - prev.networkTx) / seconds,
    read: (next.blockRead - prev.blockRead) / seconds,
    write: (next.blockWrite - prev.blockWrite) / seconds,
  };
}

// ContainerStatistics samples one running container while it is shown:
// CPU, memory, network and block I/O with rates, and processes.
export function ContainerStatistics({
  path,
  name,
  running,
  refreshSeconds,
}: {
  path: string;
  name: string;
  running: boolean;
  refreshSeconds: number;
}) {
  const [samples, setSamples] = useState<Stats[]>([]),
    [error, setError] = useState("");
  const opened = useRef(Date.now());
  useEffect(() => {
    setSamples([]);
    if (!running) return;
    let stop = false;
    const read = () =>
      api<Stats>(path)
        .then((s) => {
          if (stop) return;
          setError("");
          setSamples((list) => [...list.slice(-59), s]);
        })
        .catch((e) => !stop && setError(message(e)));
    void read();
    const stopT = poll(read, Math.max(5, refreshSeconds) * 1000);
    return () => {
      stop = true;
      stopT();
    };
  }, [path, running, refreshSeconds]);
  if (!running)
    return (
      <Panel title="Statistics">
        <p className="panel-text">
          This container is not running, so it has no current statistics.
        </p>
      </Panel>
    );
  const latest = samples[samples.length - 1];
  const r = latest ? rates(samples[samples.length - 2], latest) : null;
  const flows = samples
    .map((s, i) => ({ at: s.at, r: rates(samples[i - 1], s) }))
    .filter((p) => p.r);
  const peak = Math.max(
    1,
    ...flows.flatMap((p) => [p.r!.rx, p.r!.tx]).map((v) => v / 1024),
  );
  return (
    <>
      {error && (
        <p className="inline-error" role="alert">
          Could not sample {name}: {error}
        </p>
      )}
      <MetricStrip
        label={`${name} statistics`}
        items={[
          {
            label: "CPU",
            value: latest ? `${latest.cpu.toFixed(1)}%` : "Unknown",
            detail: "Of one core",
          },
          {
            label: "Memory",
            value: latest ? bytes(latest.memoryUsed) : "Unknown",
            detail: latest
              ? latest.memoryLimit
                ? `${latest.memoryPercent.toFixed(1)}% of ${bytes(latest.memoryLimit)}`
                : "No limit"
              : "",
          },
          {
            label: "Network",
            value: r
              ? `↓ ${rate(r.rx)}`
              : latest
                ? `↓ ${bytes(latest.networkRx)}`
                : "Unknown",
            detail: r
              ? `↑ ${rate(r.tx)}`
              : latest
                ? `↑ ${bytes(latest.networkTx)} · totals; rates follow`
                : "",
          },
          {
            label: "Disk I/O",
            value: r
              ? `Read ${rate(r.read)}`
              : latest
                ? `Read ${bytes(latest.blockRead)}`
                : "Unknown",
            detail: r
              ? `Write ${rate(r.write)}`
              : latest
                ? `Written ${bytes(latest.blockWrite)} · totals; rates follow`
                : "",
          },
          {
            label: "Processes",
            value: latest ? String(latest.pids) : "Unknown",
            detail: latest ? <Ago at={latest.at} prefix="sampled " /> : "",
          },
        ]}
      />
      <div className="workspace-stack">
        <Panel
          title="Network Traffic"
          meta={`KiB/s, sampled every ${Math.max(5, refreshSeconds)}s since you opened this tab`}
        >
          {flows.length > 1 ? (
            <LineChart
              label={`${name} network traffic since ${formatTime(opened.current)}`}
              from={opened.current}
              to={Date.now()}
              unit=" KiB/s"
              max={Math.ceil(peak * 1.2)}
              series={[
                {
                  label: "Received",
                  points: flows.map((p) => ({
                    at: p.at,
                    value: p.r!.rx / 1024,
                  })),
                },
                {
                  label: "Sent",
                  points: flows.map((p) => ({
                    at: p.at,
                    value: p.r!.tx / 1024,
                  })),
                },
              ]}
            />
          ) : (
            <p className="panel-text">
              Collecting samples. Rates appear after the second one.
            </p>
          )}
        </Panel>
        <Panel title="Interfaces" flush>
          {latest && latest.networks.length > 0 ? (
            <div className="table-scroll" tabIndex={0} aria-label="Interfaces">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Interface</th>
                    <th scope="col" className="numeric">
                      Received
                    </th>
                    <th scope="col" className="numeric">
                      Sent
                    </th>
                    <th scope="col">Errors and Drops</th>
                  </tr>
                </thead>
                <tbody>
                  {latest.networks.map((n) => {
                    const problems =
                      n.rxErrors + n.txErrors + n.rxDropped + n.txDropped;
                    return (
                      <tr key={n.name}>
                        <th scope="row">{n.name}</th>
                        <td className="numeric">
                          {bytes(n.rxBytes)}
                          <small className="row-detail">
                            {n.rxPackets.toLocaleString()} packets
                          </small>
                        </td>
                        <td className="numeric">
                          {bytes(n.txBytes)}
                          <small className="row-detail">
                            {n.txPackets.toLocaleString()} packets
                          </small>
                        </td>
                        <td>
                          {problems ? (
                            <Status tone="warn">
                              {n.rxErrors + n.txErrors} errors,{" "}
                              {n.rxDropped + n.txDropped} dropped
                            </Status>
                          ) : (
                            <Status tone="good">None</Status>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="panel-note">
              {latest
                ? "No network interfaces, such as with host or no networking."
                : "Loading…"}
            </p>
          )}
        </Panel>
      </div>
    </>
  );
}

type Row = {
  id: string;
  name: string;
  image: string;
  stats: Stats | null;
  error?: string;
};

// EngineStatistics samples every running container on a server, like
// docker stats, refreshing while shown.
export function EngineStatistics({
  environmentId,
  refreshSeconds,
  onOpen,
}: {
  environmentId: string;
  refreshSeconds: number;
  onOpen: (container: string) => void;
}) {
  const [rows, setRows] = useState<Row[] | null>(null),
    [previous, setPrevious] = useState<Record<string, Stats>>({}),
    [error, setError] = useState(""),
    [sort, setSort] = useState<"name" | "cpu" | "memory">("cpu");
  useEffect(() => {
    let stop = false;
    let last: Row[] = [];
    const read = () =>
      api<Row[]>(`/environments/${environmentId}/stats`)
        .then((next) => {
          if (stop) return;
          setPrevious(
            Object.fromEntries(
              last.filter((r) => r.stats).map((r) => [r.id, r.stats!]),
            ),
          );
          last = next;
          setRows(next);
          setError("");
        })
        .catch((e) => !stop && setError(message(e)));
    void read();
    const stopT = poll(read, Math.max(10, refreshSeconds) * 1000);
    return () => {
      stop = true;
      stopT();
    };
  }, [environmentId, refreshSeconds]);
  const sorted = [...(rows ?? [])].sort((a, b) =>
    sort === "name"
      ? a.name.localeCompare(b.name)
      : sort === "cpu"
        ? (b.stats?.cpu ?? -1) - (a.stats?.cpu ?? -1)
        : (b.stats?.memoryUsed ?? -1) - (a.stats?.memoryUsed ?? -1),
  );
  return (
    <Panel
      title="Container Statistics"
      meta={
        rows
          ? `${rows.length} running · every ${Math.max(10, refreshSeconds)}s`
          : undefined
      }
      action={
        <label className="inline-select">
          Sort by{" "}
          <select
            value={sort}
            onChange={(e) => setSort(e.target.value as typeof sort)}
          >
            <option value="cpu">CPU</option>
            <option value="memory">Memory</option>
            <option value="name">Name</option>
          </select>
        </label>
      }
      flush
    >
      {error && (
        <p className="panel-note" role="alert">
          <Status tone="unknown">Statistics unavailable: {error}</Status>
        </p>
      )}
      {rows === null && !error ? (
        <p className="panel-note">Sampling running containers…</p>
      ) : rows && rows.length === 0 ? (
        <p className="panel-note">No containers are running.</p>
      ) : (
        <div
          className="table-scroll"
          tabIndex={0}
          aria-label="Container statistics"
        >
          <table>
            <thead>
              <tr>
                <th scope="col">Container</th>
                <th scope="col" className="numeric">
                  CPU
                </th>
                <th scope="col" className="numeric">
                  Memory
                </th>
                <th scope="col" className="numeric">
                  Network
                </th>
                <th scope="col" className="numeric">
                  Disk I/O
                </th>
                <th scope="col" className="numeric">
                  Processes
                </th>
              </tr>
            </thead>
            <tbody>
              {sorted.map((c) => {
                const s = c.stats;
                const r = s ? rates(previous[c.id], s) : null;
                return (
                  <tr key={c.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        onClick={() => onOpen(c.name)}
                      >
                        {c.name}
                      </button>
                      <small className="row-detail">{c.image}</small>
                    </th>
                    {s ? (
                      <>
                        <td className="numeric">{s.cpu.toFixed(1)}%</td>
                        <td className="numeric">
                          {bytes(s.memoryUsed)}
                          <small className="row-detail">
                            {s.memoryLimit
                              ? `${s.memoryPercent.toFixed(1)}% of ${bytes(s.memoryLimit)}`
                              : "No limit"}
                          </small>
                        </td>
                        <td className="numeric">
                          {r ? `↓ ${rate(r.rx)}` : `↓ ${bytes(s.networkRx)}`}
                          <small className="row-detail">
                            {r
                              ? `↑ ${rate(r.tx)}`
                              : `↑ ${bytes(s.networkTx)} total`}
                          </small>
                        </td>
                        <td className="numeric">
                          {r
                            ? `Read ${rate(r.read)}`
                            : `Read ${bytes(s.blockRead)}`}
                          <small className="row-detail">
                            {r
                              ? `Write ${rate(r.write)}`
                              : `Written ${bytes(s.blockWrite)} total`}
                          </small>
                        </td>
                        <td className="numeric">{s.pids}</td>
                      </>
                    ) : (
                      <td colSpan={5}>
                        <Status tone="unknown">
                          No sample: {c.error || "Unknown"}
                        </Status>
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}
