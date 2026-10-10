import { useEffect, useState, type FormEvent } from "react";
import { FolderPlus, Pencil, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { WorkspaceTitle } from "./WorkspaceHome";
import { canManage, type Folder, type Member, type Workspace } from "./shared";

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
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(
        `/workspaces/${workspace.id}/folders` + (folder ? "/" + folder.id : ""),
        folder ? "PUT" : "POST",
        { name, description, owners, version: folder?.version ?? 0 },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={folder ? "Edit folder" : "New folder"} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Folder name">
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
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save folder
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
              New folder
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {folders?.length === 0 && (
        <Empty title="No folders yet">
          {canManage(workspace)
            ? "Create a folder, then file items in it from their details."
            : "Workspace admins create folders."}
        </Empty>
      )}
      {folders && folders.length > 0 && (
        <div className="table-wrap">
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
                    <strong>{f.name}</strong>
                    <small className="muted">{f.description}</small>
                  </td>
                  <td>{f.owners.map((o) => o.username).join(", ") || "—"}</td>
                  <td>
                    <button
                      className="text-button"
                      onClick={() => onShow(f.id)}
                    >
                      {f.items} item{f.items === 1 ? "" : "s"}
                    </button>
                  </td>
                  <td>
                    {f.canManage && (
                      <span className="button-row">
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
        </div>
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
              Delete folder
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
