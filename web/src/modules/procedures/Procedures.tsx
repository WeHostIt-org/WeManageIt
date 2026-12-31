import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { ArrowDown, ArrowUp, Plus, Play, Workflow } from "lucide-react";
import { makeHash } from "../chatops/panel";
import { api, message, type Resource } from "../../lib/api";
import {
  Details,
  DetailsEditor,
  useResourceDetails,
} from "../resources/Resources";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { useLive } from "../../lib/live";
import { JobDialog, type Job } from "../jobs/Executions";
import { useContributions } from "../marketplace/Contributions";
import { procedureStepServed, useEdition } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";

type Step = {
  action: string;
  targets: string[];
  tags: string[];
  image?: string;
  // An action.run step's inputs for its Actions.
  arguments?: Record<string, unknown>;
};
type Stage = { name: string; steps: Step[] };
type Procedure = {
  id: string;
  name: string;
  description: string;
  version: number;
  stages: Stage[];
  webhook: boolean;
  hasSecret: boolean;
};
type Target = { id: string; name: string; kind: string; tags: string[] };
const actions = [
  ["git.sync", "Sync Git repository", "git"],
  ["git.deploy", "Deploy from Git", "git"],
  ["compose.validate", "Validate Compose Stack", "stack"],
  ["compose.deploy", "Deploy Compose Stack", "stack"],
  ["compose.start", "Start Compose Stack", "stack"],
  ["compose.stop", "Stop Compose Stack", "stack"],
  ["compose.down", "Take down Compose Stack", "stack"],
  ["image.pull", "Pull public image", "environment"],
  [
    "image.updates",
    "Check image updates and apply automatic updates",
    "environment",
  ],
  ["checkout.pull", "Pull checkout on its Server", "checkout"],
  ["checkout.run", "Run a checkout's saved command", "checkout"],
  ["build.run", "Build an image", "build"],
  ["database.backup", "Back up the Core database", "database"],
  ["backup.run", "Run a backup policy", "backup-policy"],
  [
    "backup.restoretest",
    "Test restoring a backup policy's latest snapshot",
    "backup-policy",
  ],
  [
    "backup.verify",
    "Check a backup repository's integrity",
    "backup-repository",
  ],
  [
    "backup.replicate",
    "Copy snapshots into a backup repository",
    "backup-repository",
  ],
  ["vulnerability.scan", "Scan for vulnerabilities", "environment"],
  ["action.run", "Run an Action", "action"],
];
// ArgumentsField edits an Action step's inputs as JSON; each Action checks
// them against its own inputs when the Procedure runs.
function ArgumentsField({
  value,
  onChange,
}: {
  value?: Record<string, unknown>;
  onChange: (v: Record<string, unknown> | undefined) => void;
}) {
  const [text, setText] = useState(JSON.stringify(value ?? {}, null, 2)),
    [problem, setProblem] = useState("");
  return (
    <Field
      helpDoc="procedures"
      label="Action inputs (JSON)"
      hint={
        problem ||
        "Checked against each Action's inputs when the Procedure runs."
      }
    >
      <textarea
        className="actions-arguments"
        rows={3}
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          try {
            const v = JSON.parse(e.target.value || "{}");
            if (!v || typeof v !== "object" || Array.isArray(v))
              throw new Error();
            setProblem("");
            onChange(Object.keys(v).length ? v : undefined);
          } catch {
            setProblem("Inputs must be a JSON object");
          }
        }}
      />
    </Field>
  );
}
const newStep = (action = "git.sync"): Step => ({
  action,
  targets: [],
  tags: [],
});
const newStage = (index: number, action?: string): Stage => ({
  name: `Stage ${index + 1}`,
  steps: [newStep(action)],
});

