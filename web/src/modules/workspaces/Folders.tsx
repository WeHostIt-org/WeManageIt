import { useEffect, useState, type FormEvent } from "react";
import { FolderPlus, Lock, Pencil, Share2, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { WorkspaceTitle } from "./WorkspaceHome";
import { canManage, type Folder, type Member, type Workspace } from "./shared";
import { HelpTip } from "../../components/HelpTip";

function FolderForm({
  workspace,
  folder,
  members,
  onClose,
  onSaved,
}: {
  workspace: Workspace;
  folder: Folder | null;
  members: Member[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(folder?.name ?? ""),
    [description, setDescription] = useState(folder?.description ?? ""),
    [owners, setOwners] = useState<string[]>(
      folder?.owners.map((o) => o.id) ?? [],
    ),
    [restricted, setRestricted] = useState(folder?.restricted ?? false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(
        `/workspaces/${workspace.id}/folders` + (folder ? "/" + folder.id : ""),
        folder ? "PUT" : "POST",
        {
          name,
          description,
          owners,
          restricted,
          version: folder?.version ?? 0,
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
    <Modal title={folder ? "Edit Folder" : "New Folder"} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Folder Name">
          <input
            value={name}
            required
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <input
            value={description}
            maxLength={500}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <fieldset className="folder-owners">
          <legend>Owners</legend>
          <p className="muted small">
            Owners manage this folder together with the workspace admins.
          </p>
          {members.length === 0 ? (
            <p className="muted small">Invite members to make them owners.</p>
          ) : (
            members.map((m) => (
              <label className="check" key={m.userId}>
                <input
                  type="checkbox"
                  checked={owners.includes(m.userId)}
                  onChange={(e) =>
                    setOwners(
                      e.target.checked
                        ? [...owners, m.userId]
                        : owners.filter((o) => o !== m.userId),
                    )
                  }
                />
                {m.username}
              </label>
            ))
          )}
        </fieldset>
        <label className="check">
          <input
            type="checkbox"
            checked={restricted}
            onChange={(e) => setRestricted(e.target.checked)}
          />
          Restricted: only workspace admins, owners and people it is shared with
          see its items
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Folder
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Folders lists a workspace's folders with their owners and items.
export default function Folders({
  workspace,
  onShow,
}: {
  workspace: Workspace;
  onShow: (folder: string) => void;
}) {
  const [folders, setFolders] = useState<Folder[] | null>(null),
    [members, setMembers] = useState<Member[]>([]),
    [editing, setEditing] = useState<Folder | null | undefined>(undefined),
    [removing, setRemoving] = useState<Folder | null>(null),
    [sharing, setSharing] = useState<Folder | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      const [f, m] = await Promise.all([
        api<Folder[]>(`/workspaces/${workspace.id}/folders`),
        api<{ members: Member[] }>(`/workspaces/${workspace.id}/members`),
      ]);
      setFolders(f);
      setMembers(m.members);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [workspace.id]);
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Folders"
        description="Group items, and share responsibility for them with owners."
        action={
          canManage(workspace) && (
            <button className="primary" onClick={() => setEditing(null)}>
              <FolderPlus size={18} />
              New Folder
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {folders?.length === 0 && (
        <Empty
          title="No Folders Yet"
          action={
            canManage(workspace) ? (
              <button type="button" onClick={() => setEditing(null)}>
                New Folder
              </button>
            ) : undefined
          }
        >
          {canManage(workspace)
            ? "Create a folder, then file items in it from their details."
            : "Workspace admins create folders."}
        </Empty>
      )}
      {folders && folders.length > 0 && (
        <TableWrap>
          <table aria-label="Folders">
            <thead>
              <tr>
                <th>FOLDER</th>
                <th>OWNERS</th>
                <th>ITEMS</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {folders.map((f) => (
                <tr key={f.id}>
                  <td>
                    <strong>
                      {f.restricted && (
                        <Lock size={14} aria-label="Restricted" />
                      )}{" "}
                      {f.name}
                    </strong>
                    <small className="muted">{f.description}</small>
                  </td>
                  <td>{f.owners.map((o) => o.username).join(", ") || "—"}</td>
                  <td>
                    <button
                      className="text-button"
                      onClick={() => onShow(f.id)}
                    >
                      {f.items} Item{f.items === 1 ? "" : "s"}
                    </button>
                  </td>
                  <td>
                    {f.canManage && (
                      <span className="button-row">
                        <button
                          className="icon-button"
                          aria-label={"Share " + f.name}
                          onClick={() => setSharing(f)}
                        >
                          <Share2 size={16} />
                        </button>
                        <button
                          className="icon-button"
                          aria-label={"Edit " + f.name}
                          onClick={() => setEditing(f)}
                        >
                          <Pencil size={16} />
                        </button>
                        <button
                          className="icon-button"
                          aria-label={"Delete " + f.name}
                          disabled={f.items > 0}
                          title={
                            f.items > 0 ? "Move its items out first" : undefined
                          }
                          onClick={() => setRemoving(f)}
                        >
                          <Trash2 size={16} />
                        </button>
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {editing !== undefined && (
        <FolderForm
          workspace={workspace}
          folder={editing}
          members={members}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            void load();
          }}
        />
      )}
      {sharing && (
        <Sharing
          workspace={workspace}
          folder={sharing}
          members={members}
          onClose={() => setSharing(null)}
        />
      )}
      {removing && (
        <Modal
          title={`Delete ${removing.name}?`}
          onClose={() => setRemoving(null)}
        >
          <p>The folder is empty and is deleted for good.</p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(
                  `/workspaces/${workspace.id}/folders/${removing.id}`,
                  "DELETE",
                  { version: removing.version },
                )
                  .then(() => {
                    setRemoving(null);
                    void load();
                  })
                  .catch((e) => {
                    setRemoving(null);
                    setError(message(e));
                  })
              }
            >
              Delete Folder
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

type Permission = {
  id: string;
  targetKind: string;
  targetId: string;
  principal: string;
  principalName: string;
  level: "read" | "run" | "write";
  createdBy: string;
};
type WorkspaceGroup = { id: string; name: string };

// Sharing gives members and workspace groups read, run or write on a
// folder's items, beyond their workspace role.
function Sharing({
  workspace,
  folder,
  members,
  onClose,
}: {
  workspace: Workspace;
  folder: Folder;
  members: Member[];
  onClose: () => void;
}) {
  const [list, setList] = useState<Permission[]>([]),
    [groups, setGroups] = useState<WorkspaceGroup[]>([]),
    [principal, setPrincipal] = useState(""),
    [level, setLevel] = useState("read"),
    [error, setError] = useState("");
  const base = `/workspaces/${workspace.id}/permissions`;
  async function load() {
    try {
      const [p, g] = await Promise.all([
        api<Permission[]>(base + "?target=" + folder.id),
        api<WorkspaceGroup[]>(`/workspaces/${workspace.id}/groups`),
      ]);
      setList(p);
      setGroups(g);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [folder.id]);
  async function act(work: () => Promise<unknown>) {
    try {
      await work();
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Share ${folder.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      <HelpTip doc="workspaces" className="muted">
        Permissions raise what people may do with this folder's items: read,
        run, or write (edit).
      </HelpTip>
      <HelpTip doc="workspaces" keep={folder.restricted} className="muted">
        {folder.restricted
          ? "The folder is restricted: other members who are not workspace admins or owners do not see its items."
          : "Every member also keeps what their workspace role allows."}
      </HelpTip>
      <form
        className="inline-form"
        onSubmit={(e) => {
          e.preventDefault();
          void act(() =>
            api(base, "POST", {
              targetKind: "folder",
              targetId: folder.id,
              principal,
              level,
            }),
          );
        }}
      >
        <Field label="Share with">
          <select
            value={principal}
            required
            onChange={(e) => setPrincipal(e.target.value)}
          >
            <option value="">Choose…</option>
            <optgroup label="Groups">
              {groups.map((g) => (
                <option key={g.id} value={"group:" + g.id}>
                  {g.name}
                </option>
              ))}
            </optgroup>
            <optgroup label="Members">
              {members.map((m) => (
                <option key={m.userId} value={"user:" + m.userId}>
                  {m.username}
                </option>
              ))}
            </optgroup>
          </select>
        </Field>
        <Field label="May">
          <select value={level} onChange={(e) => setLevel(e.target.value)}>
            <option value="read">Read</option>
            <option value="run">Run</option>
            <option value="write">Write</option>
          </select>
        </Field>
        <button className="primary" disabled={!principal}>
          <Share2 size={16} /> Share
        </button>
      </form>
      <TableWrap>
        <table aria-label="Folder permissions">
          <thead>
            <tr>
              <th>WHO</th>
              <th>MAY</th>
              <th>BY</th>
              <th aria-label="Actions" />
            </tr>
          </thead>
          <tbody>
            {list.map((p) => (
              <tr key={p.id}>
                <td>
                  {p.principal.startsWith("group:") ? "Group " : ""}
                  {p.principalName}
                </td>
                <td>{p.level}</td>
                <td>{p.createdBy}</td>
                <td>
                  <button
                    className="icon-button"
                    aria-label={"Stop sharing with " + p.principalName}
                    onClick={() =>
                      void act(() => api(`${base}/${p.id}`, "DELETE"))
                    }
                  >
                    <Trash2 size={16} />
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Modal>
  );
}
