import { useEffect, useState, type FormEvent } from "react";
import { GitBranch, Plus, RefreshCw } from "lucide-react";
import MoveDialog from "../moves/MoveDialog";
import RepositoryMove from "./RepositoryMove";
import { editWarning, waitingJobs, type GitJob } from "./editwarning";
import { api, message, type Environment, type Resource } from "../../lib/api";
import {
  Details,
  DetailsEditor,
  useResourceDetails,
} from "../resources/Resources";
import {
  SectionTitle,
  Empty,
  Field,
  Modal,
  ErrorBox,
  Badge,
} from "../../components/ui";
import ActionGroup from "../../components/ActionGroup";
import { TargetScope } from "../../components/ConfirmDialog";
import { ListState, knownCount } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import { JobDialog, type Job } from "../jobs/Executions";
import {
  DeleteUsages,
  UsedBy,
  inUse,
  useUsages,
  usagesFrom,
  type Usages,
} from "./Usages";
import { HelpTip } from "../../components/HelpTip";
type Account = {
  id: string;
  name: string;
  address: string;
  username: string;
  hasToken: boolean;
  hasCA: boolean;
};
type Repo = {
  id: string;
  name: string;
  url: string;
  provider: string;
  accountId: string;
  branch: string;
  commit: string;
  composePath: string;
  environmentId: string;
  project: string;
  webhook: boolean;
  autoDeploy: boolean;
  repositoryFiles: boolean;
  version: number;
  lastCommit: string;
  syncedAt: string;
  /** remote is the address reduced to host/path, to find duplicates. */
  remote?: string;
};
function AccountForm({
  account,
  onClose,
  onSaved,
}: {
  account?: Account;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const f = new FormData(event.currentTarget);
    setBusy(true);
    setError("");
    const payload: Record<string, unknown> = {
      name: f.get("name"),
      address: f.get("address"),
      username: f.get("username"),
    };
    if (f.get("token") || f.get("clearToken"))
      payload.token = f.get("clearToken") ? "" : f.get("token");
    if (f.get("ca") || f.get("clearCA"))
      payload.ca = f.get("clearCA") ? "" : f.get("ca");
    try {
      await api(
        "/git/accounts" + (account ? "/" + account.id : ""),
        account ? "PUT" : "POST",
        payload,
      );
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={account ? "Edit Git Account" : "Add Git Account"}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Account name">
          <input
            name="name"
            required
            maxLength={80}
            defaultValue={account?.name}
            placeholder="Work GitLab"
          />
        </Field>
        <Field
          helpDoc="git"
          label="Account address"
          hint="HTTPS server address, optionally scoped to a group path. Credentials are only sent to repositories under this address."
        >
          <input
            name="address"
            type="url"
            required
            readOnly={!!account}
            defaultValue={account?.address}
            placeholder="https://git.example.org/team"
          />
        </Field>
        <Field label="Git username">
          <input
            name="username"
            defaultValue={account?.username}
            autoComplete="off"
          />
        </Field>
        <Field
          helpDoc="git"
          label="Access token"
          hint={
            account?.hasToken
              ? "Saved. Leave blank to keep it."
              : "Optional for public repositories. Use a token with repository read access."
          }
        >
          <input name="token" type="password" autoComplete="new-password" />
        </Field>
        {account?.hasToken && (
          <label className="git-check">
            <input name="clearToken" type="checkbox" />
            Remove saved token
          </label>
        )}
        <details>
          <summary>Private Certificate Authority</summary>
          <Field
            helpDoc="git"
            label="CA certificate"
            hint={
              account?.hasCA
                ? "Saved. Leave blank to keep it."
                : "Optional PEM CA certificate for a self-hosted server. Certificate verification stays enabled."
            }
          >
            <textarea name="ca" rows={4} spellCheck={false} />
          </Field>
          {account?.hasCA && (
            <label className="git-check">
              <input name="clearCA" type="checkbox" />
              Remove saved CA certificate
            </label>
          )}
        </details>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Account"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
function RepoForm({
  repo,
  accounts,
  environments,
  onClose,
  onSaved,
}: {
  repo?: Repo;
  accounts: Account[];
  environments: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [hook, setHook] = useState(repo?.webhook ?? false);
  const [waiting, setWaiting] = useState(0);
  const saved = repo?.name;
  useEffect(() => {
    if (!saved) return;
    let current = true;
    api<{ items: GitJob[] }>(
      "/jobs?state=pending,running&q=" + encodeURIComponent(saved),
    )
      .then((p) => current && setWaiting(waitingJobs(saved, p.items)))
      .catch(() => {});
    return () => {
      current = false;
    };
  }, [saved]);
  const warning = editWarning(repo, waiting);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api(
        "/git/repositories" + (repo ? "/" + repo.id : ""),
        repo ? "PUT" : "POST",
        {
          name: f.get("name"),
          url: f.get("url"),
          provider: f.get("provider"),
          accountId: f.get("accountId"),
          branch: f.get("branch"),
          commit: f.get("commit"),
          composePath: f.get("composePath"),
          environmentId: f.get("environmentId"),
          project: f.get("project"),
          webhook: hook,
          autoDeploy: hook && f.get("autoDeploy") === "on",
          repositoryFiles: f.get("repositoryFiles") === "on",
          version: repo?.version ?? 0,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={repo ? "Edit Repository" : "Add Repository"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <div className="editor-grid">
          <Field label="Repository name">
            <input
              name="name"
              required
              maxLength={80}
              defaultValue={repo?.name}
              placeholder="Production services"
            />
          </Field>
          <Field label="Provider">
            <select name="provider" defaultValue={repo?.provider ?? "gitlab"}>
              {[
                "gitlab",
                "github",
                "gitea",
                "forgejo",
                "bitbucket",
                "generic",
              ].map((p) => (
                <option key={p} value={p}>
                  {p}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field
          label="Repository URL"
          keepHint
          hint="Direct HTTPS clone URL. No embedded credentials, SSH URLs or redirects."
        >
          <input
            name="url"
            type="url"
            required
            defaultValue={repo?.url}
            placeholder="https://git.example.org/team/services.git"
          />
        </Field>
        <Field label="Git account">
          <select name="accountId" defaultValue={repo?.accountId ?? ""}>
            <option value="">Public repository — no account</option>
            {accounts.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name} · {a.address}
              </option>
            ))}
          </select>
        </Field>
        <div className="editor-grid">
          <Field
            label="Branch"
            hint="Short name, such as main or release/stable."
          >
            <input
              name="branch"
              required
              defaultValue={repo?.branch ?? "main"}
            />
          </Field>
          <Field
            label="Pinned commit"
            keepHint
            hint="Optional full 40-character SHA. A pin overrides the branch and ignores push webhooks."
          >
            <input
              name="commit"
              maxLength={40}
              defaultValue={repo?.commit}
              spellCheck={false}
            />
          </Field>
        </div>
        <Field
          label="Compose file path"
          keepHint
          hint="Optional repository-relative file, such as deploy/compose.yaml. Without the repository's files (below) it must be self-contained and image-based."
        >
          <input
            name="composePath"
            defaultValue={repo?.composePath}
            placeholder="compose.yaml"
          />
        </Field>
        <div className="editor-grid">
          <Field label="Deployment environment">
            <select
              name="environmentId"
              defaultValue={repo?.environmentId ?? ""}
            >
              <option value="">Sync only</option>
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Compose project name">
            <input
              name="project"
              defaultValue={repo?.project}
              placeholder="my-services"
            />
          </Field>
        </div>
        <label className="git-check">
          <input
            name="repositoryFiles"
            type="checkbox"
            defaultChecked={repo?.repositoryFiles}
          />
          Deploy with the repository's files
        </label>
        <HelpTip doc="git" className="editor-hint">
          Keeps the commit's files on the Server, so relative paths and build
          contexts work. Needs an agent run with -projects, or Core's local
          engine.
        </HelpTip>
        <label className="git-check">
          <input
            type="checkbox"
            checked={hook}
            onChange={(e) => setHook(e.target.checked)}
          />
          Enable push webhooks
        </label>
        {hook && (
          <>
            <HelpTip doc="git" className="editor-hint">
              GitHub, GitLab, Gitea and Forgejo push events only. After saving,
              generate a webhook secret from the repository card and configure
              it with your provider.
            </HelpTip>
            <label className="git-check">
              <input
                name="autoDeploy"
                type="checkbox"
                defaultChecked={repo?.autoDeploy}
              />
              Automatically deploy matching pushes to the selected project
            </label>
          </>
        )}
        <div className="notice">
          {warning && warning + " "}A deployment uses the configured project
          name and can update an existing project with that name.
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Repository"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
/** DeleteDialog deletes a repository or account once nothing uses it. It
 * lists what does, kept current, and Delete stays off until the list is
 * empty. */
export function DeleteDialog({
  of,
  id,
  name,
  onClose,
  onDeleted,
  known = null,
}: {
  of: "repositories" | "accounts";
  id: string;
  name: string;
  onClose: () => void;
  onDeleted: () => void;
  /** known is a list already in hand, shown until the fresh one loads. */
  known?: Usages | null;
}) {
  const { usages, error, setUsages } = useUsages(of, id, true, known),
    [busy, setBusy] = useState(false),
    [failed, setFailed] = useState("");
  const what = of === "repositories" ? "repository" : "account";
  async function remove() {
    setBusy(true);
    try {
      await api("/git/" + of + "/" + id, "DELETE");
      onDeleted();
    } catch (e) {
      const refused = usagesFrom(e);
      if (refused) setUsages(refused);
      setFailed(refused && inUse(refused) ? "" : message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        of === "repositories"
          ? targetTitle("Delete", { kind: "Git Repository", names: [name] })
          : targetTitle("Remove", { kind: "Git Account", names: [name] })
      }
      onClose={onClose}
      medium
    >
      <DeleteUsages what={what} usages={usages} error={error} />
      <ErrorBox error={failed} />
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="danger"
          disabled={busy || !usages || inUse(usages)}
          onClick={remove}
        >
          {busy
            ? "Working…"
            : of === "repositories"
              ? "Delete Repository"
              : "Remove Account"}
        </button>
      </div>
    </Modal>
  );
}
export default function GitIntegration({
  environments,
}: {
  environments: Environment[];
}) {
  // Each list shows on its own: repositories do not wait for accounts.
  const accountsRead = useList<Account[]>("/git/accounts"),
    reposRead = useList<Repo[]>("/git/repositories");
  const accounts = accountsRead.data ?? [],
    repos = reposRead.data ?? [];
  const [describing, setDescribing] = useState<Resource | null>(null),
    [error, setError] = useState(""),
    [tab, setTab] = useState("repositories"),
    [account, setAccount] = useState<Account | "new" | null>(null),
    [repo, setRepo] = useState<Repo | "new" | null>(null),
    [job, setJob] = useState(""),
    [moving, setMoving] = useState<Repo | null>(null),
    // rehoming moves what uses a repository; target is a Merge Into's.
    [rehoming, setRehoming] = useState<{ from: Repo; target?: string } | null>(
      null,
    ),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState<{
      kind: string;
      id: string;
      name: string;
    } | null>(null),
    [detail, setDetail] = useState<{ title: string; content: string } | null>(
      null,
    );
  const { details, reload } = useResourceDetails(
    "repository",
    repos.map((r) => r.id).join(),
  );
  async function load() {
    setError("");
    await Promise.all([accountsRead.reload(), reposRead.reload()]);
  }
  // accountName never calls a private repository public because the
  // accounts are still loading.
  const accountName = (id: string) =>
    !id
      ? "Public access"
      : (accounts.find((a) => a.id === id)?.name ??
        (accountsRead.phase === "loading" ? "…" : "Unknown account"));
  async function sync(id: string) {
    setBusy(true);
    try {
      const j = await api<Job>("/git/repositories/" + id + "/sync", "POST");
      setJob(j.id);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function snapshot(r: Repo) {
    try {
      const v = await api<{ commit: string; content: string }>(
        "/git/repositories/" + r.id + "/snapshot",
      );
      setDetail({
        title: r.name + " · synced snapshot",
        content:
          "Commit: " +
          (v.commit || "Not synced") +
          "\n\n" +
          (v.content || "No Compose file saved."),
      });
    } catch (e) {
      setError(message(e));
    }
  }
  async function perform() {
    if (!confirm) return;
    setBusy(true);
    try {
      if (confirm.kind === "deploy") {
        const j = await api<Job>(
          "/git/repositories/" + confirm.id + "/deploy",
          "POST",
        );
        setJob(j.id);
      } else if (confirm.kind === "convert") {
        const v = await api<{ stackId: string; adopted: boolean }>(
          "/git/repositories/" + confirm.id + "/convert",
          "POST",
          { version: repos.find((r) => r.id === confirm.id)?.version ?? 0 },
        );
        setDetail({
          title: "Converted to a Git Stack",
          content:
            (v.adopted
              ? "The saved Stack of the same Server and project now deploys from this repository."
              : "A Git Stack now deploys from this repository.") +
            " Nothing was deployed. Open it under Infrastructure to review its settings and deploy.\n\nThis repository keeps its source settings and webhook address; pushes to it deploy the Git Stack while the Stack's webhook is enabled.",
        });
      } else if (confirm.kind === "secret") {
        const v = await api<{ secret: string; path: string }>(
          "/git/repositories/" + confirm.id + "/webhook-secret",
          "POST",
        );
        setDetail({
          title: "Webhook Setup — Copy the Secret Now",
          content:
            "URL: " +
            window.location.origin +
            v.path +
            "\n\nSecret: " +
            v.secret +
            "\n\nConfigure JSON push events with this secret in your Git provider. The secret is shown once; rotation invalidates the previous secret. Use an externally reachable HTTPS address in production.",
        });
      }
      setConfirm(null);
      await load();
    } catch (e) {
      setError(message(e));
      setConfirm(null);
    } finally {
      setBusy(false);
    }
  }
  // confirmed is the repository a question is about.
  const confirmed = repos.find((r) => r.id === confirm?.id);
  return (
    <>
      <SectionTitle
        helpDoc="git"
        eyebrow="DELIVERY"
        title="Git Repositories"
        description="Your sources, accounts and deployment destinations — in one place."
        action={
          <button
            className="primary"
            onClick={() =>
              tab === "accounts" ? setAccount("new") : setRepo("new")
            }
          >
            <Plus size={18} />
            {tab === "accounts" ? "Add Account" : "Add Repository"}
          </button>
        }
      />
      <div className="toolbar">
        <button
          aria-pressed={tab === "repositories"}
          onClick={() => setTab("repositories")}
        >
          Repositories ({knownCount(reposRead, reposRead.data?.length)})
        </button>
        <button
          aria-pressed={tab === "accounts"}
          onClick={() => setTab("accounts")}
        >
          Accounts ({knownCount(accountsRead, accountsRead.data?.length)})
        </button>
        <button
          aria-label="Refresh Git integration"
          onClick={() => void load()}
        >
          <RefreshCw size={16} />
        </button>
      </div>
      <ErrorBox error={error} />
      <ListState
        read={tab === "repositories" ? reposRead : accountsRead}
        loading={
          <LoadingPlaceholder
            label={
              tab === "repositories"
                ? "Loading repositories…"
                : "Loading accounts…"
            }
            kind="cards"
          />
        }
        empty={
          tab === "repositories" ? (
            <Empty
              title="Connect Your First Repository"
              action={
                <button type="button" onClick={() => setRepo("new")}>
                  Add Repository
                </button>
              }
            >
              No repositories have been added yet.
            </Empty>
          ) : (
            <Empty
              title="Keep Credentials Organized"
              action={
                <button type="button" onClick={() => setAccount("new")}>
                  Add Account
                </button>
              }
            >
              No Git accounts have been saved yet.
            </Empty>
          )
        }
      >
        {tab === "repositories" ? (
          <div className="git-grid">
            {repos.map((r) => (
              <article className="git-card" key={r.id}>
                <div className="git-card-heading">
                  <GitBranch size={23} />
                  <div>
                    <h2>{r.name}</h2>
                    <small>
                      {r.provider} · {accountName(r.accountId)}
                    </small>
                  </div>
                  <Badge>{r.lastCommit ? "Synced" : "Not synced"}</Badge>
                </div>
                <p className="git-address" title={r.url}>
                  {r.url}
                </p>
                {repos
                  .filter(
                    (o) => o.id !== r.id && !!r.remote && o.remote === r.remote,
                  )
                  .map((o) => (
                    <div className="git-same-remote" key={o.id}>
                      <span>Same remote as {o.name}</span>
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => setRehoming({ from: r, target: o.id })}
                      >
                        Merge Into {o.name}
                      </button>
                    </div>
                  ))}
                <Details
                  resource={details[r.id]}
                  onEdit={
                    details[r.id]
                      ? () => setDescribing(details[r.id])
                      : undefined
                  }
                />
                <dl>
                  <dt>Source</dt>
                  <dd>
                    {r.commit ? "Pinned " + r.commit.slice(0, 12) : r.branch}
                  </dd>
                  <dt>Deployment</dt>
                  <dd>
                    {r.environmentId
                      ? r.project +
                        " · " +
                        (environments.find((e) => e.id === r.environmentId)
                          ?.name ?? "Unavailable")
                      : "Sync only"}
                  </dd>
                  <dt>Last commit</dt>
                  <dd className="mono">{r.lastCommit?.slice(0, 12) || "—"}</dd>
                  <dt>Push events</dt>
                  <dd>
                    {r.webhook
                      ? r.commit
                        ? "Ignored while pinned"
                        : r.autoDeploy
                          ? "Sync & deploy"
                          : "Sync only"
                      : "Disabled"}
                  </dd>
                </dl>
                <ActionGroup
                  target={r.name}
                  variant="card"
                  main={[
                    ...(r.environmentId
                      ? [
                          {
                            label: "Deploy",
                            primary: true,
                            disabled: busy,
                            onSelect: () =>
                              setConfirm({
                                kind: "deploy",
                                id: r.id,
                                name: r.name,
                              }),
                          },
                        ]
                      : []),
                    {
                      label: "Sync",
                      disabled: busy,
                      onSelect: () => sync(r.id),
                    },
                  ]}
                  more={[
                    { label: "Edit", onSelect: () => setRepo(r) },
                    {
                      label: "Snapshot",
                      onSelect: () => void snapshot(r),
                    },
                    ...(r.environmentId
                      ? [
                          {
                            label: "Move",
                            disabled: busy,
                            onSelect: () => setMoving(r),
                          },
                          {
                            label: "Convert to Git Stack",
                            disabled: busy,
                            onSelect: () =>
                              setConfirm({
                                kind: "convert",
                                id: r.id,
                                name: r.name,
                              }),
                          },
                        ]
                      : []),
                    ...(repos.length > 1
                      ? [
                          {
                            label: "Move Everything to Another Repository",
                            onSelect: () => setRehoming({ from: r }),
                          },
                        ]
                      : []),
                    ...(r.webhook
                      ? [
                          {
                            label: "New Webhook Secret",
                            danger: true,
                            onSelect: () =>
                              setConfirm({
                                kind: "secret",
                                id: r.id,
                                name: r.name,
                              }),
                          },
                        ]
                      : []),
                    {
                      label: "Delete",
                      danger: true,
                      onSelect: () =>
                        setConfirm({
                          kind: "repository",
                          id: r.id,
                          name: r.name,
                        }),
                    },
                  ]}
                />
                <UsedBy id={r.id} />
              </article>
            ))}
          </div>
        ) : (
          <div className="git-grid">
            {accounts.map((a) => (
              <article className="git-card" key={a.id}>
                <h2>{a.name}</h2>
                <p className="git-address" title={a.address}>
                  {a.address}
                </p>
                <p>
                  {a.username || "Public access"} ·{" "}
                  {a.hasToken ? "Token saved" : "No token"}
                  {a.hasCA ? " · Custom CA" : ""}
                </p>
                <ActionGroup
                  target={a.name}
                  variant="card"
                  main={[
                    { label: "Edit Account", onSelect: () => setAccount(a) },
                  ]}
                  more={[
                    {
                      label: "Remove Account",
                      danger: true,
                      onSelect: () =>
                        setConfirm({ kind: "account", id: a.id, name: a.name }),
                    },
                  ]}
                />
              </article>
            ))}
          </div>
        )}
      </ListState>
      {account && (
        <AccountForm
          account={account === "new" ? undefined : account}
          onClose={() => setAccount(null)}
          onSaved={() => {
            setAccount(null);
            void load();
          }}
        />
      )}
      {describing && (
        <DetailsEditor
          resource={describing}
          onClose={() => setDescribing(null)}
          onSaved={() => void reload()}
        />
      )}
      {repo && (
        <RepoForm
          repo={repo === "new" ? undefined : repo}
          accounts={accounts}
          environments={environments}
          onClose={() => setRepo(null)}
          onSaved={() => {
            setRepo(null);
            void load();
          }}
        />
      )}
      {moving && (
        <MoveDialog
          target={{ kind: "git", id: moving.id }}
          name={moving.name}
          sourceId={moving.environmentId}
          environments={environments}
          onClose={() => setMoving(null)}
          onQueued={(id) => {
            setMoving(null);
            setJob(id);
          }}
        />
      )}
      {rehoming && (
        <RepositoryMove
          from={rehoming.from}
          target={rehoming.target}
          onClose={() => setRehoming(null)}
          onMoved={() => void load()}
        />
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      {detail && (
        <Modal title={detail.title} onClose={() => setDetail(null)} wide>
          <pre className="log-output">{detail.content}</pre>
        </Modal>
      )}
      {(confirm?.kind === "repository" || confirm?.kind === "account") && (
        <DeleteDialog
          of={confirm.kind === "account" ? "accounts" : "repositories"}
          id={confirm.id}
          name={confirm.name}
          onClose={() => setConfirm(null)}
          onDeleted={() => {
            setConfirm(null);
            void load();
          }}
        />
      )}
      {confirm &&
        confirm.kind !== "repository" &&
        confirm.kind !== "account" && (
          <Modal
            title={
              confirm.kind === "deploy"
                ? `Deploy “${confirm.name}” From Git?`
                : confirm.kind === "convert"
                  ? `Convert “${confirm.name}” to a Git Stack?`
                  : `Generate a New Webhook Secret for “${confirm.name}”?`
            }
            onClose={() => setConfirm(null)}
          >
            {confirm.kind === "deploy" && confirmed && (
              <TargetScope
                target={{
                  kind: "Compose project",
                  names: [confirmed.project],
                  on: environments.find((e) => e.id === confirmed.environmentId)
                    ?.name,
                }}
              />
            )}
            <p>
              {confirm.kind === "deploy"
                ? "This fetches the configured branch or pinned commit and deploys its Compose file. It may change running services and remove orphan services in the target project."
                : confirm.kind === "convert"
                  ? "The deployment becomes a Git Stack with the same Server, project and Compose file, so it gains several Compose files, an environment, webhooks and image updates. A saved Stack of the same project is adopted and its editor files are replaced; its environment, shared values and update policy are kept. This repository's automation and deploy triggers move to the Stack. Git Stacks always deploy with the repository's files. Nothing is deployed now."
                  : "Any previous secret stops working immediately. Update your provider with the new secret before sending more events."}
            </p>
            <div className="form-actions">
              <button onClick={() => setConfirm(null)}>Cancel</button>
              <button
                className={confirm.kind === "secret" ? "danger" : "primary"}
                disabled={busy}
                onClick={perform}
              >
                {busy
                  ? "Working…"
                  : confirm.kind === "deploy"
                    ? "Deploy"
                    : confirm.kind === "convert"
                      ? "Convert to Git Stack"
                      : "Generate New Secret"}
              </button>
            </div>
          </Modal>
        )}
    </>
  );
}
