// Inventory ↔ Observe: the queries that show one Server, Stack or container
// in Observe, and the way back from a series, log line or span to the
// object its labels name. WeManageIt sets the labels itself (agents send
// wmi_environment; container logs carry container and compose_project;
// container metrics are cAdvisor-style), so none of this needs setup.
import {
  UID,
  exploreHash,
  fieldOf,
  framesOf,
  runQuery,
  type Frame,
  type Range,
  type Target,
} from "./pages/api";
import type { Annotation } from "./panels/types";

// ObjectRef names a Server, optionally narrowed to a Stack (its Compose
// project) or a container.
export type ObjectRef = {
  environment: string;
  stack?: string;
  container?: string;
};

export type Signal = "metrics" | "logs" | "traces";

const q = (s: string) => JSON.stringify(s);

// The label keys that name each part of an object, by signal. Container
// metrics use cAdvisor's names; logs and spans use WeManageIt's and
// OpenTelemetry's.
const metricKeys = (r: ObjectRef) =>
  [
    `wmi_environment=${q(r.environment)}`,
    r.stack && `container_label_com_docker_compose_project=${q(r.stack)}`,
    r.container && `name=${q(r.container)}`,
  ].filter(Boolean);

export function logSelector(r: ObjectRef) {
  return (
    "{" +
    [
      `wmi_environment=${q(r.environment)}`,
      r.stack && `compose_project=${q(r.stack)}`,
      r.container && `container=${q(r.container)}`,
    ]
      .filter(Boolean)
      .join(", ") +
    "}"
  );
}

export function traceQL(r: ObjectRef) {
  return (
    "{ " +
    [
      `resource.wmi_environment = ${q(r.environment)}`,
      r.stack && `resource.service.namespace = ${q(r.stack)}`,
      r.container && `resource.container.name = ${q(r.container)}`,
    ]
      .filter(Boolean)
      .join(" && ") +
    " }"
  );
}

// metricQueries are CPU and memory: the host's for a Server, its
// containers' for a Stack or container.
export function metricQueries(r: ObjectRef): { cpu: Target; memory: Target } {
  const ds = { uid: UID.metrics };
  if (!r.stack && !r.container) {
    const env = `wmi_environment=${q(r.environment)}`;
    return {
      cpu: {
        refId: "A",
        datasource: ds,
        expr: `100 * (1 - avg(rate(node_cpu_seconds_total{mode="idle", ${env}}[5m])))`,
        legendFormat: "CPU",
      },
      memory: {
        refId: "B",
        datasource: ds,
        expr: `100 * (1 - sum(node_memory_MemAvailable_bytes{${env}}) / sum(node_memory_MemTotal_bytes{${env}}))`,
        legendFormat: "Memory",
      },
    };
  }
  const sel = metricKeys(r).join(", ");
  return {
    cpu: {
      refId: "A",
      datasource: ds,
      expr: `sum by (name) (rate(container_cpu_usage_seconds_total{${sel}}[5m]))`,
      legendFormat: "{{name}}",
    },
    memory: {
      refId: "B",
      datasource: ds,
      expr: `sum by (name) (container_memory_working_set_bytes{${sel}})`,
      legendFormat: "{{name}}",
    },
  };
}

export const logQuery = (r: ObjectRef): Target => ({
  refId: "A",
  datasource: { uid: UID.logs },
  expr: logSelector(r),
});

export const traceQuery = (r: ObjectRef): Target => ({
  refId: "A",
  datasource: { uid: UID.traces },
  query: traceQL(r),
  limit: 20,
});

// deployQuery reads the object's deploys and executions from the events
// source, for annotations.
export const deployQuery = (r: ObjectRef): Target => ({
  refId: "Deploys",
  datasource: { uid: UID.annotations },
  type: "deploys",
  environment: r.environment,
  ...(r.stack ? { stack: r.stack } : {}),
  ...(r.container ? { container: r.container } : {}),
});

