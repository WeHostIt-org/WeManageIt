// Emphasis of a Server's metric tiles: a measurement at or above its alert
// threshold, or with an open alert, reads as a warning or as critical and
// links to the alert.
import type { MonitoredServer, MonitoringAlert } from "../../lib/api";

export type TileState = {
  level?: "warning" | "critical";
  /** In words, so the level does not rely on colour. */
  note?: string;
  /** The open alert behind it, or the thresholds when none is open yet. */
  link?: { href: string; label: string };
};

const names = { cpu: "CPU", memory: "Memory", disk: "Storage" };

/** tileState is how the tile for resource reads at used percent (null when
 * not known). */
export function tileState(
  server: MonitoredServer | null,
  resource: MonitoringAlert["resource"],
  used: number | null,
): TileState {
  if (!server) return {};
  const t = server.thresholds,
    warning = t?.[`${resource}Warning`] ?? 0,
    critical = t?.[`${resource}Critical`] ?? 0;
  const alert = server.alerts?.find(
    (a) => a.resource === resource && !a.resolvedAt,
  );
  // A threshold of 0 is off.
  const over = (limit: number) => limit > 0 && used !== null && used >= limit;
  const level =
    over(critical) || alert?.level === "critical"
      ? "critical"
      : over(warning) || alert
        ? "warning"
        : undefined;
  if (!level) return {};
  const limit = level === "critical" ? critical : warning;
  return {
    level,
    note: over(limit)
      ? `${level === "critical" ? "Critical" : "Warning"}: at or above ${limit}%`
      : `${level === "critical" ? "Critical" : "Warning"} alert open`,
    link: alert
      ? { href: "#Alerts", label: `Open ${names[resource]} Alert` }
      : { href: "#Monitoring", label: "Open Thresholds" },
  };
}
