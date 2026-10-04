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
} from "lucide-react";
import {
  api,
  message,
  type Environment,
  type Container,
  type User,
} from "../../lib/api";
import {
  Modal,
  Field,
  ErrorBox,
  Empty,
  Badge,
  SectionTitle,
} from "../../components/ui";
function Create({
  environment,
  onClose,
  onSaved,
}: {
  environment: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const ports = String(f.get("ports"))
        .split("\n")
        .filter((x) => x.trim())
        .map((line) => {
          const [host, container] = line.trim().split(":");
          return {
            host: Number(host),
            container: Number(container),
            protocol: "tcp",
            bind: "127.0.0.1",
          };
        });
      const mounts = String(f.get("mounts"))
        .split("\n")
        .filter((x) => x.trim())
        .map((line) => {
          const [source, target] = line.trim().split(":");
          return { source, target, readOnly: false };
        });
      await api("/environments/" + environment + "/containers", "POST", {
        name: f.get("name"),
        image: f.get("image"),
        restart: f.get("restart"),
        env: String(f.get("env")).split("\n").filter(Boolean),
        ports,
        mounts,
        command: [],
        network: "",
      });
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Create a container" onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <div className="notice">
          Creates a stopped container. Review it before starting. Pull the image
          first if it is not already on the engine.
        </div>
        <Field label="Name">
          <input name="name" placeholder="my-service" required />
        </Field>
        <Field label="Image">
          <input name="image" placeholder="nginx:alpine" required />
        </Field>
        <Field label="Restart policy">
          <select name="restart" defaultValue="unless-stopped">
            <option>unless-stopped</option>
            <option>always</option>
            <option>on-failure</option>
            <option>no</option>
          </select>
        </Field>
        <Field
          label="Port mappings"
          hint="One host:container pair per line. Bound to localhost for this guided form."
        >
          <textarea name="ports" placeholder="8080:80" rows={2} />
        </Field>
        <Field
          label="Named volumes"
          hint="One volume-name:/container/path per line."
        >
          <textarea name="mounts" placeholder="app-data:/data" rows={2} />
        </Field>
        <Field label="Environment variables" hint="One KEY=value per line.">
          <textarea name="env" rows={3} spellCheck={false} />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Creating…" : "Create container"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
export default function Containers({
  environments,
  selected,
  onSelect,
  user,
  refreshSeconds,
  allowRemoval,
}: {
  environments: Environment[];
  selected: string;
  onSelect: (s: string) => void;
  user: User;
  refreshSeconds: number;
  allowRemoval: boolean;
}) {
  const [rows, setRows] = useState<Container[]>([]),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false),
    [search, setSearch] = useState(""),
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
  async function load() {
    if (!selected) return;
    setLoading(true);
    try {
      setRows(await api<Container[]>(base));
      setError("");
    } catch (e) {
      setError(message(e));
      setRows([]);
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    setRows([]);
    void load();
    const timer = setInterval(load, refreshSeconds * 1000);
    return () => clearInterval(timer);
  }, [selected, refreshSeconds]);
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
  const visible = rows.filter(
    (c) =>
      (filter === "all" || c.State === filter) &&
      [...c.Names, c.Image]
        .join(" ")
        .toLowerCase()
        .includes(search.toLowerCase()),
  );
  return (
    <>
      {jobId && <JobDialog id={jobId} onClose={() => setJobId("")} />}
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
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
            <select
              aria-label="Container state"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            >
              <option value="all">All states</option>
              <option value="running">Running</option>
              <option value="exited">Exited</option>
              <option value="paused">Paused</option>
              <option value="created">Created</option>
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
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>CONTAINER / IMAGE</th>
                  <th>STATE</th>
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
            {visible.length} of {rows.length} containers
            <span>Refreshes every {refreshSeconds}s</span>
          </div>
        </>
      )}
      {create && (
        <Create
          environment={selected}
          onClose={() => setCreate(false)}
          onSaved={load}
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
        <Modal title="Pull a public image" onClose={() => setPull(false)}>
          <form onSubmit={pullImage}>
            <Field
              label="Image reference"
              hint="Public registries only. The pull runs in the background; progress is saved in Executions."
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
