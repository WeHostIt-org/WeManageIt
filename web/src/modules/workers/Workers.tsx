import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw, KeyRound, Server } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { QueuePanel } from "./Queue";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Worker = {
  id: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  version: string;
  runtimes: string[];
  running: number;
  startedAt: string;
  lastSeen: string;
  alive: boolean;
};
type Group = {
  name: string;
  description: string;
  tags: string[];
  concurrency: number;
  dedicated: string;
  initScript: string;
  periodicScript: string;
  periodicMinutes: number;
  autoscale: {
    enabled: boolean;
    min: number;
    max: number;
    actionId: string;
    cooldownSeconds?: number;
  };
  hasToken: boolean;
  version: number;
  workers: Worker[];
  pending: number;
  running: number;
};
type Event = { id: number; at: string; kind: string; message: string };
type Action = { id: string; name: string };
const blank: Group = {
  name: "",
  description: "",
  tags: [],
  concurrency: 2,
  dedicated: "",
  initScript: "",
  periodicScript: "",
  periodicMinutes: 0,
  autoscale: { enabled: false, min: 0, max: 4, actionId: "" },
  hasToken: false,
  version: 0,
  workers: [],
  pending: 0,
  running: 0,
};

/** Worker groups: tagged pools of remote workers that run Actions and Flow steps. */
export default function Workers() {
  const [groups, setGroups] = useState<Group[]>([]),
    [actions, setActions] = useState<Action[]>([]),
    [edit, setEdit] = useState<Group | null>(null),
    [events, setEvents] = useState<{ group: string; list: Event[] } | null>(
      null,
    ),
    [token, setToken] = useState<{ group: string; value: string } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      setGroups(await api<Group[]>("/worker-groups"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Action[]>("/actions")
      .then(setActions)
      .catch(() => {});
    return poll(load, 5000);
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!edit) return;
    setBusy(true);
    try {
      const existing =
        groups.some((g) => g.name === edit.name) && edit.version > 0;
      await api(
        existing
          ? "/worker-groups/" + encodeURIComponent(edit.name)
          : "/worker-groups",
        existing ? "PUT" : "POST",
        edit,
      );
      setEdit(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function issue(group: string) {
    try {
      const t = await api<{ token: string }>(
        "/worker-groups/" + encodeURIComponent(group) + "/token",
        "POST",
      );
      setToken({ group, value: t.token });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(g: Group) {
    if (
      !(await confirmAction({
        title: `Delete Worker Group “${g.name}”?`,
        body: "Its workers stop claiming work.",
        confirmLabel: "Delete Worker Group",
        danger: true,
      }))
    )
      return;
    try {
      await api("/worker-groups/" + encodeURIComponent(g.name), "DELETE", {
        version: g.version,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function showEvents(group: string) {
    try {
      setEvents({
        group,
        list: await api<Event[]>(
          "/worker-groups/" + encodeURIComponent(group) + "/events",
        ),
      });
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <SectionTitle
        helpDoc="workers"
        eyebrow="WORKERS"
        title="Workers"
        description="Pools of workers, by tag, that run Actions and Flow steps on other machines."
        action={
          <div className="button-row">
            <button onClick={load}>
              <RefreshCw size={17} />
              Refresh
            </button>
            <button className="primary" onClick={() => setEdit({ ...blank })}>
              <Plus size={17} />
              New Worker Group
            </button>
          </div>
        }
      />
      <ErrorBox error={error} />
      <QueuePanel />
      {groups.length === 0 && (
        <Empty
          title="No Worker Groups"
          action={
            <button type="button" onClick={() => setEdit({ ...blank })}>
              New Worker Group
            </button>
          }
        >
          Core runs untagged work itself.{" "}
          <HelpTip as="span" doc="workers">
            Create a group, tag Actions or Flow steps with it, and start{" "}
            <code>wmi-worker</code> with the group's token.
          </HelpTip>
        </Empty>
      )}
      {groups.map((g) => (
        <section
          className="panel worker-group"
          key={g.name}
          aria-label={"Worker group " + g.name}
        >
          <div className="job-detail-heading">
            <div>
              <h2>{g.name}</h2>
              <p className="muted">
                {g.description || "No description"} · tags{" "}
                {g.tags.join(", ") || "none"} · {g.concurrency} at once per
                worker
                {g.dedicated ? " · dedicated to one Action" : ""}
              </p>
            </div>
            <div className="button-row">
              <Badge tone={g.workers.some((w) => w.alive) ? "good" : "warn"}>
                {g.workers.filter((w) => w.alive).length} live
              </Badge>
              <Badge tone={g.pending ? "warn" : "neutral"}>
                {g.pending} waiting
              </Badge>
              <Badge>{g.running} running</Badge>
              {g.autoscale.enabled && (
                <Badge tone="neutral">
                  Autoscales {g.autoscale.min}–{g.autoscale.max}
                </Badge>
              )}
            </div>
          </div>
          <TableWrap>
            <table>
              <thead>
                <tr>
                  <th>Worker</th>
                  <th>Host</th>
                  <th>Runtimes</th>
                  <th>Running</th>
                  <th>Last Seen</th>
                </tr>
              </thead>
              <tbody>
                {g.workers.map((w) => (
                  <tr key={w.id}>
                    <td>
                      <strong>
                        <Server size={14} /> {w.name}
                      </strong>
                      <small>{w.version}</small>
                    </td>
                    <td>
                      {w.hostname}{" "}
                      <small>
                        {w.os}/{w.arch}
                      </small>
                    </td>
                    <td>{(w.runtimes ?? []).join(", ") || "—"}</td>
                    <td>{w.running}</td>
                    <td>
                      <Badge tone={w.alive ? "good" : "bad"}>
                        {w.alive ? "live" : "lost"}
                      </Badge>{" "}
                      <small>{formatDateTime(w.lastSeen)}</small>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {g.workers.length === 0 && (
              <p className="muted">No worker has connected yet.</p>
            )}
          </TableWrap>
          <div className="form-actions">
            <button onClick={() => setEdit({ ...g })}>Edit</button>
            <button onClick={() => issue(g.name)}>
              <KeyRound size={16} />
              {g.hasToken ? "Replace Token" : "Issue Token"}
            </button>
            <button onClick={() => showEvents(g.name)}>Events</button>
            <button className="danger" onClick={() => remove(g)}>
              Delete
            </button>
          </div>
        </section>
      ))}
      {token && (
        <Modal
          title={"Token for " + token.group}
          onClose={() => setToken(null)}
        >
          <p>
            Shown once. Start workers with it; the previous token stops working.
          </p>
          <pre className="log-output">
            {`wmi-worker --url ${location.origin} --token ${token.value} --name $(hostname)`}
          </pre>
        </Modal>
      )}
      {events && (
        <Modal
          title={"Events of " + events.group}
          onClose={() => setEvents(null)}
          wide
        >
          {events.list.length === 0 ? (
            <p className="muted">Nothing yet.</p>
          ) : (
            <ul className="event-list">
              {events.list.map((e) => (
                <li key={e.id}>
                  <Badge
                    tone={
                      e.kind.includes("fail") || e.kind === "lost"
                        ? "bad"
                        : "neutral"
                    }
                  >
                    {e.kind}
                  </Badge>{" "}
                  <small>{formatDateTime(e.at)}</small> {e.message}
                </li>
              ))}
            </ul>
          )}
        </Modal>
      )}
      {edit && (
        <Modal
          title={edit.version ? "Edit " + edit.name : "New Worker Group"}
          onClose={() => setEdit(null)}
          wide
        >
          <form onSubmit={save}>
            <div className="form-grid">
              <Field label="Name" hint="Lowercase letters, digits and dashes.">
                <input
                  required
                  disabled={edit.version > 0}
                  value={edit.name}
                  onChange={(e) => setEdit({ ...edit, name: e.target.value })}
                />
              </Field>
              <Field label="Tags" hint="Comma-separated, such as gpu, windows.">
                <input
                  value={edit.tags.join(", ")}
                  onChange={(e) =>
                    setEdit({
                      ...edit,
                      tags: e.target.value
                        .split(",")
                        .map((s) => s.trim())
                        .filter(Boolean),
                    })
                  }
                />
              </Field>
              <Field label="Description">
                <input
                  value={edit.description}
                  onChange={(e) =>
                    setEdit({ ...edit, description: e.target.value })
                  }
                />
              </Field>
              <Field label="Runs at once per worker">
                <input
                  type="number"
                  min={1}
                  max={64}
                  value={edit.concurrency}
                  onChange={(e) =>
                    setEdit({ ...edit, concurrency: Number(e.target.value) })
                  }
                />
              </Field>
              <Field
                label="Dedicated to an Action"
                hint="Only this Action's runs, for throughput."
              >
                <select
                  value={edit.dedicated}
                  onChange={(e) =>
                    setEdit({ ...edit, dedicated: e.target.value })
                  }
                >
                  <option value="">Any work with its tags</option>
                  {actions.map((a) => (
                    <option key={a.id} value={"action:" + a.id}>
                      {a.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field
                label="Periodic script every (minutes)"
                hint="0 turns it off."
              >
                <input
                  type="number"
                  min={0}
                  max={1440}
                  value={edit.periodicMinutes}
                  onChange={(e) =>
                    setEdit({
                      ...edit,
                      periodicMinutes: Number(e.target.value),
                    })
                  }
                />
              </Field>
            </div>
            <Field
              helpDoc="workers"
              label="Initialization script"
              hint="Runs in the worker's shell when it starts (install binaries, mount drives)."
            >
              <textarea
                rows={4}
                className="code"
                value={edit.initScript}
                onChange={(e) =>
                  setEdit({ ...edit, initScript: e.target.value })
                }
              />
            </Field>
            <Field
              helpDoc="workers"
              label="Periodic script"
              hint="Runs every few minutes (clean caches, rotate files)."
            >
              <textarea
                rows={3}
                className="code"
                value={edit.periodicScript}
                onChange={(e) =>
                  setEdit({ ...edit, periodicScript: e.target.value })
                }
              />
            </Field>
            <fieldset className="panel">
              <legend>Autoscaling</legend>
              <label className="check">
                <input
                  type="checkbox"
                  checked={edit.autoscale.enabled}
                  onChange={(e) =>
                    setEdit({
                      ...edit,
                      autoscale: {
                        ...edit.autoscale,
                        enabled: e.target.checked,
                      },
                    })
                  }
                />
                Start and stop workers with an Action as the queue changes
              </label>
              <div className="form-grid">
                <Field label="Minimum workers">
                  <input
                    type="number"
                    min={0}
                    max={1000}
                    value={edit.autoscale.min}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        autoscale: {
                          ...edit.autoscale,
                          min: Number(e.target.value),
                        },
                      })
                    }
                  />
                </Field>
                <Field label="Maximum workers">
                  <input
                    type="number"
                    min={0}
                    max={1000}
                    value={edit.autoscale.max}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        autoscale: {
                          ...edit.autoscale,
                          max: Number(e.target.value),
                        },
                      })
                    }
                  />
                </Field>
                <Field
                  label="Scaling Action"
                  hint="Gets group, desired, current, pending and running."
                >
                  <select
                    value={edit.autoscale.actionId}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        autoscale: {
                          ...edit.autoscale,
                          actionId: e.target.value,
                        },
                      })
                    }
                  >
                    <option value="">Choose an Action</option>
                    {actions.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name}
                      </option>
                    ))}
                  </select>
                </Field>
              </div>
            </fieldset>
            <div className="form-actions">
              <button type="button" onClick={() => setEdit(null)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                Save Worker Group
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
