import { LoadingPlaceholder } from "../../../components/Skeleton";
// Traces (#observe/traces): services with rate, errors and duration (RED)
// from the service graph, the graph itself, and trace search.
import { useEffect, useState } from "react";
import { Telescope } from "lucide-react";
import { api, message, type User } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { ErrorBox } from "../../../components/ui";
import { Panel, ResourceHeader, Status } from "../../../components/workspace";
import {
  absolute,
  durationText,
  fieldOf,
  framesOf,
  metadata,
  openExplore,
  percent,
  runQuery,
  UID,
  type Frame,
  type QueryResponse,
  type Range,
} from "./api";
import { TimePicker, Viz } from "./common";
import { TraceSearch } from "./Explore";
import { HelpTip } from "../../../components/HelpTip";

type Red = {
  service: string;
  requests: number;
  errors: number;
  p95: number | null;
};

// red reads request and error counts per service from the edges into it,
// and the slowest p95 of its incoming edges.
function red(frames: Frame[], services: string[]): Red[] {
  const edges = frames.find(
    (f) => f.name === "edges" || f.meta?.type === "node-graph-edges",
  );
  const nodes = frames.find(
    (f) => f.name === "nodes" || f.meta?.type === "node-graph-nodes",
  );
  const out = new Map<string, Red>();
  for (const s of services)
    out.set(s, { service: s, requests: 0, errors: 0, p95: null });
  if (edges) {
    const target = fieldOf(edges, "target")?.values ?? [];
    const reqs = fieldOf(edges, "mainstat")?.values ?? [];
    const errs = fieldOf(edges, "secondarystat")?.values ?? [];
    const p95 = fieldOf(edges, "detail__p95_ms")?.values ?? [];
    target.forEach((t, i) => {
      const r = out.get(String(t)) ?? {
        service: String(t),
        requests: 0,
        errors: 0,
        p95: null,
      };
      r.requests += Number(reqs[i] ?? 0);
      r.errors += Number(errs[i] ?? 0);
      const p = Number(p95[i]);
      if (Number.isFinite(p)) r.p95 = Math.max(r.p95 ?? 0, p);
      out.set(r.service, r);
    });
  } else if (nodes) {
    const ids = fieldOf(nodes, "id")?.values ?? [];
    const main = fieldOf(nodes, "mainstat")?.values ?? [];
    const rate = fieldOf(nodes, "arc__errors")?.values ?? [];
    ids.forEach((id, i) => {
      const n = Number(main[i] ?? 0);
      out.set(String(id), {
        service: String(id),
        requests: n,
        errors: Math.round(n * Number(rate[i] ?? 0)),
        p95: null,
      });
    });
  }
  return [...out.values()].sort((a, b) => b.requests - a.requests);
}

