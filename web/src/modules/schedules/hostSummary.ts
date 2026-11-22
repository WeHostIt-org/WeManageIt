// hostSummaryOf picks the per-Server summary a Script on Server hosts
// leaves on its occurrence ("5 Succeeded, 1 Failed, 1 Offline", or
// "Waiting for Approval"), for the timeline; other details are not shown
// there.
const statuses =
  "Succeeded|Failed|Offline|Skipped|Interrupted|Cancelled|Running|Waiting|Pending";
const summary = new RegExp(
  `^(Waiting for Approval|No Servers|\\d+ (${statuses})(, \\d+ (${statuses}))*)`,
);

export function hostSummaryOf(detail?: string): string {
  const m = detail?.match(summary);
  return m ? detail!.split("; ")[0] : "";
}
