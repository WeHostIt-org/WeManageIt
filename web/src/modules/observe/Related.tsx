// Related: from a log line, series or span whose labels name a Server,
// Stack, container or service, offer that object's page, logs, metrics,
// traces, profiles and recent deploys, over the same time range.
import { useEffect, useMemo, useState } from "react";
import { api, message, type Environment, type Stack } from "../../lib/api";
import { detailHash } from "../../lib/workspaces";
import { Modal } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import {
  exploreFor,
  exploreService,
  loadChanges,
  loadDeploys,
  refFromLabels,
  refKey,
  serviceFromLabels,
  serviceLabels,
  type ObjectRef,
  type ServiceRef,
} from "./inventory";
import type { Annotation } from "./panels/types";
import { describeRange, type Frame, type Range } from "./pages/api";
import { useProfilesStatus } from "./profiles/api";
import { objectFilters, profilesHash } from "./profiles/state";
import { currentEdition, detailServed, serves } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";

// useDeploys reads deploy annotations for the objects, again whenever the
// range or tick changes.
export function useDeploys(refs: ObjectRef[], range: Range, tick = 0) {
  const [annotations, setAnnotations] = useState<Annotation[]>([]);
  const [error, setError] = useState("");
  const key = JSON.stringify([refs.map(refKey), range.from, range.to, tick]);
  useEffect(() => {
    if (!refs.length) {
      setAnnotations([]);
      return;
    }
    const ctl = new AbortController();
    loadDeploys(refs, range, ctl.signal)
      .then((a) => (setAnnotations(a), setError("")))
      .catch((e) => (e as Error).name !== "AbortError" && setError(message(e)));
    return () => ctl.abort();
    // key stands for the inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  return { annotations, error };
}

const allChangesKey = "wmi-mark-all-changes";

// useChangeMarkers adds what else changed to the deploys on charts, when
// the person asked for it; the browser remembers the choice.
export function useChangeMarkers(
  refs: ObjectRef[],
  range: Range,
  deploys: Annotation[],
  tick = 0,
) {
  const served = serves(currentEdition(), "changes");
  const [on, setOn] = useState(() => {
    try {
      return localStorage.getItem(allChangesKey) === "1";
    } catch {
      return false;
    }
  });
  const [changes, setChanges] = useState<Annotation[]>([]);
  const [error, setError] = useState("");
  const wanted = served && on && refs.length > 0;
  const key = JSON.stringify([
    wanted,
    refs.map(refKey),
    range.from,
    range.to,
    tick,
  ]);
  useEffect(() => {
    if (!wanted) {
      setChanges([]);
      setError("");
      return;
    }
    const ctl = new AbortController();
    loadChanges(refs, range, ctl.signal)
      .then((a) => (setChanges(a), setError("")))
      .catch((e) => (e as Error).name !== "AbortError" && setError(message(e)));
    return () => ctl.abort();
    // key stands for the inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  const annotations = useMemo(
    () => (changes.length ? [...deploys, ...changes] : deploys),
    [deploys, changes],
  );
  const toggle = served && (
    <ChangeMarkersToggle
      on={on}
      error={error}
      onChange={(next) => {
        setOn(next);
        try {
          localStorage.setItem(allChangesKey, next ? "1" : "0");
        } catch {
          // The choice lasts as long as the page.
        }
      }}
    />
  );
  return { annotations, toggle };
}

export function ChangeMarkersToggle({
  on,
  error,
  onChange,
}: {
  on: boolean;
  error: string;
  onChange: (on: boolean) => void;
}) {
  return (
    <>
      <label className="check">
        <input
          type="checkbox"
          checked={on}
          onChange={(e) => onChange(e.target.checked)}
        />
        Mark All Changes
      </label>
      {error && (
        <span className="small" role="alert">
          Changes could not be read: {error}
        </span>
      )}
    </>
  );
}

// refsOf lists the distinct objects series labels name.
export function refsOf(labelSets: (Record<string, unknown> | undefined)[]) {
  const out = new Map<string, ObjectRef>();
  for (const l of labelSets) {
    const r = refFromLabels(l);
    if (r) out.set(refKey(r), r);
  }
  return [...out.values()];
}

// labelSetsIn lists the labels query results carry: series labels, log
// line labels and span resources.
function labelSetsIn(frames: Frame[]) {
  const sets: (Record<string, unknown> | undefined)[] = [];
  for (const f of frames) {
    for (const x of f.fields) {
      if (x.labels) sets.push(x.labels);
      if (x.name === "labels")
        for (const v of x.values.slice(0, 1000))
          if (v && typeof v === "object")
            sets.push(v as Record<string, unknown>);
      if (x.name === "serviceTags")
        for (const v of x.values.slice(0, 1000))
          if (Array.isArray(v))
            sets.push(
              Object.fromEntries(
                v.map((kv: { key: string; value: unknown }) => [
                  kv.key,
                  kv.value,
                ]),
              ),
            );
    }
  }
  return sets;
}

// objectsIn lists the objects query results name.
export const objectsIn = (frames: Frame[]) => refsOf(labelSetsIn(frames));

// servicesIn lists the services query results name.
export function servicesIn(frames: Frame[]) {
  const out = new Map<string, ServiceRef>();
  for (const l of labelSetsIn(frames)) {
    const s = serviceFromLabels(l);
    if (s) out.set(JSON.stringify([s.service, s.environment]), s);
  }
  return [...out.values()];
}

// labelsOf is the label set that names a ref.
export const labelsOf = (r: ObjectRef): Record<string, string> => ({
  wmi_environment: r.environment,
  ...(r.stack ? { compose_project: r.stack } : {}),
  ...(r.container ? { container: r.container } : {}),
});

// RelatedStrip offers Related for each object and service the results name.
export function RelatedStrip({
  objects,
  services = [],
  onOpen,
}: {
  objects: ObjectRef[];
  services?: ServiceRef[];
  onOpen: (labels: Record<string, string>) => void;
}) {
  const n = useNames();
  const shown = objects.slice(0, 8);
  const shownServices = services.slice(0, 8);
  const hidden =
    objects.length - shown.length + services.length - shownServices.length;
  const server = (id: string) =>
    n.environments.find((e) => e.id === id)?.name ?? "Server";
  return (
    <div className="ox-related-strip" role="group" aria-label="Related objects">
      <span className="muted ox-small">Related</span>
      {shown.map((r) => (
        <button
          key={refKey(r)}
          type="button"
          onClick={() => onOpen(labelsOf(r))}
        >
          {[server(r.environment), r.stack, r.container]
            .filter(Boolean)
            .join(" · ")}
        </button>
      ))}
      {shownServices.map((s) => (
        <button
          key={"service " + s.service + (s.environment ?? "")}
          type="button"
          onClick={() => onOpen(serviceLabels(s))}
        >
          {[s.environment && server(s.environment), s.service]
            .filter(Boolean)
            .join(" · ")}
        </button>
      ))}
      {hidden > 0 && <span className="muted ox-small">and {hidden} more</span>}
    </div>
  );
}

type Names = { environments: Environment[]; stacks: Stack[] };

let names: Promise<Names> | null = null;
// loadNames reads Server and Stack names once per page load; Stacks are
// only listed to administrators, so their absence is not an error.
function loadNames() {
  names ??= Promise.all([
    api<Environment[]>("/environments").catch(() => []),
    // Stacks only where the edition runs them.
    serves(currentEdition(), "stacks")
      ? api<Stack[]>("/stacks").catch(() => [])
      : Promise.resolve([] as Stack[]),
  ]).then(([environments, stacks]) => ({ environments, stacks }));
  return names;
}

export function useNames() {
  const [n, setN] = useState<Names>({ environments: [], stacks: [] });
  useEffect(() => {
    let live = true;
    void loadNames().then((x) => live && setN(x));
    return () => {
      live = false;
    };
  }, []);
  return n;
}

// RelatedLinks lists the Server, Stack and container a ref names, each with
// its page and its signals in Explore.
export function RelatedLinks({
  ref_,
  range,
  onFollow,
}: {
  ref_: ObjectRef;
  range: Range;
  onFollow?: () => void;
}) {
  const n = useNames();
  // Profiles are offered only while a profile store is in use.
  const profiles = useProfilesStatus().status?.store.installed ?? false;
  const env = n.environments.find((e) => e.id === ref_.environment);
  const stack = ref_.stack
    ? n.stacks.find(
        (s) => s.environmentId === ref_.environment && s.name === ref_.stack,
      )
    : undefined;
  const rows: { kind: string; name: string; ref: ObjectRef; page?: string }[] =
    [
      {
        kind: "Server",
        name: env?.name ?? ref_.environment,
        ref: { environment: ref_.environment },
        page: env
          ? detailHash({ kind: "server", environment: env.id, tab: "observe" })
          : undefined,
      },
    ];
  if (ref_.stack)
    rows.push({
      kind: stack ? "Stack" : "Compose project",
      name: ref_.stack,
      ref: { environment: ref_.environment, stack: ref_.stack },
      page:
        stack && detailServed(currentEdition(), "stack")
          ? detailHash({ kind: "stack", stack: stack.id, tab: "observe" })
          : undefined,
    });
  if (ref_.container)
    rows.push({
      kind: "Container",
      name: ref_.container,
      ref: { environment: ref_.environment, container: ref_.container },
      // A container's page only where the edition runs containers.
      page: detailServed(currentEdition(), "container")
        ? detailHash({
            kind: "container",
            environment: ref_.environment,
            container: ref_.container,
            tab: "observe",
          })
        : undefined,
    });
  return (
    <ul className="ox-related">
      {rows.map((r) => (
        <li key={r.kind}>
          <span>
            <span className="muted">{r.kind}</span> <strong>{r.name}</strong>
          </span>
          <span className="button-row">
            {r.page && (
              <a
                className="button ox-explore-link"
                href={r.page}
                onClick={onFollow}
              >
                Open {r.kind === "Compose project" ? "Stack" : r.kind}
              </a>
            )}
            <a
              className="button ox-explore-link"
              href={exploreFor(r.ref, "logs", range)}
              onClick={onFollow}
            >
              Logs
            </a>
            <a
              className="button ox-explore-link"
              href={exploreFor(r.ref, "metrics", range)}
              onClick={onFollow}
            >
              Metrics
            </a>
            <a
              className="button ox-explore-link"
              href={exploreFor(r.ref, "traces", range)}
              onClick={onFollow}
            >
              Traces
            </a>
            {profiles && (
              <a
                className="button ox-explore-link"
                href={profilesHash({ filters: objectFilters(r.ref), range })}
                onClick={onFollow}
              >
                Profiles
              </a>
            )}
          </span>
        </li>
      ))}
    </ul>
  );
}

// ServiceLinks opens a service's signals in Explore.
export function ServiceLinks({
  service,
  range,
  onFollow,
}: {
  service: ServiceRef;
  range: Range;
  onFollow?: () => void;
}) {
  return (
    <ul className="ox-related">
      <li>
        <span>
          <span className="muted">Service</span>{" "}
          <strong>{service.service}</strong>
        </span>
        <span className="button-row">
          {(
            [
              ["logs", "Logs"],
              ["metrics", "Metrics"],
              ["traces", "Traces"],
            ] as const
          ).map(([signal, label]) => (
            <a
              key={signal}
              className="button ox-explore-link"
              href={exploreService(service, signal, range)}
              onClick={onFollow}
            >
              {label}
            </a>
          ))}
        </span>
      </li>
    </ul>
  );
}

// DeployList lists recent deploys, newest first.
export function DeployList({
  items,
  error,
  max = 5,
}: {
  items: Annotation[];
  error?: string;
  max?: number;
}) {
  if (error)
    return (
      <p className="muted" role="alert">
        Deploys could not be read: {error}
      </p>
    );
  if (!items.length)
    return (
      <p className="muted">No deploys or executions in this time range.</p>
    );
  return (
    <ol className="ox-deploys">
      {items.slice(0, max).map((a) => (
        <li key={String(a.id)}>
          <span>{a.title}</span>
          {a.text && (
            <Status
              tone={
                /failed|error/i.test(a.text)
                  ? "bad"
                  : /succeeded|completed|done/i.test(a.text)
                    ? "good"
                    : "neutral"
              }
            >
              {a.text.replace(/^State: /, "")}
            </Status>
          )}
          <small>
            <Ago at={a.time} />
          </small>
        </li>
      ))}
    </ol>
  );
}

// RelatedDialog shows what a line's labels or a span's resource name.
export function RelatedDialog({
  labels,
  range,
  onClose,
}: {
  labels: Record<string, string>;
  range: Range;
  onClose: () => void;
}) {
  const ref_ = useMemo(() => refFromLabels(labels), [labels]);
  const service = useMemo(() => serviceFromLabels(labels), [labels]);
  const week = useMemo(() => ({ from: "now-7d", to: "now" }), []);
  const deploys = useDeploys(ref_ ? [ref_] : [], week);
  return (
    <Modal title="Related" onClose={onClose} medium>
      {!ref_ && !service && (
        <p>
          These labels do not name a Server or a service, so there is nothing to
          relate them to.
        </p>
      )}
      {(ref_ || service) && (
        <p className="help-text">
          Links open for {describeRange(range)}. Back returns to this query.
        </p>
      )}
      {ref_ && (
        <>
          <HelpTip doc="observe" className="muted">
            {currentEdition().product} labels this data with the object it came
            from.
          </HelpTip>
          <RelatedLinks ref_={ref_} range={range} onFollow={onClose} />
        </>
      )}
      {service && (
        <ServiceLinks service={service} range={range} onFollow={onClose} />
      )}
      {ref_ && (
        <>
          <h3>Recent Deploys</h3>
          <DeployList items={deploys.annotations} error={deploys.error} />
        </>
      )}
    </Modal>
  );
}
