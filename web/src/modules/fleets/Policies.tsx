import { Button } from "../../components/Button";
import { useState, type FormEvent } from "react";
import { Plus, RefreshCw, Save, Trash2, Wrench } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  splitList,
  when,
  type Finding,
  type Group,
  type Policy,
  type Report,
  type Rules,
} from "./shared";
import { HelpTip } from "../../components/HelpTip";

const emptyRules = (): Rules => ({
  registries: { allowed: [], requireDigest: false, forbidLatest: false },
  docker: {
    forbidPrivileged: false,
    forbidHostNamespaces: false,
    forbidBindMounts: false,
    allowedBindPaths: [],
    forbidDevices: false,
    forbidCapabilities: false,
    forbidSysctls: false,
    requireRestartPolicy: false,
    requireMemoryLimit: false,
    requiredLabels: [],
  },
  kubernetes: {
    forbidDefaultNamespace: false,
    allowedNamespaces: [],
    forbidPrivileged: false,
    forbidHostNamespaces: false,
    forbidHostPath: false,
    requireResourceLimits: false,
    requireNonRoot: false,
    allowedServiceTypes: [],
    requiredLabels: [],
  },
  selfService: {
    disabled: false,
    maxPerUser: 0,
    allowedCatalogs: [],
    requireApproval: false,
    namePrefix: "",
  },
});

