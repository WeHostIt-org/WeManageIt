// What a Work chart rests on: where its issues come from, what it counts
// and the time it covers (ScoreBasis shows it).
import type { Basis } from "../../components/ScoreBasis";
import type { Gadget, GadgetData, WorkReport } from "./model";

const units: Record<string, string> = {
  points: "Story points",
  time: "Estimated hours",
  size: "T-shirt sizes, as their points",
  count: "Issues",
  days: "Days",
};
const sprintReports = ["burndown", "burnup", "sprint"];
const ranged = [
  "cumulative-flow",
  "control",
  "created-resolved",
  "age",
  "time-in-status",
];

/** reportBasis says what a board's report counts. sprint and version are
 * the names chosen, when any. */
export function reportBasis(
  report: Pick<WorkReport, "kind" | "unit" | "forecast">,
  board: string,
  days: number,
  chosen: { sprint?: string; version?: string } = {},
): Basis {
  const { kind } = report;
  const period = sprintReports.includes(kind)
    ? chosen.sprint || "The active sprint, else the last one"
    : kind === "velocity"
      ? "The last seven closed sprints"
      : ranged.includes(kind)
        ? `The last ${days} days`
        : kind === "release-burndown" || kind === "version"
          ? `${chosen.version || "The next unreleased version"}, until now`
          : "Now";
  return {
    source: `Issues of the board ${board}`,
    counted: units[report.unit] ?? report.unit,
    leftOut:
      "Issues you may not see" +
      (report.unit === "points" || report.unit === "time"
        ? "; issues without an estimate count as 0"
        : ""),
    period: report.forecast
      ? `${period}; the forecast uses the last six weeks`
      : period,
  };
}

const counts = (n: number) =>
  `${n.toLocaleString()} ${n === 1 ? "issue" : "issues"}`;

/** boardGadgets read a board's active sprints, not a query. */
export const boardGadgets = ["burndown", "sprint-health", "days-remaining"];

/** gadgetBasis is the same in one line under a dashboard's gadget. */
export function gadgetBasis(gadget: Gadget, data: GadgetData): string {
  const from = boardGadgets.includes(gadget.kind)
    ? "a board's active sprint"
    : gadget.kind === "assigned"
      ? "open issues assigned to you"
      : gadget.filterId
        ? "a saved filter"
        : gadget.wql
          ? "its own query"
          : "every issue you may browse";
  const parts = [`From ${from}`];
  if (
    ["stats", "sla", "table", "results", "assigned", "workload"].includes(
      gadget.kind,
    )
  )
    parts.push(counts(data.total));
  parts.push(
    ["created-resolved", "time-in-status", "resolution-time"].includes(
      gadget.kind,
    )
      ? `the last ${gadget.days || 30} days`
      : gadget.kind === "burndown"
        ? "the whole sprint"
        : boardGadgets.includes(gadget.kind)
          ? "as it is now"
          : "as they are now",
  );
  return parts.join(", ") + ".";
}

/** gadgetHref opens the issues a gadget counted, where a query names them. */
export function gadgetHref(gadget: Gadget): string {
  if ([...boardGadgets, "assigned", "plugin"].includes(gadget.kind)) return "";
  if (gadget.filterId)
    return "#Work filters?filter=" + encodeURIComponent(gadget.filterId);
  return gadget.wql
    ? "#Work filters?wql=" + encodeURIComponent(gadget.wql)
    : "";
}
