// What saving a repository's settings costs: the synced snapshot, and jobs
// that wait with the old settings. A new repository has neither.
export type GitJob = { kind: string; label: string };

/** waitingJobs are the git jobs of the named repository in a page of
 * unfinished jobs (webhook jobs add " · webhook" to the name). */
export const waitingJobs = (name: string, jobs: GitJob[]) =>
  jobs.filter(
    (j) =>
      (j.kind === "git.sync" || j.kind === "git.deploy") &&
      (j.label === name || j.label === name + " · webhook"),
  ).length;

export function editWarning(
  repo: { lastCommit: string } | undefined,
  waiting: number,
) {
  if (!repo) return "";
  return [
    repo.lastCommit && "Saving changes clears the previous snapshot.",
    waiting > 0 &&
      "Pending jobs with the old configuration will fail for review.",
  ]
    .filter(Boolean)
    .join(" ");
}
