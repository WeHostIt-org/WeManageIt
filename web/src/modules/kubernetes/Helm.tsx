import { Button } from "../../components/Button";
// Helm: chart repositories, installing charts from a repository or Git
// with a values editor and preview, upgrades, drift against the source,
// following and enforcing it, webhooks, and uninstalling.
import { Suspense, lazy, useEffect, useState, type FormEvent } from "react";
import { Copy, Plus, Search } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { Loading, Section, useKube, withNamespace } from "./Dashboard";
import {
  can,
  gitOnly,
  gitOnlyReason,
  type ClusterSettings,
  type Me,
} from "./Access";
import { ReleaseDialog, releaseTone, type Release } from "./Applications";
import { HelpTip } from "../../components/HelpTip";

const CodeEditor = lazy(() => import("../actions/CodeEditor"));

type Repo = {
  id: string;
  name: string;
  url: string;
  oci: boolean;
  username: string;
  hasPassword: boolean;
  version: number;
};
type ChartVersion = {
  repository: string;
  name: string;
  version: string;
  appVersion: string;
  description: string;
  created: string;
  deprecated: boolean;
};
type Source = {
  id?: string;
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
  hookPath?: string;
};
type Drift = {
  source: { kind: string; name: string; reason: string }[];
  cluster: { kind: string; name: string; reason: string }[];
  newer?: string;
  inSync: boolean;
  checked: string;
};

function YamlEditor({
  value,
  onChange,
  label,
}: {
  value: string;
  onChange: (v: string) => void;
  label: string;
}) {
  return (
    <div className="kube-editor">
      <Suspense
        fallback={
          <div className="code-editor-host loading">Loading editor…</div>
        }
      >
        <CodeEditor
          value={value}
          onChange={onChange}
          declarations=""
          language="yaml"
          label={label}
        />
      </Suspense>
    </div>
  );
}

