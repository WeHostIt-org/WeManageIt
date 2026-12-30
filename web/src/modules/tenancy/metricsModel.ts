// The queries of the tenant's Metrics page and how their answers are named.
// GET /api/tenant/metrics adds the filter to the tenant's own containers, so
// a query here can never reach anything else.
import type { Series } from "../../components/LineChart";

export type TenantSeries = {
  labels: Record<string, string>;
  /** Milliseconds and value. */
  points: [number, number][];
};

export type MetricChart = {
  id: string;
  title: string;
  detail: string;
  unit: string;
  query: string;
};

const by = "sum by (wmi_environment, name)";
const rate = (metric: string) => `${by} (rate(${metric}[5m]))`;
/** Only the busiest are drawn: more lines than this cannot be told apart. */
export const drawn = 5;

export const metricCharts: MetricChart[] = [
  {
    id: "cpu",
    title: "CPU",
    detail: "Percent of one CPU core",
    unit: "%",
    query: `100 * ${rate("container_cpu_usage_seconds_total")}`,
  },
  {
    id: "memory",
    title: "Memory",
    detail: "In use, in MiB",
    unit: "MiB",
    query: `${by} (container_memory_working_set_bytes) / 1048576`,
  },
  {
    id: "received",
    title: "Network Received",
    detail: "KiB a second",
    unit: "KiB/s",
    query: `${rate("container_network_receive_bytes_total")} / 1024`,
  },
  {
    id: "sent",
    title: "Network Sent",
    detail: "KiB a second",
    unit: "KiB/s",
    query: `${rate("container_network_transmit_bytes_total")} / 1024`,
  },
];

const peak = (s: TenantSeries) =>
  s.points.reduce((a, [, v]) => Math.max(a, v), 0);

/** busiest names a chart's lines, the highest first, for one server or all
 * of them. The tenant's prefix on container names is the platform's
 * bookkeeping, so it goes. */
export function busiest(
  series: TenantSeries[],
  tenantId: number,
  server: string,
  serverName: (id: string) => string,
): { series: Series[]; left: number } {
  const own = series.filter(
    (s) =>
      s.points.length > 0 && (!server || s.labels.wmi_environment === server),
  );
  own.sort((a, b) => peak(b) - peak(a));
  const several = new Set(own.map((s) => s.labels.wmi_environment)).size > 1;
  const prefix = `t${tenantId}-`;
  return {
    left: Math.max(0, own.length - drawn),
    series: own.slice(0, drawn).map((s) => {
      const raw = s.labels.name || "Unnamed";
      const name = raw.startsWith(prefix) ? raw.slice(prefix.length) : raw;
      return {
        label: several
          ? `${name} on ${serverName(s.labels.wmi_environment)}`
          : name,
        points: s.points.map(([at, value]) => ({ at, value })),
      };
    }),
  };
}
