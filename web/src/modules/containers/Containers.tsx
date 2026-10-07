import ContainerEditor, { type Definition } from "./ContainerEditor";
import { every } from "../environments/Environments";
import { JobDialog, type Job } from "../jobs/Executions";
import { useEffect, useState, type FormEvent } from "react";
import {
  Plus,
  Search,
  Play,
  Square,
  RotateCw,
  ScrollText,
  Code2,
  Trash2,
  Pause,
  RefreshCw,
  SquareTerminal,
} from "lucide-react";
import {
  api,
  message,
  type Environment,
  type Container,
  type TerminalRequest,
  type User,
  type ContainerPage,
} from "../../lib/api";
import { Pager, SortHeader } from "../resources/Resources";
import {
  Modal,
  Field,
  ErrorBox,
  Empty,
  Badge,
  SectionTitle,
} from "../../components/ui";
type SortField = "name" | "image" | "state" | "created";
const pageSize = 50;
export default function Containers({
  environments,
  selected,
  onSelect,
  user,
  refreshSeconds,
  allowRemoval,
  onTerminal,
  search,
  onSearch,
}: {
  environments: Environment[];
  selected: string;
  onSelect: (s: string) => void;
  user: User;
  refreshSeconds: number;
  allowRemoval: boolean;
  onTerminal: (request: TerminalRequest) => void;
  search: string;
  onSearch: (search: string) => void;
}) {
  const [editing, setEditing] = useState<{
    id: string;
    definition: Definition;
  } | null>(null);
  const [rows, setRows] = useState<Container[]>([]),
    [total, setTotal] = useState(0),
    [states, setStates] = useState<Record<string, number>>({}),
    [offset, setOffset] = useState(0),
    [sort, setSort] = useState<{ field: SortField; desc: boolean }>({
      field: "name",
      desc: false,
    }),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false),
    [filter, setFilter] = useState("all"),
    [create, setCreate] = useState(false),
    [inspect, setInspect] = useState<{ title: string; text: string } | null>(
      null,
    ),
    [confirm, setConfirm] = useState<{ row: Container; action: string } | null>(
      null,
    ),
    [busy, setBusy] = useState(false),
    [jobId, setJobId] = useState(""),
    [pull, setPull] = useState(false),
    [image, setImage] = useState("");
  const admin = user.role === "admin",
    operator = user.role !== "viewer";
  const base = "/environments/" + selected + "/containers";
  // Core filters, sorts and pages the list, so very large hosts send one page.
  async function load() {
    if (!selected) return;
    setLoading(true);
    const params = new URLSearchParams({
      q: search.trim(),
      state: filter,
      sort: sort.field,
      order: sort.desc ? "desc" : "asc",
      limit: String(pageSize),
      offset: String(offset),
    });
    try {
      const page = await api<ContainerPage>(base + "/page?" + params);
      setRows(page.items);
      setTotal(page.total);
      setStates(page.states);
      setError("");
    } catch (e) {
      setError(message(e));
      setRows([]);
      setTotal(0);
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    setRows([]);
    setOffset(0);
  }, [selected]);
  useEffect(() => {
    const first = setTimeout(load, search ? 250 : 0);
    const timer = setInterval(load, refreshSeconds * 1000);
    return () => {
      clearTimeout(first);
      clearInterval(timer);
    };
  }, [selected, refreshSeconds, search, filter, sort, offset]);
  async function action() {
    if (!confirm) return;
    setBusy(true);
    try {
      await api(base + "/" + confirm.row.Id + "/" + confirm.action, "POST");
      setConfirm(null);
      await load();
    } catch (e) {
      setError(message(e));
      setConfirm(null);
    } finally {
      setBusy(false);
    }
  }
  async function edit(row: Container) {
    try {
      const definition = await api<Definition>(
        base + "/" + row.Id + "/definition",
      );
      setEditing({ id: row.Id, definition });
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function view(row: Container, kind: string) {
    setInspect({
      title: kind === "logs" ? "Container logs" : "Container inspection",
      text: "Loading…",
    });
    try {
      const data = await api<{ logs: string }>(
        base + "/" + row.Id + "/" + kind,
      );
      setInspect({
        title: row.Names[0]?.replace(/^\//, "") + " · " + kind,
        text:
          kind === "logs"
            ? data.logs || "No logs available."
            : JSON.stringify(data, null, 2),
      });
    } catch (e) {
      setInspect({ title: "Could not load " + kind, text: message(e) });
    }
  }
  async function pullImage(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const job = await api<Job>(
        "/environments/" + selected + "/images/pull",
        "POST",
        {
          image,
        },
      );
      setPull(false);
      setJobId(job.id);
    } catch (e) {
      setError(message(e));
      setPull(false);
    } finally {
      setBusy(false);
    }
  }
  const visible = rows;
  function sortBy(s: { field: SortField; desc: boolean }) {
    setSort(s);
    setOffset(0);
  }
  const all = Object.values(states).reduce((a, b) => a + b, 0);
  return (
    <>
      {jobId && (
        <JobDialog
          id={jobId}
          onClose={() => {
            setJobId("");
            void load();
          }}
        />
      )}
      <SectionTitle
        eyebrow="WORKLOADS"
        title="Containers"
        description="The things you run, and everything you need to keep them running."
        action={
          admin &&
          selected && (
            <div className="button-row">
              <button onClick={() => setPull(true)}>Pull image</button>
              <button className="primary" onClick={() => setCreate(true)}>
                <Plus size={18} />
                Create container
              </button>
            </div>
          )
        }
      />
      {environments.length === 0 ? (
        <Empty title="Connect an environment first">
          Your container inventory will appear here once an engine is connected.
        </Empty>
      ) : (
        <>
          <div className="toolbar">
            <select
              aria-label="Environment"
              value={selected}
              onChange={(e) => onSelect(e.target.value)}
            >
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
            <div className="search">
              <Search size={17} />
              <input
                placeholder="Find a container or image…"
                aria-label="Search containers"
                value={search}
                onChange={(e) => {
                  onSearch(e.target.value);
                  setOffset(0);
                }}
              />
            </div>
            <select
              aria-label="Container state"
              value={filter}
              onChange={(e) => {
                setFilter(e.target.value);
                setOffset(0);
              }}
            >
              <option value="all">All states ({all})</option>
              {["running", "exited", "paused", "created", "restarting", "dead"]
                .filter((s) => states[s] || s === filter || s === "running")
                .map((s) => (
                  <option key={s} value={s}>
                    {s[0].toUpperCase() + s.slice(1)} ({states[s] ?? 0})
                  </option>
                ))}
            </select>
            <button
              aria-label="Refresh containers"
              onClick={load}
              disabled={loading}
            >
              <RefreshCw size={17} />
            </button>
          </div>
          <ErrorBox error={error} />
          {(() => {
            const c = environments.find((e) => e.id === selected)?.connection;
            return c?.mode === "async" && c.asleep ? (
              <p className="notice" role="note">
                This server checks in every {every(c.checkinSeconds)} and is
                asleep. The list is its snapshot from{" "}
                {c.snapshotAt
                  ? new Date(c.snapshotAt).toLocaleTimeString()
                  : "its next check-in"}
                ; changes wake it and run after its next check-in.
              </p>
            ) : null;
          })()}
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <SortHeader
                    label="CONTAINER"
                    field="name"
                    sort={sort}
                    onSort={sortBy}
                  />
                  <SortHeader
                    label="STATE"
                    field="state"
                    sort={sort}
                    onSort={sortBy}
                  />
                  <SortHeader
                    label="CREATED"
                    field="created"
                    sort={sort}
                    onSort={sortBy}
                  />
                  <th>PORTS</th>
                  <th>ACTIONS</th>
                </tr>
              </thead>
              <tbody>
                {visible.map((c) => (
                  <tr key={c.Id}>
                    <td>
                      <strong>
                        {c.Names[0]?.replace(/^\//, "") || c.Id.slice(0, 12)}
                      </strong>
                      <small className="mono">{c.Image}</small>
                    </td>
                    <td>
                      <Badge
                        tone={
                          c.State === "running"
                            ? "good"
                            : c.State === "exited"
                              ? "neutral"
                              : "warn"
                        }
                      >
                        {c.State}
                      </Badge>
                      <small>{c.Status}</small>
                    </td>
                    <td>
                      {c.Created
                        ? new Date(c.Created * 1000).toLocaleDateString()
                        : "—"}
                    </td>
                    <td className="mono">
                      {c.Ports.filter((p) => p.PublicPort)
                        .map((p) => p.PublicPort + " → " + p.PrivatePort)
                        .join(", ") || "—"}
                    </td>
                    <td>
                      <div className="button-row">
                        {operator &&
                          (c.State === "running" ? (
                            <>
                              <button
                                className="icon-button"
                                title="Stop"
                                aria-label="Stop container"
                                onClick={() =>
                                  setConfirm({ row: c, action: "stop" })
                                }
                              >
                                <Square size={16} />
                              </button>
                              <button
                                className="icon-button"
                                title="Restart"
                                aria-label="Restart container"
                                onClick={() =>
                                  setConfirm({ row: c, action: "restart" })
                                }
                              >
                                <RotateCw size={16} />
                              </button>
                              <button
                                className="icon-button"
                                title="Pause"
                                aria-label="Pause container"
                                onClick={() =>
                                  setConfirm({ row: c, action: "pause" })
                                }
                              >
                                <Pause size={16} />
                              </button>
                            </>
                          ) : (
                            <button
                              className="icon-button"
                              title={c.State === "paused" ? "Unpause" : "Start"}
                              aria-label="Start or unpause container"
                              onClick={() =>
                                setConfirm({
                                  row: c,
                                  action:
                                    c.State === "paused" ? "unpause" : "start",
                                })
                              }
                            >
                              <Play size={16} />
                            </button>
                          ))}
                        {operator && (
                          <button
                            className="icon-button"
                            title="Logs"
                            aria-label="View logs"
                            onClick={() => view(c, "logs")}
                          >
                            <ScrollText size={16} />
                          </button>
                        )}
                        {admin && c.State === "running" && (
                          <button
                            className="icon-button"
                            title="Terminal"
                            aria-label="Open terminal"
                            onClick={() =>
                              onTerminal({
                                environmentId: selected,
                                target: "container",
                                container:
                                  c.Names?.[0]?.replace(/^\//, "") || c.Id,
                              })
                            }
                          >
                            <SquareTerminal size={16} />
                          </button>
                        )}
                        {admin && (
                          <button
                            className="icon-button"
                            title="Inspect"
                            aria-label="Inspect container"
                            onClick={() => view(c, "inspect")}
                          >
                            <Code2 size={16} />
                          </button>
                        )}
                        {admin && (
                          <button onClick={() => edit(c)}>
                            Edit / redeploy
                          </button>
                        )}
                        {admin && allowRemoval && (
                          <button
                            className="icon-button destructive"
                            title="Remove"
                            aria-label="Remove container"
                            onClick={() =>
                              setConfirm({ row: c, action: "remove" })
                            }
                          >
                            <Trash2 size={16} />
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {visible.length === 0 && (
              <Empty
                title={
                  loading
                    ? "Loading containers…"
                    : error
                      ? "Engine unavailable"
                      : search || filter !== "all"
                        ? "No matching containers"
                        : "Room for something new"
                }
              >
                {error
                  ? "Check the environment connection and try again."
                  : search || filter !== "all"
                    ? "Try another search or state filter."
                    : "Create a container or deploy a Compose stack to get started."}
              </Empty>
            )}
          </div>
          <div className="table-footer">
            {total} of {all} containers
            <Pager
              offset={offset}
              limit={pageSize}
              total={total}
              label="Containers"
              onChange={setOffset}
            />
            <span>Refreshes every {refreshSeconds}s</span>
          </div>
        </>
      )}
      {create && (
        <ContainerEditor
          environment={selected}
          onClose={() => setCreate(false)}
          onQueued={(id) => {
            setCreate(false);
            setJobId(id);
          }}
        />
      )}
      {editing && (
        <ContainerEditor
          environment={selected}
          containerId={editing.id}
          definition={editing.definition}
          onClose={() => setEditing(null)}
          onQueued={(id) => {
            setEditing(null);
            setJobId(id);
          }}
        />
      )}
      {inspect && (
        <Modal title={inspect.title} onClose={() => setInspect(null)} wide>
          <pre className="log-output">{inspect.text}</pre>
        </Modal>
      )}
      {confirm && (
        <Modal
          title={
            confirm.action.charAt(0).toUpperCase() +
            confirm.action.slice(1) +
            " container?"
          }
          onClose={() => setConfirm(null)}
        >
          <p>
            This will {confirm.action}{" "}
            <strong>{confirm.row.Names[0]?.replace(/^\//, "")}</strong> on the
            selected engine.
            {confirm.action === "remove"
              ? " The container must be stopped. Volumes are preserved."
              : ""}
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(null)}>Cancel</button>
            <button
              className={confirm.action === "remove" ? "danger" : "primary"}
              disabled={busy}
              onClick={action}
            >
              {busy ? "Working…" : "Confirm " + confirm.action}
            </button>
          </div>
        </Modal>
      )}
      {pull && (
        <Modal title="Pull an image" onClose={() => setPull(false)}>
          <form onSubmit={pullImage}>
            <Field
              label="Image reference"
              hint="Private images use the credentials of a matching registry under Registries. The pull runs in the background; progress is saved in Executions."
            >
              <input
                value={image}
                onChange={(e) => setImage(e.target.value)}
                placeholder="nginx:alpine"
                required
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setPull(false)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                {busy ? "Queueing…" : "Pull image"}
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
