// A Server's connection, for pages about what runs on it: whether Core
// reaches it now, and when that was checked. It is separate from the last
// known state of the workloads, which stays true to when it was read.
import type { EnvironmentHealth } from "./healthpoll";

export type HostConnection = {
  /** The Server's name. */
  name: string;
  state: "connected" | "unreachable" | "checking";
  /** Why it could not be reached. */
  failure?: string;
  /** When the connection was last checked, in this browser's clock. */
  checkedAt?: number;
};

/** hostConnection is a Server's connection as its last check left it. */
export function hostConnection(
  name: string,
  check: EnvironmentHealth | undefined,
): HostConnection {
  return {
    name,
    state: check?.failure
      ? "unreachable"
      : check?.health
        ? "connected"
        : "checking",
    failure: check?.failure,
    checkedAt: check?.checkedAt,
  };
}

/** blockedReason says why an action that needs the Server cannot run now,
 * or is empty when it can. A connection still being checked blocks
 * nothing. */
export const blockedReason = (c: HostConnection | undefined) =>
  c?.state === "unreachable"
    ? `${c.name} cannot be reached. This works again once it is connected.`
    : "";