export default function Policies({
  policies,
  groups,
  onChanged,
}: {
  policies: Policy[];
  groups: Group[];
  onChanged: () => void;
}) {
  const [selected, setSelected] = useState(""),
    [draft, setDraft] = useState<Partial<Policy> | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const p = policies.find((x) => x.id === selected) ?? policies[0];
  const report = p?.report;
  async function check() {
    if (!p) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await api<Report>(`/fleets/policies/${p.id}/check`, "POST");
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remediate() {
    if (!p) return;
    setBusy(true);
    setError("");
    try {
      const r = await api<{ jobs: unknown[] }>(
        `/fleets/policies/${p.id}/remediate`,
        "POST",
      );
      setNotice(
        `Queued ${r.jobs.length} redeployment${r.jobs.length === 1 ? "" : "s"}. Check again once they finish.`,
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const groupNames = (ids: string[]) =>
    ids
      .map((id) => groups.find((g) => g.id === id)?.name ?? "unknown group")
      .join(", ");
  return (
    <div className="tab-panel">
      <section className="rpanel" aria-labelledby="fleet-policies-title">
        <header>
          <h2 id="fleet-policies-title">Governance Policies</h2>
          <button
            className="primary"
            onClick={() =>
              setDraft({
                name: "",
                description: "",
                groupIds: [],
                enforce: false,
                autoRemediate: false,
                rules: emptyRules(),
                version: 0,
              })
            }
          >
            <Plus size={16} aria-hidden />
            New Policy
          </button>
        </header>
        {policies.length === 0 ? (
          <div className="quiet-state">
            <strong>No policies</strong>
            <HelpTip doc="fleets" section="Governance policies">
              Set registry, Docker and Kubernetes rules for groups. Report on
              them first, then enforce them to block deployments that break
              them.
            </HelpTip>
          </div>
        ) : (
          <div className="table-scroll" tabIndex={0} aria-label="Policies">
            <table>
              <thead>
                <tr>
                  <th scope="col">Policy</th>
                  <th scope="col">Groups</th>
                  <th scope="col">Mode</th>
                  <th scope="col">Last Check</th>
                </tr>
              </thead>
              <tbody>
                {policies.map((x) => (
                  <tr key={x.id}>
                    <th scope="row">
                      <button
                        className="row-link"
                        onClick={() => setSelected(x.id)}
                      >
                        {x.name}
                      </button>
                      {x.description && (
                        <span className="row-detail">{x.description}</span>
                      )}
                    </th>
                    <td>{groupNames(x.groupIds)}</td>
                    <td>
                      {x.enforce ? "Enforced" : "Report only"}
                      {x.autoRemediate ? " · remediates drift" : ""}
                    </td>
                    <td>
                      {x.report ? (
                        <span
                          className={
                            "status-text " +
                            (x.report.findings.length + x.report.drift.length
                              ? "warn"
                              : "good")
                          }
                        >
                          {x.report.compliant}/{x.report.environments} compliant
                        </span>
                      ) : (
                        "Not checked"
                      )}
                      {x.checkedAt && (
                        <span className="row-detail">{when(x.checkedAt)}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {p && (
        <section className="rpanel" aria-labelledby="fleet-policy-detail">
          <header>
            <h2 id="fleet-policy-detail">{p.name}</h2>
            <div className="rpanel-aside">
              <button onClick={() => setDraft(p)}>Edit</button>
              <Button
                busyLabel="Checking…"
                onClick={() => check()}
                disabled={busy}
              >
                <RefreshCw size={16} aria-hidden />
                Check Now
              </Button>
              <button
                className="primary"
                onClick={() => void remediate()}
                disabled={busy || !report?.drift.length}
              >
                <Wrench size={16} aria-hidden />
                Remediate Drift
              </button>
            </div>
          </header>
          <ErrorBox error={error} />
          {notice && (
            <p className="panel-note" role="status">
              {notice}
            </p>
          )}
          {!report ? (
            <p className="panel-note">
              Not checked yet. Policies are checked every 5 minutes, or now.
            </p>
          ) : (
            <>
              <p className="panel-note">
                {report.compliant} of {report.environments} environments
                compliant · {report.findings.length} finding
                {report.findings.length === 1 ? "" : "s"} ·{" "}
                {report.drift.length} drifted target
                {report.drift.length === 1 ? "" : "s"} · checked{" "}
                {when(p.checkedAt)}
              </p>
              {report.problems.map((x, i) => (
                <p key={i} className="panel-note">
                  {x}
                </p>
              ))}
              {report.drift.length > 0 && (
                <div className="table-scroll" tabIndex={0} aria-label="Drift">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Environment</th>
                        <th scope="col">Fleet Deployment</th>
                        <th scope="col">Drift</th>
                      </tr>
                    </thead>
                    <tbody>
                      {report.drift.map((d) => (
                        <tr key={d.deploymentId + d.environmentId}>
                          <th scope="row">{d.environment}</th>
                          <td>{d.deployment}</td>
                          <td>
                            {d.state === "changed"
                              ? "Saved Stack changed outside the deployment"
                              : d.state === "missing"
                                ? "Stack removed since it was deployed"
                                : "Never deployed here"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              {report.findings.length > 0 && (
                <FindingTable findings={report.findings} />
              )}
            </>
          )}
        </section>
      )}
      {draft && (
        <PolicyEditor
          draft={draft}
          groups={groups}
          onClose={() => setDraft(null)}
          onSaved={(id) => {
            setDraft(null);
            setSelected(id);
            onChanged();
          }}
        />
      )}
    </div>
  );
}

function FindingTable({
  findings,
}: {
  findings: (Finding & { environment?: string; source?: string })[];
}) {
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Findings">
      <table>
        <thead>
          <tr>
            {findings[0]?.environment !== undefined && (
              <th scope="col">Environment</th>
            )}
            <th scope="col">Where</th>
            <th scope="col">Finding</th>
          </tr>
        </thead>
        <tbody>
          {findings.map((f, i) => (
            <tr key={i}>
              {f.environment !== undefined && (
                <th scope="row">{f.environment}</th>
              )}
              <td>
                {f.source && <span>{f.source}</span>}
                {f.resource && <span className="row-detail">{f.resource}</span>}
              </td>
              <td>{f.message}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Toggle({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="check">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      {label}
    </label>
  );
}

function ListInput({
  label,
  hint,
  value,
  onChange,
}: {
  label: string;
  hint?: string;
  value: string[];
  onChange: (v: string[]) => void;
}) {
  const [text, setText] = useState(value.join(", "));
  return (
    <Field helpDoc="fleets" label={label} hint={hint}>
      <input
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={() => onChange(splitList(text))}
      />
    </Field>
  );
}

function PolicyEditor({
  draft: initial,
  groups,
  onClose,
  onSaved,
}: {
  draft: Partial<Policy>;
  groups: Group[];
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [draft, setDraft] = useState(initial),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false),
    [sample, setSample] = useState({ kind: "compose", text: "" }),
    [tested, setTested] = useState<Finding[] | null>(null);
  const rules = draft.rules ?? emptyRules();
  const set = <K extends keyof Rules>(k: K, v: Partial<Rules[K]>) =>
    setDraft({ ...draft, rules: { ...rules, [k]: { ...rules[k], ...v } } });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const {
        id,
        report: _r,
        checkedAt: _c,
        updatedAt: _u,
        updatedBy: _b,
        ...body
      } = draft as Policy;
      const saved = await api<Policy>(
        id ? "/fleets/policies/" + id : "/fleets/policies",
        id ? "PUT" : "POST",
        body,
      );
      onSaved(saved.id);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function test() {
    try {
      setTested(
        await api<Finding[]>("/fleets/policies/test", "POST", {
          rules,
          ...sample,
        }),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  async function remove() {
    try {
      await api("/fleets/policies/" + draft.id, "DELETE");
      onSaved("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={draft.id ? "Edit Policy" : "New Policy"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save} className="fleet-form">
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={draft.name}
              required
              maxLength={80}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </Field>
          <Field label="Description">
            <input
              value={draft.description}
              maxLength={500}
              onChange={(e) =>
                setDraft({ ...draft, description: e.target.value })
              }
            />
          </Field>
        </div>
        <fieldset className="fleet-checks">
          <legend>Applies to groups</legend>
          {groups.map((g) => (
            <Toggle
              key={g.id}
              label={g.name}
              checked={draft.groupIds?.includes(g.id) ?? false}
              onChange={(on) =>
                setDraft({
                  ...draft,
                  groupIds: on
                    ? [...(draft.groupIds ?? []), g.id]
                    : (draft.groupIds ?? []).filter((x) => x !== g.id),
                })
              }
            />
          ))}
        </fieldset>
        <fieldset className="fleet-checks">
          <legend>Mode</legend>
          <Toggle
            label="Enforce: block Compose deployments, image pulls and catalog deployments that break the rules"
            checked={!!draft.enforce}
            onChange={(enforce) => setDraft({ ...draft, enforce })}
          />
          <Toggle
            label="Remediate drift automatically: redeploy fleet deployment targets that changed"
            checked={!!draft.autoRemediate}
            onChange={(autoRemediate) => setDraft({ ...draft, autoRemediate })}
          />
        </fieldset>
        <fieldset className="fleet-rules">
          <legend>Registries</legend>
          <ListInput
            label="Allowed registries"
            hint="Hosts such as docker.io, ghcr.io or registry.example.org. Empty allows any."
            value={rules.registries.allowed}
            onChange={(allowed) => set("registries", { allowed })}
          />
          <Toggle
            label="Require images pinned by digest"
            checked={rules.registries.requireDigest}
            onChange={(requireDigest) => set("registries", { requireDigest })}
          />
          <Toggle
            label="Forbid the latest tag"
            checked={rules.registries.forbidLatest}
            onChange={(forbidLatest) => set("registries", { forbidLatest })}
          />
        </fieldset>
        <fieldset className="fleet-rules">
          <legend>Docker setup</legend>
          <Toggle
            label="Forbid privileged containers and disabled security profiles"
            checked={rules.docker.forbidPrivileged}
            onChange={(forbidPrivileged) => set("docker", { forbidPrivileged })}
          />
          <Toggle
            label="Forbid host network, PID, IPC, UTS and user namespaces"
            checked={rules.docker.forbidHostNamespaces}
            onChange={(forbidHostNamespaces) =>
              set("docker", { forbidHostNamespaces })
            }
          />
          <Toggle
            label="Forbid bind mounts"
            checked={rules.docker.forbidBindMounts}
            onChange={(forbidBindMounts) => set("docker", { forbidBindMounts })}
          />
          {rules.docker.forbidBindMounts && (
            <ListInput
              label="Except under"
              hint="Absolute host paths bind mounts may still use."
              value={rules.docker.allowedBindPaths}
              onChange={(allowedBindPaths) =>
                set("docker", { allowedBindPaths })
              }
            />
          )}
          <Toggle
            label="Forbid host devices"
            checked={rules.docker.forbidDevices}
            onChange={(forbidDevices) => set("docker", { forbidDevices })}
          />
          <Toggle
            label="Forbid added capabilities"
            checked={rules.docker.forbidCapabilities}
            onChange={(forbidCapabilities) =>
              set("docker", { forbidCapabilities })
            }
          />
          <Toggle
            label="Forbid kernel parameters (sysctls)"
            checked={rules.docker.forbidSysctls}
            onChange={(forbidSysctls) => set("docker", { forbidSysctls })}
          />
          <Toggle
            label="Require a restart policy"
            checked={rules.docker.requireRestartPolicy}
            onChange={(requireRestartPolicy) =>
              set("docker", { requireRestartPolicy })
            }
          />
          <Toggle
            label="Require a memory limit"
            checked={rules.docker.requireMemoryLimit}
            onChange={(requireMemoryLimit) =>
              set("docker", { requireMemoryLimit })
            }
          />
          <ListInput
            label="Required labels"
            value={rules.docker.requiredLabels}
            onChange={(requiredLabels) => set("docker", { requiredLabels })}
          />
        </fieldset>
        <fieldset className="fleet-rules">
          <legend>Kubernetes setup</legend>
          <Toggle
            label="Forbid the default namespace"
            checked={rules.kubernetes.forbidDefaultNamespace}
            onChange={(forbidDefaultNamespace) =>
              set("kubernetes", { forbidDefaultNamespace })
            }
          />
          <ListInput
            label="Allowed namespaces"
            hint="Empty allows any."
            value={rules.kubernetes.allowedNamespaces}
            onChange={(allowedNamespaces) =>
              set("kubernetes", { allowedNamespaces })
            }
          />
          <Toggle
            label="Forbid privileged containers and privilege escalation"
            checked={rules.kubernetes.forbidPrivileged}
            onChange={(forbidPrivileged) =>
              set("kubernetes", { forbidPrivileged })
            }
          />
          <Toggle
            label="Forbid host network, PID and IPC"
            checked={rules.kubernetes.forbidHostNamespaces}
            onChange={(forbidHostNamespaces) =>
              set("kubernetes", { forbidHostNamespaces })
            }
          />
          <Toggle
            label="Forbid hostPath volumes"
            checked={rules.kubernetes.forbidHostPath}
            onChange={(forbidHostPath) => set("kubernetes", { forbidHostPath })}
          />
          <Toggle
            label="Require CPU and memory limits"
            checked={rules.kubernetes.requireResourceLimits}
            onChange={(requireResourceLimits) =>
              set("kubernetes", { requireResourceLimits })
            }
          />
          <Toggle
            label="Require non-root containers"
            checked={rules.kubernetes.requireNonRoot}
            onChange={(requireNonRoot) => set("kubernetes", { requireNonRoot })}
          />
          <ListInput
            label="Allowed Service types"
            hint="ClusterIP, NodePort, LoadBalancer or ExternalName. Empty allows any."
            value={rules.kubernetes.allowedServiceTypes}
            onChange={(allowedServiceTypes) =>
              set("kubernetes", { allowedServiceTypes })
            }
          />
          <ListInput
            label="Required labels"
            value={rules.kubernetes.requiredLabels}
            onChange={(requiredLabels) => set("kubernetes", { requiredLabels })}
          />
        </fieldset>
        <fieldset className="fleet-rules">
          <legend>Self-service guardrails</legend>
          <HelpTip doc="fleets" className="muted">
            Apply to people who are not administrators deploying from the
            application catalog, whether or not the policy is enforced.
          </HelpTip>
          <Toggle
            label="Disable self-service deployments here"
            checked={rules.selfService.disabled}
            onChange={(disabled) => set("selfService", { disabled })}
          />
          <Toggle
            label="Require an administrator's approval"
            checked={rules.selfService.requireApproval}
            onChange={(requireApproval) =>
              set("selfService", { requireApproval })
            }
          />
          <div className="form-grid">
            <Field label="Deployments per person" hint="0 is unlimited.">
              <input
                type="number"
                min={0}
                max={1000}
                value={rules.selfService.maxPerUser}
                onChange={(e) =>
                  set("selfService", { maxPerUser: Number(e.target.value) })
                }
              />
            </Field>
            <Field label="Required name prefix">
              <input
                value={rules.selfService.namePrefix}
                maxLength={20}
                onChange={(e) =>
                  set("selfService", { namePrefix: e.target.value })
                }
              />
            </Field>
          </div>
          <ListInput
            label="Allowed catalogs"
            hint="Catalog names. Empty allows every published catalog."
            value={rules.selfService.allowedCatalogs}
            onChange={(allowedCatalogs) =>
              set("selfService", { allowedCatalogs })
            }
          />
        </fieldset>
        <details className="fleet-test">
          <summary>Test the Rules</summary>
          <select
            aria-label="Definition kind"
            value={sample.kind}
            onChange={(e) => setSample({ ...sample, kind: e.target.value })}
          >
            <option value="compose">Compose file</option>
            <option value="kubernetes">Kubernetes manifest</option>
          </select>
          <textarea
            aria-label="Definition to test"
            rows={6}
            className="mono"
            spellCheck={false}
            value={sample.text}
            onChange={(e) => setSample({ ...sample, text: e.target.value })}
          />
          <Button busyLabel="Testing…" type="button" onClick={() => test()}>
            Test
          </Button>
          {tested &&
            (tested.length === 0 ? (
              <p className="status-text good">No findings.</p>
            ) : (
              <FindingTable findings={tested} />
            ))}
        </details>
        <div className="form-actions">
          {draft.id &&
            (confirm ? (
              <button
                type="button"
                className="danger"
                onClick={() => void remove()}
              >
                Delete {draft.name}
              </button>
            ) : (
              <button type="button" onClick={() => setConfirm(true)}>
                <Trash2 size={16} aria-hidden />
                Delete
              </button>
            ))}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            <Save size={16} aria-hidden />
            {busy ? "Saving…" : "Save Policy"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
