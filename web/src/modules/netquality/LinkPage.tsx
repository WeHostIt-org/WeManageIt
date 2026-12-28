// One direction of a link: its history against the window before, the path
// it takes, healthy and in trouble, and the link back.
import { useState } from "react";
import { Route as RouteIcon, Target } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { pageServed, useEdition } from "../../lib/edition";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { calendarHash } from "../changes/Gate";
import { Button } from "../../components/Button";
import LineChart from "../../components/LineChart";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
} from "../../components/workspace";
import {
  change,
  comparePaths,
  historyPath,
  loss,
  methodLabels,
  ms,
  reasonLabels,
  sloDraft,
  stateLabels,
  stateTones,
  windows,
  type History,
  type Hop,
  type HopRow,
  type Link,
  type LinkState,
  type NetPath,
} from "./model";
import "./netquality.css";

export function LinkPage({
  id,
  user,
  manage,
  onBack,
  onOpen,
}: {
  id: string;
  user: User;
  manage: boolean;
  onBack: () => void;
  onOpen: (link: string) => void;
}) {
  const [window, setWindow] = useState("6h"),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const read = useList<Link>(`/network-quality/links/${id}`, {
    maxAge: 15_000,
    isEmpty: () => false,
  });
  const l = read.data;
  const history = useList<History>(historyPath(id, window), {
    keep: "netquality-history:" + id,
    maxAge: 60_000,
    isEmpty: (h) => !h.points.length,
  });
  const paths = useList<NetPath[]>(`/network-quality/links/${id}/paths`, {
    maxAge: 60_000,
  });
  const edition = useEdition();
  async function run(work: () => Promise<string>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      setNotice(await work());
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const trace = () =>
    run(async () => {
      const p = await api<NetPath>(
        `/network-quality/links/${id}/trace`,
        "POST",
      );
      invalidateCached("/network-quality");
      await paths.reload();
      return p.error
        ? `The path could not be taken: ${p.error}`
        : "Path captured.";
    });
  const objective = () =>
    run(async () => {
      await api("/observe/slos", "POST", sloDraft(l!));
      invalidateCached("/observe/slos");
      return "SLO created: 99.5% of rounds answered over 28 days. Change it under SLOs.";
    });
  const title = l ? `${l.source} to ${l.target}` : "Link";
  const h = history.data;
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[
          { label: "Observe" },
          { label: "Network Quality", onClick: onBack },
          { label: title },
        ]}
        title={title}
        meta={
          l && (
            <span className="nq-legend">
              <Status tone={stateTones[l.state]}>{stateLabels[l.state]}</Status>
              <span className="muted">
                <Ago at={l.since} prefix="Since " />
              </span>
            </span>
          )
        }
        actions={
          l && (
            <>
              {manage && (
                <Button
                  type="button"
                  disabled={busy || !!l.problem}
                  onClick={() => void trace()}
                >
                  <RouteIcon size={16} aria-hidden="true" />
                  Capture Path
                </Button>
              )}
              {user.role !== "viewer" && (
                <Button
                  type="button"
                  disabled={busy}
                  onClick={() => void objective()}
                >
                  <Target size={16} aria-hidden="true" />
                  Create SLO
                </Button>
              )}
            </>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ListState read={read} loading="Loading the link…" empty={null}>
        {l && (
          <>
            {(l.problem || l.error) && (
              <p className="notice" role="note">
                {l.problem || l.error}
              </p>
            )}
            {l.oneWay && (
              <p className="notice" role="note">
                Only one direction answers: {l.source} to {l.target} is{" "}
                {stateLabels[l.state].toLowerCase()}, the way back is{" "}
                {(
                  stateLabels[l.reverseState as LinkState] ?? "unknown"
                ).toLowerCase()}
                . Look for a firewall or route that treats the two differently.
              </p>
            )}
            <Panel title="Measurement">
              <Facts
                items={[
                  ["Group", l.group],
                  ["Address", l.address],
                  [
                    "Method",
                    methodLabels[l.method] + (l.port ? ` ${l.port}` : ""),
                  ],
                  [
                    "Pace",
                    `${l.count} packets every ${l.intervalSeconds} seconds`,
                  ],
                  ["Last Round", l.lastAt ? <Ago at={l.lastAt} /> : "Never"],
                  [
                    "Way Back",
                    l.reverseId ? (
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => onOpen(l.reverseId)}
                      >
                        {l.target} to {l.source}
                      </button>
                    ) : undefined,
                  ],
                  [
                    "What Changed",
                    pageServed(edition, "Change calendar") ? (
                      <a href={calendarHash}>Open the Change Calendar</a>
                    ) : undefined,
                  ],
                ]}
              />
            </Panel>
          </>
        )}
      </ListState>
      <Panel
        title="History"
        action={
          <select
            aria-label="Window"
            value={window}
            onChange={(e) => setWindow(e.target.value)}
          >
            {windows.map(([w, label]) => (
              <option key={w} value={w}>
                {label}
              </option>
            ))}
          </select>
        }
      >
        <ListState
          read={history}
          loading="Loading the history…"
          empty={
            <Empty title="No Measurements in This Window">
              Nothing was measured in this window. Choose a longer one.
            </Empty>
          }
        >
          {h && (
            <>
              <MetricStrip
                label="This window against the one before"
                items={[
                  {
                    label: "Median",
                    value: ms(h.summary.p50Ms),
                    detail: change(h.summary.p50Ms, h.before?.p50Ms, ms),
                  },
                  {
                    label: "95th Percentile",
                    value: ms(h.summary.p95Ms),
                    detail: change(h.summary.p95Ms, h.before?.p95Ms, ms),
                  },
                  {
                    label: "Jitter",
                    value: ms(h.summary.jitterMs),
                    detail: change(h.summary.jitterMs, h.before?.jitterMs, ms),
                  },
                  {
                    label: "Packet Loss",
                    value: loss(h.summary.loss),
                    detail:
                      change(h.summary.loss, h.before?.loss, loss) ||
                      `${h.summary.received} of ${h.summary.sent} answered`,
                  },
                ]}
              />
              <Charts history={h} />
            </>
          )}
        </ListState>
      </Panel>
      <Panel title="Paths" meta={paths.data ? String(paths.data.length) : ""}>
        <ListState
          read={paths}
          loading="Loading the paths…"
          empty={
            <Empty title="No Paths Yet">
              A path is taken while the link is healthy, and again when it
              degrades and recovers, if its group captures paths.
            </Empty>
          }
        >
          {paths.data && <Paths paths={paths.data} />}
        </ListState>
      </Panel>
    </div>
  );
}

