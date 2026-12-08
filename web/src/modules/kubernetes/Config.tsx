// ConfigMaps and Secrets: view their values (Secrets only when your role
// allows), create them from a form or YAML, change keys, see which
// workloads use them, and use them in a workload as variables or files.
import { useEffect, useState, type FormEvent } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Facts, Status } from "../../components/workspace";
import {
  ConfigTable,
  Loading,
  Section,
  useKube,
  withNamespace,
  type ConfigRow,
  type WorkloadList,
} from "./Dashboard";
import { can, type Me } from "./Access";
import { ManifestDialog } from "./Manifest";
import { HelpTip } from "../../components/HelpTip";

export type ConfigDetail = {
  name: string;
  namespace: string;
  type?: string;
  data: Record<string, string>;
  binary: string[];
  labels: Record<string, string>;
  immutable: boolean;
  manager?: string;
  resourceVersion: string;
  created: string;
  hidden: boolean;
  usedBy: { kind: string; name: string; how: string }[];
  canReveal: boolean;
  canEdit: boolean;
  yaml: string;
};

const howWords: Record<string, string> = {
  env: "every key as variables",
  key: "chosen keys as variables",
  files: "as files",
  pull: "to pull images",
};

export const secretTypes: [string, string][] = [
  ["Opaque", "Keys and values"],
  ["kubernetes.io/dockerconfigjson", "Registry credentials"],
  ["kubernetes.io/tls", "TLS certificate and key"],
  ["kubernetes.io/basic-auth", "Username and password"],
  ["kubernetes.io/ssh-auth", "SSH private key"],
];

type Pair = { key: string; value: string };

