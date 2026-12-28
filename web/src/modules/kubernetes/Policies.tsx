import { Button } from "../../components/Button";
// Policies: Pod Security levels per namespace, the admission rules
// WeManageIt applies to its own writes, Gatekeeper, and the admission
// policies WeManageIt keeps in the cluster.
import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { useKube } from "./Dashboard";
import type { ClusterSettings, Me } from "./Access";
import { CodeOnlyPanel } from "./CodeOnly";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

type Level = "" | "privileged" | "baseline" | "restricted";
const levels: { id: Level; label: string; does: string }[] = [
  { id: "", label: "None", does: "No label; the cluster's default applies." },
  { id: "privileged", label: "Privileged", does: "Anything runs." },
  {
    id: "baseline",
    label: "Baseline",
    does: "No privileged containers, host namespaces, host paths or ports, or added capabilities beyond the defaults.",
  },
  {
    id: "restricted",
    label: "Restricted",
    does: "Baseline, plus non-root users, no privilege escalation, all capabilities dropped and the RuntimeDefault seccomp profile.",
  },
];
const levelLabel = (l: string) => levels.find((x) => x.id === l)?.label ?? l;

type NamespaceSecurity = {
  name: string;
  enforce: Level;
  audit: Level;
  warn: Level;
  pods: number;
  baseline: number;
  restricted: number;
  findings: { pod: string; level: string; issues: string[] }[];
  manage: boolean;
};

type Policy = {
  id: string;
  name: string;
  template: string;
  engine: "vap" | "gatekeeper";
  params: Record<string, string[]>;
  action: "deny" | "warn" | "audit";
  namespaces: string[];
  custom?: string;
  enabled: boolean;
  state: "pending" | "applied" | "waiting" | "error" | "disabled";
  message: string;
  violations: number | null;
  appliedAt: string | null;
};
type Template = {
  id: string;
  name: string;
  description: string;
  params: { name: string; label: string; help: string }[];
};
type PolicyList = {
  policies: Policy[];
  templates: Template[];
  engines: Record<string, { available: boolean; reason?: string }>;
  checkedAt: string | null;
  manage: boolean;
};
type Gatekeeper = {
  installed: boolean;
  managed: boolean;
  version: string;
  available: string;
  controller: string;
  audit: string;
  ready: boolean;
  templates: number;
  installedBy?: string;
  installedAt?: string;
};

const stateTone: Record<Policy["state"], Tone> = {
  applied: "good",
  waiting: "warn",
  error: "bad",
  disabled: "neutral",
  pending: "unknown",
};
const stateWords: Record<Policy["state"], string> = {
  applied: "Applied",
  waiting: "Waiting",
  error: "Not applied",
  disabled: "Switched off",
  pending: "Pending",
};
const engineWords = {
  vap: "Kubernetes admission",
  gatekeeper: "Gatekeeper",
};
const actionWords = { deny: "Refuse", warn: "Warn", audit: "Record only" };