function Editor({
  procedure,
  targets,
  workspace,
  close,
  saved,
}: {
  procedure: Procedure | null;
  targets: Target[];
  workspace?: string;
  close: () => void;
  saved: () => Promise<void>;
}) {
  // Steps installed plugins add (plugin:<id>:<step>) run on the targets
  // their plugin lists.
  const pluginSteps = useContributions("procedureStep").list ?? [];
  // A standalone app (docs/EDITIONS.md) offers only the steps of the parts
  // it runs: WeRecoverIt's are the backup steps and Core's database backup.
  const edition = useEdition();
  const steps: string[][] = [
    ...actions.filter(([action]) => procedureStepServed(edition, action)),
    ...pluginSteps.map((c) => [c.id!, `${c.label} (${c.name})`, c.id!]),
  ];
  const first = steps[0]?.[0];
  // A step of a part the app leaves out (in a Procedure from the full
  // WeManageIt) stays visible, marked, so it can be removed.
  const optionsFor = (action: string) => {
    if (steps.some(([value]) => value === action)) return steps;
    const known = actions.find(([value]) => value === action),
      label = known?.[1] ?? action;
    return [
      ...steps,
      [
        action,
        procedureStepServed(edition, action)
          ? label
          : label + " (Not Included)",
        known?.[2] ?? action,
      ],
    ];
  };
  const [name, setName] = useState(procedure?.name || "");
  const [description, setDescription] = useState(procedure?.description || "");
  const [stages, setStages] = useState<Stage[]>(
    procedure?.stages || [newStage(0, first)],
  );
  const [webhook, setWebhook] = useState(procedure?.webhook || false);
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  function stageChange(index: number, stage: Stage) {
    setStages(stages.map((s, i) => (i === index ? stage : s)));
  }
  function stepChange(index: number, stepIndex: number, step: Step) {
    stageChange(index, {
      ...stages[index],
      steps: stages[index].steps.map((s, i) => (i === stepIndex ? step : s)),
    });
  }
  function move(index: number, delta: number) {
    const next = [...stages];
    [next[index], next[index + delta]] = [next[index + delta], next[index]];
    setStages(next);
  }
  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(
        "/procedures" + (procedure ? "/" + procedure.id : ""),
        procedure ? "PUT" : "POST",
        {
          name,
          description,
          stages,
          webhook,
          version: procedure?.version || 0,
          workspaceId: workspace,
        },
      );
      await saved();
      close();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={procedure ? "Edit Procedure" : "Create Procedure"}
      onClose={close}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Procedure name">
            <input
              required
              maxLength={80}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Description">
            <input
              maxLength={1000}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
        </div>
        <p className="notice">
          Stages run in order. Actions inside a stage share the worker pool and
          may run in parallel. A failed or cancelled action prevents later
          stages from starting.
        </p>
        <div className="procedure-stages">
          {stages.map((stage, index) => (
            <section
              className="procedure-stage state-surface"
              key={index}
              aria-label={`Stage ${index + 1}`}
            >
              <div className="procedure-stage-heading">
                <span className="procedure-number">
                  {String(index + 1).padStart(2, "0")}
                </span>
                <Field label={`Stage ${index + 1} name`}>
                  <input
                    required
                    maxLength={80}
                    value={stage.name}
                    onChange={(e) =>
                      stageChange(index, { ...stage, name: e.target.value })
                    }
                  />
                </Field>
                <div className="procedure-controls">
                  <button
                    type="button"
                    disabled={index === 0}
                    aria-label={`Move stage ${index + 1} up`}
                    onClick={() => move(index, -1)}
                  >
                    <ArrowUp size={16} />
                  </button>
                  <button
                    type="button"
                    disabled={index === stages.length - 1}
                    aria-label={`Move stage ${index + 1} down`}
                    onClick={() => move(index, 1)}
                  >
                    <ArrowDown size={16} />
                  </button>
                  <button
                    type="button"
                    disabled={stages.length === 1}
                    onClick={() =>
                      setStages(stages.filter((_, i) => i !== index))
                    }
                  >
                    Remove Stage
                  </button>
                </div>
              </div>
              {stage.steps.map((step, stepIndex) => {
                const options = optionsFor(step.action);
                const kind = options.find((a) => a[0] === step.action)?.[2];
                const candidates = targets.filter((t) => t.kind === kind);
                return (
                  <div className="procedure-action" key={stepIndex}>
                    <div className="form-grid">
                      <Field label={`Action ${index + 1}.${stepIndex + 1}`}>
                        <select
                          value={step.action}
                          onChange={(e) =>
                            stepChange(index, stepIndex, {
                              action: e.target.value,
                              targets: [],
                              tags: [],
                            })
                          }
                        >
                          {options.map(([value, label]) => (
                            <option key={value} value={value}>
                              {label}
                            </option>
                          ))}
                        </select>
                      </Field>
                      <Field label="Target selection">
                        <select
                          value={step.tags.length ? "tags" : "explicit"}
                          onChange={(e) =>
                            stepChange(index, stepIndex, {
                              ...step,
                              targets: [],
                              tags: e.target.value === "tags" ? [""] : [],
                            })
                          }
                        >
                          <option value="explicit">Select resources</option>
                          <option value="tags">Match environment tags</option>
                        </select>
                      </Field>
                    </div>
                    {step.tags.length ? (
                      <Field
                        label="Environment tags"
                        hint="Comma-separated. Targets must match every tag."
                      >
                        <input
                          required
                          value={step.tags.join(",")}
                          onChange={(e) =>
                            stepChange(index, stepIndex, {
                              ...step,
                              tags: e.target.value
                                .split(",")
                                .map((t) => t.trim()),
                            })
                          }
                        />
                      </Field>
                    ) : (
                      <fieldset className="procedure-targets">
                        <legend>Resources · select one or more</legend>
                        {candidates.length === 0 && (
                          <p className="muted">
                            Create a{" "}
                            {kind === "git"
                              ? "repository"
                              : kind === "stack"
                                ? "Compose Stack"
                                : kind === "checkout"
                                  ? "checkout"
                                  : kind === "build"
                                    ? "build"
                                    : kind === "backup-policy"
                                      ? "backup policy"
                                      : kind === "action"
                                        ? "Action"
                                        : "Docker environment"}{" "}
                            first.
                          </p>
                        )}
                        {step.targets
                          .filter((id) => !candidates.some((t) => t.id === id))
                          .map((id) => (
                            <label className="check" key={id}>
                              <input
                                type="checkbox"
                                checked
                                onChange={() =>
                                  stepChange(index, stepIndex, {
                                    ...step,
                                    targets: step.targets.filter(
                                      (x) => x !== id,
                                    ),
                                  })
                                }
                              />
                              Unavailable resource ({id}) — deselect to replace
                            </label>
                          ))}
                        {candidates.map((t) => (
                          <label className="check" key={t.id}>
                            <input
                              type="checkbox"
                              checked={step.targets.includes(t.id)}
                              onChange={(e) =>
                                stepChange(index, stepIndex, {
                                  ...step,
                                  targets: e.target.checked
                                    ? [...step.targets, t.id]
                                    : step.targets.filter((id) => id !== t.id),
                                })
                              }
                            />
                            <span>
                              {t.name}
                              <small>{t.tags.join(" · ")}</small>
                            </span>
                          </label>
                        ))}
                      </fieldset>
                    )}
                    {step.action === "action.run" && (
                      <ArgumentsField
                        value={step.arguments}
                        onChange={(value) =>
                          stepChange(index, stepIndex, {
                            ...step,
                            arguments: value,
                          })
                        }
                      />
                    )}
                    {step.action === "image.pull" && (
                      <Field label="Public image reference">
                        <input
                          required
                          placeholder="nginx:stable"
                          value={step.image || ""}
                          onChange={(e) =>
                            stepChange(index, stepIndex, {
                              ...step,
                              image: e.target.value,
                            })
                          }
                        />
                      </Field>
                    )}
                    <button
                      type="button"
                      disabled={stage.steps.length === 1}
                      onClick={() =>
                        stageChange(index, {
                          ...stage,
                          steps: stage.steps.filter((_, i) => i !== stepIndex),
                        })
                      }
                    >
                      Remove Action
                    </button>
                  </div>
                );
              })}
              <button
                type="button"
                disabled={stage.steps.length >= 16}
                onClick={() =>
                  stageChange(index, {
                    ...stage,
                    steps: [...stage.steps, newStep(first)],
                  })
                }
              >
                <Plus size={16} />
                Add Parallel Action
              </button>
            </section>
          ))}
        </div>
        <button
          type="button"
          disabled={stages.length >= 16}
          onClick={() => setStages([...stages, newStage(stages.length, first)])}
        >
          <Plus size={16} />
          Add Next Stage
        </button>
        <label className="check">
          <input
            type="checkbox"
            checked={webhook}
            onChange={(e) => setWebhook(e.target.checked)}
          />
          Enable signed webhook runs
        </label>
        <HelpTip doc="procedures" className="muted small">
          Save first, then generate a webhook secret. Builds, backups, scripts
          and Schedules require their own modules.
        </HelpTip>
        <div className="form-actions">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Procedure"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// workspace limits the list to an automation workspace and places new
// Procedures in it.
export default function Procedures({ workspace }: { workspace?: string }) {
  const [items, setItems] = useState<Procedure[]>([]),
    [targets, setTargets] = useState<Target[]>([]),
    [describing, setDescribing] = useState<Resource | null>(null);
  const { details, reload } = useResourceDetails(
    "procedure",
    items.map((p) => p.id).join(),
  );
  const [editing, setEditing] = useState<Procedure | null | undefined>(
      undefined,
    ),
    [error, setError] = useState("");
  const [loading, setLoading] = useState(true),
    [busy, setBusy] = useState(false),
    [job, setJob] = useState("");
  const [confirmation, setConfirmation] = useState<{
    kind: "run" | "delete" | "secret";
    procedure: Procedure;
  } | null>(null);
  const [secret, setSecret] = useState<{ secret: string; path: string } | null>(
    null,
  );
  async function load() {
    const [p, t] = await Promise.all([
      api<Procedure[]>(
        "/procedures" + (workspace ? "?workspace=" + workspace : ""),
      ),
      api<Target[]>("/procedures/targets"),
    ]);
    setItems(p);
    setTargets(t);
    setError("");
  }
  useEffect(() => {
    void load()
      .catch((e) => setError(message(e)))
      .finally(() => setLoading(false));
  }, [workspace]);
  useLive(["api:/procedures", ...(job ? [`job:${job}`] : [])], load);
  async function confirm() {
    if (!confirmation) return;
    setBusy(true);
    setError("");
    try {
      const { kind, procedure: p } = confirmation;
      if (kind === "run") {
        const j = await api<Job>(`/procedures/${p.id}/run`, "POST", {
          version: p.version,
        });
        setJob(j.id);
      } else if (kind === "delete")
        await api(`/procedures/${p.id}`, "DELETE", { version: p.version });
      else setSecret(await api(`/procedures/${p.id}/webhook-secret`, "POST"));
      setConfirmation(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SectionTitle
        helpDoc="procedures"
        eyebrow="ONE RUN. EVERY STEP."
        title="Procedures"
        description="Turn repeatable operations into an ordered workflow across your fleet."
        action={
          <button
            className="primary"
            disabled={loading}
            onClick={() => setEditing(null)}
          >
            <Plus size={18} />
            Create Procedure
          </button>
        }
      />
      <ErrorBox error={confirmation ? "" : error} />
      <HelpTip as="div" doc="procedures" className="procedure-intro">
        <Workflow size={28} />
        <div>
          <strong>A clear order of operations</strong>
          <p>
            Parallel work within each stage. A checkpoint before the next. Every
            operation recorded in Executions.
          </p>
        </div>
      </HelpTip>
      {loading ? (
        <LoadingPlaceholder label="Loading Procedures…" />
      ) : items.length === 0 ? (
        <Empty
          title="Give Repeatable Work a Routine"
          action={
            <button type="button" onClick={() => setEditing(null)}>
              Create Procedure
            </button>
          }
        >
          No Procedures yet.
        </Empty>
      ) : (
        <div className="procedure-list">
          {items.map((p) => (
            <article className="panel procedure-card" key={p.id}>
              <div className="procedure-card-heading">
                <div>
                  <h2>{p.name}</h2>
                  <p>
                    {p.description ||
                      "A repeatable workflow for your infrastructure."}
                  </p>
                </div>
                <Badge>{p.webhook ? "Webhook enabled" : "Manual / API"}</Badge>
              </div>
              <Details
                resource={details[p.id]}
                hide={["description"]}
                onEdit={
                  details[p.id] ? () => setDescribing(details[p.id]) : undefined
                }
              />
              <ol className="procedure-outline">
                {p.stages.map((s, i) => (
                  <li key={i}>
                    <span>{String(i + 1).padStart(2, "0")}</span>
                    <div>
                      <strong>{s.name}</strong>
                      <small>
                        {s.steps.length}{" "}
                        {s.steps.length === 1 ? "action" : "parallel actions"} ·{" "}
                        {s.steps.some((a) => a.tags.length)
                          ? "includes tag targets"
                          : "selected resources"}
                      </small>
                    </div>
                  </li>
                ))}
              </ol>
              <div className="procedure-controls">
                <button
                  className="primary"
                  onClick={() => setConfirmation({ kind: "run", procedure: p })}
                >
                  <Play size={16} />
                  Run Procedure
                </button>
                <button onClick={() => setEditing(p)}>Edit</button>
                <button
                  onClick={() => (location.hash = makeHash("procedure", p.id))}
                >
                  Make a Chat Command
                </button>
                {p.webhook && (
                  <button
                    onClick={() =>
                      setConfirmation({ kind: "secret", procedure: p })
                    }
                  >
                    {p.hasSecret
                      ? "Rotate Webhook Secret"
                      : "Generate Webhook Secret"}
                  </button>
                )}
                <button
                  onClick={() =>
                    setConfirmation({ kind: "delete", procedure: p })
                  }
                >
                  Delete
                </button>
              </div>
            </article>
          ))}
        </div>
      )}
      {describing && (
        <DetailsEditor
          resource={describing}
          onClose={() => setDescribing(null)}
          onSaved={() => void reload()}
        />
      )}
      {editing !== undefined && (
        <Editor
          procedure={editing}
          targets={targets}
          workspace={workspace}
          close={() => setEditing(undefined)}
          saved={load}
        />
      )}
      {confirmation && (
        <Modal
          closeOnBackdrop={false}
          title={
            confirmation.kind === "run"
              ? "Run This Procedure?"
              : confirmation.kind === "delete"
                ? "Delete This Procedure?"
                : "Generate a Webhook Secret?"
          }
          onClose={() => setConfirmation(null)}
        >
          <ErrorBox error={error} />
          <p>
            <strong>{confirmation.procedure.name}</strong>
          </p>
          <p>
            {confirmation.kind === "run"
              ? "This runs every configured stage against the selected resources. Deployments may replace services or remove orphans; stop and down actions interrupt workloads. Tag filters are resolved now. Applied changes are not rolled back."
              : confirmation.kind === "delete"
                ? "It moves to its workspace's trash, where an administrator can restore it. Queued runs will fail; runs already started keep their accepted snapshot. Execution history is retained."
                : "The secret is shown once. Rotating it immediately invalidates the previous secret. Anyone with this secret can trigger this workflow while its webhook is enabled."}
          </p>
          <div className="form-actions">
            <button disabled={busy} onClick={() => setConfirmation(null)}>
              Cancel
            </button>
            <button className="primary" disabled={busy} onClick={confirm}>
              {busy ? "Working…" : "Confirm"}
            </button>
          </div>
        </Modal>
      )}
      {secret && (
        <Modal title="Webhook Setup" onClose={() => setSecret(null)}>
          <Field label="Webhook URL">
            <input readOnly value={location.origin + secret.path} />
          </Field>
          <Field
            label="Webhook secret"
            keepHint
            hint="Copy now. This secret cannot be retrieved later."
          >
            <input readOnly value={secret.secret} />
          </Field>
          <HelpTip doc="procedures">
            Send a POST with X-WMI-Timestamp (Unix seconds), X-WMI-Delivery (a
            unique UUID), and X-WMI-Signature. Sign{" "}
            <code>timestamp.delivery.body</code> with HMAC-SHA256 and prefix the
            hex digest with <code>sha256=</code>. Timestamps expire after five
            minutes; retry with the same delivery ID and body.
          </HelpTip>
          <div className="form-actions">
            <button onClick={() => setSecret(null)}>I Saved the Secret</button>
          </div>
        </Modal>
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </>
  );
}
