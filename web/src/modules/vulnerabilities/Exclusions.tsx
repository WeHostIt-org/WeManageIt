import { useState, type FormEvent } from "react";
import { Ban, Undo2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox } from "../../components/ui";
import { serves, useEdition } from "../../lib/edition";
import type { Exclusion, Plan, PlanItem } from "./shared";

const redeploys = [
  "update-image",
  "use-fixed-image",
  "rebuild",
  "rebuild-image",
];
const runs = [
  "upgrade-packages",
  "install-packages",
  "kernel-upgrade",
  ...redeploys,
];

// wholeStep says whether a step's exclusions leave nothing for it to run.
export function wholeStep(plan: Plan, index: number) {
  const item = plan.items[index];
  const own = (plan.exclusions ?? []).filter(
    (x) => x.step === index && (!x.auto || !plan.procedures?.[String(index)]),
  );
  if (own.some((x) => !x.environmentId)) return true;
  if (!item?.places?.length || own.length === 0) return false;
  return item.places.every((p) =>
    own.some(
      (x) =>
        x.environmentId === p.environmentId &&
        (!x.containers?.length ||
          (p.containers.length > 0 &&
            p.containers.every((c) => x.containers?.includes(c)))),
    ),
  );
}

function where(x: Exclusion) {
  if (!x.environmentId) return "The whole step";
  if (x.containers?.length)
    return `${x.containers.join(", ")} on ${x.environment}`;
  return x.environment ?? "";
}

// StepExclusions shows what of a step never runs, and why: Compose projects
// the app does not manage, with what to do instead, and what people
// excluded, which they may undo before a run. Administrators exclude more.
export function StepExclusions({
  plan,
  index,
  admin,
  onChanged,
}: {
  plan: Plan;
  index: number;
  admin: boolean;
  onChanged: (p: Plan) => void;
}) {
  const item: PlanItem = plan.items[index];
  const [open, setOpen] = useState(false),
    [scope, setScope] = useState("step"),
    [everywhere, setEverywhere] = useState(false),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const list = (plan.exclusions ?? [])
    .map((x, n) => ({ x, n }))
    .filter(({ x }) => x.step === index);
  const editable = admin && plan.status !== "stale";
  // Without Stacks (WeSecureIt) a Compose project is updated where it is
  // managed.
  const withStacks = serves(useEdition(), "stacks");
  if (!runs.includes(item.action) && list.length === 0) return null;
  const places = item.places ?? [];
  const choices: [string, string][] = [["step", "The Whole Step"]];
  for (const p of places) {
    choices.push([`env:${p.environmentId}`, `Server ${p.environment}`]);
    for (const c of p.containers)
      choices.push([
        `ctr:${p.environmentId}:${c}`,
        `Container ${c} on ${p.environment}`,
      ]);
  }
  async function exclude(e: FormEvent) {
    e.preventDefault();
    const body: Record<string, unknown> = { reason };
    if (scope.startsWith("env:")) body.environmentId = scope.slice(4);
    if (scope.startsWith("ctr:")) {
      const [, env, ...name] = scope.split(":");
      body.environmentId = env;
      body.container = name.join(":");
    }
    if (!everywhere || scope === "step") body.steps = [index];
    setBusy(true);
    try {
      onChanged(
        await api<Plan>(
          `/vulnerabilities/plans/${plan.id}/exclusions`,
          "PUT",
          body,
        ),
      );
      setOpen(false);
      setReason("");
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function include(n: number) {
    setBusy(true);
    try {
      onChanged(
        await api<Plan>(
          `/vulnerabilities/plans/${plan.id}/exclusions/${n}`,
          "DELETE",
        ),
      );
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="step-exclusions">
      {list.map(({ x, n }) => (
        <div key={n} className="step-exclusion">
          <Badge tone={x.auto ? "warn" : "neutral"}>
            {x.auto ? "Manual" : "Excluded"}
          </Badge>{" "}
          <span>
            <strong>{where(x)}</strong>: {x.reason}
            {x.auto && plan.procedures?.[String(index)]
              ? "; the substituted Procedure runs it instead."
              : "."}
          </span>
          <small className="muted">
            {x.auto
              ? x.project &&
                (withStacks
                  ? `Save ${x.project} as a Stack on ${x.environment} and make the plan again, or update it in the tool that manages it.`
                  : `Update ${x.project} on ${x.environment} in the tool that manages it, then scan again.`)
              : `By ${x.by}.`}
          </small>
          {editable && !x.auto && (
            <button
              disabled={busy}
              onClick={() => void include(n)}
              title="Running it widens the plan, so it is reviewed again"
            >
              <Undo2 size={14} />
              Include Again
            </button>
          )}
        </div>
      ))}
      {editable && runs.includes(item.action) && !wholeStep(plan, index) && (
        <>
          {!open && (
            <button onClick={() => setOpen(true)}>
              <Ban size={14} />
              Exclude Step
            </button>
          )}
          {open && (
            <form
              className="toolbar exclude-form"
              onSubmit={exclude}
              aria-label={`Exclude step ${index + 1}`}
            >
              <select
                aria-label="What to exclude"
                value={scope}
                onChange={(e) => setScope(e.target.value)}
              >
                {choices.map(([value, label]) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </select>
              {scope !== "step" && (
                <label className="check">
                  <input
                    type="checkbox"
                    checked={everywhere}
                    onChange={(e) => setEverywhere(e.target.checked)}
                  />
                  In every step
                </label>
              )}
              <input
                aria-label="Reason"
                placeholder="Reason, such as managed in Komodo"
                value={reason}
                required
                maxLength={500}
                onChange={(e) => setReason(e.target.value)}
              />
              <button className="primary" disabled={busy || !reason.trim()}>
                Exclude
              </button>
              <button type="button" onClick={() => setOpen(false)}>
                Cancel
              </button>
            </form>
          )}
        </>
      )}
      <ErrorBox error={error} />
    </div>
  );
}
