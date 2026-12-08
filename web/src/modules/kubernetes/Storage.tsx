// Storage: classes and what they can do, the rules a cluster
// administrator sets for them, claims with sizing, and attaching claims
// to workloads.
import { useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status, bytes } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import {
  ClaimTable,
  Loading,
  Section,
  VolumeTable,
  useKube,
  withNamespace,
  type Storage,
  type WorkloadList,
} from "./Dashboard";
import { can, type ClusterSettings, type Me } from "./Access";
import { DeleteObject } from "./Networking";
import { HelpTip } from "../../components/HelpTip";

type StorageClass = {
  name: string;
  provisioner: string;
  default: boolean;
  expansion: boolean;
  reclaimPolicy: string;
  bindingMode: string;
  accessModes: string[];
  modesKnown: boolean;
  enabled: boolean;
  maxSize?: string;
  capacity?: string;
  claimed: number;
};
type StorageRule = {
  disabled: boolean;
  accessModes: string[];
  maxSize: string;
  capacity: string;
};
type Claim = Storage["claims"][number];

const modes = [
  "ReadWriteOnce",
  "ReadOnlyMany",
  "ReadWriteMany",
  "ReadWriteOncePod",
];
const modeWords: Record<string, string> = {
  ReadWriteOnce: "One node reads and writes",
  ReadOnlyMany: "Many nodes read",
  ReadWriteMany: "Many nodes read and write",
  ReadWriteOncePod: "One pod reads and writes",
};

