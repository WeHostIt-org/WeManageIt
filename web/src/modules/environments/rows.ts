import type { Environment, Health } from "../../lib/api";
import type { EnvironmentHealth } from "../../lib/healthpoll";

// One environment as a row of the Environments table.
export type EnvironmentRow = {
  environment: Environment;
  state: "Connected" | "Online" | "Unreachable" | "Checking";
  /** When it last answered, in this browser's clock, or null. */
  seen: number | null;
  engine: string;
  running: number | null;
};
export type SortKey =
  "name" | "connection" | "seen" | "engine" | "workloads" | "tags";
export type Sort = { key: SortKey; down: boolean };

/** withoutDocker is a Windows computer whose agent is here but that has no
 * Docker, which is ordinary there and no failure. */
export const withoutDocker = (e: Environment, failure: string | undefined) =>
  !!e.connection?.windows &&
  !!failure &&
  /cannot connect to docker/i.test(failure) &&
  Date.now() - new Date(e.connection.lastSeen).getTime() < 2 * 60_000;

export function environmentRow(
  e: Environment,
  health: Health | undefined,
  failure: string | undefined,
  check: EnvironmentHealth | undefined,
): EnvironmentRow {
  const agent = e.connection?.lastSeen
    ? new Date(e.connection.lastSeen).getTime()
    : NaN;
  const times = [check?.healthAt, agent].filter(
    (t): t is number => typeof t === "number" && Number.isFinite(t) && t > 0,
  );
  return {
    environment: e,
    state: withoutDocker(e, failure)
      ? "Online"
      : failure
        ? "Unreachable"
        : health
          ? "Connected"
          : "Checking",
    seen: times.length ? Math.max(...times) : null,
    engine: withoutDocker(e, failure)
      ? "None"
      : (e.kind === "kubernetes"
          ? "Kubernetes"
          : (health?.engine ?? "Docker")) +
        (health?.version ? " " + health.version : ""),
    running: health ? health.running : null,
  };
}

/** sortRows orders the rows; ones without a value go last either way. */
export function sortRows(rows: EnvironmentRow[], sort: Sort) {
  const value = (r: EnvironmentRow): string | number | null => {
    switch (sort.key) {
      case "name":
        return r.environment.name;
      case "connection":
        return r.state;
      case "seen":
        return r.seen;
      case "engine":
        return r.engine;
      case "workloads":
        return r.running;
      case "tags":
        return [...r.environment.tags].sort().join(" ") || null;
    }
  };
  const text = new Intl.Collator(undefined, {
    numeric: true,
    sensitivity: "base",
  });
  return [...rows].sort((a, b) => {
    const x = value(a),
      y = value(b);
    if (x === null || y === null) {
      if (x !== y) return x === null ? 1 : -1;
    } else {
      const d =
        typeof x === "number" && typeof y === "number"
          ? x - y
          : text.compare(String(x), String(y));
      if (d) return sort.down ? -d : d;
    }
    return text.compare(a.environment.name, b.environment.name);
  });
}

/** parseSort reads a remembered sort ("-seen"), or gives name order. */
export function parseSort(saved: string): Sort {
  const key = saved.replace(/^-/, "") as SortKey;
  return ["name", "connection", "seen", "engine", "workloads", "tags"].includes(
    key,
  )
    ? { key, down: saved.startsWith("-") }
    : { key: "name", down: false };
}
