import type { Container } from "../../lib/api";

export type Service = {
  name: string;
  state: string;
  ignored: boolean;
  containers: Container[];
};

/** lastKnown is a Stack's services from Core's last read of its Server's
 * containers, for a Server that cannot be read now. */
export function lastKnown(
  containers: Container[],
  project: string,
): { services: Service[]; health: string } {
  const by = new Map<string, Container[]>();
  for (const c of containers) {
    const service = c.Labels?.["com.docker.compose.service"];
    if (!service || c.Labels?.["com.docker.compose.project"] !== project)
      continue;
    by.set(service, [...(by.get(service) ?? []), c]);
  }
  const all = [...by.values()].flat(),
    up = all.filter((c) => c.State === "running").length;
  return {
    services: [...by].map(([name, list]) => ({
      name,
      state: list[0].State,
      ignored: false,
      containers: list,
    })),
    health: !all.length
      ? "unknown"
      : all.some((c) => c.Status.includes("unhealthy"))
        ? "degraded"
        : up === all.length
          ? "running"
          : up
            ? "partial"
            : "stopped",
  };
}