function ClassRules({
  base,
  settings,
  sc,
  onClose,
  onDone,
}: {
  base: string;
  settings: ClusterSettings;
  sc: StorageClass;
  onClose: () => void;
  onDone: () => void;
}) {
  const all =
    (settings.storageClasses as Record<string, StorageRule> | undefined) ?? {};
  const [rule, setRule] = useState<StorageRule>(
      all[sc.name] ?? {
        disabled: false,
        accessModes: [],
        maxSize: "",
        capacity: "",
      },
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`${base}/settings`, "PUT", {
        ...settings,
        storageClasses: { ...all, [sc.name]: rule },
      });
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Rules for ${sc.name}`} onClose={onClose}>
      <form onSubmit={submit}>
        <label className="check">
          <input
            type="checkbox"
            checked={!rule.disabled}
            onChange={(e) => setRule({ ...rule, disabled: !e.target.checked })}
          />
          <span>
            Offer this class
            <small>Off: only cluster administrators can use it.</small>
          </span>
        </label>
        <fieldset className="kube-fieldset">
          <legend>Access modes it supports</legend>
          <p className="muted">
            <HelpTip as="span" doc="kubernetes">
              Kubernetes does not say which modes a class supports.{" "}
            </HelpTip>
            {sc.modesKnown && !rule.accessModes.length ? (
              `WeManageIt knows ${sc.provisioner}: ${sc.accessModes.join(", ")}.`
            ) : (
              <HelpTip as="span" doc="kubernetes">
                Choose them so claims asking for others are refused.
              </HelpTip>
            )}{" "}
            None chosen uses what WeManageIt knows.
          </p>
          {modes.map((m) => (
            <label className="check" key={m}>
              <input
                type="checkbox"
                checked={rule.accessModes.includes(m)}
                onChange={(e) =>
                  setRule({
                    ...rule,
                    accessModes: e.target.checked
                      ? [...rule.accessModes, m]
                      : rule.accessModes.filter((x) => x !== m),
                  })
                }
              />
              <span>
                {m}
                <HelpTip as="small" doc="kubernetes">
                  {modeWords[m]}
                </HelpTip>
              </span>
            </label>
          ))}
        </fieldset>
        <div className="form-grid">
          <Field
            helpDoc="kubernetes"
            label="Largest claim"
            hint="For people below cluster administrator. Empty: no limit."
          >
            <input
              value={rule.maxSize}
              placeholder="50Gi"
              onChange={(e) =>
                setRule({ ...rule, maxSize: e.target.value.trim() })
              }
            />
          </Field>
          <Field
            helpDoc="kubernetes"
            label="Capacity behind it"
            hint="With the overcommit limit, claims past it are refused."
          >
            <input
              value={rule.capacity}
              placeholder="1Ti"
              onChange={(e) =>
                setRule({ ...rule, capacity: e.target.value.trim() })
              }
            />
          </Field>
        </div>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Rules
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ClaimDialog({
  base,
  namespaces,
  namespace,
  classes,
  onClose,
  onDone,
}: {
  base: string;
  namespaces: string[];
  namespace: string;
  classes: StorageClass[];
  onClose: () => void;
  onDone: () => void;
}) {
  const def = classes.find((c) => c.default);
  const [ns, setNs] = useState(namespace || namespaces[0] || ""),
    [name, setName] = useState(""),
    [cls, setCls] = useState(""),
    [size, setSize] = useState("10Gi"),
    [chosen, setChosen] = useState<string[]>(["ReadWriteOnce"]),
    [block, setBlock] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const sc = classes.find((c) => c.name === cls) ?? def;
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`${base}/namespaces/${ns}/claims`, "POST", {
        name,
        storageClass: cls,
        size,
        accessModes: chosen,
        volumeMode: block ? "Block" : "Filesystem",
      });
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Volume Claim" onClose={onClose}>
      <form onSubmit={submit}>
        <div className="form-grid">
          <Field label="Namespace">
            <select value={ns} onChange={(e) => setNs(e.target.value)}>
              {namespaces.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </select>
          </Field>
          <Field label="Name">
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Storage class">
            <select value={cls} onChange={(e) => setCls(e.target.value)}>
              <option value="">
                Default{def ? ` (${def.name})` : " (none set)"}
              </option>
              {classes.map((c) => (
                <option key={c.name} value={c.name}>
                  {c.name} · {c.provisioner}
                </option>
              ))}
            </select>
          </Field>
          <Field
            helpDoc="kubernetes"
            label="Size"
            hint={
              sc?.maxSize ? `At most ${sc.maxSize}.` : "Such as 10Gi or 500Mi."
            }
          >
            <input
              required
              value={size}
              onChange={(e) => setSize(e.target.value.trim())}
            />
          </Field>
        </div>
        {sc && (
          <p className="muted">
            {sc.name}{" "}
            {sc.expansion
              ? "can grow claims later"
              : "cannot grow claims later; choose the size you need"}
            {sc.bindingMode === "WaitForFirstConsumer"
              ? ", and creates the volume when a pod first uses it."
              : "."}
          </p>
        )}
        <fieldset className="kube-fieldset">
          <legend>Access</legend>
          {modes.map((m) => {
            const supported = !sc || sc.accessModes.includes(m);
            return (
              <label className="check" key={m}>
                <input
                  type="checkbox"
                  disabled={!supported}
                  checked={chosen.includes(m)}
                  onChange={(e) =>
                    setChosen(
                      e.target.checked
                        ? [...chosen, m]
                        : chosen.filter((x) => x !== m),
                    )
                  }
                />
                <span>
                  {m}
                  <HelpTip as="small" doc="kubernetes" keep={!supported}>
                    {modeWords[m]}
                    {supported ? "" : ` · ${sc?.name} does not support it`}
                  </HelpTip>
                </span>
              </label>
            );
          })}
        </fieldset>
        <label className="check">
          <input
            type="checkbox"
            checked={block}
            onChange={(e) => setBlock(e.target.checked)}
          />
          <span>
            Raw block device
            <HelpTip as="small" doc="kubernetes">
              For software that manages its own disk format.
            </HelpTip>
          </span>
        </label>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || chosen.length === 0}>
            Create Claim
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ResizeDialog({
  base,
  claim,
  sc,
  onClose,
  onDone,
}: {
  base: string;
  claim: Claim;
  sc?: StorageClass;
  onClose: () => void;
  onDone: () => void;
}) {
  const [size, setSize] = useState(claim.requested || claim.capacity || ""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Modal title={`Resize ${claim.name}`} onClose={onClose}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          try {
            await api(
              `${base}/namespaces/${claim.namespace}/claims/${claim.name}/size`,
              "PUT",
              { size },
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
          Volumes only grow.{" "}
          {sc
            ? `${sc.name} ${sc.expansion ? "allows it" : "does not allow it"}.`
            : ""}{" "}
          Some drivers grow the filesystem only when a pod restarts.
        </p>
        <Field label="New size">
          <input
            required
            value={size}
            onChange={(e) => setSize(e.target.value.trim())}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Resize
          </button>
        </div>
      </form>
    </Modal>
  );
}

function MountDialog({
  base,
  claim,
  detach,
  onClose,
  onDone,
}: {
  base: string;
  claim: Claim;
  detach: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const workloads = useKube<WorkloadList>(
    withNamespace(`${base}/workloads`, claim.namespace),
  );
  const [target, setTarget] = useState(""),
    [path, setPath] = useState("/data"),
    [subPath, setSubPath] = useState(""),
    [readOnly, setReadOnly] = useState(false),
    [container, setContainer] = useState(""),
    [override, setOverride] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const list = (workloads.data?.workloads ?? []).filter(
    (w) => w.kind !== "Job",
  );
  const picked = list.find((w) => `${w.kind}/${w.name}` === target);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!picked) return;
    setBusy(true);
    try {
      const url = `${base}/namespaces/${claim.namespace}/workloads/${picked.kind}/${picked.name}/claims`;
      if (detach)
        await api(
          `${url}/${claim.name}${override ? "?override=true" : ""}`,
          "DELETE",
        );
      else
        await api(url, "POST", {
          claim: claim.name,
          mountPath: path,
          subPath,
          readOnly,
          container,
          override,
        });
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        detach ? `Detach ${claim.name}` : `Attach ${claim.name} to a Workload`
      }
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <p className="muted">
          {detach
            ? "Removes the volume and its mounts from the workload, which rolls out. The claim and its data stay."
            : "The workload rolls out new pods with the volume mounted."}
          {claim.accessModes.includes("ReadWriteOnce") && !detach
            ? " This claim can be used by pods on one node only."
            : ""}
        </p>
        <Loading
          error={workloads.error}
          ready={!!workloads.data}
          what="workloads"
        >
          <Field label="Workload">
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
        {!detach && (
          <>
            <div className="form-grid">
              <Field label="Mount path">
                <input
                  required
                  value={path}
                  onChange={(e) => setPath(e.target.value)}
                />
              </Field>
              <Field label="Sub-path" hint="Optional folder inside the volume.">
                <input
                  value={subPath}
                  onChange={(e) => setSubPath(e.target.value)}
                />
              </Field>
              <Field
                label="Container"
                hint="Empty mounts it in every container."
              >
                <input
                  value={container}
                  onChange={(e) => setContainer(e.target.value)}
                />
              </Field>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={readOnly}
                onChange={(e) => setReadOnly(e.target.checked)}
              />
              <span>Read only</span>
            </label>
          </>
        )}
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
            className={detach ? "danger" : "primary"}
            disabled={busy || !picked || (!!picked.manager && !override)}
          >
            {detach ? "Detach" : "Attach"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function StorageTab({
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
  const storage = useKube<Storage>(
    withNamespace(`${base}/storage`, namespace),
    [generation],
  );
  const classes = useKube<StorageClass[]>(`${base}/storageclasses`, [
    generation,
  ]);
  const admin = can(me, "manage");
  const writable = namespaces.filter((n) => can(me, "deploy", n));
  const [dialog, setDialog] = useState<
    | { kind: "rules"; sc: StorageClass }
    | { kind: "create" }
    | { kind: "resize"; claim: Claim }
    | { kind: "mount" | "unmount"; claim: Claim }
    | { kind: "delete"; claim: Claim }
    | null
  >(null);
  const done = () => {
    setDialog(null);
    void storage.reload();
    void classes.reload();
  };
  const classOf = (c: Claim) =>
    classes.data?.find(
      (s) =>
        s.name ===
        (c.storageClass || classes.data?.find((d) => d.default)?.name),
    );
  return (
    <>
      <Panel
        title="Storage Classes"
        flush
        meta={classes.data ? `${classes.data.length}` : undefined}
      >
        <Loading
          error={classes.error}
          ready={!!classes.data}
          what="storage classes"
        >
          {classes.data?.length === 0 ? (
            <p className="panel-note">
              No storage classes{" "}
              {admin ? "in this cluster" : "are offered to you"}.
            </p>
          ) : (
            <div
              className="table-scroll"
              tabIndex={0}
              aria-label="Storage classes"
            >
              <table>
                <thead>
                  <tr>
                    <th scope="col">Class</th>
                    <th scope="col">Access modes</th>
                    <th scope="col">Can grow</th>
                    <th scope="col">Claimed</th>
                    {admin && <th scope="col">Offered</th>}
                    {admin && (
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    )}
                  </tr>
                </thead>
                <tbody>
                  {classes.data?.map((sc) => (
                    <tr key={sc.name}>
                      <th scope="row">
                        {sc.name}
                        <small className="row-detail">
                          {sc.provisioner}
                          {sc.default ? " · default" : ""} ·{" "}
                          {sc.reclaimPolicy === "Retain"
                            ? "keeps volumes"
                            : "deletes volumes"}{" "}
                          with their claim
                        </small>
                      </th>
                      <td>
                        {sc.accessModes.join(", ")}
                        {!sc.modesKnown && (
                          <small className="row-detail">
                            Assumed; set the class rules
                          </small>
                        )}
                      </td>
                      <td>
                        {sc.expansion ? (
                          <Status tone="good">Yes</Status>
                        ) : (
                          <Status tone="neutral">No</Status>
                        )}
                      </td>
                      <td>
                        {bytes(sc.claimed)}
                        {sc.capacity && (
                          <small className="row-detail">of {sc.capacity}</small>
                        )}
                        {sc.maxSize && (
                          <small className="row-detail">
                            at most {sc.maxSize} per claim
                          </small>
                        )}
                      </td>
                      {admin && (
                        <td>
                          {sc.enabled ? (
                            <Status tone="good">Offered</Status>
                          ) : (
                            <Status tone="neutral">Administrators only</Status>
                          )}
                        </td>
                      )}
                      {admin && (
                        <td>
                          <RowMenu
                            label={sc.name}
                            actions={[
                              {
                                label: "Rules",
                                onSelect: () =>
                                  setDialog({ kind: "rules", sc }),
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
          )}
        </Loading>
      </Panel>
      <Loading error={storage.error} ready={!!storage.data} what="volumes">
        {storage.data && (
          <>
            <Section
              title="Volume Claims"
              count={storage.data.claims.length}
              at={storage.at}
              empty="No persistent volume claims."
              action={
                writable.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setDialog({ kind: "create" })}
                  >
                    <Plus size={17} aria-hidden="true" />
                    Create Claim
                  </button>
                )
              }
            >
              <ClaimTable
                rows={storage.data.claims}
                all={namespace === ""}
                actions={(c) =>
                  can(me, "deploy", c.namespace)
                    ? [
                        {
                          label: "Resize",
                          disabled: classOf(c) ? !classOf(c)!.expansion : false,
                          reason:
                            classOf(c) && !classOf(c)!.expansion
                              ? `${classOf(c)!.name} cannot grow volumes`
                              : undefined,
                          onSelect: () =>
                            setDialog({ kind: "resize", claim: c }),
                        },
                        {
                          label: "Attach to a Workload",
                          onSelect: () =>
                            setDialog({ kind: "mount", claim: c }),
                        },
                        {
                          label: "Detach From a Workload",
                          onSelect: () =>
                            setDialog({ kind: "unmount", claim: c }),
                        },
                        {
                          label: "Delete",
                          danger: true,
                          onSelect: () =>
                            setDialog({ kind: "delete", claim: c }),
                        },
                      ]
                    : []
                }
              />
            </Section>
            {storage.data.volumesHidden ? (
              <p className="notice" role="note">
                PersistentVolumes belong to the whole cluster; your role or this
                connection cannot list them.
              </p>
            ) : (
              <Section
                title="Persistent Volumes"
                count={storage.data.volumes.length}
                empty={
                  namespace
                    ? `No volumes are bound to claims in ${namespace}.`
                    : "No persistent volumes."
                }
              >
                <VolumeTable rows={storage.data.volumes} />
              </Section>
            )}
          </>
        )}
      </Loading>
      {dialog?.kind === "rules" && settings && (
        <ClassRules
          base={base}
          settings={settings}
          sc={dialog.sc}
          onClose={() => setDialog(null)}
          onDone={() => {
            done();
            onSettings();
          }}
        />
      )}
      {dialog?.kind === "create" && (
        <ClaimDialog
          base={base}
          namespaces={writable}
          namespace={namespace}
          classes={classes.data ?? []}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "resize" && (
        <ResizeDialog
          base={base}
          claim={dialog.claim}
          sc={classOf(dialog.claim)}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {(dialog?.kind === "mount" || dialog?.kind === "unmount") && (
        <MountDialog
          base={base}
          claim={dialog.claim}
          detach={dialog.kind === "unmount"}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.kind === "delete" && (
        <DeleteObject
          base={base}
          what="PersistentVolumeClaim"
          ns={dialog.claim.namespace}
          name={dialog.claim.name}
          impact={`${dialog.claim.usedBy.length ? `Pods ${dialog.claim.usedBy.join(", ")} mount it; Kubernetes deletes the claim once they stop. ` : ""}${
            classOf(dialog.claim)?.reclaimPolicy === "Retain"
              ? "Its volume is kept, released for an administrator to reclaim."
              : "Its volume and data are deleted with it. This cannot be undone."
          }`}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
    </>
  );
}
