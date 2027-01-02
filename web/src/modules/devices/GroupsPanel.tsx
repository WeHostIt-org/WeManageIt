import { useState, type FormEvent } from "react";
import ActionGroup from "../../components/ActionGroup";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import { WindowsEditor } from "../../components/MaintenanceWindows";
import { Badge, Empty, ErrorBox, Modal, TableWrap } from "../../components/ui";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { pageHash } from "../../lib/workspaces";
import type { Group } from "./model";

// GroupsPanel shows the Fleet groups as devices use them, and when each may
// be patched. Who is in a group is decided in Fleets.
export default function GroupsPanel({ admin }: { admin: boolean }) {
  const read = useList<Group[]>("/devices/groups");
  const [editing, setEditing] = useState<Group | null>(null);
  return (
    <section className="panel" aria-label="Groups">
      <div className="panel-heading">
        <h2>Groups</h2>
        <a className="button" href={pageHash("Fleets")}>
          Manage Groups in Fleets
        </a>
      </div>
      <HelpTip doc="devices" section="Groups and Policies">
        Policies and patch runs work on groups. Each group can have hours in
        which its devices are updated.
      </HelpTip>
      {editing && (
        <WindowsDialog
          group={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void read.retry();
          }}
        />
      )}
      <ListState
        read={read}
        loading="Loading groups"
        empty={
          <Empty title="No Groups Yet">
            Make a group in Fleets, by hand or from tags.
          </Empty>
        }
      >
        <TableWrap>
          <table aria-label="Groups">
            <thead>
              <tr>
                <th>Group</th>
                <th>Devices</th>
                <th>With Updates</th>
                <th>With Violations</th>
                <th>Updated</th>
                {admin && <th>Actions</th>}
              </tr>
            </thead>
            <tbody>
              {read.data?.map((g) => (
                <tr key={g.id}>
                  <td>
                    <strong>{g.name}</strong>
                  </td>
                  <td>{g.devices}</td>
                  <td>{g.pending}</td>
                  <td>
                    {g.violation ? <Badge tone="bad">{g.violation}</Badge> : 0}
                  </td>
                  <td>
                    {!g.windows?.length
                      ? "At any time"
                      : g.open
                        ? "Open now"
                        : g.next
                          ? "Next " + formatDateTime(g.next)
                          : "Never"}
                  </td>
                  {admin && (
                    <td>
                      <ActionGroup
                        target={g.name}
                        main={[
                          { label: "Set Hours", onSelect: () => setEditing(g) },
                        ]}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </section>
  );
}

function WindowsDialog({
  group,
  onClose,
  onSaved,
}: {
  group: Group;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [windows, setWindows] = useState(group.windows ?? []),
    [by, setBy] = useState(group.updatesBy),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/devices/groups/" + group.id, "PUT", {
        windows,
        updatesBy: by,
        version: group.version,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Update Hours of " + group.name} onClose={onClose} medium>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <p>
          Patch runs update these devices only in the hours below. Without any,
          they are updated at any time.
        </p>
        <WindowsEditor windows={windows} onChange={setWindows} />
        <fieldset>
          <legend>Who Decides When Windows Updates</legend>
          <label className="check">
            <input
              type="radio"
              name="updates-by"
              checked={by === "windows"}
              onChange={() => setBy("windows")}
            />
            Windows, by its own schedule. Patch runs can still install updates
            earlier.
          </label>
          <label className="check">
            <input
              type="radio"
              name="updates-by"
              checked={by === "core"}
              onChange={() => setBy("core")}
            />
            WeManageIt. Windows stops installing by itself, so nothing installs
            until somebody starts a patch run.
          </label>
          <p className="muted">
            A computer goes back to its own schedule when you change this, or
            when it leaves the group. One that WSUS, Intune or Group Policy
            manages keeps to that.
          </p>
        </fieldset>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Save Hours
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
