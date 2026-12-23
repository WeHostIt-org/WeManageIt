import { emptyReview, type Review, type ReviewCheck } from "../../lib/review";
import type { DrillPreview } from "./drillModel";
import type { RunPreview } from "./runModel";

// The reviews of a recovery run and a drill, from the preview Core makes of
// the plan's published version (docs/RECOVERY.md).

type Restores = { stepId: string; title: string; label: string }[];

const restoreRows = (restores: Restores, detail: string) =>
  restores
    .filter((r) => r.label)
    .map((r) => ({
      name: r.title,
      kind: "Restore Step",
      effect: "create",
      detail: `${detail} ${r.label}`,
      where: "",
    }));

const problemRows = (problems: string[]): ReviewCheck[] =>
  problems.length
    ? problems.map((detail) => ({
        label: "Plan can start",
        state: "unmet",
        detail,
      }))
    : [{ label: "Plan can start", state: "met", detail: "" }];

const finish = (r: Review): Review => ({
  ...r,
  total: r.changes.length,
  blocked: r.prerequisites.some((c) => c.state === "unmet"),
});

export function runReview(
  p: RunPreview,
  o: { plan: string; environment: string; breakGlass: boolean },
): Review {
  const replaced = new Set(p.destructive.map((d) => d.stepId));
  const from = new Map(p.restores.map((r) => [r.stepId, r.label]));
  const cutovers = p.cutovers ?? [];
  // Break-Glass never skips the Approval of a plan that switches traffic.
  const skipped = o.breakGlass && !cutovers.length;
  return finish({
    ...emptyReview("Start Run"),
    target: [
      { label: "Plan", value: o.plan },
      { label: "Version", value: String(p.version) },
      ...(p.environments.length
        ? [{ label: "Environment", value: o.environment || "Default Values" }]
        : []),
    ],
    changes: [
      ...p.destructive.map((d) => ({
        name: d.title,
        kind: d.rollback ? "Rollback Step" : "Step",
        effect: "replace",
        detail: `Replaces ${d.replaces}${from.get(d.stepId) ? ` with ${from.get(d.stepId)}` : ""}. It cannot be undone.`,
        where: "",
      })),
      ...restoreRows(
        p.restores.filter((r) => !replaced.has(r.stepId)),
        "From",
      ),
      ...cutovers.map((c) => ({
        name: c.title,
        kind: "Traffic",
        effect: "change",
        detail:
          c.type === "maintenance"
            ? c.maintenance === "off"
              ? "Takes the maintenance page away"
              : "Shows a maintenance page"
            : `Switches ${c.records.length} DNS ${c.records.length === 1 ? "record" : "records"}`,
        where: "",
      })),
    ],
    prerequisites: [
      ...problemRows(p.problems),
      ...(p.activeRun
        ? [
            {
              label: "No other run",
              state: "unmet",
              detail: "This plan is already running.",
            },
          ]
        : []),
      ...cutovers
        .filter((c) => c.problem)
        .map((c) => ({
          label: c.title,
          state: "warning",
          detail: c.problem ?? "",
        })),
      ...(p.frozen
        ? [
            {
              label: "Change Calendar",
              state: o.breakGlass ? "warning" : "unmet",
              detail:
                `Frozen: ${p.frozenReason}.` +
                (o.breakGlass ? " Break-Glass starts it anyway." : ""),
            },
          ]
        : []),
    ],
    access: [
      {
        label: "Rights",
        value: "Yours",
        scope: "Every step runs with them; starting needs a recent sign-in",
      },
    ],
    approval: p.needsApproval
      ? skipped
        ? {
            state: "none",
            detail: "Break-Glass skips it. That is recorded and audited.",
          }
        : {
            state: "required",
            detail: "Someone else approves the run before its first step.",
          }
      : { state: "none", detail: "The first step starts at once." },
    runs:
      p.needsApproval && !skipped
        ? "The run opens and waits for its Approval"
        : "The run starts with its first step",
    effects: ["Every step and every choice is recorded"],
  });
}

export function drillReview(
  p: DrillPreview,
  o: { plan: string; target: string; server: string; environment: string },
): Review {
  return finish({
    ...emptyReview("Start Drill"),
    target: [
      { label: "Plan", value: o.plan },
      { label: "Version", value: String(p.version) },
      { label: "Drill Target", value: o.target },
      ...(o.server ? [{ label: "Server", value: o.server }] : []),
      ...(p.environments.length
        ? [{ label: "Environment", value: o.environment || "Default Values" }]
        : []),
    ],
    changes: restoreRows(p.restores, "Restored onto the drill target from"),
    prerequisites: [
      ...problemRows(p.problems),
      ...(p.activeDrill
        ? [
            {
              label: "No other drill",
              state: "unmet",
              detail: "A drill already runs on this Server.",
            },
          ]
        : []),
    ],
    access: [
      {
        label: "Rights",
        value: "Yours",
        scope: p.needsSignIn
          ? "Restoring needs a recent sign-in and the right to use each backup policy"
          : "",
      },
    ],
    evidence: p.isolation.length
      ? {
          at: null,
          lines: p.isolation.map((name) => ({ name, ready: true, detail: "" })),
        }
      : undefined,
    runs: "The drill starts on the drill target",
    effects: [
      "The Servers the plan names are never touched",
      ...(p.notes ?? []),
      p.notSent.length
        ? `Not sent in a drill: ${p.notSent.map((n) => n.title).join(", ")}`
        : "No notifications are sent",
      "What the drill made is removed when it ends",
    ],
  });
}
