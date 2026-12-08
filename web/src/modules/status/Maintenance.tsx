import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import RowMenu from "../../components/RowMenu";
import {
  blankSchedule,
  describeSchedule,
  ScheduleEditor,
} from "../../components/ScheduleEditor";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import type { Monitor, Window } from "./model";
import { HelpTip } from "../../components/HelpTip";

const blank = (): Window => ({
  id: "",
  title: "",
  description: "",
  ...blankSchedule(),
  monitorIds: [],
  version: 0,
  updatedAt: "",
});

export default function Maintenance({ role }: { role: Role }) {
  const [windows, setWindows] = useState<Window[] | null>(null);
  const [monitors, setMonitors] = useState<Monitor[]>([]);
  const [editing, setEditing] = useState<Window | null>(null);
  const [error, setError] = useState("");
  const operator = allows(role, "operator");
  const load = () => {
    api<Window[]>("/uptime/maintenance")
      .then(setWindows)
      .catch((e) => setError(message(e)));
  };
  useEffect(() => {
    load();
    api<Monitor[]>("/uptime/monitors")
      .then(setMonitors)
      .catch(() => {});
  }, []);
  async function remove(w: Window) {
    if (
      !(await confirmAction({
        title: `Delete Window “${w.title}”?`,
        confirmLabel: "Delete Window",
        danger: true,
      }))
    )
      return;
    try {
      await api("/uptime/maintenance/" + w.id, "DELETE");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function toggle(w: Window) {
    try {
      await api("/uptime/maintenance/" + w.id, "PUT", {
        ...w,
        active: !w.active,
        on: undefined,
        from: undefined,
        to: undefined,
      });
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="workspace-page st-page">
      <ResourceHeader
        title="Maintenance"
        meta={
          <HelpTip as="span" doc="status">
            Monitors in a window record maintenance instead of checking, and
            notify nobody
          </HelpTip>
        }
        actions={
          operator && (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing(blank())}
            >
              New Window
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {windows && windows.length === 0 ? (
        <Empty
          title="No Maintenance Windows"
          action={
            operator && (
              <button
                type="button"
                className="primary"
                onClick={() => setEditing(blank())}
              >
                New Window
              </button>
            )
          }
        >
          Plan upgrades so they do not count as outages.
        </Empty>
      ) : (
        <Panel title="Windows" flush>
          <div className="table-scroll">
            <table className="st-table">
              <thead>
                <tr>
                  <th scope="col">Window</th>
                  <th scope="col">When</th>
                  <th scope="col">State</th>
                  <th scope="col" className="num">
                    Monitors
                  </th>
                  {operator && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {!windows && (
                  <tr>
                    <td colSpan={5} className="st-quiet">
                      <LoadingPlaceholder
                        label="Loading…"
                        rows={3}
                        columns={5}
                        inset
                      />
                    </td>
                  </tr>
                )}
                {windows?.map((w) => (
                  <tr key={w.id}>
                    <th scope="row">
                      {operator ? (
                        <button
                          type="button"
                          className="row-link"
                          onClick={() => setEditing(w)}
                        >
                          {w.title}
                        </button>
                      ) : (
                        w.title
                      )}
                      {w.description && (
                        <small className="st-target">{w.description}</small>
                      )}
                    </th>
                    <td>
                      {describeSchedule(w)}
                      <small className="st-target">{w.timezone}</small>
                    </td>
                    <td>
                      {w.on ? (
                        <Status tone="neutral">On now</Status>
                      ) : w.strategy !== "manual" && !w.active ? (
                        <Status tone="neutral">Turned off</Status>
                      ) : w.from ? (
                        <Ago at={w.from} prefix="next " />
                      ) : (
                        <span className="st-quiet">No upcoming time</span>
                      )}
                    </td>
                    <td className="num">{w.monitorIds.length}</td>
                    {operator && (
                      <td className="st-actions">
                        <RowMenu
                          label={"Actions for " + w.title}
                          actions={[
                            { label: "Edit", onSelect: () => setEditing(w) },
                            {
                              label: w.active ? "Turn Off" : "Turn On",
                              onSelect: () => toggle(w),
                            },
                            {
                              label: "Delete",
                              danger: true,
                              onSelect: () => remove(w),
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
        </Panel>
      )}
      {editing && (
        <WindowEditor
          window={editing}
          monitors={monitors}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            load();
          }}
        />
      )}
    </div>
  );
}

function WindowEditor({
  window: initial,
  monitors,
  onClose,
  onSaved,
}: {
  window: Window;
  monitors: Monitor[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [w, setW] = useState(initial);
  const [filter, setFilter] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<Window>) => setW((x) => ({ ...x, ...patch }));
  const shown = useMemo(
    () =>
      monitors.filter((m) =>
        m.name.toLowerCase().includes(filter.trim().toLowerCase()),
      ),
    [monitors, filter],
  );
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const { on: _on, from: _from, to: _to, ...body } = w;
      void _on;
      void _from;
      void _to;
      await api(
        w.id ? "/uptime/maintenance/" + w.id : "/uptime/maintenance",
        w.id ? "PUT" : "POST",
        body,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={w.id ? "Edit Maintenance Window" : "New Maintenance Window"}
      onClose={onClose}
      wide
    >
      <form className="st-window-form" onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Title">
            <input
              value={w.title}
              maxLength={150}
              required
              onChange={(e) => set({ title: e.target.value })}
              placeholder="Database upgrade"
            />
          </Field>
          <Field label="Description">
            <input
              value={w.description}
              maxLength={2000}
              onChange={(e) => set({ description: e.target.value })}
            />
          </Field>
        </div>
        <ScheduleEditor value={w} onChange={set} />
        <fieldset className="st-monitor-pick">
          <legend>
            Monitors{" "}
            <span className="st-quiet">
              ({w.monitorIds.length} chosen; a group includes its members)
            </span>
          </legend>
          <input
            type="search"
            placeholder="Filter monitors"
            aria-label="Filter monitors"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          <div className="st-monitor-list">
            {shown.map((m) => (
              <label key={m.id} className="check">
                <input
                  type="checkbox"
                  checked={w.monitorIds.includes(m.id)}
                  onChange={(e) =>
                    set({
                      monitorIds: e.target.checked
                        ? [...w.monitorIds, m.id]
                        : w.monitorIds.filter((x) => x !== m.id),
                    })
                  }
                />
                {m.name}
              </label>
            ))}
            {shown.length === 0 && (
              <p className="st-quiet">No monitor matches.</p>
            )}
          </div>
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Window"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
