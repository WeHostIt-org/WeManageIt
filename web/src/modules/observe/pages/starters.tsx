// Starter queries: a few that run as they are, for someone who opens Explore
// or the Query Library with nothing in it yet.
import { Play } from "lucide-react";
import { newTarget } from "./QueryEditors";
import { exploreHash, type Datasource, type Target } from "./api";

export type Starter = { title: string; text: string };

const env = `wmi_environment=~".+"`;

// startersFor lists a data source's starters; none for a source whose names
// (tables, resources) only its owner knows.
export function startersFor(
  ds: Pick<Datasource, "queryLanguage" | "builtin">,
): Starter[] {
  switch (ds.queryLanguage) {
    case "promql":
      return ds.builtin
        ? [
            {
              title: "CPU Use by Server",
              text: `100 * (1 - avg by (wmi_environment) (rate(node_cpu_seconds_total{mode="idle"}[5m])))`,
            },
            {
              title: "Memory Use by Server",
              text: `100 * (1 - sum by (wmi_environment) (node_memory_MemAvailable_bytes) / sum by (wmi_environment) (node_memory_MemTotal_bytes))`,
            },
            {
              title: "Busiest Containers",
              text: `topk(5, sum by (name) (rate(container_cpu_usage_seconds_total{name!=""}[5m])))`,
            },
          ]
        : [
            { title: "Targets That Are Up", text: "up" },
            { title: "Targets by Job", text: "count by (job) (up)" },
          ];
    case "logql": {
      const all = ds.builtin ? `{${env}}` : `{job=~".+"}`;
      const by = ds.builtin ? "wmi_environment" : "job";
      return [
        { title: "Newest Log Lines", text: all },
        {
          title: "Lines That Mention an Error",
          text: `${all} |~ "(?i)(error|fatal|panic)"`,
        },
        {
          title: ds.builtin ? "Lines by Server" : "Lines by Job",
          text: `sum by (${by}) (count_over_time(${all}[5m]))`,
        },
      ];
    }
    case "traceql":
      return [
        { title: "Newest Traces", text: "{ }" },
        { title: "Traces With Errors", text: "{ status = error }" },
        { title: "Slow Traces", text: "{ duration > 500ms }" },
      ];
    default:
      return [];
  }
}

export function starterTarget(ds: Datasource, s: Starter): Target {
  const t = newTarget(ds);
  return { ...t, [ds.queryLanguage === "traceql" ? "query" : "expr"]: s.text };
}

/** isBlank is whether nothing was written in a query yet. */
export const isBlank = (t: Target) =>
  !["expr", "query", "rawSql", "target"].some(
    (k) => typeof t[k] === "string" && (t[k] as string).trim(),
  );

export function StarterQueries({
  ds,
  onUse,
}: {
  ds: Datasource;
  onUse: (t: Target) => void;
}) {
  const list = startersFor(ds);
  if (!list.length) return null;
  return (
    <section className="ox-starters" aria-label="Starter queries">
      <h3>Start With One of These</h3>
      <ul>
        {list.map((s) => (
          <li key={s.title}>
            <button type="button" onClick={() => onUse(starterTarget(ds, s))}>
              <Play size={16} aria-hidden="true" /> {s.title}
            </button>
            <code>{s.text}</code>
          </li>
        ))}
      </ul>
    </section>
  );
}

// StarterLinks offers the starters of the sources WeManageIt keeps itself,
// each opening in Explore, where it runs at once.
export function StarterLinks({ sources }: { sources: Datasource[] }) {
  const list = sources
    .filter((s) => s.builtin)
    .flatMap((ds) => startersFor(ds).map((s) => ({ ds, s })));
  if (!list.length) return null;
  return (
    <section className="ox-starters" aria-label="Starter queries">
      <h3>Start With One of These</h3>
      <ul>
        {list.map(({ ds, s }) => (
          <li key={ds.uid + s.title}>
            <a
              className="button"
              href={exploreHash({
                ds: ds.uid,
                queries: [starterTarget(ds, s)],
                range: { from: "now-1h", to: "now" },
              })}
            >
              <Play size={16} aria-hidden="true" /> {s.title}
            </a>
            <code>{s.text}</code>
          </li>
        ))}
      </ul>
    </section>
  );
}
