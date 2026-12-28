import { Button } from "../../components/Button";
// GitOps: manifests in Git folders synced into the cluster, and the Helm
// releases WeManageIt installed with their sources.
import { useEffect, useState } from "react";
import { Copy, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { Loading, Section, useKube } from "./Dashboard";
import { can, type Me } from "./Access";
import { ChangePreview, type Change } from "./Manifest";
import { HelpTip } from "../../components/HelpTip";

type GitSync = {
  id: string;
  name: string;
  repository: string;
  path: string;
  commit: string;
  namespace: string;
  prune: boolean;
  auto: boolean;
  heal: boolean;
  owner: string;
  lastCommit: string;
  lastCheck: string | null;
  lastResult: string;
  lastLog: string;
  objects: { kind: string; namespace?: string; name: string }[];
  hookPath: string;
};
type GitOps = {
  deployments: GitSync[];
  releases: {
    namespace: string;
    release: string;
    source: {
      repository: string;
      chart: string;
      version: string;
      git: { repository: string; path: string; commit: string } | null;
      follow: boolean;
      enforce: boolean;
      deployedVersion?: string;
      deployedCommit?: string;
      lastCheck?: string;
      lastResult?: string;
      owner?: string;
    };
  }[];
};
type Result = {
  commit: string;
  changes: Change[];
  pruned: { kind: string; namespace?: string; name: string }[];
};

const healthy = (s: GitSync) => s.lastResult.startsWith("Applied");

function SyncDialog({
  base,
  namespaces,
  namespace,
  admin,
  editing,
  onClose,
  onDone,
}: {
  base: string;
  namespaces: string[];
  namespace: string;
  admin: boolean;
  editing?: GitSync;
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
      name: editing?.name ?? "",
      repository: editing?.repository ?? "",
      path: editing?.path ?? "",
      commit: editing?.commit ?? "",
      namespace: editing?.namespace ?? (namespace || namespaces[0] || ""),
      prune: editing?.prune ?? true,
      auto: editing?.auto ?? true,
      heal: editing?.heal ?? false,
    }),
    [repos, setRepos] = useState<{ id: string; name: string }[]>([]),
    [preview, setPreview] = useState<{ key: string; result: Result } | null>(
      null,
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    if (admin)
      api<{ id: string; name: string }[]>("/git/repositories")
        .then(setRepos)
        .catch(() => setRepos([]));
  }, []);
  const key = JSON.stringify(form);
  const stale = preview !== null && preview.key !== key;
  async function send(dry: boolean) {
    setBusy(true);
    try {
      if (dry) {
        const r = await api<Result>(
          `${base}/gitops/preview${editing ? "?sync=" + editing.id : ""}`,
          "POST",
          form,
        );
        setPreview({ key, result: r });
        setError("");
      } else {
        const r = await api<{ problem?: string }>(
          editing ? `${base}/gitops/${editing.id}` : `${base}/gitops`,
          editing ? "PUT" : "POST",
          form,
        );
        if (r.problem)
          setError(`Saved, but the first sync failed: ${r.problem}`);
        else onDone();
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={editing ? `Change ${editing.name}` : "Deploy From Git"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void send(!preview || stale);
        }}
      >
        <p className="muted">
          <HelpTip as="span" doc="kubernetes">
            Every .yaml, .yml and .json manifest in the folder is applied with
            server-side apply.{" "}
          </HelpTip>
          Syncs act with your role from now on.
        </p>
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              value={form.name}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
          </Field>
          <Field label="Namespace" hint="For objects that name none.">
            <select
              value={form.namespace}
              onChange={(e) => setForm({ ...form, namespace: e.target.value })}
            >
              {namespaces.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </select>
          </Field>
          <Field
            helpDoc="kubernetes"
            label="Git repository"
            hint={
              admin ? undefined : "Its name; you need permission to read it."
            }
          >
            {admin ? (
              <select
                required
                value={form.repository}
                onChange={(e) =>
                  setForm({ ...form, repository: e.target.value })
                }
              >
                <option value="">Choose…</option>
                {repos.map((r) => (
                  <option key={r.id} value={r.name}>
                    {r.name}
                  </option>
                ))}
              </select>
            ) : (
              <input
                required
                value={form.repository}
                onChange={(e) =>
                  setForm({ ...form, repository: e.target.value })
                }
              />
            )}
          </Field>
          <Field
            helpDoc="kubernetes"
            label="Folder"
            hint="Such as deploy/production. Empty: the repository's top folder."
          >
            <input
              value={form.path}
              onChange={(e) => setForm({ ...form, path: e.target.value })}
            />
          </Field>
          <Field
            label="Pinned commit"
            hint="Optional full SHA. Empty follows the branch."
          >
            <input
              value={form.commit}
              onChange={(e) =>
                setForm({ ...form, commit: e.target.value.trim() })
              }
            />
          </Field>
        </div>
        <fieldset className="kube-switches">
          <legend className="sr-only">Sync behaviour</legend>
          {(
            [
              [
                "auto",
                "Sync when the branch moves",
                "Checked every 5 minutes and when the webhook is called.",
              ],
              [
                "heal",
                "Re-apply at every check",
                "Undoes changes made in the cluster, even when Git did not change.",
              ],
              [
                "prune",
                "Delete objects removed from Git",
                "Only objects this deployment applied, still labelled with it.",
              ],
            ] as const
          ).map(([k, l, h]) => (
            <label className="check" key={k}>
              <input
                type="checkbox"
                checked={form[k]}
                onChange={(e) => setForm({ ...form, [k]: e.target.checked })}
              />
              <span>
                {l}
                <HelpTip as="small" doc="kubernetes" keep={k === "heal"}>
                  {h}
                </HelpTip>
              </span>
            </label>
          ))}
        </fieldset>
        {preview && (
          <ChangePreview
            key={preview.key}
            changes={preview.result.changes}
            stale={stale ? "The form changed since this preview" : ""}
            extra={
              <p className="muted">
                Commit {preview.result.commit.slice(0, 12)}.
                {preview.result.pruned.length > 0 &&
                  ` Deletes ${preview.result.pruned.map((p) => `${p.kind} ${p.name}`).join(", ")}.`}
              </p>
            }
          />
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            busyLabel="Previewing…"
            type="button"
            disabled={busy}
            onClick={() => send(true)}
          >
            Preview
          </Button>
          <button
            className="primary"
            disabled={busy || !preview || stale}
            title={!preview || stale ? "Preview first" : undefined}
          >
            {editing ? "Save and Sync" : "Create and Sync"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Hook({
  base,
  sync,
  onClose,
}: {
  base: string;
  sync: GitSync;
  onClose: () => void;
}) {
  const h = useKube<{ path: string; secret: string }>(
    `${base}/gitops/${sync.id}/hook`,
  );
  const url = h.data ? location.origin + h.data.path : "";
  return (
    <Modal title={`Webhook for ${sync.name}`} onClose={onClose}>
      <Loading error={h.error} ready={!!h.data} what="the webhook">
        <HelpTip doc="kubernetes" className="muted">
          Calling it syncs the deployment at once. Add it to the repository's
          push webhooks.
        </HelpTip>
        <div className="notice kube-token">
          <code>{url}</code>
          <code>{h.data?.secret}</code>
          <button
            type="button"
            onClick={() =>
              void navigator.clipboard?.writeText(h.data?.secret ?? "")
            }
          >
            <Copy size={16} aria-hidden="true" />
            Copy Secret
          </button>
          <pre>{`GitLab: secret token = the secret\nGitHub, Gitea, Forgejo: content type application/json, secret = the secret\nOther: curl -X POST -H "X-WMI-Token: <secret>" ${url}`}</pre>
        </div>
      </Loading>
    </Modal>
  );
}

export function GitOpsTab({
  cluster,
  namespace,
  namespaces,
  me,
  generation,
}: {
  cluster: string;
  namespace: string;
  namespaces: string[];
  me: Me | undefined;
  generation: number;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const data = useKube<GitOps>(`${base}/gitops`, [generation]);
  const writable = namespaces.filter((n) => can(me, "deploy", n));
  const [dialog, setDialog] = useState<
    | { kind: "create" }
    | { kind: "edit" | "hook" | "remove" | "log"; sync: GitSync }
    | null
  >(null);
  const [notice, setNotice] = useState(""),
    [prune, setPrune] = useState(false);
  const done = () => {
    setDialog(null);
    void data.reload();
  };
  const deployments = (data.data?.deployments ?? []).filter(
    (d) => !namespace || d.namespace === namespace,
  );
  const releases = (data.data?.releases ?? []).filter(
    (r) => !namespace || r.namespace === namespace,
  );
  const actions = (s: GitSync): RowAction[] => {
    const out: RowAction[] = [
      {
        label: "Last Sync",
        onSelect: () => setDialog({ kind: "log", sync: s }),
      },
    ];
    if (can(me, "operate", s.namespace))
      out.push({
        label: "Sync Now",
        onSelect: () =>
          api<Result>(`${base}/gitops/${s.id}/sync`, "POST")
            .then((r) => {
              setNotice(
                `${s.name}: applied ${r.commit.slice(0, 12)}, ${r.changes.filter((c) => c.action !== "unchanged").length} changed, ${r.pruned.length} pruned.`,
              );
              void data.reload();
            })
            .catch((e) => {
              setNotice(message(e));
              void data.reload();
            }),
      });
    if (can(me, "deploy", s.namespace))
      out.push(
        {
          label: "Change",
          onSelect: () => setDialog({ kind: "edit", sync: s }),
        },
        {
          label: "Webhook",
          onSelect: () => setDialog({ kind: "hook", sync: s }),
        },
        {
          label: "Remove",
          danger: true,
          onSelect: () => setDialog({ kind: "remove", sync: s }),
        },
      );
    return out;
  };
  return (
    <>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <Section
        title="Deployments From Git"
        count={data.data ? deployments.length : null}
        at={data.at}
        empty="No GitOps deployments. Deploy a folder of manifests from a Git repository and keep it in step with its branch."
        action={
          writable.length > 0 && (
            <button
              type="button"
              className="primary"
              onClick={() => setDialog({ kind: "create" })}
            >
              <Plus size={17} aria-hidden="true" />
              Deploy From Git
            </button>
          )
        }
      >
        <Loading
          error={data.error}
          ready={!!data.data}
          what="GitOps deployments"
        >
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Deployments from Git"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Deployment</th>
                  <th scope="col">Last Sync</th>
                  <th scope="col">Source</th>
                  <th scope="col">Keeps in Step</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {deployments.map((s) => (
                  <tr key={s.id}>
                    <th scope="row">
                      {s.name}
                      <small className="row-detail">
                        {s.namespace} · {s.objects.length} objects ·{" "}
                        {s.owner || "no owner"}
                      </small>
                    </th>
                    <td>
                      {s.lastCheck ? (
                        <>
                          <Status tone={healthy(s) ? "good" : "bad"}>
                            {s.lastResult || "Not synced"}
                          </Status>
                          <small className="row-detail">
                            <Ago at={s.lastCheck} />
                          </small>
                        </>
                      ) : (
                        <Status tone="unknown">Not synced</Status>
                      )}
                    </td>
                    <td className="mono-cell">
                      {s.repository}:{s.path || "/"}
                      <small className="row-detail">
                        {s.commit
                          ? `pinned ${s.commit.slice(0, 12)}`
                          : `at ${s.lastCommit.slice(0, 12) || "—"}`}
                      </small>
                    </td>
                    <td>
                      {[
                        s.auto && "follows the branch",
                        s.heal && "re-applies",
                        s.prune && "prunes",
                      ]
                        .filter(Boolean)
                        .join(", ") || "Manual syncs only"}
                    </td>
                    <td>
                      <RowMenu label={s.name} actions={actions(s)} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Loading>
      </Section>
      <Panel
        title="Helm Releases with a Source"
        flush
        meta={data.data ? `${releases.length}` : undefined}
      >
        {releases.length === 0 ? (
          <p className="panel-note">No Helm releases with a source.</p>
        ) : (
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Helm releases with a source"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Release</th>
                  <th scope="col">Source</th>
                  <th scope="col">Deployed</th>
                  <th scope="col">Keeps in Step</th>
                </tr>
              </thead>
              <tbody>
                {releases.map((r) => (
                  <tr key={r.namespace + r.release}>
                    <th scope="row">
                      {r.release}
                      <small className="row-detail">{r.namespace}</small>
                    </th>
                    <td className="mono-cell">
                      {r.source.git
                        ? `Git ${r.source.git.repository}:${r.source.git.path}`
                        : `${r.source.repository}/${r.source.chart}`}
                    </td>
                    <td>
                      {r.source.deployedCommit
                        ? r.source.deployedCommit.slice(0, 12)
                        : r.source.deployedVersion}
                      {r.source.lastResult && (
                        <small className="row-detail">
                          {r.source.lastResult}
                        </small>
                      )}
                    </td>
                    <td>
                      {[
                        r.source.follow && "follows",
                        r.source.enforce && "kept in step",
                      ]
                        .filter(Boolean)
                        .join(", ") || "Manual upgrades"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {(dialog?.kind === "create" || dialog?.kind === "edit") && (
        <SyncDialog
          base={base}
          namespaces={writable}
          namespace={namespace}
          admin={me?.admin ?? false}
          editing={dialog.kind === "edit" ? dialog.sync : undefined}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "hook" && (
        <Hook base={base} sync={dialog.sync} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "log" && (
        <Modal
          title={`${dialog.sync.name}: Last Sync`}
          onClose={() => setDialog(null)}
        >
          <p>
            <Status tone={healthy(dialog.sync) ? "good" : "bad"}>
              {dialog.sync.lastResult || "Not synced yet"}
            </Status>
          </p>
          <pre className="kube-pre">{dialog.sync.lastLog || "No changes."}</pre>
        </Modal>
      )}
      {dialog?.kind === "remove" && (
        <Modal
          title={`Remove ${dialog.sync.name}`}
          onClose={() => setDialog(null)}
        >
          <p>
            Syncing stops. Its {dialog.sync.objects.length} objects stay in the
            cluster unless you delete them too.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={prune}
              onChange={(e) => setPrune(e.target.checked)}
            />
            <span>Also delete the objects it applied</span>
          </label>
          <div className="form-actions">
            <button type="button" onClick={() => setDialog(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="danger"
              onClick={() =>
                api(
                  `${base}/gitops/${dialog.sync.id}${prune ? "?prune=true" : ""}`,
                  "DELETE",
                )
                  .then(done)
                  .catch((e) => setNotice(message(e)))
              }
            >
              Remove
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