// deployAnnotations reads an events frame (time, timeEnd, title, text,
// tags) as annotations.
export function deployAnnotations(frames: Frame[]): Annotation[] {
  const out: Annotation[] = [];
  for (const f of frames) {
    const time = fieldOf(f, "time")?.values ?? [];
    const end = fieldOf(f, "timeEnd")?.values ?? [];
    const title = fieldOf(f, "title")?.values ?? [];
    const text = fieldOf(f, "text")?.values ?? [];
    time.forEach((t, i) => {
      if (typeof t !== "number") return;
      out.push({
        id: `deploy-${t}-${i}`,
        time: t,
        timeEnd: typeof end[i] === "number" ? (end[i] as number) : undefined,
        title: String(title[i] ?? "Deploy"),
        text: text[i] ? `State: ${String(text[i])}` : "",
        tags: ["deploy"],
        color: "purple",
        source: "Deploys",
      });
    });
  }
  return out.sort((a, b) => b.time - a.time);
}

// changeAnnotations reads the change timeline's events (docs/CHANGE-
// TIMELINE.md) as annotations. Deploys are marked on their own already.
export function changeAnnotations(frames: Frame[]): Annotation[] {
  const out: Annotation[] = [];
  for (const f of frames) {
    const col = (name: string) => fieldOf(f, name)?.values ?? [];
    const [time, end, title, text, tags] = [
      col("time"),
      col("timeEnd"),
      col("title"),
      col("text"),
      col("tags"),
    ];
    time.forEach((t, i) => {
      const area = String(tags[i] ?? "")
        .split(",")
        .pop();
      if (typeof t !== "number" || area === "deployments") return;
      out.push({
        id: `change-${t}-${i}`,
        time: t,
        timeEnd: typeof end[i] === "number" ? (end[i] as number) : undefined,
        title: String(title[i] ?? "Change"),
        text: text[i] ? `State: ${String(text[i])}` : "",
        tags: ["change", area ?? ""].filter(Boolean),
        color: "blue",
        source: "Changes",
      });
    });
  }
  return out.sort((a, b) => b.time - a.time);
}

// loadChanges reads what else changed on one or more objects, as the
// person: Core leaves out what they may not read.
export async function loadChanges(
  refs: ObjectRef[],
  range: Range,
  signal?: AbortSignal,
): Promise<Annotation[]> {
  if (!refs.length) return [];
  const r = await runQuery(
    {
      from: range.from,
      to: range.to,
      queries: refs.map((x, i) => ({
        ...deployQuery(x),
        type: "changes",
        refId: "Changes" + i,
      })),
    },
    signal,
  );
  const seen = new Set<string>();
  return changeAnnotations(framesOf(r)).filter((a) => {
    const k = `${a.time}|${a.title}`;
    if (seen.has(k)) return false;
    seen.add(k);
    return true;
  });
}

// loadDeploys reads the deploys and executions of one or more objects.
export async function loadDeploys(
  refs: ObjectRef[],
  range: Range,
  signal?: AbortSignal,
): Promise<Annotation[]> {
  if (!refs.length) return [];
  const r = await runQuery(
    {
      from: range.from,
      to: range.to,
      queries: refs.map((x, i) => ({
        ...deployQuery(x),
        refId: "Deploys" + i,
      })),
    },
    signal,
  );
  const seen = new Set<string>();
  return deployAnnotations(framesOf(r)).filter((a) => {
    const k = `${a.time}|${a.title}`;
    if (seen.has(k)) return false;
    seen.add(k);
    return true;
  });
}

// exploreFor is the Explore link for one signal of an object.
export function exploreFor(
  r: ObjectRef,
  signal: Signal,
  range: Range = { from: "now-1h", to: "now" },
) {
  if (signal === "metrics") {
    const m = metricQueries(r);
    return exploreHash({ ds: UID.metrics, queries: [m.cpu, m.memory], range });
  }
  if (signal === "logs")
    return exploreHash({ ds: UID.logs, queries: [logQuery(r)], range });
  return exploreHash({ ds: UID.traces, queries: [traceQuery(r)], range });
}