export function PoliciesTab({
  cluster,
  namespaces,
  me,
  settings,
  direct,
  onChanged,
}: {
  cluster: string;
  namespaces: string[];
  me: Me | undefined;
  settings: ClusterSettings | undefined;
  direct: boolean;
  onChanged: () => void;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const [generation, setGeneration] = useState(0);
  const admin = !!me?.admin || !!me?.cluster.includes("manage");
  return (
    <>
      <PodSecurity base={base} direct={direct} generation={generation} />
      {admin && settings && (
        <AdmissionRules
          base={base}
          settings={settings}
          onSaved={() => {
            onChanged();
            setGeneration((g) => g + 1);
          }}
        />
      )}
      {admin && settings && direct && (
        <CodeOnlyPanel
          base={base}
          namespaces={namespaces}
          settings={settings}
          onSaved={onChanged}
        />
      )}
      <Policies
        base={base}
        namespaces={namespaces}
        direct={direct}
        generation={generation}
      />
      <GatekeeperPanel
        base={base}
        admin={admin}
        direct={direct}
        onChanged={() => setGeneration((g) => g + 1)}
      />
    </>
  );
}

function PodSecurity({
  base,
  direct,
  generation,
}: {
  base: string;
  direct: boolean;
  generation: number;
}) {
  const view = useKube<{ namespaces: NamespaceSecurity[]; default: Level }>(
    `${base}/podsecurity`,
    [generation],
  );
  const [editing, setEditing] = useState<NamespaceSecurity | null>(null);
  return (
    <Panel
      title="Pod Security"
      meta={
        view.data?.default
          ? `New namespaces enforce ${levelLabel(view.data.default)}`
          : "Kubernetes Pod Security Standards"
      }
      flush
    >
      {view.error && (
        <p className="inline-error" role="alert">
          {view.error}
        </p>
      )}
      {view.data && (
        <div className="table-scroll" tabIndex={0} aria-label="Pod Security">
          <table>
            <thead>
              <tr>
                <th scope="col">Namespace</th>
                <th scope="col">Enforced</th>
                <th scope="col">Warns / Records</th>
                <th scope="col">Running Pods</th>
                <th scope="col">Would Refuse</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {view.data.namespaces.map((n) => (
                <tr key={n.name}>
                  <th scope="row">{n.name}</th>
                  <td>
                    {n.enforce ? (
                      <Status tone="good">{levelLabel(n.enforce)}</Status>
                    ) : (
                      <span className="muted">Not set</span>
                    )}
                  </td>
                  <td>
                    {[n.warn, n.audit].some(Boolean)
                      ? `${levelLabel(n.warn) || "—"} / ${levelLabel(n.audit) || "—"}`
                      : "—"}
                  </td>
                  <td>{n.pods}</td>
                  <td>
                    {n.restricted === 0 ? (
                      <Status tone="good">Meets restricted</Status>
                    ) : n.baseline === 0 ? (
                      <Status tone="warn">
                        {`${n.restricted} under restricted`}
                      </Status>
                    ) : (
                      <Status tone="bad">
                        {`${n.baseline} under baseline, ${n.restricted} under restricted`}
                      </Status>
                    )}
                  </td>
                  <td>
                    <RowMenu
                      label={`${n.name} Pod Security`}
                      actions={[
                        {
                          label: "Set Levels",
                          onSelect: () => setEditing(n),
                          disabled: !n.manage || !direct,
                          reason: !direct
                            ? "Clusters connected through an agent are read-only"
                            : "Needs a cluster administrator role in the namespace",
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && (
        <LevelsDialog
          base={base}
          ns={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void view.reload();
          }}
        />
      )}
    </Panel>
  );
}

function LevelsDialog({
  base,
  ns,
  onClose,
  onSaved,
}: {
  base: string;
  ns: NamespaceSecurity;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState({
      enforce: ns.enforce,
      warn: ns.warn,
      audit: ns.audit,
    }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const refused =
    form.enforce === "restricted"
      ? ns.findings
      : form.enforce === "baseline"
        ? ns.findings.filter((f) => f.level === "baseline")
        : [];
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`${base}/namespaces/${ns.name}/podsecurity`, "PUT", form);
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const select = (key: "enforce" | "warn" | "audit") => (
    <select
      value={form[key]}
      onChange={(e) => setForm({ ...form, [key]: e.target.value as Level })}
    >
      {levels.map((l) => (
        <option key={l.id} value={l.id}>
          {l.label}
        </option>
      ))}
    </select>
  );
  return (
    <Modal title={`Pod Security for ${ns.name}`} onClose={onClose}>
      <form onSubmit={save}>
        <Field
          helpDoc="kubernetes"
          label="Enforce"
          hint={levels.find((l) => l.id === form.enforce)?.does}
        >
          {select("enforce")}
        </Field>
        <Field label="Warn" hint="People applying workloads see a warning.">
          {select("warn")}
        </Field>
        <Field label="Record" hint="Breaches go to the cluster's audit log.">
          {select("audit")}
        </Field>
        {refused.length > 0 && (
          <div className="kube-impact" role="status">
            <p>
              <Status tone="warn">
                {`${refused.length} running ${refused.length === 1 ? "pod breaks" : "pods break"} this level`}
              </Status>
            </p>
            <p className="muted">
              They keep running, but are refused when they restart elsewhere or
              are replaced. WeManageIt refuses workloads that break it.
            </p>
            <ul>
              {refused.slice(0, 8).map((f) => (
                <li key={f.pod}>
                  <strong>{f.pod}</strong>: {f.issues.slice(0, 2).join("; ")}
                  {f.issues.length > 2 && ` and ${f.issues.length - 2} more`}
                </li>
              ))}
            </ul>
          </div>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Levels
          </button>
        </div>
      </form>
    </Modal>
  );
}

function AdmissionRules({
  base,
  settings,
  onSaved,
}: {
  base: string;
  settings: ClusterSettings;
  onSaved: () => void;
}) {
  const initial = () => ({
    podSecurity: (settings.podSecurity as Level) ?? "",
    requireLimits: !!settings.requireLimits,
    blockLatest: !!settings.blockLatest,
    registries: ((settings.registries as string[]) ?? []).join("\n"),
  });
  const [form, setForm] = useState(initial),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => setForm(initial()), [settings.version]);
  const start = initial();
  const dirty = (Object.keys(form) as (keyof typeof form)[]).some(
    (k) => form[k] !== start[k],
  );
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`${base}/settings`, "PUT", {
        ...settings,
        podSecurity: form.podSecurity,
        requireLimits: form.requireLimits,
        blockLatest: form.blockLatest,
        registries: form.registries
          .split(/\s+/)
          .map((s) => s.trim())
          .filter(Boolean),
      });
      setError("");
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="Admission Rules"
      meta="Checked before WeManageIt applies anything"
    >
      <SettingScope
        scope="instance"
        detail="for this cluster"
        changed={dirty}
      />
      <form onSubmit={save}>
        <Field
          label="Pod Security for new namespaces"
          hint="Enforced in namespaces created from WeManageIt."
        >
          <select
            value={form.podSecurity}
            onChange={(e) =>
              setForm({ ...form, podSecurity: e.target.value as Level })
            }
          >
            {levels.map((l) => (
              <option key={l.id} value={l.id}>
                {l.label}
              </option>
            ))}
          </select>
        </Field>
        <fieldset className="kube-switches">
          <legend className="sr-only">Admission rules</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={form.requireLimits}
              onChange={(e) =>
                setForm({ ...form, requireLimits: e.target.checked })
              }
            />
            <span>
              Containers set CPU and memory limits
              <small>Workloads without limits are refused.</small>
            </span>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={form.blockLatest}
              onChange={(e) =>
                setForm({ ...form, blockLatest: e.target.checked })
              }
            />
            <span>
              Images are pinned
              <HelpTip as="small" doc="kubernetes" section="Admission rules">
                Images need a version tag other than latest, or a digest.
              </HelpTip>
            </span>
          </label>
        </fieldset>
        <Field
          label="Allowed registries"
          keepHint
          hint="One per line, such as ghcr.io/team. Empty allows any; Docker Hub is docker.io."
        >
          <textarea
            rows={3}
            value={form.registries}
            spellCheck={false}
            onChange={(e) => setForm({ ...form, registries: e.target.value })}
          />
        </Field>
        <HelpTip doc="kubernetes" className="muted">
          These rules cover what goes through WeManageIt. To enforce them for
          every client of the cluster, add a policy below.
        </HelpTip>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="submit" disabled={busy || !dirty}>
            Save Rules
          </button>
        </div>
      </form>
    </Panel>
  );
}

function Policies({
  base,
  namespaces,
  direct,
  generation,
}: {
  base: string;
  namespaces: string[];
  direct: boolean;
  generation: number;
}) {
  const view = useKube<PolicyList>(`${base}/policies`, [generation]);
  const [editing, setEditing] = useState<Policy | "new" | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [removing, setRemoving] = useState<Policy | null>(null);
  const data = view.data;
  const manage = !!data?.manage && direct;
  async function reconcile() {
    setBusy(true);
    try {
      await api(`${base}/policies/reconcile`, "POST");
      setError("");
      await view.reload();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function toggle(p: Policy) {
    try {
      await api(`${base}/policies/${p.id}`, "PUT", {
        ...p,
        enabled: !p.enabled,
      });
      setError("");
      await view.reload();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Panel
      title="Admission Policies"
      meta={
        data?.checkedAt ? (
          <Ago at={data.checkedAt} prefix="checked " />
        ) : (
          "Kept in the cluster by WeManageIt"
        )
      }
      action={
        manage && (
          <>
            <button onClick={() => void reconcile()} disabled={busy}>
              <RefreshCw size={16} />
              Reconcile Now
            </button>
            <button className="primary" onClick={() => setEditing("new")}>
              <Plus size={16} />
              Add Policy
            </button>
          </>
        )
      }
      flush
    >
      {(view.error || error) && (
        <p className="inline-error" role="alert">
          {view.error || error}
        </p>
      )}
      {data && data.policies.length === 0 && (
        <p className="panel-note">No policies yet.</p>
      )}
      {data && data.policies.length > 0 && (
        <div className="table-scroll" tabIndex={0} aria-label="Policies">
          <table>
            <thead>
              <tr>
                <th scope="col">Policy</th>
                <th scope="col">Rule</th>
                <th scope="col">Engine</th>
                <th scope="col">On Breach</th>
                <th scope="col">State</th>
                <th scope="col">Violations</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {data.policies.map((p) => (
                <tr key={p.id}>
                  <th scope="row">
                    {p.name}
                    <small className="row-detail">
                      {p.namespaces.length
                        ? p.namespaces.join(", ")
                        : "All namespaces but kube-system"}
                    </small>
                  </th>
                  <td>
                    {data.templates.find((t) => t.id === p.template)?.name ??
                      p.template}
                    {Object.values(p.params).some((v) => v.length > 0) && (
                      <small className="row-detail">
                        {Object.values(p.params).flat().join(", ")}
                      </small>
                    )}
                  </td>
                  <td>{engineWords[p.engine]}</td>
                  <td>{actionWords[p.action]}</td>
                  <td>
                    <Status tone={stateTone[p.state]}>
                      {stateWords[p.state]}
                    </Status>
                    {p.message && (
                      <small className="row-detail">{p.message}</small>
                    )}
                  </td>
                  <td>
                    {p.violations === null
                      ? p.engine === "vap"
                        ? "Not counted"
                        : "—"
                      : p.violations}
                  </td>
                  <td>
                    {manage && (
                      <RowMenu
                        label={`${p.name} actions`}
                        actions={[
                          { label: "Edit", onSelect: () => setEditing(p) },
                          {
                            label: p.enabled ? "Switch Off" : "Switch On",
                            onSelect: () => void toggle(p),
                          },
                          {
                            label: "Delete",
                            danger: true,
                            onSelect: () => setRemoving(p),
                          },
                        ]}
                      />
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && data && (
        <PolicyDialog
          base={base}
          policy={editing === "new" ? null : editing}
          templates={data.templates}
          engines={data.engines}
          namespaces={namespaces}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void view.reload();
          }}
        />
      )}
      {removing && (
        <Modal
          title={`Delete ${removing.name}`}
          onClose={() => setRemoving(null)}
        >
          <p>
            This removes the policy from WeManageIt and its objects from the
            cluster. To stop enforcing it but keep the definition, switch it off
            instead.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(`${base}/policies/${removing.id}`, "DELETE")
                  .then(() => {
                    setRemoving(null);
                    void view.reload();
                  })
                  .catch((err) => {
                    setRemoving(null);
                    setError(message(err));
                  })
              }
            >
              Delete Policy
            </button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

function PolicyDialog({
  base,
  policy,
  templates,
  engines,
  namespaces,
  onClose,
  onSaved,
}: {
  base: string;
  policy: Policy | null;
  templates: Template[];
  engines: PolicyList["engines"];
  namespaces: string[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const firstEngine = engines.vap?.available ? "vap" : "gatekeeper";
  const [form, setForm] = useState({
      name: policy?.name ?? "",
      template: policy?.template ?? "require-limits",
      engine: policy?.engine ?? firstEngine,
      action: policy?.action ?? "deny",
      params: Object.fromEntries(
        Object.entries(policy?.params ?? {}).map(([k, v]) => [k, v.join("\n")]),
      ) as Record<string, string>,
      namespaces: policy?.namespaces ?? [],
      custom: policy?.custom ?? "",
    }),
    [preview, setPreview] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const template = templates.find((t) => t.id === form.template);
  const body = (dryRun: boolean) => ({
    name: form.name,
    template: form.template,
    engine: form.engine,
    action: form.action,
    namespaces: form.namespaces,
    custom: form.custom,
    enabled: policy?.enabled ?? true,
    params: Object.fromEntries(
      Object.entries(form.params).map(([k, v]) => [k, v.split(/\s+/)]),
    ),
    dryRun,
  });
  const url = policy ? `${base}/policies/${policy.id}` : `${base}/policies`;
  const method = policy ? "PUT" : "POST";
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(url, method, body(false));
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  async function showPreview() {
    try {
      const r = await api<{ yaml: string }>(url, method, body(true));
      setPreview(r.yaml);
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  const engine = engines[form.engine];
  return (
    <Modal
      title={policy ? `Edit ${policy.name}` : "Add an Admission Policy"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit}>
        {!policy && (
          <Field label="Name" hint="Lowercase letters, digits and dashes.">
            <input
              value={form.name}
              required
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
          </Field>
        )}
        <Field helpDoc="kubernetes" label="Rule" hint={template?.description}>
          <select
            value={form.template}
            onChange={(e) => {
              setForm({ ...form, template: e.target.value });
              setPreview("");
            }}
          >
            {templates.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
        </Field>
        {template?.params.map((p) => (
          <Field
            helpDoc="kubernetes"
            key={p.name}
            label={p.label}
            hint={p.help}
          >
            <textarea
              rows={3}
              spellCheck={false}
              value={form.params[p.name] ?? ""}
              onChange={(e) =>
                setForm({
                  ...form,
                  params: { ...form.params, [p.name]: e.target.value },
                })
              }
            />
          </Field>
        ))}
        <fieldset className="kube-scope-choice">
          <legend>Engine</legend>
          {(["vap", "gatekeeper"] as const).map((id) => (
            <label className="check" key={id}>
              <input
                type="radio"
                name="engine"
                checked={form.engine === id}
                disabled={!engines[id]?.available}
                onChange={() => setForm({ ...form, engine: id })}
              />
              <span>
                {engineWords[id]}
                <HelpTip
                  as="small"
                  doc="kubernetes"
                  keep={!engines[id]?.available}
                >
                  {engines[id]?.available
                    ? id === "vap"
                      ? "ValidatingAdmissionPolicy, built into Kubernetes 1.30 and later."
                      : "OPA Gatekeeper constraints; violations of running objects are counted."
                    : engines[id]?.reason}
                </HelpTip>
              </span>
            </label>
          ))}
        </fieldset>
        {form.template === "custom" && (
          <Field
            helpDoc="kubernetes"
            label="YAML"
            hint={
              form.engine === "vap"
                ? "ValidatingAdmissionPolicies and their bindings."
                : "ConstraintTemplates and constraints."
            }
          >
            <textarea
              className="mono"
              rows={12}
              spellCheck={false}
              value={form.custom}
              onChange={(e) => setForm({ ...form, custom: e.target.value })}
            />
          </Field>
        )}
        <Field label="On breach">
          <select
            value={form.action}
            onChange={(e) =>
              setForm({ ...form, action: e.target.value as Policy["action"] })
            }
          >
            <option value="deny">Refuse the request</option>
            <option value="warn">Allow it with a warning</option>
            <option value="audit">Allow it and record the breach</option>
          </select>
        </Field>
        <fieldset className="kube-scope-choice">
          <legend>Namespaces</legend>
          <small className="muted">
            None chosen applies the policy everywhere but kube-system.
          </small>
          <ul className="kube-namespace-picks">
            {namespaces.map((ns) => (
              <li key={ns}>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={form.namespaces.includes(ns)}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        namespaces: e.target.checked
                          ? [...form.namespaces, ns]
                          : form.namespaces.filter((x) => x !== ns),
                      })
                    }
                  />
                  {ns}
                </label>
              </li>
            ))}
          </ul>
        </fieldset>
        {preview && <pre className="kube-pre">{preview}</pre>}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            busyLabel="Previewing…"
            type="button"
            onClick={() => showPreview()}
          >
            Preview YAML
          </Button>
          <button
            className="primary"
            disabled={busy || !engine?.available}
            title={engine?.available ? undefined : engine?.reason}
          >
            {policy ? "Save and Apply" : "Add and Apply"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function GatekeeperPanel({
  base,
  admin,
  direct,
  onChanged,
}: {
  base: string;
  admin: boolean;
  direct: boolean;
  onChanged: () => void;
}) {
  const view = useKube<Gatekeeper>(`${base}/gatekeeper`);
  const [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [confirm, setConfirm] = useState(false);
  const g = view.data;
  async function run(method: "POST" | "DELETE") {
    setBusy(true);
    setConfirm(false);
    try {
      await api(`${base}/gatekeeper`, method);
      setError("");
      await view.reload();
      onChanged();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const upgrade = g?.managed && g.version && g.version !== g.available;
  return (
    <Panel
      title="Gatekeeper"
      meta="Open Policy Agent admission controller"
      action={
        admin &&
        direct &&
        g && (
          <>
            {(!g.installed || upgrade) && (
              <button disabled={busy} onClick={() => void run("POST")}>
                {busy
                  ? "Working…"
                  : g.installed
                    ? `Upgrade to ${g.available}`
                    : `Install ${g.available}`}
              </button>
            )}
            {g.managed && (
              <button
                className="danger"
                disabled={busy}
                onClick={() => setConfirm(true)}
              >
                Remove
              </button>
            )}
          </>
        )
      }
    >
      <ErrorBox error={view.error || error} />
      {g && !g.installed && (
        <p className="muted">
          Not installed.
          <HelpTip as="span" doc="kubernetes">
            {" "}
            Gatekeeper enforces policies written in Rego and counts the running
            objects that break them.
          </HelpTip>
        </p>
      )}
      {g?.installed && (
        <Facts
          items={[
            [
              "State",
              <Status key="s" tone={g.ready ? "good" : "warn"}>
                {g.ready ? "Running" : "Starting or degraded"}
              </Status>,
            ],
            ["Version", g.version || "Unknown"],
            ["Controller", g.controller || "Not found"],
            ["Audit", g.audit || "Not found"],
            ["Constraint templates", String(g.templates)],
            [
              "Installed",
              g.managed ? (
                <span key="i">
                  by {g.installedBy}
                  {g.installedAt && (
                    <>
                      {", "}
                      <Ago at={g.installedAt} />
                    </>
                  )}
                </span>
              ) : (
                "Outside WeManageIt"
              ),
            ],
          ]}
        />
      )}
      {confirm && (
        <Modal title="Remove Gatekeeper" onClose={() => setConfirm(false)}>
          <p>
            This deletes Gatekeeper and with it every constraint template and
            constraint in the cluster, including ones made outside WeManageIt.
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(false)}>Cancel</button>
            <Button
              busyLabel="Removing…"
              className="danger"
              onClick={() => run("DELETE")}
            >
              Remove Gatekeeper
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}
