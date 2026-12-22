// What a Stack's row says on the Compose Stacks landing list, in words.
import { formatDate } from "../../lib/datetime";
import { STATE_LABELS, type StackStatus } from "./filters";

/** stateText is the state, with the health when containers report one. */
export function stateText(s: StackStatus) {
  const health = { healthy: "Healthy", unhealthy: "Unhealthy" }[s.health];
  return (STATE_LABELS[s.state] ?? s.state) + (health ? " · " + health : "");
}

/** deployText is the latest deploy; nothing until the status is read. */
export function deployText(s?: StackStatus) {
  if (!s) return "";
  if (!s.lastDeploy) return "Never Deployed";
  const day = formatDate(s.lastDeploy.finished, { dateStyle: "medium" });
  return s.lastDeploy.state === "failed"
    ? "Deploy Failed " + day
    : "Deployed " + day;
}
