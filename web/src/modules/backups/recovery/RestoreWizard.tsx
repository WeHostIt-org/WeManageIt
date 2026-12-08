import { LoadingPlaceholder } from "../../../components/Skeleton";
// RestoreWizard restores a container or a whole machine in five steps:
// choose the recovery point (or a point in time), choose where, review the
// plan the server's agent made without changing anything, confirm, then
// follow the restore. Nothing is written before the confirm step.
import { useEffect, useRef, useState } from "react";
import {
  ArrowLeft,
  Check,
  ArrowRight,
  History,
  RotateCcw,
  ShieldAlert,
} from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { ErrorBox, Field } from "../../../components/ui";
import {
  Ago,
  Breadcrumbs,
  Facts,
  Panel,
  Status,
  bytes,
} from "../../../components/workspace";
import { JobDialog } from "../../jobs/Executions";
import {
  ContainerReview,
  ContainerTargetFields,
  containerTargetFor,
  type ContainerTarget,
} from "./ContainerRestore";
import {
  MachineReview,
  MachineTargetFields,
  recoveryServers,
  type MachineTarget,
} from "./MachineRestore";
import type {
  ContainerManifest,
  MachineManifest,
  Manifest,
  RecoveryItem,
  RecoveryPlan,
  RecoveryPoint,
} from "./types";
import { formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

const steps = ["Recovery point", "Target", "Review", "Confirm", "Restore"];

function Steps({ current }: { current: number }) {
  return (
    <ol className="recovery-steps" aria-label="Restore steps">
      {steps.map((s, i) => (
        <li
          key={s}
          aria-current={i === current ? "step" : undefined}
          className={i < current ? "done" : i === current ? "current" : ""}
        >
          <span>
            {i < current ? <Check size={14} aria-hidden="true" /> : i + 1}
          </span>
          {s}
          {i < current && <span className="sr-only"> (done)</span>}
        </li>
      ))}
    </ol>
  );
}

const testTone = (s: string) =>
  s === "passed" ? "good" : s === "failed" ? "bad" : s ? "warn" : "unknown";
const testWords = (s: string) =>
  s === "passed"
    ? "Restore test passed"
    : s === "failed"
      ? "Restore test failed"
      : s
        ? "Restore test " + s
        : "Not restore-tested";

// localInput turns a time into a datetime-local value.
const localInput = (d: Date) => {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
};

export default function RestoreWizard({
  item,
  servers,
  onClose,
}: {
  item: RecoveryItem;
  servers: Environment[];
  onClose: () => void;
}) {
  const machine = item.kind === "machine";
  const [step, setStep] = useState(0),
    [points, setPoints] = useState<RecoveryPoint[] | null>(null),
    [point, setPoint] = useState(item.latestId),
    [at, setAt] = useState(localInput(new Date())),
    [atNote, setAtNote] = useState(""),
    [manifest, setManifest] = useState<Manifest | null>(null),
    [manifestError, setManifestError] = useState(""),
    [container, setContainer] = useState<ContainerTarget>(() =>
      containerTargetFor(item, servers),
    ),
    [machineTarget, setMachineTarget] = useState<MachineTarget>(() => ({
      environmentId:
        recoveryServers(servers, item).find((s) => s.tags.includes("recovery"))
          ?.id ?? "",
      disks: {},
      newIdentity: false,
    })),
    [plan, setPlan] = useState<RecoveryPlan | null>(null),
    [confirm, setConfirm] = useState(""),
    [job, setJob] = useState(""),
    [openJob, setOpenJob] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  // Each step moves focus to the heading, so keyboard and screen reader
  // users start the new step at its top.
  useEffect(() => {
    heading.current?.focus();
  }, [step]);
  const query = `kind=${item.kind}&name=${encodeURIComponent(item.name)}&host=${encodeURIComponent(item.host)}`;
  useEffect(() => {
    api<{ points: RecoveryPoint[] }>("/backup-recovery/timeline?" + query)
      .then((r) => setPoints(r.points))
      .catch((e) => setError(message(e)));
  }, [query]);
  useEffect(() => {
    setManifest(null);
    setManifestError("");
    api<Manifest>(`/backup-snapshots/${point}/manifest`)
      .then(setManifest)
      .catch((e) => setManifestError(message(e)));
  }, [point]);
  const selected = points?.find((p) => p.id === point);

  async function pickTime() {
    try {
      const r = await api<{ selected: string | null }>(
        `/backup-recovery/timeline?${query}&at=${encodeURIComponent(new Date(at).toISOString())}`,
      );
      if (r.selected) {
        setPoint(r.selected);
        const p = points?.find((x) => x.id === r.selected);
        setAtNote(
          p
            ? `The newest point at or before then: ${formatDateTime(p.time)}.`
            : "",
        );
      } else setAtNote("There is no recovery point at or before that time.");
    } catch (e) {
      setError(message(e));
    }
  }
  async function review() {
    setBusy(true);
    setError("");
    try {
      setPlan(
        machine
          ? await api<RecoveryPlan>("/backup-recovery/machine/plan", "POST", {
              snapshotId: point,
              ...machineTarget,
            })
          : await api<RecoveryPlan>("/backup-recovery/container/plan", "POST", {
              snapshotId: point,
              environmentId: container.environmentId,
              mode: container.mode,
              name: container.mode === "replace" ? "" : container.name,
              bindRoot: container.bindRoot,
              dropPorts: container.dropPorts,
              start: container.start,
            }),
      );
      setConfirm("");
      setStep(2);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function run() {
    if (!plan) return;
    setBusy(true);
    try {
      const j = await api<{ id: string }>(
        `/backup-recovery/plans/${plan.id}/run`,
        "POST",
        { digest: plan.digest, confirm },
      );
      setJob(j.id);
      setStep(4);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const conflicts =
    plan?.container?.conflicts.length ?? plan?.machine?.conflicts.length ?? 0;
  const targetReady = machine
    ? !!machineTarget.environmentId &&
      Object.keys(machineTarget.disks).length > 0
    : !!container.environmentId && !!container.name;

  return (
    <div className="rc-wizard">
      <Breadcrumbs
        items={[{ label: "Recovery", onClick: onClose }, { label: item.name }]}
      />
      <div className="rc-wizard-head">
        <div className="resource-title">
          <h2 ref={heading} tabIndex={-1}>
            Restore {item.name}
          </h2>
          <span className="kind-tag">{machine ? "Machine" : "Container"}</span>
        </div>
        <p className="resource-meta">
          {machine ? "Backed up from " : "On "}
          {item.host} · {item.points} recovery{" "}
          {item.points === 1 ? "point" : "points"} ·{" "}
          {item.policies.join(", ") || "imported"}
        </p>
      </div>
      <Steps current={step} />
      <p className="sr-only" role="status">
        Step {step + 1} of {steps.length}: {steps[step]}
      </p>
      <ErrorBox error={error} />
      <div className="workspace-columns">
        <div className="rc-main">
          {step === 0 && (
            <Panel
              title="Choose the Recovery Point"
              meta={
                points
                  ? `${points.length} ${points.length === 1 ? "point" : "points"}, newest first`
                  : "Loading…"
              }
              flush
            >
              <div className="rc-pit">
                <Field
                  helpDoc="backups.recovery"
                  label="Restore to a point in time"
                  hint="Picks the newest recovery point at or before it."
                >
                  <input
                    type="datetime-local"
                    value={at}
                    onChange={(e) => {
                      setAt(e.target.value);
                      setAtNote("");
                    }}
                  />
                </Field>
                <button type="button" onClick={() => void pickTime()}>
                  <History size={16} aria-hidden="true" />
                  Pick That Point
                </button>
                {atNote && (
                  <p className="muted" role="status">
                    {atNote}
                  </p>
                )}
              </div>
              <fieldset className="rc-points">
                <legend className="sr-only">Recovery points</legend>
                {(points ?? []).map((p) => (
                  <label
                    key={p.id}
                    className={"rc-point" + (p.id === point ? " selected" : "")}
                  >
                    <input
                      type="radio"
                      name="point"
                      checked={p.id === point}
                      onChange={() => {
                        setPoint(p.id);
                        setAtNote("");
                      }}
                    />
                    <span className="rc-point-when">
                      <strong>{formatDateTime(p.time)}</strong>
                      <Ago at={p.time} />
                    </span>
                    <span className="rc-point-what">
                      <span>
                        {p.repository} · {p.policy || "imported"}
                      </span>
                      <small className="mono">{p.snapshot.slice(0, 8)}</small>
                    </span>
                    <span className="rc-point-size">{bytes(p.bytes)}</span>
                    <span className="rc-point-flags">
                      <Status tone={testTone(p.testStatus)}>
                        {testWords(p.testStatus)}
                      </Status>
                      {p.image && <span className="kind-tag">Image saved</span>}
                      {p.held && <span className="kind-tag">Held</span>}
                    </span>
                  </label>
                ))}
              </fieldset>
            </Panel>
          )}
          {step === 1 && (
            <Panel
              title={
                machine ? "Choose the Disks to Rebuild" : "Choose Where It Goes"
              }
              flush
            >
              {machine ? (
                <MachineTargetFields
                  item={item}
                  servers={servers}
                  manifest={
                    manifest?.kind === "machine" ? manifest.manifest : null
                  }
                  value={machineTarget}
                  onChange={(p) => setMachineTarget((t) => ({ ...t, ...p }))}
                />
              ) : (
                <ContainerTargetFields
                  item={item}
                  servers={servers}
                  value={container}
                  onChange={(p) => setContainer((t) => ({ ...t, ...p }))}
                />
              )}
            </Panel>
          )}
          {step === 2 && plan && (
            <Panel
              title="Review the Plan"
              meta={
                <>
                  Planned on {plan.server} without changing anything · expires{" "}
                  <Ago at={plan.expiresAt} />
                </>
              }
              flush
            >
              {plan.container && (
                <ContainerReview plan={plan.container} server={plan.server} />
              )}
              {plan.machine && (
                <MachineReview plan={plan.machine} server={plan.server} />
              )}
              {conflicts > 0 && (
                <p className="muted rc-pad">
                  Change the target and review again; a plan with conflicts
                  cannot run.
                </p>
              )}
            </Panel>
          )}
          {step === 3 && plan && (
            <Panel title="Confirm the Restore">
              <div className="rc-confirm">
                {plan.kind === "machine" ? (
                  <p className="rc-warning">
                    <ShieldAlert size={20} aria-hidden="true" />
                    <span>
                      This erases{" "}
                      {plan.machine?.erase.map((d) => d.path).join(", ")} on{" "}
                      {plan.server} and rebuilds{" "}
                      <strong>{plan.machine?.hostname}</strong> from the point
                      of {formatDateTime(plan.time)} (
                      <span className="mono">{plan.snapshot.slice(0, 8)}</span>
                      ). It cannot be undone.
                    </span>
                  </p>
                ) : plan.container?.mode === "replace" ? (
                  <p className="rc-warning">
                    <ShieldAlert size={20} aria-hidden="true" />
                    <span>
                      This stops <strong>{plan.container.name}</strong> on{" "}
                      {plan.server} and puts the backup of{" "}
                      {formatDateTime(plan.time)} (
                      <span className="mono">{plan.snapshot.slice(0, 8)}</span>)
                      in its place. The original is kept as{" "}
                      <span className="mono">{plan.container.replaces}</span>.
                    </span>
                  </p>
                ) : (
                  <p>
                    Creates <strong>{plan.container?.name}</strong> on{" "}
                    {plan.server} from the point of {formatDateTime(plan.time)}{" "}
                    (<span className="mono">{plan.snapshot.slice(0, 8)}</span>).
                    Nothing that exists is changed.
                  </p>
                )}
                <HelpTip doc="backups.recovery" className="muted">
                  The Server plans again first and stops without writing
                  anything if its{" "}
                  {plan.kind === "machine" ? "disks" : "containers or volumes"}{" "}
                  or the snapshot changed since this review.
                </HelpTip>
                {plan.confirm && (
                  <Field label={`Type ${plan.confirm} to confirm`}>
                    <input
                      className="mono"
                      value={confirm}
                      autoComplete="off"
                      spellCheck={false}
                      onChange={(e) => setConfirm(e.target.value)}
                    />
                  </Field>
                )}
              </div>
            </Panel>
          )}
          {step === 4 && job && (
            <RunProgress
              job={job}
              plan={plan?.id ?? ""}
              onOpen={() => setOpenJob(true)}
              onReview={() => {
                setPlan(null);
                setJob("");
                setStep(1);
              }}
            />
          )}
          <div className="rc-actions">
            {step > 0 && step < 4 && (
              <button
                type="button"
                onClick={() => setStep(step === 3 ? 2 : step === 2 ? 1 : 0)}
                disabled={busy}
              >
                <ArrowLeft size={16} aria-hidden="true" />
                Back
              </button>
            )}
            {step === 0 && (
              <button
                type="button"
                className="primary"
                disabled={!selected}
                onClick={() => setStep(1)}
              >
                Choose Where
                <ArrowRight size={16} aria-hidden="true" />
              </button>
            )}
            {step === 1 && (
              <button
                type="button"
                className="primary"
                disabled={!targetReady || busy}
                onClick={() => void review()}
              >
                {busy ? "Planning on the Server…" : "Review Restore"}
              </button>
            )}
            {step === 2 && (
              <button
                type="button"
                className="primary"
                disabled={conflicts > 0}
                onClick={() => setStep(3)}
              >
                Continue to Confirm
                <ArrowRight size={16} aria-hidden="true" />
              </button>
            )}
            {step === 3 && plan && (
              <button
                type="button"
                className={
                  plan.kind === "machine" || plan.container?.mode === "replace"
                    ? "danger"
                    : "primary"
                }
                disabled={
                  busy ||
                  plan.snapshotId !== point ||
                  (!!plan.confirm && confirm !== plan.confirm)
                }
                onClick={() => void run()}
              >
                <RotateCcw size={16} aria-hidden="true" />
                {plan.kind === "machine"
                  ? "Erase Disks and Restore"
                  : plan.container?.mode === "replace"
                    ? "Replace and Restore"
                    : "Restore Container"}
              </button>
            )}
            {(step === 0 || step === 4) && (
              <button type="button" onClick={onClose}>
                {step === 4 ? "Back to Recovery" : "Cancel"}
              </button>
            )}
          </div>
        </div>
        <aside className="rc-facts" aria-label="Restore details">
          {plan && step >= 2 && (
            <Panel title="Where It Goes">
              <Facts
                items={[
                  ["Server", plan.server],
                  plan.container
                    ? [
                        "Container",
                        <span className="mono">{plan.container.name}</span>,
                      ]
                    : [
                        "Erases",
                        plan.machine?.erase.map((d) => d.path).join(", "),
                      ],
                  plan.container
                    ? [
                        "How",
                        plan.container.mode === "replace"
                          ? "In place; the original is kept as " +
                            (plan.container.replaces ?? "")
                          : "Alongside; nothing existing changes",
                      ]
                    : ["Rebuilds", plan.machine?.hostname],
                ]}
              />
            </Panel>
          )}
          <Panel title="This Recovery Point">
            {selected ? (
              <Facts
                items={[
                  ["Taken", formatDateTime(selected.time)],
                  ["Repository", selected.repository],
                  ["Policy", selected.policy],
                  [
                    "Snapshot",
                    <span className="mono">
                      {selected.snapshot.slice(0, 8)}
                    </span>,
                  ],
                  ["Size", bytes(selected.bytes)],
                  [
                    "Restore test",
                    <Status tone={testTone(selected.testStatus)}>
                      {testWords(selected.testStatus)}
                    </Status>,
                  ],
                ]}
              />
            ) : (
              <LoadingPlaceholder label="Loading…" />
            )}
          </Panel>
          <Panel title="What It Holds">
            {manifestError && (
              <p className="muted">
                Could not read its manifest: {manifestError}
              </p>
            )}
            {!manifest && !manifestError && (
              <LoadingPlaceholder
                label="Reading the manifest through an agent…"
                kind="dialog"
              />
            )}
            {manifest?.kind === "container" && (
              <ContainerHolds m={manifest.manifest} />
            )}
            {manifest?.kind === "machine" && (
              <MachineHolds m={manifest.manifest} />
            )}
          </Panel>
        </aside>
      </div>
      {openJob && <JobDialog id={job} onClose={() => setOpenJob(false)} />}
    </div>
  );
}

function ContainerHolds({ m: c }: { m: ContainerManifest }) {
  return (
    <div className="rc-holds">
      <Facts
        items={[
          ["Image", <span className="mono">{c.image}</span>],
          [
            "Consistency",
            {
              none: "Copied while running",
              exec: "Commands inside it",
              pause: "Paused for the copy",
              stop: "Stopped for the copy",
            }[c.consistency] ?? c.consistency,
          ],
          [
            "Compose",
            c.compose ? `${c.compose.project} / ${c.compose.service}` : "",
          ],
          ["Networks", c.networks.join(", ")],
        ]}
      />
      <ul className="rc-mounts">
        {c.mounts.map((mt) => (
          <li key={mt.destination}>
            <span className="mono">{mt.destination}</span>
            <small>
              {mt.data
                ? mt.type === "volume"
                  ? "volume " + mt.name
                  : mt.source
                : (mt.reason ?? "not data").replace(
                    /^Not data: /,
                    "kept as is: ",
                  )}
            </small>
          </li>
        ))}
      </ul>
    </div>
  );
}

function MachineHolds({ m: h }: { m: MachineManifest }) {
  return (
    <div className="rc-holds">
      <Facts
        items={[
          ["Host name", h.hostname],
          ["System", h.os],
          ["Kernel", h.kernel],
          ["Boot", `${h.boot.toUpperCase()}, ${h.loader}`],
          ["Image", h.mode === "block" ? "Whole disks" : "File systems"],
          [
            "Disks",
            h.disks.map((d) => `${d.path} ${bytes(d.size)}`).join(", "),
          ],
        ]}
      />
      {h.unsupported.length > 0 && (
        <ul className="rc-issues">
          {h.unsupported.map((u) => (
            <li key={u}>
              <Status tone="warn">{u}</Status>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// RunProgress follows the restore's execution, live, and once it ends
// says what the plan's own outcome was: restored, stopped before writing
// because something changed, partly restored, or failed.
function RunProgress({
  job,
  plan,
  onOpen,
  onReview,
}: {
  job: string;
  plan: string;
  onOpen: () => void;
  onReview: () => void;
}) {
  const [state, setState] = useState("pending"),
    [output, setOutput] = useState(""),
    [outcome, setOutcome] = useState<RecoveryPlan | null>(null);
  useEffect(() => {
    let stop = false;
    const tick = async () => {
      try {
        const j = await api<{ state: string; output?: string }>("/jobs/" + job);
        if (stop) return;
        setState(j.state);
        setOutput(j.output ?? "");
        if (j.state === "pending" || j.state === "running")
          setTimeout(tick, 1500);
        else if (plan)
          setOutcome(await api<RecoveryPlan>("/backup-recovery/plans/" + plan));
      } catch {
        if (!stop) setTimeout(tick, 3000);
      }
    };
    void tick();
    return () => {
      stop = true;
    };
  }, [job, plan]);
  const created = outcome?.result?.created ?? [];
  let tone: "good" | "warn" | "bad" | "neutral" = "neutral",
    words =
      { pending: "Waiting to start", running: "Restoring" }[state] ?? state;
  if (state === "succeeded" || outcome?.status === "restored")
    [tone, words] = ["good", "Restored"];
  else if (outcome?.status === "changed")
    [tone, words] = [
      "warn",
      "Stopped before writing: the Server or the snapshot changed since the review",
    ];
  else if (state === "failed" || state === "cancelled")
    [tone, words] =
      created.length > 0
        ? ["warn", "Partly restored"]
        : ["bad", state === "cancelled" ? "Cancelled" : "Failed"];
  return (
    <Panel
      title="Restore"
      meta={<Status tone={tone}>{words}</Status>}
      action={
        <button type="button" onClick={onOpen}>
          Open the Execution
        </button>
      }
    >
      <p className="sr-only" role="status">
        {words}
      </p>
      {outcome?.status === "changed" && (
        <div className="rc-outcome">
          <p>Nothing was written. Plan the restore again and review it.</p>
          <button type="button" onClick={onReview}>
            Review Again
          </button>
        </div>
      )}
      {tone !== "good" && created.length > 0 && (
        <div className="rc-outcome">
          <p>
            Created before it stopped; remove them, or keep them to inspect:
          </p>
          <ul>
            {created.map((c) => (
              <li key={c} className="mono">
                {c}
              </li>
            ))}
          </ul>
        </div>
      )}
      <pre className="rc-log" tabIndex={0} aria-label="Restore output">
        {output.split("\n").slice(-200).join("\n") || "Waiting for output…"}
      </pre>
      {tone === "good" && (
        <HelpTip doc="backups.recovery" className="muted">
          Check the application, such as its health check or a query, before
          relying on it.
        </HelpTip>
      )}
    </Panel>
  );
}