function RepoDialog({
  repo,
  onClose,
  onDone,
}: {
  repo?: Repo;
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
      name: repo?.name ?? "",
      url: repo?.url ?? "",
      username: repo?.username ?? "",
      password: "",
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Modal
      title={repo ? `Change ${repo.name}` : "Add Helm Repository"}
      onClose={onClose}
    >
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          try {
            if (repo)
              await api(`/kubernetes/helm/repositories/${repo.id}`, "PUT", {
                ...form,
                version: repo.version,
              });
            else await api("/kubernetes/helm/repositories", "POST", form);
            onDone();
          } catch (err) {
            setError(message(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <Field label="Name">
          <input
            required
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field
          label="Address"
          hint="Such as https://charts.example.com or oci://registry.example.com/charts."
        >
          <input
            required
            value={form.url}
            onChange={(e) => setForm({ ...form, url: e.target.value.trim() })}
          />
        </Field>
        <div className="form-grid">
          <Field label="Username" hint="Optional.">
            <input
              autoComplete="off"
              value={form.username}
              onChange={(e) => setForm({ ...form, username: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="kubernetes"
            label="Password or token"
            hint={
              repo?.hasPassword ? "Empty keeps the stored one." : "Optional."
            }
          >
            <input
              type="password"
              autoComplete="new-password"
              value={form.password}
              onChange={(e) => setForm({ ...form, password: e.target.value })}
            />
          </Field>
        </div>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {repo ? "Save" : "Add Repository"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ReleaseForm installs a chart or upgrades a release.
function ReleaseForm({
  base,
  namespaces,
  namespace,
  repos,
  admin,
  upgrade,
  repoBlocked,
  onClose,
  onDone,
}: {
  base: string;
  namespaces: string[];
  namespace: string;
  repos: Repo[];
  admin: boolean;
  // repoBlocked reports namespaces that deploy from Git only, where
  // charts must come from a Git folder.
  repoBlocked: (ns: string) => boolean;
  upgrade?: {
    release: Release;
    source: Source | null;
    values: string;
    valuesHidden: boolean;
  };
  onClose: () => void;
  onDone: () => void;
}) {
  const [ns, setNs] = useState(
      upgrade?.release.namespace ?? (namespace || namespaces[0] || ""),
    ),
    [name, setName] = useState(upgrade?.release.name ?? ""),
    [from, setFrom] = useState<"repository" | "git">(
      upgrade?.source?.git ||
        (!upgrade && repoBlocked(namespace || namespaces[0] || ""))
        ? "git"
        : "repository",
    ),
    [repository, setRepository] = useState(
      upgrade?.source?.repository ?? repos[0]?.name ?? "",
    ),
    [query, setQuery] = useState(
      upgrade?.source?.chart ?? upgrade?.release.chart ?? "",
    ),
    [found, setFound] = useState<ChartVersion[]>([]),
    [chart, setChart] = useState(
      upgrade?.source?.chart ?? upgrade?.release.chart ?? "",
    ),
    [versions, setVersions] = useState<ChartVersion[]>([]),
    [version, setVersion] = useState(upgrade?.source?.version ?? ""),
    [git, setGit] = useState(
      upgrade?.source?.git ?? { repository: "", path: "", commit: "" },
    ),
    [gitRepos, setGitRepos] = useState<{ id: string; name: string }[]>([]),
    [values, setValues] = useState(upgrade?.values ?? ""),
    [defaults, setDefaults] = useState(""),
    [reuse, setReuse] = useState(!!upgrade?.valuesHidden),
    [follow, setFollow] = useState(upgrade?.source?.follow ?? false),
    [preview, setPreview] = useState<{
      key: string;
      manifest: string;
      version: string;
      objects: { kind: string; name: string }[];
    } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const repo = repos.find((r) => r.name === repository || r.id === repository);
  useEffect(() => {
    if (admin)
      api<{ id: string; name: string }[]>("/git/repositories")
        .then(setGitRepos)
        .catch(() => setGitRepos([]));
  }, []);
  useEffect(() => {
    if (from !== "repository" || !repo || !chart) return;
    api<ChartVersion[]>(
      `/kubernetes/helm/repositories/${repo.id}/charts/${encodeURIComponent(chart)}`,
    )
      .then((v) => {
        setVersions(v);
        setError("");
      })
      .catch((e) => {
        setVersions([]);
        setError(message(e));
      });
  }, [repo?.id, chart, from]);
  const shownVersion =
    version ||
    versions.find((v) => !v.version.includes("-") && !v.deprecated)?.version ||
    versions[0]?.version ||
    "";
  useEffect(() => {
    if (from !== "repository" || !repo || !chart || !shownVersion) return;
    api<{ values: string }>(
      `/kubernetes/helm/repositories/${repo.id}/charts/${encodeURIComponent(chart)}/values?version=${encodeURIComponent(shownVersion)}`,
    )
      .then((v) => setDefaults(v.values))
      .catch(() => setDefaults(""));
  }, [repo?.id, chart, shownVersion, from]);
  const source = () =>
    from === "git"
      ? {
          git: {
            repository: git.repository,
            path: git.path,
            commit: git.commit,
          },
          follow,
          enforce: upgrade?.source?.enforce ?? false,
        }
      : {
          repository: repo?.name ?? repository,
          chart,
          version,
          follow,
          enforce: upgrade?.source?.enforce ?? false,
        };
  const body = () => ({
    name,
    source: source(),
    values: reuse ? "" : values,
    reuseValues: reuse,
  });
  const key = JSON.stringify([ns, body()]);
  async function search(e?: FormEvent) {
    e?.preventDefault();
    try {
      const r = await api<{ charts: ChartVersion[]; problems: string[] }>(
        `/kubernetes/helm/charts?q=${encodeURIComponent(query)}${repo ? "&repository=" + repo.id : ""}`,
      );
      setFound(r.charts);
      setError(r.problems.join("; "));
    } catch (err) {
      setError(message(err));
    }
  }
  async function send(dry: boolean) {
    setBusy(true);
    try {
      if (dry) {
        const r = await api<{
          manifest: string;
          version: string;
          objects: { kind: string; name: string }[];
        }>(`${base}/namespaces/${ns}/helm/preview`, "POST", body());
        setPreview({ key, ...r });
      } else if (upgrade)
        await api(
          `${base}/namespaces/${ns}/helm/releases/${name}`,
          "PUT",
          body(),
        );
      else await api(`${base}/namespaces/${ns}/helm/releases`, "POST", body());
      setError("");
      if (!dry) onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const stale = preview !== null && preview.key !== key;
  return (
    <Modal
      title={upgrade ? `Upgrade ${upgrade.release.name}` : "Install a Chart"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void send(!preview || stale);
        }}
      >
        <fieldset className="kube-fieldset">
          <legend>Chart</legend>
          {!upgrade && (
            <div
              className="button-row"
              role="radiogroup"
              aria-label="Chart from"
            >
              <button
                type="button"
                aria-pressed={from === "repository"}
                disabled={repoBlocked(ns)}
                title={repoBlocked(ns) ? gitOnlyReason : undefined}
                onClick={() => setFrom("repository")}
              >
                A Repository
              </button>
              <button
                type="button"
                aria-pressed={from === "git"}
                onClick={() => setFrom("git")}
              >
                A Git Folder
              </button>
            </div>
          )}
          {from === "repository" ? (
            <>
              <div className="form-grid">
                <Field label="Repository">
                  <select
                    value={repository}
                    onChange={(e) => setRepository(e.target.value)}
                  >
                    {repos.map((r) => (
                      <option key={r.id} value={r.name}>
                        {r.name} · {r.url}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field
                  label={repo?.oci ? "Chart name" : "Find a chart"}
                  keepHint
                  hint={
                    repo?.oci
                      ? "OCI registries cannot be searched; type the chart's name."
                      : undefined
                  }
                >
                  <span className="kube-search">
                    <input
                      value={query}
                      onChange={(e) => {
                        setQuery(e.target.value);
                        if (repo?.oci) setChart(e.target.value.trim());
                      }}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && !repo?.oci) {
                          e.preventDefault();
                          void search();
                        }
                      }}
                    />
                    {!repo?.oci && (
                      <button
                        type="button"
                        className="icon-button"
                        aria-label="Search charts"
                        onClick={() => void search()}
                      >
                        <Search size={16} aria-hidden="true" />
                      </button>
                    )}
                  </span>
                </Field>
              </div>
              {found.length > 0 && (
                <ul className="kube-chart-list" aria-label="Charts found">
                  {found.map((c) => (
                    <li key={c.repository + c.name}>
                      <button
                        type="button"
                        className="row-link"
                        aria-pressed={c.name === chart}
                        onClick={() => {
                          setChart(c.name);
                          setVersion("");
                          setFound([]);
                          setQuery(c.name);
                        }}
                      >
                        {c.name}
                      </button>
                      <small className="row-detail">
                        {c.version}
                        {c.appVersion ? ` · app ${c.appVersion}` : ""} ·{" "}
                        {c.description}
                      </small>
                    </li>
                  ))}
                </ul>
              )}
              {chart && (
                <Field
                  helpDoc="kubernetes"
                  label="Version"
                  hint={
                    version
                      ? undefined
                      : `Newest stable: ${shownVersion || "unknown"}.`
                  }
                >
                  <select
                    value={version}
                    onChange={(e) => setVersion(e.target.value)}
                  >
                    <option value="">
                      Newest stable{shownVersion ? ` (${shownVersion})` : ""}
                    </option>
                    {versions.map((v) => (
                      <option key={v.version} value={v.version}>
                        {v.version}
                        {v.appVersion ? ` · app ${v.appVersion}` : ""}
                        {v.deprecated ? " · deprecated" : ""}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
            </>
          ) : (
            <div className="form-grid">
              <Field
                helpDoc="kubernetes"
                label="Git repository"
                hint={
                  admin
                    ? undefined
                    : "Its name; you need permission to read it."
                }
              >
                {admin ? (
                  <select
                    required
                    value={git.repository}
                    disabled={!!upgrade}
                    onChange={(e) =>
                      setGit({ ...git, repository: e.target.value })
                    }
                  >
                    <option value="">Choose…</option>
                    {gitRepos.map((r) => (
                      <option key={r.id} value={r.name}>
                        {r.name}
                      </option>
                    ))}
                  </select>
                ) : (
                  <input
                    required
                    value={git.repository}
                    disabled={!!upgrade}
                    onChange={(e) =>
                      setGit({ ...git, repository: e.target.value })
                    }
                  />
                )}
              </Field>
              <Field
                label="Chart folder"
                hint="The folder with Chart.yaml, such as deploy/chart"
              >
                <input
                  required
                  value={git.path}
                  onChange={(e) => setGit({ ...git, path: e.target.value })}
                />
              </Field>
              <Field
                helpDoc="kubernetes"
                label="Pinned commit"
                hint="Optional full SHA. Empty uses the branch's newest commit."
              >
                <input
                  value={git.commit}
                  onChange={(e) =>
                    setGit({ ...git, commit: e.target.value.trim() })
                  }
                />
              </Field>
            </div>
          )}
          <label className="check">
            <input
              type="checkbox"
              checked={follow}
              onChange={(e) => setFollow(e.target.checked)}
            />
            <span>
              Follow new {from === "git" ? "commits" : "chart versions"}
              <HelpTip as="small" doc="kubernetes">
                {from === "git"
                  ? "Without a pinned commit, the release upgrades when the branch moves."
                  : "Without a pinned version, the release upgrades to new stable versions."}
              </HelpTip>
            </span>
          </label>
        </fieldset>
        <fieldset className="kube-fieldset">
          <legend>Release</legend>
          <div className="form-grid">
            <Field label="Namespace">
              <select
                value={ns}
                disabled={!!upgrade}
                onChange={(e) => setNs(e.target.value)}
              >
                {namespaces.map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </select>
            </Field>
            <Field label="Release name">
              <input
                required
                disabled={!!upgrade}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
          </div>
        </fieldset>
        <fieldset className="kube-fieldset">
          <legend>Values</legend>
          {upgrade?.valuesHidden && (
            <label className="check">
              <input
                type="checkbox"
                checked={reuse}
                onChange={(e) => setReuse(e.target.checked)}
              />
              <span>
                Keep the values it was deployed with
                <small>
                  They may hold passwords, so your role does not show them. Off:
                  the values below replace them.
                </small>
              </span>
            </label>
          )}
          {!reuse && (
            <>
              <p className="muted">
                <HelpTip as="span" doc="kubernetes">
                  Only what differs from the chart's defaults.{" "}
                </HelpTip>
                {defaults && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setValues(defaults)}
                  >
                    Start From the Defaults
                  </button>
                )}
              </p>
              <YamlEditor value={values} onChange={setValues} label="Values" />
            </>
          )}
          {defaults && (
            <details className="kube-defaults">
              <summary>The Chart's Default Values</summary>
              <pre className="kube-pre">{defaults}</pre>
            </details>
          )}
        </fieldset>
        {preview && (
          <section className="kube-preview" aria-label="Preview">
            <h3>
              Preview · {preview.version || "Git"}{" "}
              {stale && (
                <Status tone="warn">The form changed since this preview</Status>
              )}
            </h3>
            <p className="muted">
              {preview.objects.map((o) => `${o.kind} ${o.name}`).join(", ") ||
                "The chart rendered no objects."}
            </p>
            <details>
              <summary>Rendered Manifest</summary>
              <pre className="kube-pre">{preview.manifest}</pre>
            </details>
          </section>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            busyLabel="Previewing…"
            type="button"
            disabled={busy || (from === "repository" && !chart)}
            onClick={() => send(true)}
          >
            Preview
          </Button>
          <button
            className="primary"
            disabled={
              busy ||
              !preview ||
              stale ||
              (from === "repository" && repoBlocked(ns))
            }
            title={
              from === "repository" && repoBlocked(ns)
                ? gitOnlyReason
                : !preview || stale
                  ? "Preview the release first"
                  : undefined
            }
          >
            {upgrade ? "Upgrade" : "Install"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function DriftDialog({
  base,
  release,
  onClose,
}: {
  base: string;
  release: Release;
  onClose: () => void;
}) {
  const d = useKube<Drift>(
    `${base}/namespaces/${release.namespace}/helm/releases/${release.name}/drift`,
  );
  return (
    <Modal title={`${release.name} Against Its Source`} onClose={onClose}>
      <Loading error={d.error} ready={!!d.data} what="the source">
        {d.data && (
          <>
            <p>
              {d.data.inSync ? (
                <Status tone="good">
                  In step with its source and the cluster
                </Status>
              ) : (
                <Status tone="warn">Differs</Status>
              )}{" "}
              <Ago at={d.data.checked} prefix="checked " />
            </p>
            {d.data.newer && (
              <p>{d.data.newer} is newer than what is deployed.</p>
            )}
            {[
              ["Source", d.data.source],
              ["Cluster", d.data.cluster],
            ].map(
              ([label, items]) =>
                (items as Drift["source"]).length > 0 && (
                  <Panel
                    key={label as string}
                    title={
                      label === "Source"
                        ? "Differs From the Source"
                        : "Changed in the Cluster"
                    }
                    flush
                  >
                    <ul className="kube-roles">
                      {(items as Drift["source"]).map((i) => (
                        <li key={i.kind + i.name + i.reason}>
                          <strong>
                            {i.kind} {i.name}
                          </strong>
                          <span>{i.reason}</span>
                        </li>
                      ))}
                    </ul>
                  </Panel>
                ),
            )}
          </>
        )}
      </Loading>
    </Modal>
  );
}

function HookDialog({
  base,
  release,
  onClose,
}: {
  base: string;
  release: Release;
  onClose: () => void;
}) {
  const h = useKube<{ path: string; secret: string }>(
    `${base}/namespaces/${release.namespace}/helm/releases/${release.name}/hook`,
  );
  const url = h.data ? location.origin + h.data.path : "";
  return (
    <Modal title={`Webhook for ${release.name}`} onClose={onClose}>
      <Loading error={h.error} ready={!!h.data} what="the webhook">
        <HelpTip doc="kubernetes" className="muted">
          Calling it checks the release against its source at once. Add it to
          your Git repository's push webhooks or your CI.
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

function SourceDialog({
  base,
  release,
  source,
  onClose,
  onDone,
}: {
  base: string;
  release: Release;
  source: Source;
  onClose: () => void;
  onDone: () => void;
}) {
  const [follow, setFollow] = useState(source.follow),
    [enforce, setEnforce] = useState(source.enforce),
    [error, setError] = useState("");
  return (
    <Modal title={`How ${release.name} Follows Its Source`} onClose={onClose}>
      <p className="muted">
        {source.git
          ? `Git ${source.git.repository}:${source.git.path}`
          : `${source.repository}/${source.chart}`}{" "}
        · deployed{" "}
        {source.deployedCommit?.slice(0, 12) || source.deployedVersion}
        {source.lastResult && (
          <>
            {" · last check: "}
            {source.lastResult}
          </>
        )}
      </p>
      <label className="check">
        <input
          type="checkbox"
          checked={follow}
          onChange={(e) => setFollow(e.target.checked)}
        />
        <span>
          Follow new {source.git ? "commits" : "chart versions"}
          <small>
            {(source.git ? source.git.commit : source.version)
              ? "The source is pinned, so nothing newer comes."
              : "Upgrades when something newer appears."}
          </small>
        </span>
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={enforce}
          onChange={(e) => setEnforce(e.target.checked)}
        />
        <span>
          Keep it in step with its source
          <HelpTip as="small" doc="kubernetes">
            Re-applies the deployed version when objects change in the cluster
            or the source renders differently.
          </HelpTip>
        </span>
      </label>
      <p className="muted">Checks act with your role from now on.</p>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          onClick={() =>
            api(
              `${base}/namespaces/${release.namespace}/helm/releases/${release.name}/source`,
              "PUT",
              { follow, enforce },
            )
              .then(onDone)
              .catch((e) => setError(message(e)))
          }
        >
          Save
        </button>
      </div>
    </Modal>
  );
}

export function HelmTab({
  cluster,
  namespace,
  namespaces,
  me,
  settings,
  generation,
}: {
  cluster: string;
  namespace: string;
  namespaces: string[];
  me: Me | undefined;
  settings?: ClusterSettings;
  generation: number;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const releases = useKube<Release[]>(
    withNamespace(`${base}/helm/releases`, namespace),
    [generation],
  );
  const repos = useKube<Repo[]>("/kubernetes/helm/repositories", [generation]);
  const admin = me?.admin ?? false;
  const writable = namespaces.filter((n) => can(me, "deploy", n));
  const [dialog, setDialog] = useState<
    | { kind: "repo"; repo?: Repo }
    | { kind: "install" }
    | {
        kind: "upgrade";
        release: Release;
        source: Source | null;
        values: string;
        valuesHidden: boolean;
      }
    | { kind: "open" | "drift" | "hook"; release: Release }
    | { kind: "source"; release: Release; source: Source }
    | { kind: "uninstall"; release: Release }
    | null
  >(null);
  const [notice, setNotice] = useState("");
  const done = () => {
    setDialog(null);
    void releases.reload();
    void repos.reload();
  };
  const detail = (r: Release) =>
    api<{ source: Source | null; values: string; valuesHidden: boolean }>(
      `${base}/namespaces/${r.namespace}/helm/releases/${r.name}`,
    );
  const actions = (r: Release): RowAction[] => {
    const out: RowAction[] = [
      {
        label: "Open",
        onSelect: () => setDialog({ kind: "open", release: r }),
      },
    ];
    if (!can(me, "deploy", r.namespace)) return out;
    out.push(
      {
        label: "Upgrade",
        onSelect: () =>
          detail(r)
            .then((d) =>
              setDialog({
                kind: "upgrade",
                release: r,
                source: d.source,
                values: d.values,
                valuesHidden: d.valuesHidden && !!d.source,
              }),
            )
            .catch((e) => setNotice(message(e))),
      },
      {
        label: "Check Against Its Source",
        onSelect: () => setDialog({ kind: "drift", release: r }),
      },
      {
        label: "Follow and Keep in Step",
        onSelect: () =>
          detail(r)
            .then((d) =>
              d.source
                ? setDialog({ kind: "source", release: r, source: d.source })
                : setNotice(
                    `${r.name} was not installed with WeManageIt, so it has no recorded source.`,
                  ),
            )
            .catch((e) => setNotice(message(e))),
      },
      {
        label: "Webhook",
        onSelect: () => setDialog({ kind: "hook", release: r }),
      },
      {
        label: "Uninstall",
        danger: true,
        onSelect: () => setDialog({ kind: "uninstall", release: r }),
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
        title="Helm Releases"
        count={releases.data?.length ?? null}
        at={releases.at}
        empty="No Helm releases, or this connection cannot read their Secrets."
        action={
          writable.length > 0 &&
          (repos.data?.length ?? 0) + (admin ? 1 : 0) > 0 && (
            <button
              type="button"
              className="primary"
              onClick={() => setDialog({ kind: "install" })}
            >
              <Plus size={17} aria-hidden="true" />
              Install a Chart
            </button>
          )
        }
      >
        <Loading
          error={releases.error}
          ready={!!releases.data}
          what="Helm releases"
        >
          <div className="table-scroll" tabIndex={0} aria-label="Helm releases">
            <table>
              <thead>
                <tr>
                  <th scope="col">Release</th>
                  <th scope="col">Status</th>
                  <th scope="col">Chart</th>
                  <th scope="col">Revision</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {releases.data?.map((r) => (
                  <tr key={r.namespace + r.name}>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        onClick={() => setDialog({ kind: "open", release: r })}
                      >
                        {r.name}
                      </button>
                      <small className="row-detail">{r.namespace}</small>
                    </th>
                    <td>
                      <Status tone={releaseTone(r.status)}>{r.status}</Status>
                    </td>
                    <td>
                      {r.chart} {r.chartVersion}
                      {r.appVersion && (
                        <small className="row-detail">app {r.appVersion}</small>
                      )}
                    </td>
                    <td>
                      {r.revision}
                      <small className="row-detail">
                        <Ago at={r.updated} />
                      </small>
                    </td>
                    <td>
                      <RowMenu label={r.name} actions={actions(r)} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Loading>
      </Section>
      <Section
        title="Chart Repositories"
        count={repos.data?.length ?? null}
        empty={
          admin
            ? "No repositories yet. Add one to install charts from it."
            : "No repositories. An administrator adds them."
        }
        action={
          admin && (
            <button type="button" onClick={() => setDialog({ kind: "repo" })}>
              <Plus size={17} aria-hidden="true" />
              Add Repository
            </button>
          )
        }
      >
        <Loading error={repos.error} ready={!!repos.data} what="repositories">
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Chart repositories"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Repository</th>
                  <th scope="col">Address</th>
                  <th scope="col">Sign-in</th>
                  {admin && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {repos.data?.map((r) => (
                  <tr key={r.id}>
                    <th scope="row">
                      {r.name}
                      <small className="row-detail">
                        {r.oci ? "OCI registry" : "Chart repository"}
                      </small>
                    </th>
                    <td className="mono-cell">{r.url}</td>
                    <td>
                      {r.username
                        ? `${r.username}${r.hasPassword ? " with a password" : ""}`
                        : "Anonymous"}
                    </td>
                    {admin && (
                      <td>
                        <RowMenu
                          label={r.name}
                          actions={[
                            {
                              label: "Change",
                              onSelect: () =>
                                setDialog({ kind: "repo", repo: r }),
                            },
                            {
                              label: "Remove",
                              danger: true,
                              onSelect: () =>
                                api(
                                  `/kubernetes/helm/repositories/${r.id}`,
                                  "DELETE",
                                )
                                  .then(done)
                                  .catch((e) => setNotice(message(e))),
                            },
                          ]}
                        />
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Loading>
      </Section>
      {dialog?.kind === "repo" && (
        <RepoDialog
          repo={dialog.repo}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {(dialog?.kind === "install" || dialog?.kind === "upgrade") && (
        <ReleaseForm
          base={base}
          namespaces={writable}
          namespace={namespace}
          repos={repos.data ?? []}
          admin={admin}
          repoBlocked={(ns) => gitOnly(settings, me, "helm", ns)}
          upgrade={dialog.kind === "upgrade" ? dialog : undefined}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "open" && (
        <ReleaseDialog
          base={base}
          release={dialog.release}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "drift" && (
        <DriftDialog
          base={base}
          release={dialog.release}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "hook" && (
        <HookDialog
          base={base}
          release={dialog.release}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "source" && (
        <SourceDialog
          base={base}
          release={dialog.release}
          source={dialog.source}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "uninstall" && (
        <Modal
          title={`Uninstall ${dialog.release.name}`}
          onClose={() => setDialog(null)}
        >
          <p>
            helm uninstall removes the release's objects from{" "}
            {dialog.release.namespace}. Volume claims a chart creates through
            StatefulSet templates are kept by Kubernetes; others go with it.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setDialog(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="danger"
              onClick={() =>
                api(
                  `${base}/namespaces/${dialog.release.namespace}/helm/releases/${dialog.release.name}`,
                  "DELETE",
                )
                  .then(done)
                  .catch((e) => setNotice(message(e)))
              }
            >
              Uninstall
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
