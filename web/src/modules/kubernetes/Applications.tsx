// Applications: workloads as applications grouped into stacks, created
// and changed with the guided form or YAML, inspected with their objects,
// pods and webhooks, and Helm releases.
import { Fragment, useState, type FormEvent } from "react";
import { Copy, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import {
  Loading,
  Section,
  stateTone,
  useKube,
  withNamespace,
  type WorkloadState,
} from "./Dashboard";
import {
  can,
  type Me,
  gitOnly,
  gitOnlyReason,
  type ClusterSettings,
} from "./Access";
import { ManifestDialog } from "./Manifest";
import { AppForm, type AppSpec } from "./AppForm";
import { PodTable, type KubePodRow } from "./Kubernetes";
import type { Detail } from "../../lib/workspaces";
import { HelpTip } from "../../components/HelpTip";

type Application = {
  name: string;
  namespace: string;
  stack?: string;
  kind: string;
  images: string[];
  state: WorkloadState;
  status: string;
  ready: number;
  desired: number;
  services: string[];
  urls: string[];
  manager?: string;
  editable: boolean;
  created: string;
};
type Webhook = {
  id: string;
  action: "restart" | "image";
  anyImage: boolean;
  createdBy: string;
  createdAt: string;
  lastUsedAt: string | null;
  lastResult: string;
  path: string;
};
type AppDetail = Application & {
  spec: AppSpec | null;
  objects: { kind: string; name: string }[];
  detail: {
    pods: KubePodRow[];
    events: { reason: string; message: string; type: string; last: string }[];
  };
  hooks: Webhook[];
};
export type Release = {
  name: string;
  namespace: string;
  revision: number;
  status: string;
  chart: string;
  chartVersion: string;
  appVersion: string;
  updated: string;
};
type ReleaseDetail = Release & {
  history: {
    revision: number;
    status: string;
    chartVersion: string;
    appVersion: string;
    updated: string;
    description: string;
  }[];
  notes: string;
  values: string;
  valuesHidden: boolean;
  manifest: string;
  objects: { kind: string; name: string }[];
  source: {
    repository: string;
    chart: string;
    version: string;
    git: { repository: string; path: string; commit: string } | null;
    follow: boolean;
    enforce: boolean;
    lastResult?: string;
    owner?: string;
  } | null;
};

export const releaseTone = (s: string) =>
  s === "deployed"
    ? "good"
    : s === "failed"
      ? "bad"
      : s.startsWith("pending")
        ? "warn"
        : "neutral";

function Scale({
  base,
  app,
  onClose,
  onDone,
}: {
  base: string;
  app: Application;
  onClose: () => void;
  onDone: () => void;
}) {
  const [replicas, setReplicas] = useState(app.desired),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Modal title={`Scale ${app.name}`} onClose={onClose}>
      <form
        onSubmit={async (e: FormEvent) => {
          e.preventDefault();
          setBusy(true);
          try {
            await api(
              `${base}/namespaces/${app.namespace}/workloads/${app.kind}/${app.name}/scale`,
              "POST",
              { replicas },
            );
            onDone();
          } catch (err) {
            setError(message(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <p className="muted">
          {app.ready} of {app.desired} replicas are ready. 0 stops the
          application without removing it.
          {app.manager ? ` ${app.manager} may set it back.` : ""}
        </p>
        <Field label="Replicas">
          <input
            type="number"
            min={0}
            max={1000}
            value={replicas}
            onChange={(e) => setReplicas(Number(e.target.value))}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Scale
          </button>
        </div>
      </form>
    </Modal>
  );
}

function RemoveApp({
  base,
  ns,
  name,
  stack,
  manager,
  onClose,
  onDone,
}: {
  base: string;
  ns: string;
  name: string;
  stack?: boolean;
  manager?: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [claims, setClaims] = useState(false),
    [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const what = stack ? `stack ${name}` : name;
  return (
    <Modal title={`Remove ${what}`} onClose={onClose}>
      <p>
        {stack
          ? "Removes every application of this stack made with the application form in"
          : "Removes the application's workload, Service and Ingress from"}{" "}
        <strong>{ns}</strong>. Its webhooks stop working.
        {manager ? ` ${manager} manages it and may create it again.` : ""}
      </p>
      <label className="check">
        <input
          type="checkbox"
          checked={claims}
          onChange={(e) => setClaims(e.target.checked)}
        />
        <span>
          Also delete its volume claims
          <small>
            Their data is deleted with them when the storage class deletes
            volumes. Leave this off to keep the data.
          </small>
        </span>
      </label>
      {claims && (
        <Field label={`Type ${name} to confirm deleting data`}>
          <input
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
          />
        </Field>
      )}
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={busy || (claims && typed !== name)}
          onClick={async () => {
            setBusy(true);
            try {
              const q = [
                claims ? "claims=true" : "",
                manager ? "override=true" : "",
              ]
                .filter(Boolean)
                .join("&");
              await api(
                `${base}/namespaces/${ns}/${stack ? "stacks" : "applications"}/${name}${q ? "?" + q : ""}`,
                "DELETE",
              );
              onDone();
            } catch (e) {
              setError(message(e));
            } finally {
              setBusy(false);
            }
          }}
        >
          Remove {stack ? "Stack" : "Application"}
        </button>
      </div>
    </Modal>
  );
}

function Webhooks({
  base,
  app,
  hooks,
  canOperate,
  canDeploy,
  onChanged,
}: {
  base: string;
  app: AppDetail;
  hooks: Webhook[];
  canOperate: boolean;
  canDeploy: boolean;
  onChanged: () => void;
}) {
  const [created, setCreated] = useState<{
      token: string;
      path: string;
    } | null>(null),
    [action, setAction] = useState<"restart" | "image">("restart"),
    [anyImage, setAnyImage] = useState(false),
    [error, setError] = useState("");
  const url = (path: string) => `${location.origin}${path}`;
  return (
    <Panel title="Webhooks" meta="For CI and registries">
      <HelpTip doc="kubernetes" className="panel-text">
        A webhook restarts {app.name}, or rolls it to the image its request
        names, when called with its token. It acts with the role of the person
        who made it.
      </HelpTip>
      {hooks.length > 0 && (
        <ul className="kube-hooks">
          {hooks.map((h) => (
            <li key={h.id}>
              <div>
                <strong>
                  {h.action === "restart"
                    ? "Restart"
                    : h.anyImage
                      ? "Roll to any image"
                      : "Roll to a new tag"}
                </strong>
                <code>{url(h.path)}</code>
                <small className="row-detail">
                  Made by {h.createdBy || "someone removed"}{" "}
                  <Ago at={h.createdAt} />
                  {h.lastUsedAt ? (
                    <>
                      {" · last called "}
                      <Ago at={h.lastUsedAt} />:{" "}
                      {h.lastResult === "ok" ? "accepted" : h.lastResult}
                    </>
                  ) : (
                    " · never called"
                  )}
                </small>
              </div>
              {canOperate && (
                <button
                  type="button"
                  className="danger"
                  onClick={() =>
                    api(
                      `${base}/namespaces/${app.namespace}/applications/${app.name}/webhooks/${h.id}`,
                      "DELETE",
                    )
                      .then(onChanged)
                      .catch((e) => setError(message(e)))
                  }
                >
                  Delete
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {created && (
        <div className="notice kube-token" role="status">
          <p>Copy the token now; it is not shown again.</p>
          <code>{created.token}</code>
          <button
            type="button"
            onClick={() => void navigator.clipboard?.writeText(created.token)}
          >
            <Copy size={16} aria-hidden="true" />
            Copy Token
          </button>
          <pre>{`curl -X POST -H "X-WMI-Token: ${created.token}" \\\n  ${action === "image" ? `-d '{"image":"${app.images[0]?.replace(/:[^:/@]*$/, "")}:NEW-TAG"}' ` : ""}${url(created.path)}`}</pre>
        </div>
      )}
      {canOperate && (
        <form
          className="kube-inline-form"
          onSubmit={async (e) => {
            e.preventDefault();
            try {
              const r = await api<{ token: string; path: string }>(
                `${base}/namespaces/${app.namespace}/applications/${app.name}/webhooks`,
                "POST",
                { action, anyImage },
              );
              setCreated(r);
              setError("");
              onChanged();
            } catch (err) {
              setError(message(err));
            }
          }}
        >
          <Field label="New webhook">
            <select
              value={action}
              onChange={(e) => setAction(e.target.value as "restart" | "image")}
            >
              <option value="restart">Restart the application</option>
              <option value="image" disabled={!canDeploy}>
                Roll to the image named in the request
              </option>
            </select>
          </Field>
          {action === "image" && (
            <label className="check">
              <input
                type="checkbox"
                checked={anyImage}
                onChange={(e) => setAnyImage(e.target.checked)}
              />
              <span>
                Any repository
                <small>
                  Off: only new tags of{" "}
                  {app.images[0]?.replace(/:[^:/@]*$/, "") || "its image"}.
                </small>
              </span>
            </label>
          )}
          <button type="submit">Create Webhook</button>
        </form>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

function AppDialog({
  base,
  cluster,
  app,
  me,
  onClose,
  onEdit,
  onOpenWorkload,
}: {
  base: string;
  cluster: string;
  app: Application;
  me: Me | undefined;
  onClose: () => void;
  onEdit: (d: AppDetail) => void;
  onOpenWorkload: (d: Detail) => void;
}) {
  const d = useKube<AppDetail>(
    `${base}/namespaces/${app.namespace}/applications/${app.name}`,
  );
  return (
    <Modal closeOnBackdrop={false} title={app.name} onClose={onClose} wide>
      <Loading error={d.error} ready={!!d.data} what={app.name}>
        {d.data && (
          <>
            <Facts
              items={[
                [
                  "State",
                  <Status key="s" tone={stateTone[d.data.state] ?? "unknown"}>
                    {d.data.status}
                  </Status>,
                ],
                ["Runs as", `${d.data.kind} in ${d.data.namespace}`],
                ["Stack", d.data.stack || "None"],
                ["Image", <code key="i">{d.data.images.join(", ")}</code>],
                [
                  "Reachable at",
                  d.data.urls.length
                    ? d.data.urls.map((u) => (
                        <a key={u} href={u} target="_blank" rel="noreferrer">
                          {u}
                        </a>
                      ))
                    : d.data.services.length
                      ? `Service ${d.data.services.join(", ")} inside the cluster`
                      : "Not exposed",
                ],
                [
                  "Made with",
                  d.data.spec
                    ? "The application form"
                    : d.data.manager
                      ? d.data.manager
                      : "A manifest",
                ],
                [
                  "Objects",
                  d.data.objects.map((o) => `${o.kind} ${o.name}`).join(", "),
                ],
              ]}
            />
            {d.data.manager && (
              <p className="notice" role="note">
                Managed by {d.data.manager}. Change it there; edits made here
                are reverted or drift from its source.
              </p>
            )}
            <PodTable
              pods={d.data.detail.pods}
              onOpen={(pod) =>
                onOpenWorkload({
                  kind: "pod",
                  environment: cluster,
                  namespace: app.namespace,
                  pod,
                  tab: "overview",
                })
              }
            />
            {d.data.detail.events.length > 0 && (
              <Panel title="Recent Events" flush>
                <ul className="attention-list">
                  {d.data.detail.events.slice(0, 8).map((e, i) => (
                    <li key={i}>
                      <span />
                      <div>
                        <strong>{e.reason}</strong>
                        <span>{e.message}</span>
                        <small>
                          <Status
                            tone={e.type === "Warning" ? "warn" : "neutral"}
                          >
                            {e.type}
                          </Status>
                          <Ago at={e.last} />
                        </small>
                      </div>
                    </li>
                  ))}
                </ul>
              </Panel>
            )}
            <Webhooks
              base={base}
              app={d.data}
              hooks={d.data.hooks}
              canOperate={can(me, "operate", app.namespace)}
              canDeploy={can(me, "deploy", app.namespace)}
              onChanged={() => void d.reload()}
            />
            <div className="form-actions">
              <button
                type="button"
                onClick={() =>
                  onOpenWorkload({
                    kind: "workload",
                    environment: cluster,
                    namespace: app.namespace,
                    workloadKind: app.kind,
                    name: app.name,
                    tab: "overview",
                  })
                }
              >
                Open Workload
              </button>
              {d.data.spec && can(me, "deploy", app.namespace) && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => onEdit(d.data!)}
                >
                  Change
                </button>
              )}
            </div>
          </>
        )}
      </Loading>
    </Modal>
  );
}

export function ReleaseDialog({
  base,
  release,
  onClose,
}: {
  base: string;
  release: Release;
  onClose: () => void;
}) {
  const d = useKube<ReleaseDetail>(
    `${base}/namespaces/${release.namespace}/helm/releases/${release.name}`,
  );
  const [show, setShow] = useState<"" | "values" | "manifest">("");
  return (
    <Modal title={`Helm Release ${release.name}`} onClose={onClose} wide>
      <Loading error={d.error} ready={!!d.data} what={release.name}>
        {d.data && (
          <>
            <Facts
              items={[
                [
                  "Status",
                  <Status key="s" tone={releaseTone(d.data.status)}>
                    {d.data.status}
                  </Status>,
                ],
                ["Chart", `${d.data.chart} ${d.data.chartVersion}`],
                ["App version", d.data.appVersion || "—"],
                ["Revision", String(d.data.revision)],
                ["Deployed", <Ago key="u" at={d.data.updated} />],
                [
                  "Objects",
                  d.data.objects.map((o) => `${o.kind} ${o.name}`).join(", "),
                ],
              ]}
            />
            <Panel title="History" flush>
              <div className="table-scroll" tabIndex={0} aria-label="Revisions">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Revision</th>
                      <th scope="col">Status</th>
                      <th scope="col">Chart</th>
                      <th scope="col">When</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.data.history.map((h) => (
                      <tr key={h.revision}>
                        <th scope="row">
                          {h.revision}
                          <small className="row-detail">{h.description}</small>
                        </th>
                        <td>
                          <Status tone={releaseTone(h.status)}>
                            {h.status}
                          </Status>
                        </td>
                        <td>
                          {h.chartVersion}
                          {h.appVersion && (
                            <small className="row-detail">
                              app {h.appVersion}
                            </small>
                          )}
                        </td>
                        <td>
                          <Ago at={h.updated} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Panel>
            {d.data.notes && (
              <Panel title="Notes">
                <pre className="kube-pre">{d.data.notes}</pre>
              </Panel>
            )}
            <div className="button-row">
              <button
                type="button"
                aria-pressed={show === "values"}
                onClick={() => setShow(show === "values" ? "" : "values")}
              >
                Values
              </button>
              <button
                type="button"
                aria-pressed={show === "manifest"}
                onClick={() => setShow(show === "manifest" ? "" : "manifest")}
              >
                Manifest
              </button>
            </div>
            {show === "values" &&
              (d.data.valuesHidden ? (
                <p className="notice" role="note">
                  Values often hold passwords, so only people who may read
                  Secret values see them.
                </p>
              ) : (
                <pre className="kube-pre">
                  {d.data.values ||
                    "No values were set; the chart's defaults apply."}
                </pre>
              ))}
            {show === "manifest" && (
              <pre className="kube-pre">{d.data.manifest}</pre>
            )}
          </>
        )}
      </Loading>
    </Modal>
  );
}

export function ApplicationsTab({
  cluster,
  namespace,
  namespaces,
  me,
  settings,
  generation,
  onOpen,
}: {
  cluster: string;
  namespace: string;
  namespaces: string[];
  me: Me | undefined;
  settings?: ClusterSettings;
  generation: number;
  onOpen: (d: Detail) => void;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const apps = useKube<Application[]>(
    withNamespace(`${base}/applications`, namespace),
    [generation],
  );
  const releases = useKube<Release[]>(
    withNamespace(`${base}/helm/releases`, namespace),
    [generation],
  );
  const writable = namespaces.filter((n) => can(me, "deploy", n));
  // Where the cluster deploys from Git only, forms and the YAML editor
  // give way to GitOps and Helm from Git.
  const formable = writable.filter((n) => !gitOnly(settings, me, "form", n));
  const editable = writable.filter(
    (n) =>
      !gitOnly(settings, me, "editor", n) || !gitOnly(settings, me, "url", n),
  );
  const [dialog, setDialog] = useState<
    | { kind: "create" }
    | { kind: "yaml" }
    | { kind: "edit"; namespace: string; spec: AppSpec }
    | { kind: "open"; app: Application }
    | { kind: "scale"; app: Application }
    | {
        kind: "remove";
        ns: string;
        name: string;
        stack?: boolean;
        manager?: string;
      }
    | { kind: "release"; release: Release }
    | { kind: "editYaml"; ns: string; title: string; yaml: string }
    | null
  >(null);
  const [notice, setNotice] = useState("");
  const done = () => {
    setDialog(null);
    void apps.reload();
    void releases.reload();
  };
  const restart = (a: Application) =>
    api(
      `${base}/namespaces/${a.namespace}/workloads/${a.kind}/${a.name}/restart`,
      "POST",
    )
      .then(() => {
        setNotice(
          `Restarting ${a.name}: new pods replace the old ones one by one.`,
        );
        void apps.reload();
      })
      .catch((e) => setNotice(message(e)));
  const actions = (a: Application): RowAction[] => {
    const out: RowAction[] = [
      { label: "Open", onSelect: () => setDialog({ kind: "open", app: a }) },
    ];
    if (can(me, "operate", a.namespace)) {
      out.push({ label: "Restart", onSelect: () => void restart(a) });
      if (a.kind !== "DaemonSet")
        out.push({
          label: "Scale",
          onSelect: () => setDialog({ kind: "scale", app: a }),
        });
    }
    if (can(me, "deploy", a.namespace)) {
      if (a.editable)
        out.push({
          label: "Change",
          disabled: gitOnly(settings, me, "form", a.namespace),
          reason: gitOnlyReason,
          onSelect: () =>
            api<AppDetail>(
              `${base}/namespaces/${a.namespace}/applications/${a.name}`,
            )
              .then(
                (d) =>
                  d.spec &&
                  setDialog({
                    kind: "edit",
                    namespace: a.namespace,
                    spec: d.spec,
                  }),
              )
              .catch((e) => setNotice(message(e))),
        });
      out.push({
        label: "Edit YAML",
        disabled: gitOnly(settings, me, "editor", a.namespace),
        reason: gitOnlyReason,
        onSelect: () =>
          api<{ yaml: string }>(
            `${base}/namespaces/${a.namespace}/objects/${a.kind}/${a.name}`,
          )
            .then((v) =>
              setDialog({
                kind: "editYaml",
                ns: a.namespace,
                title: `Edit ${a.kind} ${a.name}`,
                yaml: v.yaml,
              }),
            )
            .catch((e) => setNotice(message(e))),
      });
      out.push({
        label: "Remove",
        danger: true,
        onSelect: () =>
          setDialog({
            kind: "remove",
            ns: a.namespace,
            name: a.name,
            manager: a.manager,
          }),
      });
    }
    return out;
  };
  // Applications grouped by namespace and stack.
  const groups: {
    key: string;
    ns: string;
    stack: string;
    apps: Application[];
  }[] = [];
  for (const a of apps.data ?? []) {
    const key = a.namespace + "/" + (a.stack ?? "");
    const g = groups.find((x) => x.key === key);
    if (g) g.apps.push(a);
    else groups.push({ key, ns: a.namespace, stack: a.stack ?? "", apps: [a] });
  }
  const stacks = [
    ...new Set(
      (apps.data ?? []).map((a) => a.stack).filter((s): s is string => !!s),
    ),
  ];
  return (
    <>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <Section
        title="Applications"
        count={apps.data?.length ?? null}
        at={apps.at}
        empty={`No applications ${namespace ? "in " + namespace : "in this cluster"}.`}
        action={
          writable.length > 0 &&
          (formable.length > 0 || editable.length > 0 ? (
            <div className="button-row">
              {editable.length > 0 && (
                <button
                  type="button"
                  className={formable.length > 0 ? undefined : "primary"}
                  onClick={() => setDialog({ kind: "yaml" })}
                >
                  Deploy YAML
                </button>
              )}
              {formable.length > 0 && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setDialog({ kind: "create" })}
                >
                  <Plus size={17} aria-hidden="true" />
                  Create Application
                </button>
              )}
            </div>
          ) : (
            <span className="muted">Deploys from Git: use GitOps or Helm</span>
          ))
        }
      >
        <Loading error={apps.error} ready={!!apps.data} what="applications">
          <div className="table-scroll" tabIndex={0} aria-label="Applications">
            <table>
              <thead>
                <tr>
                  <th scope="col">Application</th>
                  <th scope="col">State</th>
                  <th scope="col">Image</th>
                  <th scope="col">Reachable At</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {groups.map((g) => (
                  <Fragment key={g.key}>
                    {(g.stack || namespace === "") && (
                      <tr className="kube-group-row">
                        <th scope="rowgroup" colSpan={4}>
                          {g.stack ? `Stack ${g.stack}` : "Not in a stack"}
                          {namespace === "" && (
                            <small className="row-detail">{g.ns}</small>
                          )}
                        </th>
                        <td>
                          {g.stack &&
                            can(me, "deploy", g.ns) &&
                            g.apps.some((a) => a.editable) && (
                              <RowMenu
                                label={`stack ${g.stack}`}
                                actions={[
                                  {
                                    label: "Remove Stack",
                                    danger: true,
                                    onSelect: () =>
                                      setDialog({
                                        kind: "remove",
                                        ns: g.ns,
                                        name: g.stack,
                                        stack: true,
                                      }),
                                  },
                                ]}
                              />
                            )}
                        </td>
                      </tr>
                    )}
                    {g.apps.map((a) => (
                      <tr key={a.namespace + a.kind + a.name}>
                        <th scope="row">
                          <button
                            type="button"
                            className="row-link"
                            onClick={() => setDialog({ kind: "open", app: a })}
                          >
                            {a.name}
                          </button>
                          <small className="row-detail">
                            {a.kind}
                            {a.manager
                              ? ` · ${a.manager}`
                              : a.editable
                                ? " · application form"
                                : ""}
                          </small>
                        </th>
                        <td>
                          <Status tone={stateTone[a.state] ?? "unknown"}>
                            {a.status}
                          </Status>
                        </td>
                        <td className="mono-cell">{a.images.join(", ")}</td>
                        <td>
                          {a.urls.length
                            ? a.urls.map((u) => (
                                <a
                                  key={u}
                                  href={u}
                                  target="_blank"
                                  rel="noreferrer"
                                  className="kube-url"
                                >
                                  {u}
                                </a>
                              ))
                            : a.services.length
                              ? `Service ${a.services.join(", ")}`
                              : "Not exposed"}
                        </td>
                        <td>
                          <RowMenu label={a.name} actions={actions(a)} />
                        </td>
                      </tr>
                    ))}
                  </Fragment>
                ))}
              </tbody>
            </table>
          </div>
        </Loading>
      </Section>
      <Section
        title="Helm Releases"
        count={releases.data?.length ?? null}
        at={releases.at}
        empty="No Helm releases, or this connection cannot read their Secrets."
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
                </tr>
              </thead>
              <tbody>
                {releases.data?.map((r) => (
                  <tr key={r.namespace + r.name}>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        onClick={() =>
                          setDialog({ kind: "release", release: r })
                        }
                      >
                        {r.name}
                      </button>
                      {namespace === "" && (
                        <small className="row-detail">{r.namespace}</small>
                      )}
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
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Loading>
      </Section>
      {dialog?.kind === "create" && (
        <AppForm
          cluster={cluster}
          namespaces={formable}
          namespace={formable.includes(namespace) ? namespace : ""}
          stacks={stacks}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "edit" && (
        <AppForm
          cluster={cluster}
          namespaces={writable}
          namespace={dialog.namespace}
          editing={{ namespace: dialog.namespace, spec: dialog.spec }}
          stacks={stacks}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "yaml" && (
        <ManifestDialog
          cluster={cluster}
          namespace={
            editable.includes(namespace) ? namespace : editable[0] || "default"
          }
          allowEditor={editable.some(
            (n) => !gitOnly(settings, me, "editor", n),
          )}
          allowUrl={editable.some((n) => !gitOnly(settings, me, "url", n))}
          title="Deploy YAML"
          initial={`apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: hello\nspec:\n  replicas: 1\n  selector:\n    matchLabels: {app: hello}\n  template:\n    metadata:\n      labels: {app: hello}\n    spec:\n      containers:\n      - name: hello\n        image: nginxinc/nginx-unprivileged:1.27\n        ports: [{containerPort: 8080}]\n`}
          onClose={() => setDialog(null)}
          onApplied={done}
        />
      )}
      {dialog?.kind === "editYaml" && (
        <ManifestDialog
          cluster={cluster}
          namespace={dialog.ns}
          title={dialog.title}
          initial={dialog.yaml}
          onClose={() => setDialog(null)}
          onApplied={done}
        />
      )}
      {dialog?.kind === "open" && (
        <AppDialog
          base={base}
          cluster={cluster}
          app={dialog.app}
          me={me}
          onClose={() => setDialog(null)}
          onEdit={(d) =>
            d.spec &&
            setDialog({ kind: "edit", namespace: d.namespace, spec: d.spec })
          }
          onOpenWorkload={(d) => {
            setDialog(null);
            onOpen(d);
          }}
        />
      )}
      {dialog?.kind === "scale" && (
        <Scale
          base={base}
          app={dialog.app}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "remove" && (
        <RemoveApp
          base={base}
          {...dialog}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "release" && (
        <ReleaseDialog
          base={base}
          release={dialog.release}
          onClose={() => setDialog(null)}
        />
      )}
    </>
  );
}
