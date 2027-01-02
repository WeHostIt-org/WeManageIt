import { emptyReview, type Review } from "../../lib/review";
import {
  importSourceLabels,
  type ImportCount,
  type ImportJob,
  type ImportMapping,
} from "./model";

const left = (rows: ImportCount[] | null) =>
  (rows ?? []).filter((r) => !r.mappedTo);

/** importReview is the review of an import, from the report of its last
 * check on Core (a dry run that creates nothing). mapping is what the page
 * shows now: a choice changed since the check needs another one. */
export function importReview(job: ImportJob, mapping: ImportMapping): Review {
  const r = job.report;
  // What an earlier import made is skipped, with all that belongs to it.
  const old = job.mapping.again ? 0 : (r.existing ?? 0);
  const made: [string, number, string][] = [
    [
      "Issues",
      r.issues - old,
      "Created as you, keeping the author in the text",
    ],
    ["Comments", r.comments, "Internal, under your name with the author's"],
    ["Attachments", job.mapping.attachments ? r.attachments : 0, "Copied here"],
    ["Issue links", r.links, ""],
    [
      "Milestones",
      job.mapping.milestones === "ignore" ? 0 : r.milestones,
      `Become ${{ sprint: "sprints", label: "labels" }[job.mapping.milestones as string] ?? "versions"}`,
    ],
  ];
  const changes = made
    .filter(([, n]) => n > 0)
    .map(([kind, n, detail]) => ({
      name: `${n} ${kind}`,
      kind: "",
      effect: "create",
      detail,
      where: "",
    }));
  const people = left(r.users),
    changed = JSON.stringify(mapping) !== JSON.stringify(job.mapping);
  return {
    ...emptyReview("Run Import"),
    target: [
      { label: "Project", value: job.projectKey },
      { label: "Source", value: importSourceLabels[job.source] },
      ...(job.name ? [{ label: "Import", value: job.name }] : []),
    ],
    changes,
    total: changes.length,
    prerequisites: [
      ...(r.existing
        ? [
            old
              ? {
                  label: `${old} of ${r.issues} issues are already in Work`,
                  state: "met",
                  detail:
                    "They are skipped, with their comments and files. The other counts include them.",
                }
              : {
                  label: `${r.existing} issues get a second copy`,
                  state: "warning",
                  detail: "An earlier import already made them.",
                },
          ]
        : []),
      changed || !job.checked
        ? {
            label: "Checked with these choices",
            state: "unmet",
            detail: "You changed a choice since the last check; check again.",
          }
        : { label: "Checked with these choices", state: "met", detail: "" },
      ...(people.length
        ? [
            {
              label: "People are matched",
              state: "warning",
              detail: `${people.length} of the source's people match nobody here; their name stays in the text.`,
            },
          ]
        : []),
      ...(r.problems ?? []).map((detail) => ({
        label: "Problem found by the check",
        state: "warning",
        detail,
      })),
    ],
    access: [
      {
        label: "Permission",
        value: "Administrator",
        scope: `Creates issues in ${job.projectKey} as you`,
      },
    ],
    effects: ["Running again later skips issues already imported"],
    runs: "The import starts in the background",
    evidence: r.sample?.length
      ? {
          at: job.updatedAt,
          lines: r.sample.slice(0, 5).map((s) => ({
            name: `${s.ref} becomes ${s.key}`,
            ready: true,
            detail: s.summary,
          })),
        }
      : undefined,
    blocked: changed || !job.checked,
  };
}
