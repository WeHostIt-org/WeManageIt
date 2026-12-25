// Networking: Services and Ingresses with forms and YAML, and the rules a
// cluster administrator sets for them.
import { useEffect, useState, type FormEvent } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
  IngressTable,
  Loading,
  Section,
  ServiceTable,
  useKube,
  withNamespace,
  type ConfigRow,
  type IngressRow,
  type ServiceRow,
  type WorkloadList,
} from "./Dashboard";
import { can, type ClusterSettings, type Me } from "./Access";
import { ManifestDialog } from "./Manifest";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

type Port = {
  name: string;
  port: number;
  targetPort: string;
  protocol: string;
  nodePort: number;
};
type ServiceForm = {
  name: string;
  type: string;
  selector: Record<string, string>;
  ports: Port[];
  externalName: string;
  labels?: Record<string, string>;
};
type Rule = {
  host: string;
  path: string;
  pathType: string;
  service: string;
  port: string;
};
type IngressForm = {
  name: string;
  class: string;
  rules: Rule[];
  tls: { hosts: string[]; secret: string }[];
  annotations?: Record<string, string>;
  labels?: Record<string, string>;
};
type IngressClass = {
  name: string;
  controller: string;
  default: boolean;
  allowed: boolean;
};

const lines = (m: Record<string, string> | undefined) =>
  Object.entries(m ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");
const parse = (text: string) => {
  const out: Record<string, string> = {};
  for (const l of text
    .split("\n")
    .map((x) => x.trim())
    .filter(Boolean)) {
    const [k, ...v] = l.split("=");
    out[k.trim()] = v.join("=").trim();
  }
  return out;
};

function ServiceDialog({
  base,
  namespaces,
  namespace,
  editing,
  onClose,
  onDone,
}: {
  base: string;
  namespaces: string[];
  namespace: string;
  editing?: ServiceRow;
  onClose: () => void;
  onDone: () => void;
}) {
  const [ns, setNs] = useState(
      editing?.namespace ?? (namespace || namespaces[0] || ""),
    ),
    [form, setForm] = useState<ServiceForm>({
      name: "",
      type: "ClusterIP",
      selector: {},
      ports: [
        { name: "", port: 80, targetPort: "", protocol: "TCP", nodePort: 0 },
      ],
      externalName: "",
    }),
    [selector, setSelector] = useState(""),
    [manager, setManager] = useState(""),
    [override, setOverride] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const workloads = useKube<
    WorkloadList & { workloads: { selector?: Record<string, string> }[] }
  >(ns ? withNamespace(`${base}/workloads`, ns) : null);
  useEffect(() => {
    if (!editing) return;
    api<{ service: ServiceForm; manager: string }>(
      `${base}/namespaces/${editing.namespace}/services/${editing.name}`,
    )
      .then((r) => {
        setForm(r.service);
        setSelector(lines(r.service.selector));
        setManager(r.manager);
      })
      .catch((e) => setError(message(e)));
  }, [editing?.name]);
  const external = form.type === "ExternalName";
  const setPort = (i: number, p: Partial<Port>) =>
    setForm({
      ...form,
      ports: form.ports.map((x, j) => (j === i ? { ...x, ...p } : x)),
    });
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = { ...form, selector: parse(selector) };
      if (editing)
        await api(
          `${base}/namespaces/${ns}/services/${form.name}${override ? "?override=true" : ""}`,
          "PUT",
          body,
        );
      else await api(`${base}/namespaces/${ns}/services`, "POST", body);
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={editing ? `Change Service ${editing.name}` : "Create Service"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit}>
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
          <Field label="Name">
            <input
              required
              disabled={!!editing}
              value={form.name}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
          </Field>
        </div>
        <Field
          label="Type"
          keepHint
          hint={
            {
              ClusterIP: "Reachable inside the cluster only.",
              NodePort: "Also reachable on a port of every node (30000-32767).",
              LoadBalancer:
                "Also reachable through an external load balancer the cluster provides.",
              ExternalName:
                "A cluster DNS name for a host outside the cluster.",
            }[form.type]
          }
        >
          <select
            value={form.type}
            onChange={(e) => setForm({ ...form, type: e.target.value })}
          >
            {["ClusterIP", "NodePort", "LoadBalancer", "ExternalName"].map(
              (t) => (
                <option key={t}>{t}</option>
              ),
            )}
          </select>
        </Field>
        {external ? (
          <Field label="External DNS name">
            <input
              required
              value={form.externalName}
              onChange={(e) =>
                setForm({ ...form, externalName: e.target.value })
              }
            />
          </Field>
        ) : (
          <>
            <Field
              label="Send traffic to"
              keepHint
              hint="The pods whose labels match. Pick a workload or write key=value lines."
            >
              <select
                value=""
                onChange={(e) => {
                  const w = workloads.data?.workloads.find(
                    (x) => `${x.kind}/${x.name}` === e.target.value,
                  ) as { selector?: Record<string, string> } | undefined;
                  if (w?.selector) setSelector(lines(w.selector));
                }}
              >
                <option value="">Use a workload's pods…</option>
                {workloads.data?.workloads
                  .filter((w) => w.kind !== "Job" && w.kind !== "CronJob")
                  .map((w) => (
                    <option key={w.kind + w.name} value={`${w.kind}/${w.name}`}>
                      {w.name} ({w.kind})
                    </option>
                  ))}
              </select>
            </Field>
            <Field label="Pod labels">
              <textarea
                rows={2}
                value={selector}
                spellCheck={false}
                onChange={(e) => setSelector(e.target.value)}
              />
            </Field>
            <fieldset className="kube-fieldset">
              <legend>Ports</legend>
              {form.ports.map((p, i) => (
                <div className="kube-port-row" key={i}>
                  <input
                    aria-label="Port name"
                    placeholder="name"
                    value={p.name}
                    onChange={(e) => setPort(i, { name: e.target.value })}
                  />
                  <input
                    aria-label="Port"
                    type="number"
                    min={1}
                    max={65535}
                    value={p.port || ""}
                    onChange={(e) =>
                      setPort(i, { port: Number(e.target.value) })
                    }
                  />
                  <input
                    aria-label="Target port"
                    placeholder="target port"
                    value={p.targetPort}
                    onChange={(e) => setPort(i, { targetPort: e.target.value })}
                  />
                  <select
                    aria-label="Protocol"
                    value={p.protocol}
                    onChange={(e) => setPort(i, { protocol: e.target.value })}
                  >
                    <option>TCP</option>
                    <option>UDP</option>
                    <option>SCTP</option>
                  </select>
                  {form.type !== "ClusterIP" && (
                    <input
                      aria-label="Node port"
                      type="number"
                      placeholder="node port"
                      min={30000}
                      max={32767}
                      value={p.nodePort || ""}
                      onChange={(e) =>
                        setPort(i, { nodePort: Number(e.target.value) })
                      }
                    />
                  )}
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="Remove this port"
                    onClick={() =>
                      setForm({
                        ...form,
                        ports: form.ports.filter((_, j) => j !== i),
                      })
                    }
                  >
                    <Trash2 size={16} aria-hidden="true" />
                  </button>
                </div>
              ))}
              <button
                type="button"
                onClick={() =>
                  setForm({
                    ...form,
                    ports: [
                      ...form.ports,
                      {
                        name: "",
                        port: 0,
                        targetPort: "",
                        protocol: "TCP",
                        nodePort: 0,
                      },
                    ],
                  })
                }
              >
                <Plus size={17} aria-hidden="true" />
                Add Port
              </button>
            </fieldset>
          </>
        )}
        {manager && (
          <label className="check">
            <input
              type="checkbox"
              checked={override}
              onChange={(e) => setOverride(e.target.checked)}
            />
            <span>
              Change it although {manager} manages it
              <small>The controller may undo the change.</small>
            </span>
          </label>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || (!!manager && !override)}
          >
            {editing ? "Save Service" : "Create Service"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function IngressDialog({
  base,
  namespaces,
  namespace,
  editing,
  classes,
  onClose,
  onDone,
}: {
  base: string;
  namespaces: string[];
  namespace: string;
  editing?: IngressRow;
  classes: IngressClass[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [ns, setNs] = useState(
      editing?.namespace ?? (namespace || namespaces[0] || ""),
    ),
    [form, setForm] = useState<IngressForm>({
      name: "",
      class: "",
      rules: [
        { host: "", path: "/", pathType: "Prefix", service: "", port: "" },
      ],
      tls: [],
    }),
    [manager, setManager] = useState(""),
    [override, setOverride] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const services = useKube<ServiceRow[]>(
    ns ? withNamespace(`${base}/services`, ns) : null,
  );
  const secrets = useKube<ConfigRow[]>(
    ns ? withNamespace(`${base}/secrets`, ns) : null,
  );
  useEffect(() => {
    if (!editing) return;
    api<{ ingress: IngressForm; manager: string }>(
      `${base}/namespaces/${editing.namespace}/ingresses/${editing.name}`,
    )
      .then((r) => {
        setForm(r.ingress);
        setManager(r.manager);
      })
      .catch((e) => setError(message(e)));
  }, [editing?.name]);
  const setRule = (i: number, r: Partial<Rule>) =>
    setForm({
      ...form,
      rules: form.rules.map((x, j) => (j === i ? { ...x, ...r } : x)),
    });
  const tlsSecrets = (secrets.data ?? []).filter(
    (s) => s.type === "kubernetes.io/tls",
  );
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      if (editing)
        await api(
          `${base}/namespaces/${ns}/ingresses/${form.name}${override ? "?override=true" : ""}`,
          "PUT",
          form,
        );
      else await api(`${base}/namespaces/${ns}/ingresses`, "POST", form);
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={editing ? `Change Ingress ${editing.name}` : "Create Ingress"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit}>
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
          <Field label="Name">
            <input
              required
              disabled={!!editing}
              value={form.name}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
          </Field>
        </div>
        <Field label="Ingress class">
          <select
            value={form.class}
            onChange={(e) => setForm({ ...form, class: e.target.value })}
          >
            <option value="">
              Cluster default
              {classes.find((c) => c.default)
                ? ` (${classes.find((c) => c.default)!.name})`
                : ""}
            </option>
            {classes.map((c) => (
              <option key={c.name} value={c.name} disabled={!c.allowed}>
                {c.name} · {c.controller}
                {c.allowed ? "" : " · not allowed"}
              </option>
            ))}
          </select>
        </Field>
        <fieldset className="kube-fieldset">
          <legend>Routes</legend>
          {form.rules.map((r, i) => {
            const svc = services.data?.find((s) => s.name === r.service);
            return (
              <div className="kube-route-row" key={i}>
                <input
                  aria-label="Host"
                  placeholder="shop.example.com"
                  value={r.host}
                  onChange={(e) => setRule(i, { host: e.target.value })}
                />
                <input
                  aria-label="Path"
                  value={r.path}
                  onChange={(e) => setRule(i, { path: e.target.value })}
                />
                <select
                  aria-label="Path match"
                  value={r.pathType}
                  onChange={(e) => setRule(i, { pathType: e.target.value })}
                >
                  <option value="Prefix">Prefix</option>
                  <option value="Exact">Exact</option>
                  <option value="ImplementationSpecific">
                    Controller decides
                  </option>
                </select>
                <select
                  aria-label="Service"
                  required
                  value={r.service}
                  onChange={(e) =>
                    setRule(i, { service: e.target.value, port: "" })
                  }
                >
                  <option value="">Service…</option>
                  {services.data?.map((s) => (
                    <option key={s.name}>{s.name}</option>
                  ))}
                </select>
                <select
                  aria-label="Service port"
                  required
                  value={r.port}
                  onChange={(e) => setRule(i, { port: e.target.value })}
                >
                  <option value="">Port…</option>
                  {(svc?.ports ?? []).map((p) => {
                    const n = p.split("/")[0];
                    return (
                      <option key={p} value={n}>
                        {p}
                      </option>
                    );
                  })}
                  {r.port &&
                    !svc?.ports.some((p) => p.startsWith(r.port + "/")) && (
                      <option value={r.port}>{r.port}</option>
                    )}
                </select>
                <button
                  type="button"
                  className="icon-button"
                  aria-label="Remove this route"
                  onClick={() =>
                    setForm({
                      ...form,
                      rules: form.rules.filter((_, j) => j !== i),
                    })
                  }
                >
                  <Trash2 size={16} aria-hidden="true" />
                </button>
              </div>
            );
          })}
          <button
            type="button"
            onClick={() =>
              setForm({
                ...form,
                rules: [
                  ...form.rules,
                  {
                    host: form.rules.at(-1)?.host ?? "",
                    path: "/",
                    pathType: "Prefix",
                    service: "",
                    port: "",
                  },
                ],
              })
            }
          >
            <Plus size={17} aria-hidden="true" />
            Add Route
          </button>
        </fieldset>
        <fieldset className="kube-fieldset">
          <legend>TLS</legend>
          {form.tls.map((t, i) => (
            <div className="kube-access-row" key={i}>
              <input
                aria-label="Hosts"
                placeholder="shop.example.com, www.example.com"
                value={t.hosts.join(", ")}
                onChange={(e) =>
                  setForm({
                    ...form,
                    tls: form.tls.map((x, j) =>
                      j === i
                        ? {
                            ...x,
                            hosts: e.target.value
                              .split(",")
                              .map((h) => h.trim())
                              .filter(Boolean),
                          }
                        : x,
                    ),
                  })
                }
              />
              <select
                aria-label="TLS Secret"
                value={t.secret}
                onChange={(e) =>
                  setForm({
                    ...form,
                    tls: form.tls.map((x, j) =>
                      j === i ? { ...x, secret: e.target.value } : x,
                    ),
                  })
                }
              >
                <option value="">Controller's certificate</option>
                {tlsSecrets.map((s) => (
                  <option key={s.name}>{s.name}</option>
                ))}
                {t.secret && !tlsSecrets.some((s) => s.name === t.secret) && (
                  <option>{t.secret}</option>
                )}
              </select>
              <button
                type="button"
                className="icon-button"
                aria-label="Remove TLS"
                onClick={() =>
                  setForm({ ...form, tls: form.tls.filter((_, j) => j !== i) })
                }
              >
                <Trash2 size={16} aria-hidden="true" />
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setForm({
                ...form,
                tls: [
                  ...form.tls,
                  {
                    hosts: [
                      ...new Set(form.rules.map((r) => r.host).filter(Boolean)),
                    ],
                    secret: "",
                  },
                ],
              })
            }
          >
            <Plus size={17} aria-hidden="true" />
            Serve Hosts Over HTTPS
          </button>
        </fieldset>
        {manager && (
          <label className="check">
            <input
              type="checkbox"
              checked={override}
              onChange={(e) => setOverride(e.target.checked)}
            />
            <span>
              Change it although {manager} manages it
              <small>The controller may undo the change.</small>
            </span>
          </label>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || (!!manager && !override)}
          >
            {editing ? "Save Ingress" : "Create Ingress"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function RulesPanel({
  base,
  settings,
  classes,
  namespaces,
  onSaved,
}: {
  base: string;
  settings: ClusterSettings;
  classes: IngressClass[];
  namespaces: string[];
  onSaved: () => void;
}) {
  const [form, setForm] = useState(settings),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [busy, setBusy] = useState(false);
  useEffect(() => setForm(settings), [settings.version]);
  const allowed = (form.ingressClasses as string[] | undefined) ?? [];
  const byNs =
    (form.ingressNamespaces as Record<string, string[]> | undefined) ?? {};
  const toggle = (list: string[], v: string, on: boolean) =>
    on ? [...list, v] : list.filter((x) => x !== v);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`${base}/settings`, "PUT", form);
      setError("");
      setSaved(true);
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="Networking Rules"
      meta="For people below cluster administrator"
    >
      <SettingScope
        scope="instance"
        detail="for this cluster"
        value={form}
        saved={settings}
      />
      <form onSubmit={save}>
        <fieldset className="kube-switches">
          <legend className="sr-only">Load balancers and Ingress</legend>
          {(
            [
              [
                "blockLoadBalancers",
                "Refuse external load balancers",
                "LoadBalancer Services are refused.",
              ],
              [
                "blockNodePorts",
                "Refuse node ports",
                "NodePort Services are refused.",
              ],
              [
                "ingressAdminOnly",
                "Keep Ingress to cluster administrators",
                "Nobody else creates or changes Ingresses.",
              ],
            ] as const
          ).map(([k, l, h]) => (
            <label className="check" key={k}>
              <input
                type="checkbox"
                checked={!!form[k]}
                onChange={(e) => setForm({ ...form, [k]: e.target.checked })}
              />
              <span>
                {l}
                <HelpTip as="small" doc="kubernetes">
                  {h}
                </HelpTip>
              </span>
            </label>
          ))}
        </fieldset>
        <fieldset className="kube-fieldset">
          <legend>Allowed ingress classes</legend>
          <p className="muted">None chosen allows every class.</p>
          {classes.length === 0 && (
            <p className="muted">The cluster has no IngressClasses.</p>
          )}
          <ul className="kube-namespace-picks">
            {classes.map((c) => (
              <li key={c.name}>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={allowed.includes(c.name)}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        ingressClasses: toggle(
                          allowed,
                          c.name,
                          e.target.checked,
                        ),
                      })
                    }
                  />
                  <span>
                    {c.name}
                    <small>
                      {c.controller}
                      {c.default ? " · default" : ""}
                    </small>
                  </span>
                </label>
              </li>
            ))}
          </ul>
        </fieldset>
        <fieldset className="kube-fieldset">
          <legend>Ingress by namespace</legend>
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Ingress by namespace"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Namespace</th>
                  <th scope="col">Ingress</th>
                </tr>
              </thead>
              <tbody>
                {namespaces.map((ns) => {
                  const own = byNs[ns];
                  const mode =
                    own === undefined
                      ? "cluster"
                      : own.length === 0
                        ? "none"
                        : "chosen";
                  return (
                    <tr key={ns}>
                      <th scope="row">{ns}</th>
                      <td>
                        <select
                          aria-label={`Ingress in ${ns}`}
                          value={mode}
                          onChange={(e) => {
                            const next = { ...byNs };
                            if (e.target.value === "cluster") delete next[ns];
                            else
                              next[ns] =
                                e.target.value === "none"
                                  ? []
                                  : classes.map((c) => c.name).slice(0, 1);
                            setForm({ ...form, ingressNamespaces: next });
                          }}
                        >
                          <option value="cluster">As the cluster allows</option>
                          <option value="none">Not available</option>
                          <option value="chosen">Only chosen classes</option>
                        </select>
                        {mode === "chosen" && (
                          <span className="kube-inline-checks">
                            {classes.map((c) => (
                              <label className="check" key={c.name}>
                                <input
                                  type="checkbox"
                                  checked={own!.includes(c.name)}
                                  onChange={(e) =>
                                    setForm({
                                      ...form,
                                      ingressNamespaces: {
                                        ...byNs,
                                        [ns]: toggle(
                                          own!,
                                          c.name,
                                          e.target.checked,
                                        ),
                                      },
                                    })
                                  }
                                />
                                <span>{c.name}</span>
                              </label>
                            ))}
                          </span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </fieldset>
        <ErrorBox error={error} />
        <div className="form-actions">
          {saved && <Status tone="good">Saved</Status>}
          <button type="submit" disabled={busy}>
            Save Rules
          </button>
        </div>
      </form>
    </Panel>
  );
}

export function NetworkingTab({
  cluster,
  namespace,
  namespaces,
  me,
  settings,
  generation,
  onSettings,
}: {
  cluster: string;
  namespace: string;
  namespaces: string[];
  me: Me | undefined;
  settings: ClusterSettings | undefined;
  generation: number;
  onSettings: () => void;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const services = useKube<ServiceRow[]>(
    withNamespace(`${base}/services`, namespace),
    [generation],
  );
  const ingresses = useKube<IngressRow[]>(
    withNamespace(`${base}/ingresses`, namespace),
    [generation],
  );
  const classes = useKube<IngressClass[]>(`${base}/ingressclasses`, [
    generation,
  ]);
  const writable = namespaces.filter((n) => can(me, "deploy", n));
  const ingressOK = !settings?.ingressAdminOnly || can(me, "manage");
  const [dialog, setDialog] = useState<
    | { kind: "service"; row?: ServiceRow }
    | { kind: "ingress"; row?: IngressRow }
    | { kind: "yaml"; title: string; ns: string; yaml: string }
    | {
        kind: "delete";
        what: "Service" | "Ingress";
        ns: string;
        name: string;
        manager?: string;
      }
    | null
  >(null);
  const [error, setError] = useState("");
  const done = () => {
    setDialog(null);
    void services.reload();
    void ingresses.reload();
  };
  const yaml = (what: string, ns: string, name: string) =>
    api<{ yaml: string }>(`${base}/namespaces/${ns}/objects/${what}/${name}`)
      .then((v) =>
        setDialog({
          kind: "yaml",
          title: `Edit ${what} ${name}`,
          ns,
          yaml: v.yaml,
        }),
      )
      .catch((e) => setError(message(e)));
  const all = namespace === "";
  return (
    <>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <Section
        title="Services"
        count={services.data?.length ?? null}
        at={services.at}
        empty="No Services."
        action={
          writable.length > 0 && (
            <button
              type="button"
              onClick={() => setDialog({ kind: "service" })}
            >
              <Plus size={17} aria-hidden="true" />
              Create Service
            </button>
          )
        }
      >
        <Loading error={services.error} ready={!!services.data} what="Services">
          <ServiceTable
            rows={services.data ?? []}
            all={all}
            actions={(s) =>
              can(me, "deploy", s.namespace) && s.name !== "kubernetes"
                ? [
                    {
                      label: "Change",
                      onSelect: () => setDialog({ kind: "service", row: s }),
                    },
                    {
                      label: "Edit YAML",
                      onSelect: () => void yaml("Service", s.namespace, s.name),
                    },
                    {
                      label: "Delete",
                      danger: true,
                      onSelect: () =>
                        setDialog({
                          kind: "delete",
                          what: "Service",
                          ns: s.namespace,
                          name: s.name,
                          manager: s.manager,
                        }),
                    },
                  ]
                : []
            }
          />
        </Loading>
      </Section>
      <Section
        title="Ingresses"
        count={ingresses.data?.length ?? null}
        at={ingresses.at}
        empty="No Ingresses."
        action={
          writable.length > 0 &&
          ingressOK && (
            <button
              type="button"
              onClick={() => setDialog({ kind: "ingress" })}
            >
              <Plus size={17} aria-hidden="true" />
              Create Ingress
            </button>
          )
        }
      >
        <Loading
          error={ingresses.error}
          ready={!!ingresses.data}
          what="Ingresses"
        >
          <IngressTable
            rows={ingresses.data ?? []}
            all={all}
            actions={(i) =>
              can(me, "deploy", i.namespace) && ingressOK
                ? [
                    {
                      label: "Change",
                      onSelect: () => setDialog({ kind: "ingress", row: i }),
                    },
                    {
                      label: "Edit YAML",
                      onSelect: () => void yaml("Ingress", i.namespace, i.name),
                    },
                    {
                      label: "Delete",
                      danger: true,
                      onSelect: () =>
                        setDialog({
                          kind: "delete",
                          what: "Ingress",
                          ns: i.namespace,
                          name: i.name,
                          manager: i.manager,
                        }),
                    },
                  ]
                : []
            }
          />
        </Loading>
      </Section>
      {can(me, "manage") && settings && (
        <RulesPanel
          base={base}
          settings={settings}
          classes={classes.data ?? []}
          namespaces={namespaces}
          onSaved={onSettings}
        />
      )}
      {dialog?.kind === "service" && (
        <ServiceDialog
          base={base}
          namespaces={writable}
          namespace={namespace}
          editing={dialog.row}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "ingress" && (
        <IngressDialog
          base={base}
          namespaces={writable}
          namespace={namespace}
          editing={dialog.row}
          classes={classes.data ?? []}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "yaml" && (
        <ManifestDialog
          cluster={cluster}
          namespace={dialog.ns}
          title={dialog.title}
          initial={dialog.yaml}
          onClose={() => setDialog(null)}
          onApplied={done}
        />
      )}
      {dialog?.kind === "delete" && (
        <DeleteObject
          base={base}
          {...dialog}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
    </>
  );
}

export function DeleteObject({
  base,
  what,
  ns,
  name,
  manager,
  impact,
  onClose,
  onDone,
}: {
  base: string;
  what: string;
  ns: string;
  name: string;
  manager?: string;
  impact?: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [error, setError] = useState(""),
    [override, setOverride] = useState(false),
    [busy, setBusy] = useState(false);
  return (
    <Modal title={`Delete ${what} ${name}`} onClose={onClose}>
      <p>{impact ?? `Removes ${what} ${name} from namespace ${ns}.`}</p>
      {manager && (
        <label className="check">
          <input
            type="checkbox"
            checked={override}
            onChange={(e) => setOverride(e.target.checked)}
          />
          <span>
            Delete it although {manager} manages it
            <small>
              The controller may create it again, and its source drifts.
            </small>
          </span>
        </label>
      )}
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={busy || (!!manager && !override)}
          onClick={async () => {
            setBusy(true);
            try {
              await api(
                `${base}/namespaces/${ns}/objects/${what}/${name}${override ? "?override=true" : ""}`,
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
          Delete {what}
        </button>
      </div>
    </Modal>
  );
}
