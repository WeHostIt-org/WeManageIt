import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { GitBranch, Plus, Rocket, Save, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { useLive } from "../../lib/live";
import { JobDialog } from "../jobs/Executions";
import {
  ExecutionState,
  TargetPicker,
  VariablesField,
  when,
  type Deployment,
  type FleetPlan,
  type Group,
} from "./shared";
import { HelpTip } from "../../components/HelpTip";
import { AIHelpButton } from "../ai/assistant/AIHelp";

type Repo = { id: string; name: string };
const blank = (): Partial<Deployment> => ({
  name: "",
  description: "",
  project: "",
  groupIds: [],
  environmentIds: [],
  source: "inline",
  compose:
    "services:\n  app:\n    image: nginx:1.29\n    environment:\n      SITE: ${WMI_ENVIRONMENT}\n",
  repositoryId: "",
  file: "compose.yaml",
  configDir: "",
  variables: {},
  autoReconcile: false,
  version: 0,
});

const actionLabels: Record<string, string> = {
  create: "Create",
  update: "Update",
  unchanged: "Unchanged",
  blocked: "Blocked",
};

export default function Deployments({
  deployments,
  groups,
  environments,
  admin,
  onChanged,
}: {
  deployments: Deployment[];
  groups: Group[];
  environments: Environment[];
  admin: boolean;
  onChanged: () => void;
}) {
  const [selected, setSelected] = useState(""),
    [draft, setDraft] = useState<Partial<Deployment> | null>(null),
    [plan, setPlan] = useState<FleetPlan | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [job, setJob] = useState("");
  const d = deployments.find((x) => x.id === selected) ?? deployments[0];
  useEffect(() => {
    setPlan(null);
    setNotice("");
    setError("");
  }, [d?.id]);
  // The deployments come from the parent: it reloads them.
  useLive(
    ["api:/fleets/deployments", ...(job ? [`job:${job}`] : [])],
    onChanged,
  );
  async function review() {
    if (!d) return;
    setBusy(true);
    setError("");
    try {
      setPlan(await api<FleetPlan>(`/fleets/deployments/${d.id}/plan`));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function deploy(redeploy = false) {
    if (!d) return;
    setBusy(true);
    setError("");
    try {
      const started = await api<{ jobs: unknown[]; skipped: unknown[] }>(
        `/fleets/deployments/${d.id}/deploy`,
        "POST",
        { redeploy, commit: plan?.commit ?? "" },
      );
      setNotice(
        `Queued ${started.jobs.length} deployment${started.jobs.length === 1 ? "" : "s"}` +
          (started.skipped.length
            ? `; skipped ${started.skipped.length}.`
            : "."),
      );
      setPlan(null);
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const groupName = (id: string) =>
    groups.find((g) => g.id === id)?.name ?? "unknown group";
  const envName = (id: string) =>
    environments.find((e) => e.id === id)?.name ?? "unknown";
  return (
    <div className="tab-panel">
      <section className="rpanel" aria-labelledby="fleet-deployments-title">
        <header>
          <h2 id="fleet-deployments-title">Fleet Deployments</h2>
          {admin && (
            <button className="primary" onClick={() => setDraft(blank())}>
              <Plus size={16} aria-hidden />
              New Deployment
            </button>
          )}
        </header>
        {deployments.length === 0 ? (
          <div className="quiet-state">
            <strong>No fleet deployments</strong>
            <HelpTip doc="fleets" section="Fleet deployments">
              Put one Compose definition on every environment of a group, with
              per-group and per-device variables.
            </HelpTip>
          </div>
        ) : (
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Fleet deployments"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Deployment</th>
                  <th scope="col">Targets</th>
                  <th scope="col">Source</th>
                  <th scope="col">Environments</th>
                </tr>
              </thead>
              <tbody>
                {deployments.map((x) => {
                  const failed = x.targets.filter(
                    (t) => t.state === "failed",
                  ).length;
                  return (
                    <tr key={x.id}>
                      <th scope="row">
                        <button
                          className="row-link"
                          onClick={() => setSelected(x.id)}
                        >
                          {x.name}
                        </button>
                        <span className="row-detail">
                          Compose project {x.project}
                        </span>
                      </th>
                      <td>
                        {[
                          ...x.groupIds.map(groupName),
                          ...x.environmentIds.map(envName),
                        ].join(", ")}
                      </td>
                      <td>
                        {x.source === "git" ? (
                          <span className="status-text neutral">
                            <GitBranch size={16} aria-hidden />
                            {x.file}
                            {x.autoReconcile ? " · reconciled" : ""}
                          </span>
                        ) : (
                          "Inline"
                        )}
                      </td>
                      <td>
                        {x.targets.length} deployed
                        {failed > 0 && (
                          <span className="row-detail">
                            {failed} failed last time
                          </span>
                        )}
                        {failed > 0 && (
                          <AIHelpButton
                            kind="error"
                            node="infrastructure/fleets"
                            title={x.name}
                            item={{
                              kind: "deployment",
                              id: x.id,
                              name: x.name,
                            }}
                            error={`The deployment ${x.name} failed on ${failed} of ${x.targets.length} Servers.`}
                            details={Object.fromEntries(
                              x.targets
                                .filter((t) => t.state === "failed")
                                .slice(0, 20)
                                .map((t) => [
                                  t.environment,
                                  `failed${t.jobId ? `, run ${t.jobId}` : ""}`,
                                ]),
                            )}
                          />
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {d && (
        <section className="rpanel" aria-labelledby="fleet-deployment-detail">
          <header>
            <h2 id="fleet-deployment-detail">{d.name}</h2>
            <div className="rpanel-aside">
              {admin && <button onClick={() => setDraft(d)}>Edit</button>}
              <button onClick={() => void review()} disabled={busy}>
                Review Changes
              </button>
              <Button
                busyLabel="Deploying…"
                className="primary"
                disabled={busy || !plan}
                onClick={() => deploy()}
              >
                <Rocket size={16} aria-hidden />
                Deploy Changes
              </Button>
            </div>
          </header>
          <ErrorBox error={error} />
          {notice && (
            <p className="panel-note" role="status">
              {notice}
            </p>
          )}
          {d.description && <p className="panel-note">{d.description}</p>}
          {plan ? (
            <>
              <p className="panel-note">
                {Object.entries(plan.summary)
                  .map(
                    ([k, n]) => `${n} ${actionLabels[k]?.toLowerCase() ?? k}`,
                  )
                  .join(" · ")}
                {plan.commit && ` · commit ${plan.commit.slice(0, 10)}`}.{" "}
                <HelpTip as="span" doc="fleets">
                  Review each environment, then deploy. Unchanged environments
                  are skipped; blocked ones never run.
                </HelpTip>
              </p>
              <div className="table-scroll" tabIndex={0} aria-label="Plan">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Environment</th>
                      <th scope="col">Change</th>
                      <th scope="col">Details</th>
                    </tr>
                  </thead>
                  <tbody>
                    {plan.targets.map((t) => (
                      <tr key={t.environmentId}>
                        <th scope="row">{t.environment}</th>
                        <td>
                          <span
                            className={
                              "status-text " +
                              (t.action === "blocked"
                                ? "bad"
                                : t.action === "unchanged"
                                  ? "neutral"
                                  : "warn")
                            }
                          >
                            {actionLabels[t.action]}
                          </span>
                        </td>
                        <td>
                          {t.problem && (
                            <span className="row-detail">{t.problem}</span>
                          )}
                          {t.findings.map((f, i) => (
                            <span key={i} className="row-detail">
                              {f.resource}: {f.message}
                            </span>
                          ))}
                          {t.missing.length > 0 && (
                            <span className="row-detail">
                              Left for Compose: {t.missing.join(", ")}
                            </span>
                          )}
                          {t.diff && (
                            <details>
                              <summary>Show Diff</summary>
                              <pre className="fleet-diff">{t.diff}</pre>
                            </details>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          ) : (
            <>
              <p className="panel-note">
                Last deployed{" "}
                {when(
                  d.targets
                    .map((t) => t.deployedAt)
                    .filter(Boolean)
                    .sort()
                    .pop(),
                )}
                {d.commit && ` from commit ${d.commit.slice(0, 10)}`}
                {d.autoReconcile &&
                  d.reconciledAt &&
                  ` · reconciled ${when(d.reconciledAt)}`}
              </p>
              {d.targets.length > 0 && (
                <div className="table-scroll" tabIndex={0} aria-label="Targets">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Environment</th>
                        <th scope="col">Last execution</th>
                        <th scope="col">Deployed</th>
                      </tr>
                    </thead>
                    <tbody>
                      {d.targets.map((t) => (
                        <tr key={t.environmentId}>
                          <th scope="row">{t.environment}</th>
                          <td>
                            {t.jobId && admin ? (
                              <button
                                className="row-link"
                                onClick={() => setJob(t.jobId!)}
                              >
                                <ExecutionState state={t.state} />
                              </button>
                            ) : (
                              <ExecutionState state={t.state} />
                            )}
                          </td>
                          <td>
                            {when(t.deployedAt)}
                            {t.deployedBy && (
                              <span className="row-detail">
                                by {t.deployedBy}
                              </span>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          )}
        </section>
      )}
      {draft && (
        <DeploymentEditor
          draft={draft}
          groups={groups}
          environments={environments}
          onClose={() => setDraft(null)}
          onSaved={(id) => {
            setDraft(null);
            setSelected(id);
            onChanged();
          }}
        />
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </div>
  );
}

function DeploymentEditor({
  draft: initial,
  groups,
  environments,
  onClose,
  onSaved,
}: {
  draft: Partial<Deployment>;
  groups: Group[];
  environments: Environment[];
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [draft, setDraft] = useState(initial),
    [repos, setRepos] = useState<Repo[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false);
  useEffect(() => {
    api<Repo[]>("/git/repositories")
      .then(setRepos)
      .catch(() => setRepos([]));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const {
        id,
        targets: _t,
        updatedAt: _u,
        updatedBy: _b,
        commit: _c,
        reconciledAt: _r,
        ...body
      } = draft as Deployment;
      const saved = await api<Deployment>(
        id ? "/fleets/deployments/" + id : "/fleets/deployments",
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
  async function remove() {
    try {
      await api("/fleets/deployments/" + draft.id, "DELETE");
      onSaved("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={draft.id ? "Edit Fleet Deployment" : "New Fleet Deployment"}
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
          <Field
            label="Compose project"
            hint="The Stack name on every environment."
          >
            <input
              value={draft.project}
              required
              pattern="[a-z0-9][a-z0-9_-]*"
              onChange={(e) => setDraft({ ...draft, project: e.target.value })}
            />
          </Field>
        </div>
        <Field label="Description">
          <input
            value={draft.description}
            maxLength={500}
            onChange={(e) =>
              setDraft({ ...draft, description: e.target.value })
            }
          />
        </Field>
        <TargetPicker
          groups={groups}
          environments={environments}
          groupIds={draft.groupIds ?? []}
          environmentIds={draft.environmentIds ?? []}
          only={(e) => e.kind !== "kubernetes"}
          onChange={(groupIds, environmentIds) =>
            setDraft({ ...draft, groupIds, environmentIds })
          }
        />
        <fieldset className="terminal-choice">
          <legend>Definition</legend>
          <label>
            <input
              type="radio"
              checked={draft.source === "inline"}
              onChange={() => setDraft({ ...draft, source: "inline" })}
            />
            Inline
          </label>
          <label>
            <input
              type="radio"
              checked={draft.source === "git"}
              onChange={() => setDraft({ ...draft, source: "git" })}
            />
            From Git
          </label>
        </fieldset>
        {draft.source === "git" ? (
          <>
            <div className="form-grid">
              <Field label="Repository">
                <select
                  value={draft.repositoryId}
                  required
                  onChange={(e) =>
                    setDraft({ ...draft, repositoryId: e.target.value })
                  }
                >
                  <option value="">Choose…</option>
                  {repos.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Compose file">
                <input
                  value={draft.file}
                  required
                  onChange={(e) => setDraft({ ...draft, file: e.target.value })}
                />
              </Field>
            </div>
            <Field
              helpDoc="fleets"
              label="Configuration directory"
              hint="Optional. groups/<group>.env and devices/<environment>.env in this directory are layered over the variables below."
            >
              <input
                value={draft.configDir}
                placeholder="fleet"
                onChange={(e) =>
                  setDraft({ ...draft, configDir: e.target.value })
                }
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={draft.autoReconcile}
                onChange={(e) =>
                  setDraft({ ...draft, autoReconcile: e.target.checked })
                }
              />
              Reconcile automatically: deploy when the branch moves or an
              environment drifts (checked every 5 minutes)
            </label>
          </>
        ) : (
          <Field
            helpDoc="fleets"
            label="Compose definition"
            hint="${NAME} and ${NAME:-default} are filled in per environment; unknown names are left for Compose."
          >
            <textarea
              rows={10}
              spellCheck={false}
              className="mono"
              value={draft.compose}
              required
              onChange={(e) => setDraft({ ...draft, compose: e.target.value })}
            />
          </Field>
        )}
        <VariablesField
          label="Deployment variables"
          value={draft.variables ?? {}}
          onChange={(variables) => setDraft({ ...draft, variables })}
          hint="Defaults for every environment. Group and device variables override them."
        />
        <div className="form-actions">
          {draft.id &&
            (confirm ? (
              <button
                type="button"
                className="danger"
                onClick={() => void remove()}
              >
                Forget {draft.name}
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
            {busy ? "Saving…" : "Save Deployment"}
          </button>
        </div>
        {draft.id && confirm && (
          <p className="muted">
            Deleting forgets the deployment. Saved Stacks and running services
            on its environments stay as they are.
          </p>
        )}
      </form>
    </Modal>
  );
}
