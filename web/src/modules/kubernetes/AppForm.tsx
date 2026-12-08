import { Button } from "../../components/Button";
// The guided application form: an image becomes a workload with its
// Service, Ingress, variables and volumes. A preview runs everything as a
// dry run first; Create or Save then applies exactly that form.
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { useKube, withNamespace, type ConfigRow } from "./Dashboard";
import { ChangePreview, type Change } from "./Manifest";
import { HelpTip } from "../../components/HelpTip";

export type AppEnv = {
  name: string;
  value: string;
  from: "" | "ConfigMap" | "Secret";
  source: string;
  key: string;
};
export type AppVolume = {
  name: string;
  type: "claim" | "existing" | "configmap" | "secret" | "scratch";
  mountPath: string;
  readOnly: boolean;
  size: string;
  storageClass: string;
  accessMode: string;
  source: string;
  keys: string[];
};
export type AppSpec = {
  name: string;
  kind: "Deployment" | "StatefulSet" | "DaemonSet";
  image: string;
  replicas: number;
  stack: string;
  command: string[];
  args: string[];
  env: AppEnv[];
  envFrom: { from: "ConfigMap" | "Secret"; source: string; prefix: string }[];
  ports: { name: string; port: number; protocol: string }[];
  expose: "" | "ClusterIP" | "NodePort" | "LoadBalancer";
  ingress: {
    host: string;
    path: string;
    class: string;
    tlsSecret: string;
    tls: boolean;
  } | null;
  volumes: AppVolume[];
  resources: {
    requestCpu: string;
    requestMemory: string;
    limitCpu: string;
    limitMemory: string;
  };
  health: { path: string; port: number } | null;
  pullSecret: string;
  labels: Record<string, string>;
};

export const blankSpec = (): AppSpec => ({
  name: "",
  kind: "Deployment",
  image: "",
  replicas: 1,
  stack: "",
  command: [],
  args: [],
  env: [],
  envFrom: [],
  ports: [],
  expose: "",
  ingress: null,
  volumes: [],
  resources: {
    requestCpu: "",
    requestMemory: "",
    limitCpu: "",
    limitMemory: "",
  },
  health: null,
  pullSecret: "",
  labels: {},
});

