import { LoadingPlaceholder } from "../../components/Skeleton";
// The Observe tab of a Server, Stack or container: its metrics with its
// deploys marked, its recent logs and traces, each with Open in Explore,
// and its top functions by CPU while a profile store is in use.
// The queries come from the object itself (see inventory.ts), so nothing
// needs setting up.
import { useEffect, useMemo, useState } from "react";
import { Compass } from "lucide-react";
import { message } from "../../lib/api";
import { Panel } from "../../components/workspace";
import {
  UID,
  errorsOf,
  exploreHash,
  framesOf,
  rowsOf,
  runQuery,
  type QueryResponse,
  type Range,
  type Target,
} from "./pages/api";
import { TimePicker, Viz } from "./pages/common";
import { TraceSearch } from "./pages/Explore";
import {
  exploreFor,
  logQuery,
  metricQueries,
  refKey,
  traceQuery,
  type ObjectRef,
  type Signal,
} from "./inventory";
import {
  DeployList,
  RelatedDialog,
  useChangeMarkers,
  useDeploys,
} from "./Related";
import ProfilesCard from "./profiles/ProfilesCard";
import { currentEdition, serves } from "../../lib/edition";
import { poll } from "../../lib/poll";
import { HelpTip } from "../../components/HelpTip";

// useSignal runs one object's queries, again on every tick.
function useSignal(queries: Target[], range: Range, tick: number) {
  const [res, setRes] = useState<QueryResponse | null>(null);
  const [error, setError] = useState("");
  const key = JSON.stringify([queries, range, tick]);
  useEffect(() => {
    const ctl = new AbortController();
    runQuery({ from: range.from, to: range.to, queries }, ctl.signal)
      .then((r) => {
        setRes(r);
        const errs = errorsOf(r);
        setError(errs.length ? errs.join("; ") : "");
      })
      .catch((e) => (e as Error).name !== "AbortError" && setError(message(e)));
    return () => ctl.abort();
    // key stands for the inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  return { frames: framesOf(res), loaded: res !== null, error };
}

function OpenInExplore({
  ref_,
  signal,
  range,
  what,
}: {
  ref_: ObjectRef;
  signal: Signal;
  range: Range;
  what: string;
}) {
  return (
    <a
      className="button ox-explore-link"
      href={exploreFor(ref_, signal, range)}
      aria-label={`Open ${what} in Explore`}
    >
      <Compass size={15} aria-hidden="true" /> Open in Explore
    </a>
  );
}

export default function ObjectTelemetry({
  object,
  deploys: deployRef,
  name,
  kind,
  refreshSeconds = 30,
}: {
  // What the signals are scoped to.
  object: ObjectRef;
  // Whose deploys mark the charts (a container's include its Stack's).
  deploys?: ObjectRef;
  name: string;
  kind: "Server" | "Stack" | "Container";
  refreshSeconds?: number;
}) {
  const [range, setRange] = useState<Range>({ from: "now-1h", to: "now" });
  const [tick, setTick] = useState(0);
  const [related, setRelated] = useState<Record<string, string> | null>(null);
  useEffect(() => {
    return poll(
      () => setTick((t) => t + 1),
      Math.max(10, refreshSeconds) * 1000,
    );
  }, [refreshSeconds]);
  const m = useMemo(() => metricQueries(object), [refKey(object)]);
  const logs = useMemo(
    () => [{ ...logQuery(object), maxLines: 100 }],
    [refKey(object)],
  );
  const traces = useMemo(() => [traceQuery(object)], [refKey(object)]);
  const cpu = useSignal([m.cpu], range, tick);
  const memory = useSignal([m.memory], range, tick);
  const lines = useSignal(logs, range, tick);
  const found = useSignal(traces, range, tick);
  const deploys = useDeploys([deployRef ?? object], range, tick);
  const marks = useChangeMarkers(
    [deployRef ?? object],
    range,
    deploys.annotations,
    tick,
  );
  const host = kind === "Server";
  const chart = (
    title: string,
    s: ReturnType<typeof useSignal>,
    unit: string,
  ) => (
    <Viz
      type="timeseries"
      title={title}
      frames={s.frames}
      range={range}
      height={240}
      loading={!s.loaded}
      error={s.error || undefined}
      annotations={marks.annotations}
      onRange={setRange}
      fieldConfig={{
        defaults: { unit, ...(host ? { min: 0, max: 100 } : {}) },
        overrides: [],
      }}
    />
  );
  return (
    <div className="ox-object" aria-label={`${name} in Observe`}>
      <div className="button-row ox-object-bar">
        <TimePicker
          value={range}
          onChange={setRange}
          onRefresh={() => setTick((t) => t + 1)}
        />
        {marks.toggle}
        <HelpTip as="span" doc="observe" className="muted ox-small">
          Scoped to this {kind}; deploys and executions are marked on the
          charts.
        </HelpTip>
      </div>
      <Panel
        title="Metrics"
        meta={host ? "Host CPU and memory" : `CPU and memory by container`}
        action={
          <OpenInExplore
            ref_={object}
            signal="metrics"
            range={range}
            what={`${name} metrics`}
          />
        }
      >
        {[cpu, memory].every(
          (s) => s.loaded && !s.error && !s.frames.some((f) => rowsOf(f) > 0),
        ) ? (
          <p className="muted">
            No {host ? "host" : "container"} metrics in this time range.{" "}
            <HelpTip as="span" doc="observe">
              Agent-managed Servers send them while telemetry collection is on
              for the Server.
            </HelpTip>
          </p>
        ) : (
          <div className="ox-object-charts">
            {chart(
              host ? "CPU Use" : "CPU (cores)",
              cpu,
              host ? "percent" : "short",
            )}
            {chart(
              host ? "Memory Use" : "Memory Working Set",
              memory,
              host ? "percent" : "bytes",
            )}
          </div>
        )}
      </Panel>
      <div className="workspace-columns">
        <Panel
          title="Logs"
          meta="Stored lines, newest first"
          action={
            <OpenInExplore
              ref_={object}
              signal="logs"
              range={range}
              what={`${name} logs`}
            />
          }
        >
          {lines.loaded &&
          !lines.frames.some((f) => rowsOf(f) > 0) &&
          !lines.error ? (
            <p className="muted">No stored log lines in this time range.</p>
          ) : (
            <Viz
              type="logs"
              title={`${name} Logs`}
              frames={lines.frames}
              range={range}
              height={320}
              loading={!lines.loaded}
              error={lines.error || undefined}
              options={{
                showTime: true,
                wrapLogMessage: true,
                sortOrder: "Descending",
              }}
              onRelated={setRelated}
            />
          )}
        </Panel>
        <Panel title="Recent Deploys">
          <DeployList
            items={deploys.annotations}
            error={deploys.error}
            max={8}
          />
        </Panel>
      </div>
      <Panel
        title="Traces"
        action={
          <OpenInExplore
            ref_={object}
            signal="traces"
            range={range}
            what={`${name} traces`}
          />
        }
      >
        {found.error ? (
          <p className="muted" role="alert">
            {found.error}
          </p>
        ) : !found.loaded ? (
          <LoadingPlaceholder label="Loading traces…" />
        ) : found.frames.some((f) =>
            f.fields.some((x) => x.name === "traceID" && x.values.length),
          ) ? (
          found.frames.map((f, i) => (
            <TraceSearch
              key={i}
              frame={f}
              onOpen={(id) => (location.hash = exploreTrace(id, range))}
            />
          ))
        ) : (
          <p className="muted">
            No traces in this time range.{" "}
            <HelpTip as="span" doc="observe">
              {kind === "Server"
                ? "Spans sent through this Server's agent are matched to it."
                : kind === "Stack"
                  ? "Spans are matched to a Stack by the OpenTelemetry resource attribute service.namespace set to the Stack's name."
                  : "Spans are matched to a container by the OpenTelemetry resource attribute container.name."}
            </HelpTip>
          </p>
        )}
      </Panel>
      {/* Profiles need the Pyroscope add-on, which a standalone app such as
          WeObserveIt leaves out. */}
      {serves(currentEdition(), "addons") && (
        <ProfilesCard
          object={object}
          kind={kind}
          name={name}
          range={range}
          tick={tick}
        />
      )}
      {related && (
        <RelatedDialog
          labels={related}
          range={range}
          onClose={() => setRelated(null)}
        />
      )}
    </div>
  );
}

const exploreTrace = (id: string, range: Range) =>
  exploreHash({
    ds: UID.traces,
    queries: [{ refId: "A", datasource: { uid: UID.traces }, query: id }],
    range,
  });
