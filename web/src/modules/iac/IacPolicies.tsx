import { useEffect, useState, type FormEvent } from "react";
import {
  Ban,
  FlaskConical,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  createWaiver,
  loadPolicies,
  loadProjects,
  loadRuns,
  loadWaivers,
  removePolicy,
  revokeWaiver,
  savePolicy,
  testPolicy,
  type Policy,
  type PolicyInput,
  type Project,
  type Run,
  type Waiver,
} from "./api";
import "./iac.css";

const example = `package wmi

# Each deny message fails the policy; warn messages only report.
deny contains msg if {
	some c in input.changes
	c.action == "delete"
	input.environment.name == "production"
	msg := sprintf("%s is destroyed in production", [c.address])
}
`;

/** IacPolicies keeps administrators' Rego policies, which every plan of
 * the environments they name must pass before it is applied, and the
 * waivers that let a failing policy pass in one environment for a while. */
export default function IacPolicies({ admin }: { admin: boolean }) {
  const [policies, setPolicies] = useState<Policy[] | null>(null),
    [waivers, setWaivers] = useState<Waiver[]>([]),
    [projects, setProjects] = useState<Project[]>([]),
    [editing, setEditing] = useState<Policy | "new" | null>(null),
    [waiving, setWaiving] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      const [p, w, pr] = await Promise.all([
        loadPolicies(),
        loadWaivers(),
        loadProjects(),
      ]);
      setPolicies(p);
      setWaivers(w);
      setProjects(pr);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function remove(p: Policy) {
    if (
      !(await confirmAction({
        title: `Remove Policy “${p.name}”?`,
        body: "Plans are no longer checked against it, and its waivers end.",
        confirmLabel: "Remove Policy",
        danger: true,
      }))
    )
      return;
    try {
      await removePolicy(p.id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function revoke(w: Waiver) {
    if (
      !(await confirmAction({
        title: "Revoke This Waiver?",
        body: `${w.policy} blocks applies in ${w.project} · ${w.environment} again when it fails, also for plans already made.`,
        confirmLabel: "Revoke Waiver",
        danger: true,
      }))
    )
      return;
    try {
      await revokeWaiver(w.id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const now = Date.now();
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="INFRASTRUCTURE AS CODE"
        title="IaC Policies"
        description="Rules every plan must pass before it is applied, written in Rego and checked inside Core."
        action={
          <span className="iac-actions">
            <button onClick={() => void load()}>
              <RefreshCw size={16} />
              Refresh
            </button>
            {admin && (
              <button className="primary" onClick={() => setEditing("new")}>
                <Plus size={16} />
                Add Policy
              </button>
            )}
          </span>
        }
      />
      <ErrorBox error={error} />
      <p className="help-text">
        A policy sees a plan&apos;s resource changes with sensitive values
        masked, its cost estimate, the project and the environment. It runs
        inside Core with a time limit and without network access. A project may
        also bring policies in its policy folder: they can only add failures and
        are never waived.
      </p>
      {policies === null ? (
        !error && <p className="muted">Loading policies…</p>
      ) : policies.length === 0 ? (
        <Empty
          title="No Policies"
          action={
            admin && (
              <button className="primary" onClick={() => setEditing("new")}>
                <Plus size={16} />
                Add Policy
              </button>
            )
          }
        >
          Without policies, plans are applied after their Approvals alone.
        </Empty>
      ) : (
        <TableWrap label="Policies">
          <table className="iac-table">
            <thead>
              <tr>
                <th scope="col">Policy</th>
                <th scope="col">Enforcement</th>
                <th scope="col">Environments</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {policies.map((p) => (
                <tr key={p.id}>
                  <td>
                    <strong className="iac-name">{p.name}</strong>
                    <small className="iac-sub">
                      {p.description || `Changed by ${p.updatedBy}`}
                    </small>
                  </td>
                  <td>
                    <span className="iac-tags">
                      {p.enforcement === "deny" ? (
                        <Badge tone="bad">Blocks Applies</Badge>
                      ) : (
                        <Badge tone="warn">Warns Only</Badge>
                      )}
                      {!p.enabled && <Badge tone="neutral">Off</Badge>}
                    </span>
                  </td>
                  <td>
                    {p.environments.length === 0
                      ? "Every Environment"
                      : p.environmentNames.length
                        ? p.environmentNames.join(", ")
                        : "Environments You Cannot See"}
                  </td>
                  <td>
                    {admin && (
                      <span className="iac-actions">
                        <button
                          aria-label={`Edit ${p.name}`}
                          onClick={() => setEditing(p)}
                        >
                          <Pencil size={16} />
                          Edit
                        </button>
                        <button
                          aria-label={`Remove ${p.name}`}
                          onClick={() => void remove(p)}
                        >
                          <Trash2 size={16} />
                          Remove
                        </button>
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <div className="iac-section">
        <header>
          <h3>Waivers</h3>
          {admin && (policies?.length ?? 0) > 0 && (
            <span className="iac-actions">
              <button onClick={() => setWaiving(true)}>
                <Plus size={16} />
                Add Waiver
              </button>
            </span>
          )}
        </header>
        <p>
          A waiver lets one failing policy pass in one environment until a date
          at most 90 days ahead. Administrators add and revoke waivers; each is
          audited.
        </p>
        {waivers.length > 0 && (
          <TableWrap label="Waivers">
            <table className="iac-table">
              <thead>
                <tr>
                  <th scope="col">Policy</th>
                  <th scope="col">Environment</th>
                  <th scope="col">Reason</th>
                  <th scope="col">Until</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {waivers.map((w) => {
                  const active =
                    !w.revokedAt && new Date(w.expiresAt).getTime() > now;
                  return (
                    <tr key={w.id}>
                      <td>{w.policy}</td>
                      <td>
                        {w.project} · {w.environment}
                      </td>
                      <td>
                        {w.reason}
                        <small className="iac-sub">By {w.createdBy}</small>
                      </td>
                      <td>
                        {w.revokedAt ? (
                          <Badge tone="neutral">Revoked</Badge>
                        ) : active ? (
                          formatDateTime(w.expiresAt)
                        ) : (
                          <Badge tone="neutral">Ended</Badge>
                        )}
                      </td>
                      <td>
                        {admin && active && (
                          <button
                            aria-label={`Revoke the waiver of ${w.policy} in ${w.environment}`}
                            onClick={() => void revoke(w)}
                          >
                            <Ban size={16} />
                            Revoke
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
      </div>
      {editing && (
        <PolicyForm
          policy={editing === "new" ? null : editing}
          projects={projects}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {waiving && policies && (
        <WaiverForm
          policies={policies}
          projects={projects}
          onClose={() => setWaiving(false)}
          onSaved={() => {
            setWaiving(false);
            void load();
          }}
        />
      )}
    </section>
  );
}

function PolicyForm({
  policy,
  projects,
  onClose,
  onSaved,
}: {
  policy: Policy | null;
  projects: Project[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState<PolicyInput>(
      policy ?? {
        name: "",
        description: "",
        rego: example,
        enforcement: "deny",
        environments: [],
        enabled: true,
      },
    ),
    [envs, setEnvs] = useState<string[]>(policy?.environments ?? []),
    [runs, setRuns] = useState<Run[]>([]),
    [runId, setRunId] = useState(""),
    [tried, setTried] = useState<{ deny: string[]; warn: string[] } | null>(
      null,
    ),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    loadRuns("", 30)
      .then((r) => {
        const plans = r.filter(
          (x) =>
            x.kind === "plan" &&
            (x.state === "planned" || x.state === "no_changes"),
        );
        setRuns(plans);
        setRunId(plans[0]?.id ?? "");
      })
      .catch(() => setRuns([]));
  }, []);
  async function tryIt() {
    setBusy(true);
    try {
      setTried(await testPolicy(form.rego, runId));
      setError("");
    } catch (e) {
      setTried(null);
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await savePolicy({ ...form, environments: envs }, policy?.id ?? "");
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={policy ? "Edit Policy" : "Add Policy"} onClose={onClose}>
      <form className="iac-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Name" required>
          <input
            required
            maxLength={100}
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            maxLength={500}
            value={form.description}
            onChange={(e) => setForm({ ...form, description: e.target.value })}
          />
        </Field>
        <div className="iac-form-row">
          <Field label="Enforcement" required>
            <select
              value={form.enforcement}
              onChange={(e) =>
                setForm({
                  ...form,
                  enforcement: e.target.value as PolicyInput["enforcement"],
                })
              }
            >
              <option value="deny">Block Applies When It Fails</option>
              <option value="warn">Warn Only</option>
            </select>
          </Field>
        </div>
        <fieldset className="iac-fieldset">
          <legend>Environments</legend>
          <p className="muted">
            The policy checks plans of the environments you tick. None ticked:
            every environment.
          </p>
          {projects.flatMap((p) =>
            (p.environments ?? []).map((e) => (
              <label className="iac-check" key={e.id}>
                <input
                  type="checkbox"
                  checked={envs.includes(e.id)}
                  onChange={(ev) =>
                    setEnvs(
                      ev.target.checked
                        ? [...envs, e.id]
                        : envs.filter((x) => x !== e.id),
                    )
                  }
                />
                <span>
                  {p.name} · {e.name}
                </span>
              </label>
            )),
          )}
        </fieldset>
        <Field
          label="Rego"
          required
          hint="package wmi, with deny and warn rules that give messages. Up to 64 KB; only pure functions of data, strings, numbers, sets, objects, regular expressions and time."
        >
          <textarea
            required
            rows={14}
            spellCheck={false}
            className="iac-code"
            value={form.rego}
            onChange={(e) => setForm({ ...form, rego: e.target.value })}
          />
        </Field>
        <label className="iac-check">
          <input
            type="checkbox"
            checked={form.enabled}
            onChange={(e) => setForm({ ...form, enabled: e.target.checked })}
          />
          <span>Policy Is On</span>
        </label>
        {runs.length > 0 && (
          <div className="iac-form-row">
            <Field label="Try It on a Plan">
              <select value={runId} onChange={(e) => setRunId(e.target.value)}>
                {runs.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.project} · {r.environment} ·{" "}
                    {formatDateTime(r.createdAt)}
                  </option>
                ))}
              </select>
            </Field>
            <div className="iac-actions">
              <button
                type="button"
                disabled={busy || !runId}
                onClick={() => void tryIt()}
              >
                <FlaskConical size={16} />
                Try Policy
              </button>
            </div>
          </div>
        )}
        {tried && (
          <div role="status">
            {tried.deny.length + tried.warn.length === 0 ? (
              <p>The plan passes this policy.</p>
            ) : (
              <ul className="iac-changes">
                {tried.deny.map((m) => (
                  <li key={"d" + m}>
                    <Badge tone="bad">Deny</Badge> {m}
                  </li>
                ))}
                {tried.warn.map((m) => (
                  <li key={"w" + m}>
                    <Badge tone="warn">Warn</Badge> {m}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            {policy ? "Save Policy" : "Add Policy"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function WaiverForm({
  policies,
  projects,
  onClose,
  onSaved,
}: {
  policies: Policy[];
  projects: Project[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const envs = projects.flatMap((p) =>
    (p.environments ?? []).map((e) => ({
      id: e.id,
      label: p.name + " · " + e.name,
    })),
  );
  const [policyId, setPolicyId] = useState(policies[0]?.id ?? ""),
    [environmentId, setEnvironmentId] = useState(envs[0]?.id ?? ""),
    [reason, setReason] = useState(""),
    [days, setDays] = useState(7),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await createWaiver({
        policyId,
        environmentId,
        reason,
        expiresAt: new Date(Date.now() + days * 86400000).toISOString(),
      });
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title="Add Waiver" onClose={onClose}>
      <form className="iac-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Policy" required>
          <select
            required
            value={policyId}
            onChange={(e) => setPolicyId(e.target.value)}
          >
            {policies.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Environment" required>
          <select
            required
            value={environmentId}
            onChange={(e) => setEnvironmentId(e.target.value)}
          >
            {envs.map((e) => (
              <option key={e.id} value={e.id}>
                {e.label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Reason" required hint="5 to 500 characters.">
          <input
            required
            minLength={5}
            maxLength={500}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <Field label="Days" required hint="1 to 90.">
          <input
            type="number"
            required
            min={1}
            max={90}
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          />
        </Field>
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            type="submit"
            disabled={busy || !policyId || !environmentId}
          >
            Add Waiver
          </button>
        </div>
      </form>
    </Modal>
  );
}
