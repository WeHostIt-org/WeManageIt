// What Relocate Stack's dialogs work out from a preview and the Stacks.
import type { Environment, RelocatePreview, Stack } from "../../lib/api";

/** sizeText is a byte count in the largest unit that keeps it above 1. */
export function sizeText(n: number): string {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${i === 0 ? n : n.toFixed(1)} ${units[i]}`;
}

/** downtime is a preview's estimate, rounded to what it is worth. */
export function downtime(
  plan: Pick<RelocatePreview, "downtimeSeconds">,
): string {
  const s = plan.downtimeSeconds;
  if (s <= 0) return "None";
  if (s < 60) return "Under a minute";
  const minutes = Math.ceil(s / 60);
  if (minutes < 60)
    return `About ${minutes} ${minutes === 1 ? "minute" : "minutes"}`;
  const hours = Math.ceil(minutes / 60);
  return `About ${hours} ${hours === 1 ? "hour" : "hours"}`;
}

/** relocatableServers groups the Stacks that run outside their Server's
 * projects directory by Server, both in name order. */
export function relocatableServers(
  stacks: Stack[],
  environments: Pick<Environment, "id" | "name">[],
): { id: string; name: string; stacks: Stack[] }[] {
  return environments
    .map((e) => ({
      id: e.id,
      name: e.name,
      stacks: stacks
        .filter((s) => s.relocatable && s.environmentId === e.id)
        .sort((a, b) => a.name.localeCompare(b.name)),
    }))
    .filter((e) => e.stacks.length > 0)
    .sort((a, b) => a.name.localeCompare(b.name));
}