// refFromLabels reads the object a series, log line or span belongs to.
// It needs the Server; the Stack and container are optional.
export function refFromLabels(
  labels: Record<string, unknown> | undefined | null,
): ObjectRef | null {
  if (!labels) return null;
  const s = (k: string) => {
    const v = labels[k];
    return typeof v === "string" && v ? v : undefined;
  };
  const environment = s("wmi_environment");
  if (!environment) return null;
  const stack =
    s("compose_project") ??
    s("container_label_com_docker_compose_project") ??
    s("wmi_stack") ??
    s("service.namespace") ??
    s("service_namespace");
  // cAdvisor's "name" is the container only on container series.
  const container =
    s("container") ??
    s("container.name") ??
    (s("container_label_com_docker_compose_project") !== undefined || s("image")
      ? s("name")
      : undefined);
  return {
    environment,
    ...(stack ? { stack } : {}),
    ...(container ? { container } : {}),
  };
}

// ServiceRef names a service as OpenTelemetry does, on one Server when the
// labels say which.
export type ServiceRef = { service: string; environment?: string };

// serviceFromLabels reads the service a series, log line or span belongs
// to. Metrics sent over OpenTelemetry name it in job, as namespace/service;
// on the series of a Server or container, job names only the exporter.
export function serviceFromLabels(
  labels: Record<string, unknown> | undefined | null,
): ServiceRef | null {
  if (!labels) return null;
  const s = (k: string) => {
    const v = labels[k];
    return typeof v === "string" && v ? v : undefined;
  };
  const environment = s("wmi_environment");
  const service =
    s("service_name") ??
    s("service.name") ??
    (environment ? undefined : s("job")?.split("/").pop());
  if (!service) return null;
  return { service, ...(environment ? { environment } : {}) };
}

export const serviceLabels = (r: ServiceRef): Record<string, string> => ({
  service_name: r.service,
  ...(r.environment ? { wmi_environment: r.environment } : {}),
});

const regexText = (s: string) => s.replace(/[\\^$.*+?()[\]{}|]/g, "\\$&");

// serviceQuery is one signal of a service.
export function serviceQuery(r: ServiceRef, signal: Signal): Target {
  const env = r.environment && `wmi_environment=${q(r.environment)}`;
  if (signal === "metrics")
    return {
      refId: "A",
      datasource: { uid: UID.metrics },
      expr: `limitk(20, {${[`job=~${q(`(.+/)?${regexText(r.service)}`)}`, env].filter(Boolean).join(", ")}})`,
    };
  if (signal === "logs")
    return {
      refId: "A",
      datasource: { uid: UID.logs },
      expr: `{${[`service_name=${q(r.service)}`, env].filter(Boolean).join(", ")}}`,
    };
  return {
    refId: "A",
    datasource: { uid: UID.traces },
    query: `{ ${[
      `resource.service.name = ${q(r.service)}`,
      r.environment && `resource.wmi_environment = ${q(r.environment)}`,
    ]
      .filter(Boolean)
      .join(" && ")} }`,
    limit: 20,
  };
}

// exploreService is the Explore link for one signal of a service.
export function exploreService(r: ServiceRef, signal: Signal, range: Range) {
  return exploreHash({
    ds: UID[signal],
    queries: [serviceQuery(r, signal)],
    range,
  });
}

// canRelate is whether labels lead to a Server or a service.
export const canRelate = (labels: Record<string, unknown> | undefined) =>
  !!refFromLabels(labels) || !!serviceFromLabels(labels);

export const refKey = (r: ObjectRef) =>
  [r.environment, r.stack ?? "", r.container ?? ""].join("\u0000");
