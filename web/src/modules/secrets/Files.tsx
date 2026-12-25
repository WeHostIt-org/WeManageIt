// Config Files: trees of files with references to secrets, kept in the
// memory of the Servers they are assigned to (docs/CONFIG-FILES.md).
import { useState } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { Loaded } from "./Loaded";
import { ReasonField } from "./Rotation";
import { PendingTargets } from "./Targets";
import { fromDateInput, reasonProblem, type Choices } from "./model";
import {
  chainOf,
  deliveryState,
  parseValues,
  releaseVersions,
  targetKinds,
  toSave,
  valuesText,
  type Assignment,
  type Tree,
  type TreeChange,
  type TreeDetail,
  type TreeFile,
} from "./files-model";

export function FilesTab() {
  const [open, setOpen] = useState(""),
    [creating, setCreating] = useState(false),
    [assigning, setAssigning] = useState(false),
    [archived, setArchived] = useState(false),
    [notice, setNotice] = useState("");
  const read = useList<Tree[]>("/config-trees");
  const assignments = useList<Assignment[]>("/config-assignments");
  if (open)
    return (
      <TreeView
        id={open}
        onBack={() => {
          setOpen("");
          void read.reload();
          void assignments.reload();
        }}
      />
    );
  return (
    <>
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <Loaded read={read} label="Loading config files…">
        {(trees) => {
          const list = trees.filter((t) => archived || !t.archivedAt);
          return (
            <Panel
              title="Trees"
              action={
                <button
                  type="button"
                  className="primary"
                  onClick={() => setCreating(true)}
                >
                  <Plus size={16} aria-hidden="true" /> Create Tree
                </button>
              }
            >
              <p className="help-text">
                A tree takes the files and values of its parent over and may
                replace each of them.
              </p>
              {list.length === 0 ? (
                <p>No trees yet.</p>
              ) : (
                <div className="table-scroll">
                  <table aria-label="Config file trees">
                    <thead>
                      <tr>
                        <th>TREE</th>
                        <th>FILES</th>
                        <th>ASSIGNED</th>
                        <th>VERSION</th>
                        <th>CHANGED</th>
                      </tr>
                    </thead>
                    <tbody>
                      {list.map((t) => (
                        <tr key={t.id}>
                          <td>
                            <button
                              type="button"
                              className="link"
                              onClick={() => setOpen(t.id)}
                            >
                              {t.path}
                            </button>{" "}
                            {t.archivedAt && (
                              <Status tone="neutral">Archived</Status>
                            )}
                            {t.description && (
                              <div className="muted">{t.description}</div>
                            )}
                          </td>
                          <td>{t.files}</td>
                          <td>{t.assignments}</td>
                          <td>{t.version}</td>
                          <td>
                            {formatDateTime(t.updatedAt)}
                            <div className="muted">{t.updatedBy}</div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              {trees.some((t) => t.archivedAt) && (
                <label className="check">
                  <input
                    type="checkbox"
                    checked={archived}
                    onChange={(e) => setArchived(e.target.checked)}
                  />{" "}
                  Show Archived Trees
                </label>
              )}
            </Panel>
          );
        }}
      </Loaded>
      <Loaded read={assignments} label="Loading assignments…">
        {(list) => (
          <Assignments
            list={list}
            trees={read.data ?? []}
            onAssign={() => setAssigning(true)}
            onChanged={(text) => {
              setNotice(text);
              void assignments.reload();
            }}
          />
        )}
      </Loaded>
      {creating && (
        <CreateTree
          trees={(read.data ?? []).filter((t) => !t.archivedAt)}
          onClose={() => setCreating(false)}
          onSaved={(id) => {
            setCreating(false);
            setOpen(id);
          }}
        />
      )}
      {assigning && (
        <AssignDialog
          trees={(read.data ?? []).filter((t) => !t.archivedAt)}
          onClose={() => setAssigning(false)}
          onSaved={() => {
            setAssigning(false);
            setNotice("Assigned.");
            void assignments.reload();
            void read.reload();
          }}
        />
      )}
    </>
  );
}

function CreateTree({
  trees,
  onClose,
  onSaved,
}: {
  trees: Tree[];
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [name, setName] = useState(""),
    [parentId, setParent] = useState(""),
    [description, setDescription] = useState(""),
    [error, setError] = useState("");
  return (
    <Modal title="Create Tree" onClose={onClose}>
      <form onSubmit={(e) => e.preventDefault()}>
        <ErrorBox error={error} />
        <Field label="Name" hint="Small letters, digits, dots and dashes.">
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Parent">
          <select value={parentId} onChange={(e) => setParent(e.target.value)}>
            <option value="">None</option>
            {trees.map((t) => (
              <option key={t.id} value={t.id}>
                {t.path}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Description">
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            disabled={!name.trim()}
            onClick={async () => {
              try {
                const t = await api<Tree>("/config-trees", "POST", {
                  name,
                  parentId,
                  description,
                  files: [],
                  values: {},
                });
                onSaved(t.id);
              } catch (e) {
                setError(message(e));
              }
            }}
          >
            Create Tree
          </Button>
        </div>
      </form>
    </Modal>
  );
}

type Draft = TreeFile & { key: number; fresh?: boolean };
let keys = 0;

function TreeView({ id, onBack }: { id: string; onBack: () => void }) {
  const read = useList<TreeDetail>("/config-trees/" + id);
  return (
    <>
      <div className="form-actions">
        <button type="button" onClick={onBack}>
          Back to Config Files
        </button>
      </div>
      <Loaded read={read} label="Loading the files…">
        {(t) => (
          <>
            <TreeEditor
              key={t.version + (t.archivedAt ?? "")}
              tree={t}
              onSaved={() => void read.reload()}
            />
            <Effective files={t.effective} />
            <Versions tree={t} onChanged={() => void read.reload()} />
          </>
        )}
      </Loaded>
    </>
  );
}

function TreeEditor({
  tree,
  onSaved,
}: {
  tree: TreeDetail;
  onSaved: () => void;
}) {
  const [files, setFiles] = useState<Draft[]>(() =>
      tree.own.map((f) => ({ ...f, key: ++keys })),
    ),
    [values, setValues] = useState(valuesText(tree.values)),
    [name, setName] = useState(tree.name),
    [description, setDescription] = useState(tree.description),
    [note, setNote] = useState(""),
    [error, setError] = useState("");
  const locked = !!tree.archivedAt;
  const patch = (key: number, p: Partial<Draft>) =>
    setFiles((all) => all.map((f) => (f.key === key ? { ...f, ...p } : f)));
  async function save() {
    setError("");
    try {
      await api("/config-trees/" + tree.id, "PUT", {
        name,
        description,
        note,
        version: tree.version,
        files: files.map(toSave),
        values: parseValues(values),
      });
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  async function archive() {
    if (
      !locked &&
      !(await confirmAction({
        title: `Archive ${tree.path}?`,
        body: "Its versions stay, and it can be brought back.",
        confirmLabel: "Archive Tree",
      }))
    )
      return;
    setError("");
    try {
      await api(`/config-trees/${tree.id}/archive`, "POST", {
        restore: locked,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title={tree.path}
      action={
        <Button type="button" onClick={archive}>
          {locked ? "Bring Back" : "Archive Tree"}
        </Button>
      }
    >
      <ErrorBox error={error} />
      {tree.problem && (
        <p className="notice warning" role="status">
          Not deliverable: {tree.problem}.
        </p>
      )}
      <fieldset className="plain-fieldset" disabled={locked}>
        <legend className="sr-only">Files and Values</legend>
        <div className="form-grid">
          <Field label="Name">
            <input value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Description">
            <input
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
        </div>
        <p className="help-text">
          Write <code>{"${secret:NAME}"}</code> for a secret and{" "}
          <code>{"${value:NAME}"}</code> for a value. Both are filled in when
          the files are delivered.
        </p>
        {files.map((f) => (
          <FileFields
            key={f.key}
            file={f}
            inherited={!!tree.parentId}
            onChange={(p) => patch(f.key, p)}
            onRemove={() => setFiles((x) => x.filter((y) => y.key !== f.key))}
          />
        ))}
        <button
          type="button"
          onClick={() =>
            setFiles((x) => [
              ...x,
              {
                key: ++keys,
                path: "",
                mode: "0400",
                sensitive: false,
                hidden: false,
                content: "",
                fresh: true,
              },
            ])
          }
        >
          <Plus size={16} aria-hidden="true" /> Add File
        </button>
        <Field
          label="Values"
          hint="One NAME=text a line. A value may name a secret."
        >
          <textarea
            className="mono"
            rows={5}
            spellCheck={false}
            value={values}
            onChange={(e) => setValues(e.target.value)}
          />
        </Field>
        {Object.keys(tree.inherited ?? {}).length > 0 && (
          <p>
            Values from the parent: {Object.keys(tree.inherited!).join(", ")}
          </p>
        )}
        <Field label="What Changed">
          <input value={note} onChange={(e) => setNote(e.target.value)} />
        </Field>
        <div className="form-actions">
          <Button type="button" className="primary" onClick={save}>
            Save Version {tree.version + 1}
          </Button>
        </div>
      </fieldset>
    </Panel>
  );
}

function FileFields({
  file,
  inherited,
  onChange,
  onRemove,
}: {
  file: Draft;
  inherited: boolean;
  onChange: (p: Partial<Draft>) => void;
  onRemove: () => void;
}) {
  const title = file.path || "New File";
  return (
    <fieldset className="secret-file">
      <legend>{title}</legend>
      <div className="form-grid">
        <Field label="Path">
          <input
            value={file.path}
            placeholder="conf/app.conf"
            onChange={(e) => onChange({ path: e.target.value })}
          />
        </Field>
        {!file.hidden && (
          <Field label="Mode">
            <input
              value={file.mode}
              onChange={(e) => onChange({ mode: e.target.value })}
            />
          </Field>
        )}
      </div>
      {!file.hidden && (
        <Field
          label="Content"
          hint={
            file.sensitive && !file.fresh
              ? "Kept, and not shown. Type a new content to replace it."
              : undefined
          }
        >
          <textarea
            className="mono"
            rows={6}
            spellCheck={false}
            value={file.content}
            onChange={(e) => onChange({ content: e.target.value, fresh: true })}
          />
        </Field>
      )}
      <label className="check">
        <input
          type="checkbox"
          checked={file.sensitive}
          disabled={file.hidden}
          onChange={(e) => onChange({ sensitive: e.target.checked })}
        />{" "}
        Sensitive: Never Show the Content Again
      </label>
      {inherited && (
        <label className="check">
          <input
            type="checkbox"
            checked={file.hidden}
            onChange={(e) => onChange({ hidden: e.target.checked })}
          />{" "}
          Leave the Parent's File Out
        </label>
      )}
      <button type="button" aria-label={`Remove ${title}`} onClick={onRemove}>
        Remove
      </button>
    </fieldset>
  );
}

function Effective({ files }: { files: TreeFile[] }) {
  return (
    <Panel title="What Is Delivered">
      {files.length === 0 ? (
        <p>No files yet.</p>
      ) : (
        <div className="table-scroll">
          <table aria-label="Files that are delivered">
            <thead>
              <tr>
                <th>FILE</th>
                <th>FROM</th>
                <th>MODE</th>
                <th>REFERS TO</th>
              </tr>
            </thead>
            <tbody>
              {files.map((f) => (
                <tr key={f.path}>
                  <td>
                    <code>{f.path}</code>{" "}
                    {f.sensitive && <Status tone="neutral">Sensitive</Status>}
                  </td>
                  <td>{f.from}</td>
                  <td>{f.mode}</td>
                  <td>
                    {(f.refs ?? [])
                      .map((r) => r.slice(r.indexOf(":") + 1))
                      .join(", ") || "Nothing"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}

function Versions({
  tree,
  onChanged,
}: {
  tree: TreeDetail;
  onChanged: () => void;
}) {
  const [changes, setChanges] = useState<{
      from: number;
      list: TreeChange[];
    } | null>(null),
    [naming, setNaming] = useState(0),
    [name, setName] = useState(""),
    [error, setError] = useState("");
  async function run(work: () => Promise<unknown>) {
    setError("");
    try {
      await work();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Versions">
      <ErrorBox error={error} />
      <div className="table-scroll">
        <table aria-label="Versions">
          <thead>
            <tr>
              <th>VERSION</th>
              <th>SAVED</th>
              <th>NOTE</th>
              <th>ACTIONS</th>
            </tr>
          </thead>
          <tbody>
            {tree.versions.map((v) => {
              const points = tree.checkpoints.filter(
                (c) => c.number === v.number,
              );
              return (
                <tr key={v.number}>
                  <td>
                    {v.number}{" "}
                    {points.map((c) => (
                      <Status key={c.name} tone="good">
                        {c.name}
                      </Status>
                    ))}
                  </td>
                  <td>
                    {formatDateTime(v.createdAt)}
                    <div className="muted">{v.username}</div>
                  </td>
                  <td>{v.note}</td>
                  <td>
                    <div className="secret-asks">
                      <button
                        type="button"
                        aria-label={`Name version ${v.number} as a checkpoint`}
                        onClick={() => {
                          setName("");
                          setNaming(v.number);
                        }}
                      >
                        Checkpoint
                      </button>
                      {v.number !== tree.version && (
                        <>
                          <Button
                            type="button"
                            aria-label={`Compare version ${v.number} with the current one`}
                            onClick={() =>
                              run(async () =>
                                setChanges({
                                  from: v.number,
                                  list: await api<TreeChange[]>(
                                    `/config-trees/${tree.id}/compare?from=${v.number}&to=${tree.version}`,
                                  ),
                                }),
                              )
                            }
                          >
                            Compare
                          </Button>
                          <Button
                            type="button"
                            aria-label={`Restore version ${v.number}`}
                            disabled={!!tree.archivedAt}
                            onClick={() =>
                              run(async () => {
                                if (
                                  !(await confirmAction({
                                    title: `Restore Version ${v.number}?`,
                                    body: "It is saved as a new version. Assignments that are not production get it at once.",
                                    confirmLabel: "Restore Version",
                                  }))
                                )
                                  return;
                                await api(
                                  `/config-trees/${tree.id}/restore`,
                                  "POST",
                                  { number: v.number },
                                );
                                onChanged();
                              })
                            }
                          >
                            Restore
                          </Button>
                        </>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {naming > 0 && (
        <Modal title={`Name Version ${naming}`} onClose={() => setNaming(0)}>
          <form onSubmit={(e) => e.preventDefault()}>
            <Field label="Checkpoint">
              <input value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setNaming(0)}>
                Cancel
              </button>
              <Button
                type="submit"
                className="primary"
                disabled={!name.trim()}
                onClick={() =>
                  run(async () => {
                    const number = naming;
                    setNaming(0);
                    await api(`/config-trees/${tree.id}/checkpoints`, "POST", {
                      name,
                      number,
                    });
                    onChanged();
                  })
                }
              >
                Save Checkpoint
              </Button>
            </div>
          </form>
        </Modal>
      )}
      {changes && (
        <Modal
          title={`Version ${changes.from} and Version ${tree.version}`}
          onClose={() => setChanges(null)}
          wide
        >
          <Changes list={changes.list} />
        </Modal>
      )}
    </Panel>
  );
}

const whatText: Record<TreeChange["what"], string> = {
  added: "Added",
  removed: "Removed",
  changed: "Changed",
  hidden: "Left Out",
};

export function Changes({ list }: { list: TreeChange[] }) {
  if (list.length === 0) return <p>Nothing differs.</p>;
  return (
    <ul className="plain-list">
      {list.map((c) => (
        <li key={c.path}>
          <code>{c.path}</code>{" "}
          <Status tone="neutral">{whatText[c.what]}</Status>
          {c.masked ? (
            <p>The content is sensitive and is not shown.</p>
          ) : (
            <div className="form-grid">
              {c.before && (
                <pre tabIndex={0} aria-label={`${c.path} before`}>
                  {c.before}
                </pre>
              )}
              {c.after && (
                <pre tabIndex={0} aria-label={`${c.path} after`}>
                  {c.after}
                </pre>
              )}
            </div>
          )}
        </li>
      ))}
    </ul>
  );
}

function Assignments({
  list,
  trees,
  onAssign,
  onChanged,
}: {
  list: Assignment[];
  trees: Tree[];
  onAssign: () => void;
  onChanged: (text: string) => void;
}) {
  const [error, setError] = useState(""),
    [releasing, setReleasing] = useState<Assignment | null>(null);
  const active = list.filter((a) => !a.endedAt);
  async function end(a: Assignment) {
    if (
      !(await confirmAction({
        title: `End the Assignment ${a.folder}?`,
        body: "The files are removed from the Servers' memory. Containers that need them may stop working.",
        confirmLabel: "End Assignment",
        danger: true,
      }))
    )
      return;
    setError("");
    try {
      await api(`/config-assignments/${a.id}/end`, "POST");
      onChanged("Assignment ended.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Assignments"
      action={
        <div className="secret-asks">
          <Button
            type="button"
            busyLabel="Checking"
            onClick={async () => {
              setError("");
              try {
                await api("/config-deliveries/sync", "POST");
                onChanged("Every Server was checked.");
              } catch (e) {
                setError(message(e));
              }
            }}
          >
            Check Servers
          </Button>
          <button
            type="button"
            className="primary"
            onClick={onAssign}
            disabled={trees.length === 0}
          >
            <Plus size={16} aria-hidden="true" /> Assign Tree
          </button>
        </div>
      }
    >
      <ErrorBox error={error} />
      {active.length === 0 && <p>Nothing is assigned.</p>}
      {active.map((a) => (
        <section key={a.id} className="secret-file" aria-label={a.folder}>
          <h4>
            {a.folder}{" "}
            {a.production && <Status tone="neutral">Production</Status>}
          </h4>
          <p>
            {a.treePath} to {targetKinds[a.targetKind]} {a.targetName}
            {a.endsAt && `, until ${formatDateTime(a.endsAt)}`}
          </p>
          {a.unreleased.length > 0 && (
            <p className="notice warning" role="status">
              Waits for a release:{" "}
              {a.unreleased
                .map((u) => `${u.path} version ${u.latest}`)
                .join(", ")}
            </p>
          )}
          <PendingTargets
            kind="files"
            id={a.id}
            name={a.folder}
            list={a.pending}
            onDone={onChanged}
          />
          <Deliveries a={a} />
          <div className="secret-asks">
            {a.unreleased.length > 0 && (
              <button type="button" onClick={() => setReleasing(a)}>
                Release
              </button>
            )}
            <Button type="button" onClick={() => end(a)}>
              End Assignment
            </Button>
          </div>
        </section>
      ))}
      {releasing && (
        <ReleaseDialog
          a={releasing}
          trees={trees}
          onClose={() => setReleasing(null)}
          onDone={(waiting) => {
            setReleasing(null);
            onChanged(
              waiting
                ? "Another administrator was asked to approve the release."
                : "Released.",
            );
          }}
        />
      )}
    </Panel>
  );
}

export function Deliveries({ a }: { a: Assignment }) {
  if (a.deliveries.length === 0) return <p>No Server has it yet.</p>;
  return (
    <div className="table-scroll">
      <table aria-label={`Servers with ${a.folder}`}>
        <thead>
          <tr>
            <th>SERVER</th>
            <th>STATE</th>
            <th>LAST DELIVERED</th>
            <th>FOLDER</th>
          </tr>
        </thead>
        <tbody>
          {a.deliveries.map((d) => (
            <tr key={d.serverId}>
              <td>{d.server || d.serverId}</td>
              <td>
                <Status tone={deliveryState[d.state].tone}>
                  {deliveryState[d.state].label}
                </Status>
                {d.message && <div>{d.message}</div>}
                {d.driftAt && (
                  <div>
                    Changed on the Server and put right{" "}
                    {formatDateTime(d.driftAt)}
                  </div>
                )}
                {d.swap && (
                  <div>This Server can move memory to disk (swap).</div>
                )}
              </td>
              <td>
                {d.deliveredAt ? formatDateTime(d.deliveredAt) : "Never"}
                <div className="muted">{d.versions}</div>
              </td>
              <td>{d.path && <code>{d.path}</code>}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function ReleaseDialog({
  a,
  trees,
  onClose,
  onDone,
}: {
  a: Assignment;
  trees: Tree[];
  onClose: () => void;
  onDone: (waiting: boolean) => void;
}) {
  const [reason, setReason] = useState(""),
    [error, setError] = useState("");
  return (
    <Modal title={`Release ${a.folder}`} onClose={onClose}>
      <form onSubmit={(e) => e.preventDefault()}>
        <ErrorBox error={error} />
        <ul className="plain-list">
          {a.unreleased.map((u) => (
            <li key={u.treeId}>
              {u.path}: version {u.latest}
              {u.released > 0 && `, now ${u.released}`}
            </li>
          ))}
        </ul>
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            disabled={!!reasonProblem(reason)}
            onClick={async () => {
              try {
                const out = await api<{ state: string }>(
                  `/config-assignments/${a.id}/release`,
                  "POST",
                  {
                    reason,
                    versions: releaseVersions(chainOf(trees, a.treeId)),
                  },
                );
                onDone(out.state === "waiting");
              } catch (e) {
                setError(message(e));
              }
            }}
          >
            Release
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function AssignDialog({
  trees,
  onClose,
  onSaved,
}: {
  trees: Tree[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const choices = useList<Choices>("/secret-access/choices");
  const [treeId, setTree] = useState(trees[0]?.id ?? ""),
    [folder, setFolder] = useState(""),
    [kind, setKind] = useState<Assignment["targetKind"]>("server"),
    [target, setTarget] = useState(""),
    [uid, setUid] = useState("0"),
    [gid, setGid] = useState("0"),
    [container, setContainer] = useState(""),
    [signal, setSignal] = useState("HUP"),
    [production, setProduction] = useState(false),
    [ends, setEnds] = useState(""),
    [reason, setReason] = useState(""),
    [error, setError] = useState("");
  const options = choices.data
    ? {
        server: choices.data.servers,
        host_group: choices.data.hostGroups,
        stack: choices.data.stacks,
      }[kind]
    : [];
  async function save() {
    setError("");
    try {
      await api("/config-assignments", "POST", {
        treeId,
        folder,
        targetKind: kind,
        targetRef: target,
        uid: Number(uid),
        gid: Number(gid),
        production,
        reload: container.trim()
          ? [{ container: container.trim(), signal }]
          : [],
        reason,
        endsAt: ends ? fromDateInput(ends) : null,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Assign Tree" onClose={onClose} wide>
      <form onSubmit={(e) => e.preventDefault()}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Tree">
            <select value={treeId} onChange={(e) => setTree(e.target.value)}>
              {trees.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.path}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Folder"
            hint="Its name in /run/wemanageit-files on the Server."
          >
            <input value={folder} onChange={(e) => setFolder(e.target.value)} />
          </Field>
          <Field label="Assign To">
            <select
              value={kind}
              onChange={(e) => {
                setKind(e.target.value as Assignment["targetKind"]);
                setTarget("");
              }}
            >
              {Object.entries(targetKinds).map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <Field label={targetKinds[kind]}>
            <select value={target} onChange={(e) => setTarget(e.target.value)}>
              <option value="">Choose</option>
              {options.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Owner (User ID)">
            <input
              inputMode="numeric"
              value={uid}
              onChange={(e) => setUid(e.target.value)}
            />
          </Field>
          <Field label="Group (Group ID)">
            <input
              inputMode="numeric"
              value={gid}
              onChange={(e) => setGid(e.target.value)}
            />
          </Field>
          <Field
            label="Container to Tell"
            hint="After a file changed. Optional."
          >
            <input
              value={container}
              onChange={(e) => setContainer(e.target.value)}
            />
          </Field>
          <Field label="How">
            <select value={signal} onChange={(e) => setSignal(e.target.value)}>
              {["HUP", "USR1", "USR2", "TERM"].map((s) => (
                <option key={s} value={s}>
                  Send {s}
                </option>
              ))}
              <option value="restart">Restart It</option>
            </select>
          </Field>
          <Field label="Ends On" hint="Optional.">
            <input
              type="date"
              value={ends}
              onChange={(e) => setEnds(e.target.value)}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={production}
            onChange={(e) => setProduction(e.target.checked)}
          />{" "}
          Production: Changes Wait for a Release
        </label>
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className="primary"
            disabled={!treeId || !folder || !target || !!reasonProblem(reason)}
            onClick={save}
          >
            Assign Tree
          </Button>
        </div>
      </form>
    </Modal>
  );
}