function Charts({ history: h }: { history: History }) {
  // The window before is drawn over this one, point for point.
  const shift = new Date(h.to).getTime() - new Date(h.from).getTime();
  const later = (at: string) => new Date(at).getTime() + shift;
  const chart = (
    label: string,
    unit: string,
    pick: (p: History["points"][number]) => number | null,
  ) => (
    <div>
      <h3>{label}</h3>
      <LineChart
        label={label}
        unit={unit}
        max={0}
        from={h.from}
        to={h.to}
        series={[
          {
            label: "This window",
            points: h.points.map((p) => ({ at: p.at, value: pick(p) })),
          },
          {
            label: "Window before",
            points: h.previous.map((p) => ({
              at: later(p.at),
              value: pick(p),
            })),
          },
        ]}
      />
    </div>
  );
  return (
    <div className="nq-charts">
      {chart("Latency, 95th Percentile", " ms", (p) => p.p95Ms)}
      {chart("Packet Loss", "%", (p) => p.loss)}
      {chart("Latency, Median", " ms", (p) => p.p50Ms)}
      {chart("Jitter", " ms", (p) => p.jitterMs)}
    </div>
  );
}

const changeWords: Record<HopRow["change"], string> = {
  same: "Same",
  moved: "Another Router",
  added: "Extra Hop",
  gone: "No Longer There",
  silent: "Did Not Answer",
};
const named = (p: NetPath) =>
  `${reasonLabels[p.reason]}, ${formatDateTime(p.at)}`;

/** Paths compares two captures: by default the newest against the last
 * healthy baseline before it. */
function Paths({ paths }: { paths: NetPath[] }) {
  const [after, setAfter] = useState(""),
    [before, setBefore] = useState("");
  const a = paths.find((p) => p.id === after) ?? paths[0];
  const older = paths.slice(paths.indexOf(a) + 1);
  const b =
    paths.find((p) => p.id === before && p.id !== a.id) ??
    older.find((p) => p.reason === "baseline" || p.reason === "recovered");
  const rows = b
    ? comparePaths(b.hops, a.hops)
    : a.hops.map((x): HopRow => ({ ttl: x.ttl, after: x, change: "same" }));
  const moved = rows.filter((r) =>
    ["moved", "added", "gone"].includes(r.change),
  ).length;
  const cell = (h?: Hop) =>
    !h ? (
      "—"
    ) : h.address ? (
      <>
        {h.address}{" "}
        <small className="muted">
          {ms(h.avgUs / 1000)}, {h.received} of {h.sent}
        </small>
      </>
    ) : (
      <span className="muted">No answer</span>
    );
  return (
    <>
      <div className="nq-bar">
        <label>
          <span>Path</span>
          <select value={a.id} onChange={(e) => setAfter(e.target.value)}>
            {paths.map((p) => (
              <option key={p.id} value={p.id}>
                {named(p)}
              </option>
            ))}
          </select>
        </label>
        {paths.length > 1 && (
          <label>
            <span>Compare With</span>
            <select
              value={b?.id ?? ""}
              onChange={(e) => setBefore(e.target.value)}
            >
              {!b && <option value="">No Healthy Path Yet</option>}
              {paths
                .filter((p) => p.id !== a.id)
                .map((p) => (
                  <option key={p.id} value={p.id}>
                    {named(p)}
                  </option>
                ))}
            </select>
          </label>
        )}
      </div>
      {[a, b].map(
        (p) =>
          p?.error && (
            <p className="notice" role="note" key={p.id}>
              {named(p)}: {p.error}
            </p>
          ),
      )}
      {!a.error && (
        <p>
          <Status tone={a.reached ? "good" : "warn"}>
            {a.reached ? "Reached the Target" : "Did Not Reach the Target"}
          </Status>{" "}
          {b && !b.error && (
            <Status tone={moved ? "warn" : "good"}>
              {moved === 0
                ? "Same Path"
                : `${moved} ${moved === 1 ? "Hop" : "Hops"} Changed`}
            </Status>
          )}
        </p>
      )}
      {rows.length > 0 && (
        <TableWrap label="Path, hop by hop">
          <table>
            <thead>
              <tr>
                <th scope="col">Hop</th>
                {b && <th scope="col">Before</th>}
                <th scope="col">{b ? "After" : "Router"}</th>
                {b && <th scope="col">Change</th>}
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.ttl} className="nq-hop" data-change={r.change}>
                  <td>{r.ttl}</td>
                  {b && <td>{cell(r.before)}</td>}
                  <td>{cell(r.after)}</td>
                  {b && <td>{changeWords[r.change]}</td>}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </>
  );
}
