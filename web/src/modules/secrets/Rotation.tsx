// Rotating secrets (docs/SECRETS.md): a secret's policy and what a rotation
// would do, starting one, following and settling it, and rotating what a
// Server used after an incident. Runs hold steps and messages, never values.
import { useEffect, useState } from "react";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import { Button } from "../../components/Button";
import { TargetScope } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import { reasonProblem, type Secret } from "./model";
import {
  active,
  decisions,
  emptyPolicy,
  moving,
  newPolicy,
  policyProblems,
  policyText,
  runState,
  stepState,
  triggers,
  withRotator,
  type Decision,
  type IncidentPlan,
  type Policy,
  type Rotation,
  type Rotator,
  type Run,
} from "./rotationModel";

export function ReasonField({
  value,
  onChange,
}: {
  value: string;
  onChange: (reason: string) => void;
}) {
  return (
    <Field label="Reason" hint="5 to 500 characters.">
      <textarea
        rows={2}
        required
        minLength={5}
        maxLength={500}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  );
}

export function RunsTable({
  runs,
  named = false,
  onOpen,
}: {
  runs: Run[];
  /** named: show which secret each run is of. */
  named?: boolean;
  onOpen: (run: Run) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Rotations">
        <thead>
          <tr>
            <th>WHEN</th>
            {named && <th>SECRET</th>}
            <th>STARTED BY</th>
            <th>STATE</th>
            <th>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {runs.map((r) => {
            const st = runState(r);
            return (
              <tr key={r.id}>
                <td>
                  <Ago at={r.createdAt} />
                </td>
                {named && (
                  <td>
                    {r.secretName}
                    {r.field && <div className="muted">{r.field}</div>}
                  </td>
                )}
                <td>
                  {triggers[r.trigger]}
                  {r.requestedBy && (
                    <div className="muted">{r.requestedBy}</div>
                  )}
                </td>
                <td>
                  <Status tone={st.tone}>{st.text}</Status>
                  {r.message && <div className="muted">{r.message}</div>}
                </td>
                <td>
                  <button
                    type="button"
                    aria-label={`${decisions(r).length ? "Decide" : "Show Steps"}: ${r.secretName}, ${formatDateTime(r.createdAt)}`}
                    onClick={() => onOpen(r)}
                  >
                    {decisions(r).length ? "Decide" : "Show Steps"}
                  </button>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** RunView is one rotation: its steps, and what can be decided about it. */
export function RunView({
  run,
  choice,
  onChoice,
}: {
  run: Run;
  choice: Decision | "";
  onChoice: (action: Decision) => void;
}) {
  const st = runState(run),
    ways = decisions(run);
  return (
    <>
      <Facts
        items={[
          [
            "State",
            <Status key="s" tone={st.tone}>
              {st.text}
            </Status>,
          ],
          ["Started By", run.requestedBy || triggers[run.trigger]],
          ...(run.approver
            ? [["Approved By", run.approver] as [string, string]]
            : []),
          ...(run.reason ? [["Reason", run.reason] as [string, string]] : []),
          ...(run.graceUntil
            ? [
                ["Old Value Kept Until", formatDateTime(run.graceUntil)] as [
                  string,
                  string,
                ],
              ]
            : []),
        ]}
      />
      {run.message && (
        <p
          className={
            run.state === "stuck"
              ? "notice warning secret-message"
              : "secret-message"
          }
        >
          {run.message}
        </p>
      )}
      {!!run.steps?.length && (
        <ol className="secret-steps" aria-label="Steps">
          {run.steps.map((s, i) => {
            const x = stepState(s);
            return (
              <li key={i}>
                <span>
                  {s.name}
                  {s.target && <span className="muted"> {s.target}</span>}
                  {s.message && <div className="muted">{s.message}</div>}
                </span>
                <Status tone={x.tone}>{x.text}</Status>
              </li>
            );
          })}
        </ol>
      )}
      {ways.length > 0 && (
        <fieldset className="secret-choices">
          <legend>What to Do</legend>
          {ways.map((d) => (
            <label key={d.action} className="check">
              <input
                type="radio"
                name="decision"
                checked={choice === d.action}
                onChange={() => onChoice(d.action)}
              />
              <span className="secret-option">
                {d.label}
                <small>{d.what}</small>
              </span>
            </label>
          ))}
        </fieldset>
      )}
    </>
  );
}

export function RunDialog({
  id,
  onClose,
  onChanged,
}: {
  id: string;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [run, setRun] = useState<Run | null>(null),
    [choice, setChoice] = useState<Decision | "">(""),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const wait = !run || moving(run);
  useEffect(() => {
    let live = true;
    const load = () =>
      api<Run>(`/secret-rotations/${id}`)
        .then((r) => {
          if (live) setRun(r);
        })
        .catch((e) => {
          if (live) setError(message(e));
        });
    if (!run) void load();
    const t = wait ? setInterval(load, 2000) : undefined;
    return () => {
      live = false;
      clearInterval(t);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id, wait]);
  const way = run && decisions(run).find((d) => d.action === choice);
  async function decide() {
    setBusy(true);
    try {
      setRun(
        await api<Run>(`/secret-rotations/${id}/resolve`, "POST", {
          action: choice,
          reason,
        }),
      );
      setChoice("");
      setReason("");
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  return (
    <Modal
      title={run ? `Rotation of “${run.secretName}”` : "Rotation"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void decide();
        }}
      >
        <ErrorBox error={error} />
        {run ? (
          <>
            <RunView run={run} choice={choice} onChoice={setChoice} />
            {way && <ReasonField value={reason} onChange={setReason} />}
          </>
        ) : (
          !error && (
            <LoadingPlaceholder label="Loading the rotation…" kind="card" />
          )
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          {way && (
            <Button
              type="submit"
              className="danger"
              busy={busy}
              disabled={!!reasonProblem(reason)}
            >
              {way.label}
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}

/** PolicyFields are the policy form without its reading and saving. */
export function PolicyFields({
  policy,
  rotators,
  fields = [],
  onChange,
}: {
  policy: Policy;
  rotators: Rotator[];
  /** fields: a Credential's, one of which the policy rotates. */
  fields?: string[];
  onChange: (p: Policy) => void;
}) {
  const how = rotators.find((r) => r.id === policy.rotator);
  const number = (
    key: "everyDays" | "graceMinutes" | "batch" | "pauseSeconds",
    label: string,
    min: number,
    max: number,
    hint?: string,
  ) => (
    <Field label={label} hint={hint}>
      <input
        type="number"
        min={min}
        max={max}
        value={policy[key]}
        onChange={(e) => onChange({ ...policy, [key]: Number(e.target.value) })}
      />
    </Field>
  );
  return (
    <>
      {fields.length > 0 && (
        <Field label="Field" hint="The one field of the Credential to rotate.">
          <select
            value={policy.field}
            onChange={(e) => onChange({ ...policy, field: e.target.value })}
          >
            {!fields.includes(policy.field) && (
              <option value={policy.field}>Choose…</option>
            )}
            {fields.map((f) => (
              <option key={f}>{f}</option>
            ))}
          </select>
        </Field>
      )}
      <Field label="How It Is Rotated" hint={how?.description}>
        <select
          value={policy.rotator}
          onChange={(e) => {
            const next = rotators.find((r) => r.id === e.target.value);
            if (next) onChange(withRotator(policy, next));
          }}
        >
          {!how && <option value={policy.rotator}>Choose…</option>}
          {rotators.map((r) => (
            <option key={r.id} value={r.id}>
              {r.label}
            </option>
          ))}
        </select>
      </Field>
      {how?.fields.map((f) => (
        <Field key={f.key} label={f.label} hint={f.hint}>
          <input
            required={f.required}
            maxLength={300}
            autoComplete="off"
            spellCheck={false}
            value={policy.config[f.key] ?? ""}
            onChange={(e) =>
              onChange({
                ...policy,
                config: { ...policy.config, [f.key]: e.target.value },
              })
            }
          />
        </Field>
      ))}
      {how && !how.overlap && !how.supplied && how.id !== "generated" && (
        <p className="notice warning">
          The old value stops working as soon as the new one is set. Anything
          that signs in before it is deployed again fails until then.
        </p>
      )}
      {!how?.supplied && (
        <>
          <label className="check">
            <input
              type="checkbox"
              checked={policy.enabled}
              onChange={(e) =>
                onChange({ ...policy, enabled: e.target.checked })
              }
            />{" "}
            Rotate on a Schedule
          </label>
          {policy.enabled && number("everyDays", "Every (Days)", 1, 3650)}
          <label className="check">
            <input
              type="checkbox"
              checked={policy.onOffboarding}
              onChange={(e) =>
                onChange({ ...policy, onOffboarding: e.target.checked })
              }
            />
            <span className="secret-option">
              Rotate When the Owner Leaves
              <small className="help-text">
                Starts when the account whose username is the owner is disabled
                or deleted.
              </small>
            </span>
          </label>
          {(policy.enabled || policy.onOffboarding) && (
            <label className="check">
              <input
                type="checkbox"
                checked={policy.approval}
                onChange={(e) =>
                  onChange({ ...policy, approval: e.target.checked })
                }
              />
              <span className="secret-option">
                Wait for Approval
                <small>
                  {policy.approval
                    ? "An administrator approves each one under Approvals."
                    : "Rotations then start with nobody watching."}
                </small>
              </span>
            </label>
          )}
        </>
      )}
      <div className="form-grid">
        {number(
          "graceMinutes",
          "Grace Period (Minutes)",
          0,
          10080,
          "How long the old value is kept for a rollback.",
        )}
        {number("batch", "Deploy at a Time", 1, 50)}
        {number("pauseSeconds", "Pause Between (Seconds)", 0, 600)}
      </div>
    </>
  );
}

export function PolicyDialog({
  secret,
  policy,
  fields,
  onClose,
  onSaved,
}: {
  secret: Secret;
  policy: Policy | null;
  fields: string[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [p, setP] = useState<Policy>(policy ?? emptyPolicy),
    [rotators, setRotators] = useState<Rotator[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Rotator[]>("/secret-rotations/rotators")
      .then((all) => {
        const fit = all.filter(
          (r) => !r.sharedOnly || secret.source === "shared",
        );
        setRotators(fit);
        if (!policy) setP(newPolicy(fit, fields));
      })
      .catch((e) => setError(message(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const problems = rotators
    ? policyProblems(
        p,
        rotators.find((r) => r.id === p.rotator),
        fields,
      )
    : [];
  async function save() {
    setBusy(true);
    try {
      const { nextAt: _next, updatedBy: _by, ...body } = p;
      await api(`/secrets/${secret.id}/rotation`, "PUT", body);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Rotation Policy for “${secret.name}”`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        {rotators ? (
          <PolicyFields
            policy={p}
            rotators={rotators}
            fields={fields}
            onChange={setP}
          />
        ) : (
          !error && (
            <LoadingPlaceholder label="Loading the policy…" kind="card" />
          )
        )}
        {problems.length > 0 && (
          <ul className="notice warning plain-list" role="status">
            {problems.map((x) => (
              <li key={x}>{x}</li>
            ))}
          </ul>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            busyLabel="Saving…"
            disabled={!rotators || problems.length > 0}
          >
            Save Policy
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** PlanView is the dry run: the steps in order, before any is taken. */
export function PlanView({ rotation }: { rotation: Rotation }) {
  return (
    <>
      <ol className="secret-steps" aria-label="What will happen">
        {rotation.plan.map((s, i) => (
          <li key={i}>
            <span>
              {s.name}
              {s.target && <span className="muted"> {s.target}</span>}
            </span>
          </li>
        ))}
      </ol>
      <p>
        If a step fails, the old value is put back.{" "}
        {rotation.policy && rotation.policy.graceMinutes > 0
          ? `The old value is kept for ${rotation.policy.graceMinutes.toLocaleString()} minutes, then revoked.`
          : "The old value is revoked at the end."}
      </p>
    </>
  );
}

export function RotateDialog({
  secret,
  rotation,
  onClose,
  onStarted,
}: {
  secret: Secret;
  rotation: Rotation;
  onClose: () => void;
  onStarted: (run: Run) => void;
}) {
  const [reason, setReason] = useState(""),
    [value, setValue] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const supplied = rotation.policy?.rotator === "supplied";
  async function start() {
    setBusy(true);
    try {
      onStarted(
        await api<Run>(`/secrets/${secret.id}/rotate`, "POST", {
          reason,
          ...(supplied ? { value } : {}),
        }),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={targetTitle("Rotate", { kind: "Secret", names: [secret.name] })}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void start();
        }}
      >
        <ErrorBox error={error} />
        <TargetScope
          target={{
            kind: "Secret",
            names: [secret.name],
            within: secret.sourceLabel,
          }}
        />
        <PlanView rotation={rotation} />
        {supplied && (
          <Field label="New Value" hint="Set it at its source first.">
            <input
              type="password"
              required
              autoComplete="new-password"
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
        )}
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            busy={busy}
            busyLabel="Starting…"
            disabled={!!reasonProblem(reason) || (supplied && !value)}
          >
            Rotate Secret
          </Button>
        </div>
      </form>
    </Modal>
  );
}

type Dialog =
  { kind: "policy" } | { kind: "rotate" } | { kind: "run"; id: string };

/** RotationPanel is a secret's rotation on its details page. */
export function RotationPanel({
  secret,
  onChanged,
}: {
  secret: Secret;
  onChanged: () => void;
}) {
  const read = useList<Rotation>(`/secrets/${secret.id}/rotation`),
    [dialog, setDialog] = useState<Dialog | null>(null);
  const x = read.data;
  const busy = x?.runs.some(active);
  const changed = () => {
    void read.reload();
    onChanged();
  };
  if (!secret.canRotate) return null;
  return (
    <>
      <Panel
        title="Rotation"
        action={
          x && (
            <>
              <button
                type="button"
                onClick={() => setDialog({ kind: "policy" })}
              >
                {x.policy ? "Edit Policy" : "Set Up Rotation"}
              </button>
              {x.policy && (
                <button
                  type="button"
                  className="primary"
                  disabled={busy}
                  onClick={() => setDialog({ kind: "rotate" })}
                >
                  Rotate Now
                </button>
              )}
            </>
          )
        }
      >
        <ListState
          read={read}
          loading={
            <LoadingPlaceholder label="Loading the rotation…" kind="card" />
          }
          empty={null}
        >
          {x && !x.policy && (
            <p>This secret has no rotation policy, so it is never rotated.</p>
          )}
          {x?.policy && (
            <Facts
              items={[
                ["Policy", policyText(x.policy)],
                [
                  "Next Rotation",
                  x.policy.nextAt
                    ? formatDateTime(x.policy.nextAt)
                    : "Not scheduled",
                ],
              ]}
            />
          )}
          {!!x?.runs.length && (
            <RunsTable
              runs={x.runs}
              onOpen={(r) => setDialog({ kind: "run", id: r.id })}
            />
          )}
        </ListState>
      </Panel>
      {dialog?.kind === "policy" && x && (
        <PolicyDialog
          secret={secret}
          policy={x.policy}
          fields={x.fields ?? []}
          onClose={() => setDialog(null)}
          onSaved={() => {
            setDialog(null);
            changed();
          }}
        />
      )}
      {dialog?.kind === "rotate" && x && (
        <RotateDialog
          secret={secret}
          rotation={x}
          onClose={() => setDialog(null)}
          onStarted={(run) => {
            setDialog({ kind: "run", id: run.id });
            changed();
          }}
        />
      )}
      {dialog?.kind === "run" && (
        <RunDialog
          key={dialog.id}
          id={dialog.id}
          onClose={() => {
            setDialog(null);
            changed();
          }}
          onChanged={changed}
        />
      )}
    </>
  );
}

/** IncidentView lists what an incident rotation covers and what it leaves. */
export function IncidentView({ plan }: { plan: IncidentPlan }) {
  const left = plan.items.filter((i) => !i.rotates && !i.runId);
  const going = plan.items.filter((i) => i.rotates || i.runId);
  const list = (items: IncidentPlan["items"]) => (
    <ul>
      {items.map((i) => (
        <li key={i.secretId}>
          {i.name} <span className="muted">{i.source}</span>
          {i.note && <div className="muted">{i.note}</div>}
        </li>
      ))}
    </ul>
  );
  if (plan.items.length === 0)
    return <p>Nothing on this Server uses a secret WeManageIt knows of.</p>;
  return (
    <>
      <h3>
        {plan.started ? "Started" : "Will Be Rotated"} ({going.length})
      </h3>
      {going.length ? list(going) : <p>None.</p>}
      {left.length > 0 && (
        <>
          <h3>Left for You ({left.length})</h3>
          <p className="notice warning">
            These are not rotated from here. Change each one yourself.
          </p>
          {list(left)}
        </>
      )}
    </>
  );
}

export function IncidentDialog({
  environments,
  onClose,
  onStarted,
}: {
  environments: Environment[];
  onClose: () => void;
  onStarted: () => void;
}) {
  const [serverId, setServer] = useState(""),
    [plan, setPlan] = useState<IncidentPlan | null>(null),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const count = plan?.items.filter((i) => i.rotates).length ?? 0,
    started = !!plan?.started;
  async function send(start: boolean) {
    setBusy(true);
    try {
      setPlan(
        await api<IncidentPlan>("/secret-rotations/incident", "POST", {
          serverId,
          start,
          ...(start ? { reason } : {}),
        }),
      );
      setError("");
      if (start) onStarted();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  return (
    <Modal title="Rotate After an Incident" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void send(!!plan);
        }}
      >
        <ErrorBox error={error} />
        {!started && (
          <Field
            label="Server"
            hint="Every secret something on this Server uses is rotated, if it has a policy."
          >
            <select
              required
              value={serverId}
              onChange={(e) => {
                setServer(e.target.value);
                setPlan(null);
              }}
            >
              <option value="">Choose…</option>
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {plan && <IncidentView plan={plan} />}
        {count > 0 && !started && (
          <ReasonField value={reason} onChange={setReason} />
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            {started ? "Close" : "Cancel"}
          </button>
          {!plan && (
            <Button
              type="submit"
              className="primary"
              busy={busy}
              busyLabel="Checking…"
              disabled={!serverId}
            >
              Show What Is Affected
            </Button>
          )}
          {count > 0 && !started && (
            <Button
              type="submit"
              className="danger"
              busy={busy}
              busyLabel="Starting…"
              disabled={!!reasonProblem(reason)}
            >
              {count === 1 ? "Rotate 1 Secret" : `Rotate ${count} Secrets`}
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}

/** RotationsTab is every secret's latest rotations. */
export function RotationsTab({
  environments,
}: {
  environments: Environment[];
}) {
  const read = useList<Run[]>("/secret-rotations", {
      keep: "secret-rotations",
    }),
    [open, setOpen] = useState(""),
    [incident, setIncident] = useState(false);
  return (
    <>
      <div className="toolbar" role="group" aria-label="Rotations">
        <button type="button" onClick={() => setIncident(true)}>
          Rotate After an Incident
        </button>
      </div>
      <ListState
        read={read}
        loading="Loading rotations…"
        empty={
          <Empty title="No Rotations Yet">
            Open a secret and set up its rotation.
          </Empty>
        }
      >
        <Panel title="Rotations" flush>
          <RunsTable
            named
            runs={read.data ?? []}
            onOpen={(r) => setOpen(r.id)}
          />
        </Panel>
      </ListState>
      {open && (
        <RunDialog
          key={open}
          id={open}
          onClose={() => {
            setOpen("");
            void read.reload();
          }}
          onChanged={() => void read.reload()}
        />
      )}
      {incident && (
        <IncidentDialog
          environments={environments}
          onClose={() => setIncident(false)}
          onStarted={() => void read.reload()}
        />
      )}
    </>
  );
}