function KeyValues({
  pairs,
  onChange,
  secret,
  keep,
}: {
  pairs: Pair[];
  onChange: (p: Pair[]) => void;
  secret: boolean;
  // keep lists keys whose hidden value stays as it is when left empty.
  keep?: string[];
}) {
  return (
    <fieldset className="kube-fieldset">
      <legend>Keys</legend>
      {pairs.map((p, i) => (
        <div className="kube-kv-row" key={i}>
          <input
            aria-label="Key"
            placeholder="KEY"
            value={p.key}
            pattern="[\-._a-zA-Z0-9]+"
            onChange={(e) =>
              onChange(
                pairs.map((x, j) =>
                  j === i ? { ...x, key: e.target.value } : x,
                ),
              )
            }
          />
          <textarea
            aria-label={`Value of ${p.key || "this key"}`}
            rows={Math.min(8, Math.max(1, p.value.split("\n").length))}
            placeholder={
              keep?.includes(p.key) ? "Hidden; leave empty to keep" : "value"
            }
            spellCheck={false}
            autoComplete={secret ? "off" : undefined}
            className={secret ? "kube-secret-value" : undefined}
            value={p.value}
            onChange={(e) =>
              onChange(
                pairs.map((x, j) =>
                  j === i ? { ...x, value: e.target.value } : x,
                ),
              )
            }
          />
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove ${p.key || "this key"}`}
            onClick={() => onChange(pairs.filter((_, j) => j !== i))}
          >
            <Trash2 size={16} aria-hidden="true" />
          </button>
        </div>
      ))}
      <button
        type="button"
        onClick={() => onChange([...pairs, { key: "", value: "" }])}
      >
        <Plus size={17} aria-hidden="true" />
        Add Key
      </button>
    </fieldset>
  );
}

const parseLabels = (text: string) => {
  const out: Record<string, string> = {};
  for (const line of text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)) {
    const [k, ...v] = line.split("=");
    out[k.trim()] = v.join("=").trim();
  }
  return out;
};

export function ConfigForm({
  base,
  namespaces,
  namespace,
  secret,
  onClose,
  onDone,
}: {
  base: string;
  namespaces: string[];
  namespace: string;
  secret: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [ns, setNs] = useState(namespace || namespaces[0] || ""),
    [name, setName] = useState(""),
    [type, setType] = useState("Opaque"),
    [pairs, setPairs] = useState<Pair[]>([{ key: "", value: "" }]),
    [registry, setRegistry] = useState({
      server: "",
      username: "",
      password: "",
      email: "",
    }),
    [tls, setTls] = useState({ certificate: "", key: "" }),
    [labels, setLabels] = useState(""),
    [immutable, setImmutable] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const what = secret ? "Secret" : "ConfigMap";
  async function submit(e: FormEvent) {
    e.preventDefault();
    const data: Record<string, string> = {};
    for (const p of pairs) if (p.key) data[p.key] = p.value;
    setBusy(true);
    try {
      await api(
        `${base}/namespaces/${ns}/${secret ? "secrets" : "configmaps"}`,
        "POST",
        {
          name,
          data,
          labels: parseLabels(labels),
          immutable,
          ...(secret
            ? {
                type,
                registry:
                  type === "kubernetes.io/dockerconfigjson" ? registry : null,
                tls: type === "kubernetes.io/tls" ? tls : null,
              }
            : {}),
        },
      );
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const typed =
    secret &&
    (type === "kubernetes.io/dockerconfigjson" || type === "kubernetes.io/tls");
  return (
    <Modal title={`Create ${what}`} onClose={onClose} wide>
      <form onSubmit={submit}>
        <div className="form-grid">
          <Field label="Namespace">
            <select value={ns} onChange={(e) => setNs(e.target.value)}>
              {namespaces.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </select>
          </Field>
          <Field
            label="Name"
            hint="Lower-case letters, digits, dashes and dots."
          >
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
        </div>
        {secret && (
          <Field label="Type">
            <select value={type} onChange={(e) => setType(e.target.value)}>
              {secretTypes.map(([v, l]) => (
                <option key={v} value={v}>
                  {l} ({v})
                </option>
              ))}
            </select>
          </Field>
        )}
        {type === "kubernetes.io/dockerconfigjson" && secret && (
          <div className="form-grid">
            <Field
              label="Registry"
              hint="For example ghcr.io or registry.example.com"
            >
              <input
                required
                value={registry.server}
                onChange={(e) =>
                  setRegistry({ ...registry, server: e.target.value })
                }
              />
            </Field>
            <Field label="Email" hint="Optional">
              <input
                value={registry.email}
                onChange={(e) =>
                  setRegistry({ ...registry, email: e.target.value })
                }
              />
            </Field>
            <Field label="Username">
              <input
                required
                autoComplete="off"
                value={registry.username}
                onChange={(e) =>
                  setRegistry({ ...registry, username: e.target.value })
                }
              />
            </Field>
            <Field label="Password or token">
              <input
                required
                type="password"
                autoComplete="new-password"
                value={registry.password}
                onChange={(e) =>
                  setRegistry({ ...registry, password: e.target.value })
                }
              />
            </Field>
          </div>
        )}
        {type === "kubernetes.io/tls" && secret && (
          <>
            <Field label="Certificate (PEM)">
              <textarea
                required
                rows={5}
                spellCheck={false}
                value={tls.certificate}
                onChange={(e) =>
                  setTls({ ...tls, certificate: e.target.value })
                }
              />
            </Field>
            <Field label="Private key (PEM)">
              <textarea
                required
                rows={5}
                spellCheck={false}
                className="kube-secret-value"
                value={tls.key}
                onChange={(e) => setTls({ ...tls, key: e.target.value })}
              />
            </Field>
          </>
        )}
        {!typed && (
          <KeyValues pairs={pairs} onChange={setPairs} secret={secret} />
        )}
        <Field label="Labels" hint="One key=value per line. Optional.">
          <textarea
            rows={2}
            value={labels}
            onChange={(e) => setLabels(e.target.value)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={immutable}
            onChange={(e) => setImmutable(e.target.checked)}
          />
          <span>
            Immutable
            <small>
              Its values can never change; replace it with a new one instead.
            </small>
          </span>
        </label>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create {what}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function EditValues({
  base,
  detail,
  secret,
  onClose,
  onDone,
}: {
  base: string;
  detail: ConfigDetail;
  secret: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const original = Object.keys(detail.data).sort();
  const [pairs, setPairs] = useState<Pair[]>(
      original.map((k) => ({ key: k, value: detail.data[k] })),
    ),
    [labels, setLabels] = useState(
      Object.entries(detail.labels)
        .map(([k, v]) => `${k}=${v}`)
        .join("\n"),
    ),
    [override, setOverride] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const set: Record<string, string> = {};
    for (const p of pairs) {
      if (!p.key) continue;
      // A hidden value left empty keeps what is stored.
      if (detail.hidden && original.includes(p.key) && p.value === "") continue;
      if (!detail.hidden && detail.data[p.key] === p.value) continue;
      set[p.key] = p.value;
    }
    const remove = original.filter((k) => !pairs.some((p) => p.key === k));
    setBusy(true);
    try {
      await api(
        `${base}/namespaces/${detail.namespace}/${secret ? "secrets" : "configmaps"}/${detail.name}${override ? "?override=true" : ""}`,
        "PATCH",
        {
          set,
          remove,
          labels: parseLabels(labels),
          resourceVersion: detail.resourceVersion,
        },
      );
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Change ${detail.name}`} onClose={onClose} wide>
      <form onSubmit={submit}>
        {detail.hidden && (
          <p className="notice" role="note">
            You may change this Secret but not read it. Leave a value empty to
            keep it; type a new one to replace it.
          </p>
        )}
        {detail.usedBy.length > 0 && (
          <p className="muted">
            Used by {detail.usedBy.map((u) => `${u.kind} ${u.name}`).join(", ")}
            .
            <HelpTip as="span" doc="kubernetes">
              {" "}
              Variables change when their pods restart; mounted files update on
              their own after a short delay.
            </HelpTip>
          </p>
        )}
        <KeyValues
          pairs={pairs}
          onChange={setPairs}
          secret={secret}
          keep={detail.hidden ? original : undefined}
        />
        <Field label="Labels" hint="One key=value per line.">
          <textarea
            rows={2}
            value={labels}
            onChange={(e) => setLabels(e.target.value)}
          />
        </Field>
        {detail.manager && (
          <label className="check">
            <input
              type="checkbox"
              checked={override}
              onChange={(e) => setOverride(e.target.checked)}
            />
            <span>
              Change it although {detail.manager} manages it
              <small>
                The controller may undo the change, and its source drifts.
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
            className="primary"
            disabled={busy || (!!detail.manager && !override)}
          >
            Save Changes
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function UseInWorkload({
  base,
  namespace,
  source,
  name,
  keys,
  onClose,
  onDone,
}: {
  base: string;
  namespace: string;
  source: "ConfigMap" | "Secret";
  name: string;
  keys: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const workloads = useKube<WorkloadList>(
    withNamespace(`${base}/workloads`, namespace),
  );
  const [target, setTarget] = useState(""),
    [as, setAs] = useState<"env" | "keys" | "files">("env"),
    [prefix, setPrefix] = useState(""),
    [mount, setMount] = useState(`/etc/${name}`),
    [container, setContainer] = useState(""),
    [chosen, setChosen] = useState<Record<string, string>>({}),
    [override, setOverride] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const list = (workloads.data?.workloads ?? []).filter(
    (w) => w.namespace === namespace && w.kind !== "Job",
  );
  const picked = list.find((w) => `${w.kind}/${w.name}` === target);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!picked) return;
    setBusy(true);
    try {
      await api(
        `${base}/namespaces/${namespace}/workloads/${picked.kind}/${picked.name}/attach`,
        "POST",
        {
          source,
          name,
          as,
          prefix,
          mountPath: mount,
          container,
          keys: as === "env" ? {} : chosen,
          override,
        },
      );
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Use ${name} in a Workload`} onClose={onClose}>
      <form onSubmit={submit}>
        <Loading
          error={workloads.error}
          ready={!!workloads.data}
          what="workloads"
        >
          <Field label="Workload" hint="New pods roll out with the change.">
            <select
              required
              value={target}
              onChange={(e) => setTarget(e.target.value)}
            >
              <option value="">Choose…</option>
              {list.map((w) => (
                <option key={w.kind + w.name} value={`${w.kind}/${w.name}`}>
                  {w.name} ({w.kind})
                  {w.manager ? ` · managed by ${w.manager}` : ""}
                </option>
              ))}
            </select>
          </Field>
        </Loading>
        <fieldset className="kube-scope-choice">
          <legend>How</legend>
          {(
            [
              ["env", "Every key as an environment variable"],
              ["keys", "Chosen keys as named variables"],
              ["files", "As files in a folder"],
            ] as const
          ).map(([v, l]) => (
            <label className="check" key={v}>
              <input
                type="radio"
                name="as"
                checked={as === v}
                onChange={() => setAs(v)}
              />
              <span>{l}</span>
            </label>
          ))}
        </fieldset>
        {as === "env" && (
          <Field label="Variable prefix" hint="Optional, such as APP_">
            <input value={prefix} onChange={(e) => setPrefix(e.target.value)} />
          </Field>
        )}
        {as === "files" && (
          <Field
            label="Folder"
            keepHint
            hint="An absolute path; each key becomes a file there."
          >
            <input
              required
              value={mount}
              onChange={(e) => setMount(e.target.value)}
            />
          </Field>
        )}
        {as !== "env" && (
          <fieldset className="kube-fieldset">
            <legend>
              {as === "keys"
                ? "Keys and variable names"
                : "Only these keys (optional)"}
            </legend>
            {keys.map((k) => (
              <div className="kube-kv-row compact" key={k}>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={k in chosen}
                    onChange={(e) => {
                      const next = { ...chosen };
                      if (e.target.checked)
                        next[k] =
                          as === "keys"
                            ? k.toUpperCase().replace(/[^A-Z0-9_]/g, "_")
                            : "";
                      else delete next[k];
                      setChosen(next);
                    }}
                  />
                  <span className="mono-cell">{k}</span>
                </label>
                {as === "keys" && k in chosen && (
                  <input
                    aria-label={`Variable for ${k}`}
                    value={chosen[k]}
                    onChange={(e) =>
                      setChosen({ ...chosen, [k]: e.target.value })
                    }
                  />
                )}
              </div>
            ))}
          </fieldset>
        )}
        <Field label="Container" hint="Empty changes every container.">
          <input
            value={container}
            onChange={(e) => setContainer(e.target.value)}
          />
        </Field>
        {picked?.manager && (
          <label className="check">
            <input
              type="checkbox"
              checked={override}
              onChange={(e) => setOverride(e.target.checked)}
            />
            <span>
              Change it although {picked.manager} manages it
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
            disabled={busy || !picked || (!!picked.manager && !override)}
          >
            Use in Workload
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ConfigDetailDialog({
  base,
  row,
  secret,
  onClose,
  onEdit,
  onUse,
  onYaml,
  onDelete,
}: {
  base: string;
  row: ConfigRow;
  secret: boolean;
  onClose: () => void;
  onEdit: (d: ConfigDetail) => void;
  onUse: (d: ConfigDetail) => void;
  onYaml: (d: ConfigDetail) => void;
  onDelete: (d: ConfigDetail) => void;
}) {
  const d = useKube<ConfigDetail>(
    `${base}/namespaces/${row.namespace}/${secret ? "secrets" : "configmaps"}/${row.name}`,
  );
  const [shown, setShown] = useState<Record<string, boolean>>({});
  return (
    <Modal
      title={`${secret ? "Secret" : "ConfigMap"} ${row.name}`}
      onClose={onClose}
      wide
    >
      <Loading error={d.error} ready={!!d.data} what={row.name}>
        {d.data && (
          <>
            <Facts
              items={[
                ["Namespace", d.data.namespace],
                ["Type", secret ? d.data.type : undefined],
                ["Created", <Ago key="c" at={d.data.created} />],
                ["Managed by", d.data.manager || "Applied directly"],
                ["Immutable", d.data.immutable ? "Yes" : "No"],
                [
                  "Used by",
                  d.data.usedBy.length
                    ? d.data.usedBy
                        .map(
                          (u) =>
                            `${u.kind} ${u.name} (${howWords[u.how] ?? u.how})`,
                        )
                        .join("; ")
                    : "No workload in this namespace",
                ],
              ]}
            />
            {d.data.hidden && (
              <p className="notice" role="note">
                Your role shows this Secret's keys, not its values.
              </p>
            )}
            <dl className="kube-values">
              {Object.keys(d.data.data)
                .sort()
                .map((k) => (
                  <div key={k}>
                    <dt>{k}</dt>
                    <dd>
                      {d.data!.hidden ? (
                        <span className="muted">Hidden</span>
                      ) : secret && !shown[k] ? (
                        <button
                          type="button"
                          onClick={() => setShown({ ...shown, [k]: true })}
                        >
                          Show Value
                        </button>
                      ) : (
                        <pre>{d.data!.data[k] || " "}</pre>
                      )}
                    </dd>
                  </div>
                ))}
              {d.data.binary.map((k) => (
                <div key={k}>
                  <dt>{k}</dt>
                  <dd className="muted">Binary data</dd>
                </div>
              ))}
            </dl>
            <div className="form-actions">
              {d.data.canEdit && (
                <>
                  <button
                    type="button"
                    className="danger"
                    onClick={() => onDelete(d.data!)}
                  >
                    Delete
                  </button>
                  <button
                    type="button"
                    onClick={() => onYaml(d.data!)}
                    disabled={d.data.hidden}
                  >
                    Edit YAML
                  </button>
                  <button type="button" onClick={() => onUse(d.data!)}>
                    Use in a Workload
                  </button>
                  <button
                    type="button"
                    className="primary"
                    onClick={() => onEdit(d.data!)}
                    disabled={d.data.immutable}
                  >
                    Change Values
                  </button>
                </>
              )}
            </div>
          </>
        )}
      </Loading>
    </Modal>
  );
}

function DeleteConfig({
  base,
  detail,
  secret,
  onClose,
  onDone,
}: {
  base: string;
  detail: ConfigDetail;
  secret: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const kind = secret ? "Secret" : "ConfigMap";
  return (
    <Modal title={`Delete ${kind} ${detail.name}`} onClose={onClose}>
      <p>
        {detail.usedBy.length ? (
          <>
            <Status tone="warn">In use</Status> by{" "}
            {detail.usedBy.map((u) => `${u.kind} ${u.name}`).join(", ")}. Their
            new pods will not start until it exists again.
          </>
        ) : (
          "No workload in this namespace uses it."
        )}
      </p>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            try {
              await api(
                `${base}/namespaces/${detail.namespace}/objects/${kind}/${detail.name}${detail.manager ? "?override=true" : ""}`,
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
          Delete {kind}
        </button>
      </div>
    </Modal>
  );
}

// ConfigSection is the ConfigMaps or Secrets list with its actions.
export function ConfigSection({
  cluster,
  namespace,
  namespaces,
  me,
  secret,
  generation,
}: {
  cluster: string;
  namespace: string;
  namespaces: string[];
  me: Me | undefined;
  secret: boolean;
  generation: number;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const rows = useKube<ConfigRow[]>(
    withNamespace(`${base}/${secret ? "secrets" : "configmaps"}`, namespace),
    [generation],
  );
  const writable = namespaces.filter((n) => can(me, "deploy", n));
  const [mode, setMode] = useState<"" | "form" | "yaml">(""),
    [open, setOpen] = useState<ConfigRow | null>(null),
    [editing, setEditing] = useState<ConfigDetail | null>(null),
    [using, setUsing] = useState<ConfigDetail | null>(null),
    [yaml, setYaml] = useState<ConfigDetail | null>(null),
    [removing, setRemoving] = useState<ConfigDetail | null>(null);
  const kind = secret ? "Secret" : "ConfigMap";
  const done = () => {
    setMode("");
    setOpen(null);
    setEditing(null);
    setUsing(null);
    setYaml(null);
    setRemoving(null);
    void rows.reload();
  };
  useEffect(() => setOpen(null), [namespace]);
  const target = namespace || writable[0] || "default";
  const template = secret
    ? `apiVersion: v1\nkind: Secret\nmetadata:\n  name: my-secret\n  namespace: ${target}\ntype: Opaque\nstringData:\n  PASSWORD: change-me\n`
    : `apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: my-config\n  namespace: ${target}\ndata:\n  LOG_LEVEL: info\n`;
  return (
    <>
      <Section
        title={secret ? "Secrets" : "ConfigMaps"}
        count={rows.data?.length ?? null}
        at={rows.at}
        empty={`No ${secret ? "Secrets" : "ConfigMaps"}.`}
        action={
          writable.length > 0 && (
            <div className="button-row">
              <button type="button" onClick={() => setMode("yaml")}>
                From YAML
              </button>
              <button type="button" onClick={() => setMode("form")}>
                <Plus size={17} aria-hidden="true" />
                Create {kind}
              </button>
            </div>
          )
        }
      >
        <Loading
          error={rows.error}
          ready={!!rows.data}
          what={secret ? "Secrets" : "ConfigMaps"}
        >
          {secret && (
            <HelpTip doc="kubernetes" className="panel-note">
              Lists show key names and sizes only, never values.
            </HelpTip>
          )}
          <ConfigTable
            rows={rows.data ?? []}
            all={namespace === ""}
            secret={secret}
            onOpen={setOpen}
            actions={(c) =>
              can(me, "deploy", c.namespace)
                ? [
                    { label: "Open", onSelect: () => setOpen(c) },
                    {
                      label: "Delete",
                      danger: true,
                      onSelect: () =>
                        api<ConfigDetail>(
                          `${base}/namespaces/${c.namespace}/${secret ? "secrets" : "configmaps"}/${c.name}`,
                        )
                          .then(setRemoving)
                          .catch(() => setOpen(c)),
                    },
                  ]
                : [{ label: "Open", onSelect: () => setOpen(c) }]
            }
          />
        </Loading>
      </Section>
      {mode === "form" && (
        <ConfigForm
          base={base}
          namespaces={writable}
          namespace={namespace}
          secret={secret}
          onClose={() => setMode("")}
          onDone={done}
        />
      )}
      {mode === "yaml" && (
        <ManifestDialog
          cluster={cluster}
          namespace={target}
          title={`${kind} From YAML`}
          initial={template}
          onClose={() => setMode("")}
          onApplied={done}
        />
      )}
      {open && !editing && !using && !yaml && !removing && (
        <ConfigDetailDialog
          base={base}
          row={open}
          secret={secret}
          onClose={() => setOpen(null)}
          onEdit={setEditing}
          onUse={setUsing}
          onYaml={setYaml}
          onDelete={setRemoving}
        />
      )}
      {editing && (
        <EditValues
          base={base}
          detail={editing}
          secret={secret}
          onClose={() => setEditing(null)}
          onDone={done}
        />
      )}
      {using && (
        <UseInWorkload
          base={base}
          namespace={using.namespace}
          source={kind}
          name={using.name}
          keys={[...Object.keys(using.data), ...using.binary].sort()}
          onClose={() => setUsing(null)}
          onDone={done}
        />
      )}
      {yaml && (
        <ManifestDialog
          cluster={cluster}
          namespace={yaml.namespace}
          title={`Edit ${kind} ${yaml.name}`}
          initial={yaml.yaml}
          onClose={() => setYaml(null)}
          onApplied={done}
        />
      )}
      {removing && (
        <DeleteConfig
          base={base}
          detail={removing}
          secret={secret}
          onClose={() => setRemoving(null)}
          onDone={done}
        />
      )}
    </>
  );
}