export default function Traces(_props: { user: User }) {
  const [range, setRange] = useState<Range>({ from: "now-1h", to: "now" });
  const [services, setServices] = useState<string[]>([]);
  const [graph, setGraph] = useState<QueryResponse | null>(null);
  const [error, setError] = useState("");
  const [search, setSearch] = useState({
    serviceName: "",
    spanName: "",
    minDuration: "",
    errorsOnly: false,
  });
  const [found, setFound] = useState<QueryResponse | null>(null);
  const [busy, setBusy] = useState(false);
  const [trace, setTrace] = useState<{
    id: string;
    frames: Frame[];
    error: string;
  } | null>(null);
  const readServices = () =>
    metadata(UID.traces, "services")
      .then(setServices)
      .catch((e) => setError(message(e)));
  const readGraph = () =>
    runQuery({
      from: range.from,
      to: range.to,
      queries: [
        {
          refId: "A",
          datasource: { uid: UID.traces },
          queryType: "serviceMap",
        },
      ],
    })
      .then(setGraph)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void readServices();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    setGraph(null);
    void readGraph();
  }, [range.from, range.to]); // eslint-disable-line react-hooks/exhaustive-deps
  // Switching the trace store changes what is read; spans themselves are
  // read again with the time picker.
  useLive(["api:/observe/storage"], () =>
    Promise.all([readServices(), readGraph()]),
  );
  const find = (s = search) => {
    setBusy(true);
    runQuery({
      from: range.from,
      to: range.to,
      queries: [
        { refId: "A", datasource: { uid: UID.traces }, ...s, limit: 50 },
      ],
    })
      .then(setFound)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  const openTrace = (id: string) => {
    setTrace({ id, frames: [], error: "" });
    api<Frame[]>(`/observe/traces/${encodeURIComponent(id)}`)
      .then((f) => setTrace({ id, frames: f, error: "" }))
      .catch((e) => setTrace({ id, frames: [], error: message(e) }));
  };
  const frames = framesOf(graph);
  const rows = red(frames, services);
  const { from, to } = absolute(range);
  const seconds = Math.max(1, (to - from) / 1000);
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Traces" }]}
        title="Traces"
        actions={<TimePicker value={range} onChange={setRange} />}
      />
      <ErrorBox error={error} />
      <Panel title="Services" meta={`${rows.length} seen`} flush>
        {!graph && (
          <LoadingPlaceholder label="Reading spans…" className="ox-pad" />
        )}
        {graph && rows.length === 0 && (
          <p className="muted ox-pad">
            No spans in this time range.{" "}
            <HelpTip as="span" doc="observe">
              Send OpenTelemetry traces to /otlp/v1/traces (see Ingestion).
            </HelpTip>
          </p>
        )}
        {rows.length > 0 && (
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Services: rate, errors and duration"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">Service</th>
                  <th scope="col" className="num">
                    Requests Per Second
                  </th>
                  <th scope="col">Errors</th>
                  <th scope="col" className="num">
                    P95 Duration
                  </th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => {
                  const rate = r.requests ? r.errors / r.requests : 0;
                  return (
                    <tr key={r.service}>
                      <th scope="row">{r.service}</th>
                      <td className="num">
                        {r.requests
                          ? (r.requests / seconds).toFixed(2)
                          : "None called"}
                      </td>
                      <td>
                        {!r.requests ? (
                          <Status tone="unknown">Unknown</Status>
                        ) : r.errors ? (
                          <Status tone={rate > 0.05 ? "bad" : "warn"}>
                            {r.errors} ({percent(rate, 1)})
                          </Status>
                        ) : (
                          <Status tone="good">None</Status>
                        )}
                      </td>
                      <td className="num">
                        {r.p95 === null ? "Unknown" : durationText(r.p95)}
                      </td>
                      <td>
                        <button
                          type="button"
                          className="text-button"
                          onClick={() => {
                            const s = { ...search, serviceName: r.service };
                            setSearch(s);
                            find(s);
                          }}
                        >
                          Find Traces
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel
        title="Service Graph"
        meta={
          <HelpTip as="span" doc="observe">
            Calls between services; the data table lists every edge
          </HelpTip>
        }
      >
        <Viz
          type="nodeGraph"
          title="Service Graph"
          frames={frames}
          range={range}
          height={420}
          loading={!graph}
        />
      </Panel>
      <Panel
        title="Trace Search"
        action={
          <button
            type="button"
            onClick={() =>
              openExplore({
                ds: UID.traces,
                queries: [
                  {
                    refId: "A",
                    datasource: { uid: UID.traces },
                    ...search,
                    limit: 50,
                  },
                ],
                range,
              })
            }
          >
            <Telescope size={16} aria-hidden="true" /> Open in Explore
          </button>
        }
      >
        <form
          className="ox-options"
          onSubmit={(e) => {
            e.preventDefault();
            find(search);
          }}
        >
          <label>
            Service
            <select
              value={search.serviceName}
              onChange={(e) =>
                setSearch({ ...search, serviceName: e.target.value })
              }
            >
              <option value="">Any service</option>
              {services.map((s) => (
                <option key={s}>{s}</option>
              ))}
            </select>
          </label>
          <label>
            Span name
            <input
              value={search.spanName}
              onChange={(e) =>
                setSearch({ ...search, spanName: e.target.value })
              }
            />
          </label>
          <label>
            Longer than
            <input
              value={search.minDuration}
              placeholder="250ms"
              onChange={(e) =>
                setSearch({ ...search, minDuration: e.target.value })
              }
            />
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={search.errorsOnly}
              onChange={(e) =>
                setSearch({ ...search, errorsOnly: e.target.checked })
              }
            />
            Errors only
          </label>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Searching…" : "Search Traces"}
          </button>
        </form>
        {found &&
          framesOf(found).map((f, i) => (
            <TraceSearch key={i} frame={f} onOpen={openTrace} />
          ))}
        {found && !framesOf(found).length && (
          <p className="muted">No traces match.</p>
        )}
        {trace && (
          <section className="ox-trace" aria-label={`Trace ${trace.id}`}>
            <header className="ox-row-head">
              <h3>Trace {trace.id}</h3>
              <button type="button" onClick={() => setTrace(null)}>
                Close Trace
              </button>
            </header>
            <ErrorBox error={trace.error} />
            {!trace.error && !trace.frames.length && (
              <LoadingPlaceholder label="Loading the trace…" kind="detail" />
            )}
            {trace.frames.length > 0 && (
              <Viz
                type="traces"
                title={`Trace ${trace.id}`}
                frames={trace.frames}
                range={range}
                height={520}
                fill
              />
            )}
          </section>
        )}
      </Panel>
    </div>
  );
}