// words splits a command line on spaces, keeping quoted parts together.
const words = (s: string) =>
  (s.match(/"[^"]*"|'[^']*'|\S+/g) ?? []).map((w) =>
    w.replace(/^["']|["']$/g, ""),
  );
const line = (l: string[]) =>
  l.map((w) => (/\s/.test(w) ? JSON.stringify(w) : w)).join(" ");

function Group({
  title,
  hint,
  keepHint,
  children,
}: {
  title: string;
  hint?: string;
  // keepHint keeps a warning visible with Help off.
  keepHint?: boolean;
  children: ReactNode;
}) {
  return (
    <fieldset className="kube-fieldset">
      <legend>{title}</legend>
      {hint && (
        <HelpTip doc="kubernetes" keep={keepHint} className="muted">
          {hint}
        </HelpTip>
      )}
      {children}
    </fieldset>
  );
}

function Remove({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button
      type="button"
      className="icon-button"
      aria-label={label}
      onClick={onClick}
    >
      <Trash2 size={16} aria-hidden="true" />
    </button>
  );
}

export function AppForm({
  cluster,
  namespaces,
  namespace,
  editing,
  stacks,
  onClose,
  onDone,
}: {
  cluster: string;
  namespaces: string[];
  namespace: string;
  editing?: { namespace: string; spec: AppSpec };
  stacks: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const [ns, setNs] = useState(
      editing?.namespace ?? (namespace || namespaces[0] || ""),
    ),
    [spec, setSpec] = useState<AppSpec>(() => ({
      ...blankSpec(),
      ...(editing?.spec ?? {}),
    })),
    [command, setCommand] = useState(line(editing?.spec.command ?? [])),
    [args, setArgs] = useState(line(editing?.spec.args ?? [])),
    [preview, setPreview] = useState<{
      key: string;
      changes: Change[];
      removed: { kind: string; name: string }[];
      kept: { kind: string; name: string }[];
    } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const maps = useKube<ConfigRow[]>(
    ns ? withNamespace(`${base}/configmaps`, ns) : null,
  );
  const secrets = useKube<ConfigRow[]>(
    ns ? withNamespace(`${base}/secrets`, ns) : null,
  );
  const claims = useKube<{
    claims: { name: string; namespace: string; accessModes: string[] }[];
  }>(ns ? withNamespace(`${base}/storage`, ns) : null);
  const classes = useKube<
    { name: string; default: boolean; accessModes: string[] }[]
  >(`${base}/storageclasses`);
  const ingressClasses = useKube<
    { name: string; default: boolean; allowed: boolean }[]
  >(`${base}/ingressclasses`);
  const body = () => ({ ...spec, command: words(command), args: words(args) });
  const key = JSON.stringify([ns, body()]);
  const stale = preview !== null && preview.key !== key;
  const set = (p: Partial<AppSpec>) => setSpec({ ...spec, ...p });
  const sources = (from: string) =>
    (from === "Secret" ? secrets.data : maps.data) ?? [];
  useEffect(() => setPreview(null), [ns]);
  async function send(dryRun: boolean) {
    setBusy(true);
    try {
      const url = editing
        ? `${base}/namespaces/${ns}/applications/${spec.name}`
        : `${base}/namespaces/${ns}/applications`;
      const r = await api<{
        changes: Change[];
        removed: { kind: string; name: string }[];
        kept: { kind: string; name: string }[];
      }>(url, editing ? "PUT" : "POST", { spec: body(), dryRun });
      setError("");
      if (dryRun) setPreview({ key, ...r });
      else onDone();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function submit(e: FormEvent) {
    e.preventDefault();
    void send(!preview || stale);
  }
  const kind = spec.kind;
  return (
    <Modal
      title={editing ? `Change ${spec.name}` : "Create Application"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit} className="kube-app-form">
        <Group title="Application">
          <div className="form-grid">
            <Field label="Namespace">
              <select
                value={ns}
                disabled={!!editing}
                onChange={(e) => setNs(e.target.value)}
              >
                {namespaces.map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </select>
            </Field>
            <Field label="Name" hint="Lower-case letters, digits and dashes.">
              <input
                required
                disabled={!!editing}
                value={spec.name}
                onChange={(e) => set({ name: e.target.value })}
              />
            </Field>
            <Field
              label="Image"
              hint="Such as nginx:1.27 or registry.example.com/team/app:2.1"
            >
              <input
                required
                value={spec.image}
                onChange={(e) => set({ image: e.target.value.trim() })}
              />
            </Field>
            <Field
              label="Stack"
              hint="Optional: groups applications that belong together."
            >
              <input
                list="kube-stacks"
                value={spec.stack}
                onChange={(e) => set({ stack: e.target.value.trim() })}
              />
              <datalist id="kube-stacks">
                {stacks.map((s) => (
                  <option key={s} value={s} />
                ))}
              </datalist>
            </Field>
            <Field
              helpDoc="kubernetes"
              label="Runs as"
              hint={
                {
                  Deployment: "Interchangeable replicas; the usual choice.",
                  StatefulSet:
                    "Replicas with stable names, each with its own volumes.",
                  DaemonSet: "One pod on every node.",
                }[kind]
              }
            >
              <select
                value={kind}
                disabled={!!editing}
                onChange={(e) =>
                  set({ kind: e.target.value as AppSpec["kind"] })
                }
              >
                <option>Deployment</option>
                <option>StatefulSet</option>
                <option>DaemonSet</option>
              </select>
            </Field>
            {kind !== "DaemonSet" && (
              <Field label="Replicas">
                <input
                  type="number"
                  min={0}
                  max={1000}
                  value={spec.replicas}
                  onChange={(e) => set({ replicas: Number(e.target.value) })}
                />
              </Field>
            )}
          </div>
        </Group>
        <Group
          title="Command"
          hint="Optional: overrides the image's entry point and arguments."
        >
          <div className="form-grid">
            <Field label="Command">
              <input
                value={command}
                spellCheck={false}
                onChange={(e) => setCommand(e.target.value)}
              />
            </Field>
            <Field label="Arguments">
              <input
                value={args}
                spellCheck={false}
                onChange={(e) => setArgs(e.target.value)}
              />
            </Field>
          </div>
        </Group>
        <Group title="Environment Variables">
          {spec.env.map((v, i) => {
            const upd = (p: Partial<AppEnv>) =>
              set({
                env: spec.env.map((x, j) => (j === i ? { ...x, ...p } : x)),
              });
            const src = sources(v.from).find((s) => s.name === v.source);
            return (
              <div className="kube-env-row" key={i}>
                <input
                  aria-label="Variable"
                  placeholder="NAME"
                  value={v.name}
                  onChange={(e) => upd({ name: e.target.value })}
                />
                <select
                  aria-label="Value from"
                  value={v.from}
                  onChange={(e) =>
                    upd({
                      from: e.target.value as AppEnv["from"],
                      source: "",
                      key: "",
                    })
                  }
                >
                  <option value="">Value</option>
                  <option value="ConfigMap">ConfigMap key</option>
                  <option value="Secret">Secret key</option>
                </select>
                {v.from === "" ? (
                  <input
                    aria-label={`Value of ${v.name || "the variable"}`}
                    value={v.value}
                    onChange={(e) => upd({ value: e.target.value })}
                  />
                ) : (
                  <span className="kube-pair">
                    <select
                      aria-label="Source"
                      required
                      value={v.source}
                      onChange={(e) => upd({ source: e.target.value, key: "" })}
                    >
                      <option value="">{v.from}…</option>
                      {sources(v.from).map((s) => (
                        <option key={s.name}>{s.name}</option>
                      ))}
                    </select>
                    <select
                      aria-label="Key"
                      required
                      value={v.key}
                      onChange={(e) => upd({ key: e.target.value })}
                    >
                      <option value="">Key…</option>
                      {(src?.keys ?? (v.key ? [v.key] : [])).map((k) => (
                        <option key={k}>{k}</option>
                      ))}
                    </select>
                  </span>
                )}
                <Remove
                  label="Remove this variable"
                  onClick={() =>
                    set({ env: spec.env.filter((_, j) => j !== i) })
                  }
                />
              </div>
            );
          })}
          {spec.envFrom.map((v, i) => {
            const upd = (p: Partial<AppSpec["envFrom"][number]>) =>
              set({
                envFrom: spec.envFrom.map((x, j) =>
                  j === i ? { ...x, ...p } : x,
                ),
              });
            return (
              <div className="kube-env-row" key={"from" + i}>
                <span className="muted">Every key of</span>
                <select
                  aria-label="Kind"
                  value={v.from}
                  onChange={(e) =>
                    upd({
                      from: e.target.value as "ConfigMap" | "Secret",
                      source: "",
                    })
                  }
                >
                  <option>ConfigMap</option>
                  <option>Secret</option>
                </select>
                <span className="kube-pair">
                  <select
                    aria-label="Source"
                    required
                    value={v.source}
                    onChange={(e) => upd({ source: e.target.value })}
                  >
                    <option value="">{v.from}…</option>
                    {sources(v.from).map((s) => (
                      <option key={s.name}>{s.name}</option>
                    ))}
                  </select>
                  <input
                    aria-label="Prefix"
                    placeholder="prefix"
                    value={v.prefix}
                    onChange={(e) => upd({ prefix: e.target.value })}
                  />
                </span>
                <Remove
                  label="Remove this source"
                  onClick={() =>
                    set({ envFrom: spec.envFrom.filter((_, j) => j !== i) })
                  }
                />
              </div>
            );
          })}
          <div className="button-row">
            <button
              type="button"
              onClick={() =>
                set({
                  env: [
                    ...spec.env,
                    { name: "", value: "", from: "", source: "", key: "" },
                  ],
                })
              }
            >
              <Plus size={17} aria-hidden="true" />
              Add Variable
            </button>
            <button
              type="button"
              onClick={() =>
                set({
                  envFrom: [
                    ...spec.envFrom,
                    { from: "ConfigMap", source: "", prefix: "" },
                  ],
                })
              }
            >
              <Plus size={17} aria-hidden="true" />
              All Keys of a ConfigMap or Secret
            </button>
          </div>
        </Group>
        <Group title="Network">
          {spec.ports.map((p, i) => (
            <div className="kube-env-row" key={i}>
              <input
                aria-label="Port name"
                placeholder="name (http)"
                value={p.name}
                onChange={(e) =>
                  set({
                    ports: spec.ports.map((x, j) =>
                      j === i ? { ...x, name: e.target.value } : x,
                    ),
                  })
                }
              />
              <input
                aria-label="Container port"
                type="number"
                min={1}
                max={65535}
                value={p.port || ""}
                onChange={(e) =>
                  set({
                    ports: spec.ports.map((x, j) =>
                      j === i ? { ...x, port: Number(e.target.value) } : x,
                    ),
                  })
                }
              />
              <select
                aria-label="Protocol"
                value={p.protocol || "TCP"}
                onChange={(e) =>
                  set({
                    ports: spec.ports.map((x, j) =>
                      j === i ? { ...x, protocol: e.target.value } : x,
                    ),
                  })
                }
              >
                <option>TCP</option>
                <option>UDP</option>
              </select>
              <Remove
                label="Remove this port"
                onClick={() =>
                  set({ ports: spec.ports.filter((_, j) => j !== i) })
                }
              />
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              set({
                ports: [
                  ...spec.ports,
                  {
                    name: spec.ports.length ? "" : "http",
                    port: spec.ports.length ? 0 : 8080,
                    protocol: "TCP",
                  },
                ],
              })
            }
          >
            <Plus size={17} aria-hidden="true" />
            Add Port
          </button>
          {spec.ports.length > 0 && (
            <div className="form-grid">
              <Field
                label="Reachable"
                hint="A Service named after the application."
              >
                <select
                  value={spec.expose}
                  onChange={(e) =>
                    set({
                      expose: e.target.value as AppSpec["expose"],
                      ingress: e.target.value ? spec.ingress : null,
                    })
                  }
                >
                  <option value="">Not exposed</option>
                  <option value="ClusterIP">
                    Inside the cluster (ClusterIP)
                  </option>
                  <option value="NodePort">On every node (NodePort)</option>
                  <option value="LoadBalancer">Through a load balancer</option>
                </select>
              </Field>
              {spec.expose && (
                <Field
                  helpDoc="kubernetes"
                  label="Web address"
                  hint={`An Ingress to port ${spec.ports[0].port}.`}
                >
                  <select
                    value={spec.ingress ? "yes" : ""}
                    onChange={(e) =>
                      set({
                        ingress: e.target.value
                          ? {
                              host: "",
                              path: "/",
                              class: "",
                              tlsSecret: "",
                              tls: true,
                            }
                          : null,
                      })
                    }
                  >
                    <option value="">None</option>
                    <option value="yes">Publish through an Ingress</option>
                  </select>
                </Field>
              )}
            </div>
          )}
          {spec.ingress && (
            <div className="form-grid">
              <Field label="Host">
                <input
                  value={spec.ingress.host}
                  placeholder="app.example.com"
                  onChange={(e) =>
                    set({
                      ingress: {
                        ...spec.ingress!,
                        host: e.target.value.trim(),
                      },
                    })
                  }
                />
              </Field>
              <Field label="Path">
                <input
                  value={spec.ingress.path}
                  onChange={(e) =>
                    set({ ingress: { ...spec.ingress!, path: e.target.value } })
                  }
                />
              </Field>
              <Field label="Ingress class">
                <select
                  value={spec.ingress.class}
                  onChange={(e) =>
                    set({
                      ingress: { ...spec.ingress!, class: e.target.value },
                    })
                  }
                >
                  <option value="">Cluster default</option>
                  {ingressClasses.data?.map((c) => (
                    <option key={c.name} value={c.name} disabled={!c.allowed}>
                      {c.name}
                      {c.allowed ? "" : " · not allowed"}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="HTTPS">
                <select
                  value={
                    spec.ingress.tls
                      ? spec.ingress.tlsSecret || "@controller"
                      : ""
                  }
                  onChange={(e) =>
                    set({
                      ingress: {
                        ...spec.ingress!,
                        tls: e.target.value !== "",
                        tlsSecret:
                          e.target.value === "@controller"
                            ? ""
                            : e.target.value,
                      },
                    })
                  }
                >
                  <option value="">HTTP only</option>
                  <option value="@controller">
                    The controller's certificate
                  </option>
                  {(secrets.data ?? [])
                    .filter((s) => s.type === "kubernetes.io/tls")
                    .map((s) => (
                      <option key={s.name} value={s.name}>
                        TLS Secret {s.name}
                      </option>
                    ))}
                </select>
              </Field>
            </div>
          )}
        </Group>
        <Group
          title="Folders Kept in Volumes"
          keepHint
          hint="Data written elsewhere in a container is lost when it restarts."
        >
          {spec.volumes.map((v, i) => {
            const upd = (p: Partial<AppVolume>) =>
              set({
                volumes: spec.volumes.map((x, j) =>
                  j === i ? { ...x, ...p } : x,
                ),
              });
            const cls =
              (classes.data ?? []).find((c) => c.name === v.storageClass) ??
              (classes.data ?? []).find((c) => c.default);
            return (
              <div className="kube-volume" key={i}>
                <div className="kube-env-row">
                  <input
                    aria-label="Volume name"
                    placeholder="data"
                    value={v.name}
                    onChange={(e) => upd({ name: e.target.value })}
                  />
                  <select
                    aria-label="Kept in"
                    value={v.type}
                    onChange={(e) =>
                      upd({
                        type: e.target.value as AppVolume["type"],
                        source: "",
                      })
                    }
                  >
                    <option value="claim" disabled={kind === "DaemonSet"}>
                      A new volume{kind === "StatefulSet" ? " per replica" : ""}
                    </option>
                    <option value="existing">An existing claim</option>
                    <option value="configmap">
                      A ConfigMap's keys as files
                    </option>
                    <option value="secret">A Secret's keys as files</option>
                    <option value="scratch">
                      Scratch space, lost with the pod
                    </option>
                  </select>
                  <input
                    aria-label="Folder"
                    placeholder="/data"
                    value={v.mountPath}
                    onChange={(e) => upd({ mountPath: e.target.value })}
                  />
                  <Remove
                    label="Remove this folder"
                    onClick={() =>
                      set({ volumes: spec.volumes.filter((_, j) => j !== i) })
                    }
                  />
                </div>
                {v.type === "claim" && (
                  <div className="kube-env-row nested">
                    <input
                      aria-label="Size"
                      placeholder="10Gi"
                      value={v.size}
                      onChange={(e) => upd({ size: e.target.value.trim() })}
                    />
                    <select
                      aria-label="Storage class"
                      value={v.storageClass}
                      onChange={(e) => upd({ storageClass: e.target.value })}
                    >
                      <option value="">Default class</option>
                      {classes.data?.map((c) => (
                        <option key={c.name}>{c.name}</option>
                      ))}
                    </select>
                    <select
                      aria-label="Access"
                      value={v.accessMode || "ReadWriteOnce"}
                      onChange={(e) => upd({ accessMode: e.target.value })}
                    >
                      {(cls?.accessModes ?? ["ReadWriteOnce"]).map((m) => (
                        <option key={m}>{m}</option>
                      ))}
                    </select>
                  </div>
                )}
                {v.type !== "claim" && v.type !== "scratch" && (
                  <div className="kube-env-row nested">
                    <select
                      aria-label="Source"
                      required
                      value={v.source}
                      onChange={(e) => upd({ source: e.target.value })}
                    >
                      <option value="">Choose…</option>
                      {(v.type === "existing"
                        ? (claims.data?.claims ?? []).map((c) => c.name)
                        : sources(
                            v.type === "secret" ? "Secret" : "ConfigMap",
                          ).map((c) => c.name)
                      ).map((n) => (
                        <option key={n}>{n}</option>
                      ))}
                    </select>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={v.readOnly}
                        onChange={(e) => upd({ readOnly: e.target.checked })}
                      />
                      <span>Read only</span>
                    </label>
                  </div>
                )}
              </div>
            );
          })}
          <button
            type="button"
            onClick={() =>
              set({
                volumes: [
                  ...spec.volumes,
                  {
                    name: spec.volumes.length ? "" : "data",
                    type: kind === "DaemonSet" ? "existing" : "claim",
                    mountPath: "",
                    readOnly: false,
                    size: "10Gi",
                    storageClass: "",
                    accessMode: "",
                    source: "",
                    keys: [],
                  },
                ],
              })
            }
          >
            <Plus size={17} aria-hidden="true" />
            Keep a Folder
          </button>
        </Group>
        <Group
          title="Resources and Health"
          hint="Optional. Empty fields use the namespace defaults."
        >
          <div className="form-grid">
            <Field label="CPU request">
              <input
                placeholder="100m"
                value={spec.resources.requestCpu}
                onChange={(e) =>
                  set({
                    resources: {
                      ...spec.resources,
                      requestCpu: e.target.value.trim(),
                    },
                  })
                }
              />
            </Field>
            <Field label="Memory request">
              <input
                placeholder="128Mi"
                value={spec.resources.requestMemory}
                onChange={(e) =>
                  set({
                    resources: {
                      ...spec.resources,
                      requestMemory: e.target.value.trim(),
                    },
                  })
                }
              />
            </Field>
            <Field label="CPU limit">
              <input
                placeholder="1"
                value={spec.resources.limitCpu}
                onChange={(e) =>
                  set({
                    resources: {
                      ...spec.resources,
                      limitCpu: e.target.value.trim(),
                    },
                  })
                }
              />
            </Field>
            <Field label="Memory limit">
              <input
                placeholder="512Mi"
                value={spec.resources.limitMemory}
                onChange={(e) =>
                  set({
                    resources: {
                      ...spec.resources,
                      limitMemory: e.target.value.trim(),
                    },
                  })
                }
              />
            </Field>
            <Field
              helpDoc="kubernetes"
              label="Ready when this path answers"
              hint="An HTTP path such as /healthz. Empty: when the container starts."
            >
              <input
                value={spec.health?.path ?? ""}
                onChange={(e) =>
                  set({
                    health: e.target.value
                      ? {
                          path: e.target.value,
                          port:
                            spec.health?.port || spec.ports[0]?.port || 8080,
                        }
                      : null,
                  })
                }
              />
            </Field>
            <Field label="Image pull Secret" hint="For private registries.">
              <select
                value={spec.pullSecret}
                onChange={(e) => set({ pullSecret: e.target.value })}
              >
                <option value="">None</option>
                {(secrets.data ?? [])
                  .filter((s) => s.type === "kubernetes.io/dockerconfigjson")
                  .map((s) => (
                    <option key={s.name}>{s.name}</option>
                  ))}
              </select>
            </Field>
          </div>
        </Group>
        {preview && (
          <ChangePreview
            key={preview.key}
            changes={preview.changes}
            stale={stale ? "The form changed since this preview" : ""}
            extra={
              (preview.removed.length > 0 || preview.kept.length > 0) && (
                <p className="muted">
                  {preview.removed.length > 0 &&
                    `Removes ${preview.removed.map((o) => `${o.kind} ${o.name}`).join(", ")}. `}
                  {preview.kept.length > 0 &&
                    `Keeps ${preview.kept.map((o) => `${o.kind} ${o.name}`).join(", ")} and its data; delete it on the Storage tab when it is no longer needed.`}
                </p>
              )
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
            title={!preview || stale ? "Preview the changes first" : undefined}
          >
            {editing ? "Save Changes" : "Create Application"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
