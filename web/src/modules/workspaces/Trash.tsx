import { useEffect, useState } from "react";
import { RotateCcw, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Modal, TableWrap } from "../../components/ui";
import { WorkspaceTitle } from "./WorkspaceHome";
import {
  canEdit,
  kinds,
  when,
  type TrashEntry,
  type Workspace,
} from "./shared";

// Trash lists deleted items until their workspace's retention removes
// them; administrators restore them or delete them for good.
export default function Trash({
  workspace,
  onChanged,
}: {
  workspace: Workspace;
  onChanged: () => void;
}) {
  const [entries, setEntries] = useState<TrashEntry[] | null>(null),
    [purging, setPurging] = useState<TrashEntry | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const base = `/workspaces/${workspace.id}/trash`;
  async function load() {
    try {
      setEntries(await api<TrashEntry[]>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setNotice("");
    void load();
  }, [workspace.id]);
  async function act(work: Promise<unknown>, done: string) {
    try {
      await work;
      setNotice(done);
      setError("");
      onChanged();
    } catch (e) {
      setNotice("");
      setError(message(e));
    }
    setPurging(null);
    await load();
  }
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Trash"
        description={`Deleted items are kept for ${workspace.trashDays} days, then removed for good.`}
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {entries?.length === 0 && (
        <Empty title="The trash is empty">
          Deleted Actions, Procedures and Schedules appear here.
        </Empty>
      )}
      {entries && entries.length > 0 && (
        <TableWrap>
          <table aria-label="Deleted items">
            <thead>
              <tr>
                <th>TYPE</th>
                <th>NAME</th>
                <th>FOLDER</th>
                <th>DELETED</th>
                <th>REMOVED FOR GOOD</th>
                {canEdit(workspace) && <th aria-label="Actions" />}
              </tr>
            </thead>
            <tbody>
              {entries.map((e) => (
                <tr key={e.id}>
                  <td>{kinds[e.kind]}</td>
                  <td>
                    <strong>{e.name}</strong>
                  </td>
                  <td>{e.folder || "—"}</td>
                  <td>
                    {when(e.deletedAt)}
                    <small className="muted">by {e.deletedBy}</small>
                  </td>
                  <td>{when(e.purgeAt)}</td>
                  {canEdit(workspace) && (
                    <td>
                      <span className="button-row">
                        <button
                          onClick={() =>
                            void act(
                              api(`${base}/${e.id}/restore`, "POST"),
                              `Restored ${e.name}` +
                                (e.kind === "schedule"
                                  ? "; it is disabled until you enable it."
                                  : "."),
                            )
                          }
                        >
                          <RotateCcw size={16} />
                          Restore
                        </button>
                        <button
                          className="icon-button"
                          aria-label={"Delete " + e.name + " for good"}
                          onClick={() => setPurging(e)}
                        >
                          <Trash2 size={16} />
                        </button>
                      </span>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {purging && (
        <Modal
          title={`Delete ${purging.name} for Good?`}
          onClose={() => setPurging(null)}
        >
          <p>
            It cannot be restored afterwards. Its tags are removed; its run
            history stays in Executions.
          </p>
          <div className="form-actions">
            <button onClick={() => setPurging(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void act(
                  api(`${base}/${purging.id}`, "DELETE"),
                  `Deleted ${purging.name} for good.`,
                )
              }
            >
              Delete for Good
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
