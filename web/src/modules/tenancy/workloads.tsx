// A tenant's servers, containers and container logs (docs/TENANTS.md
// "Servers" and "Logs"). The server decides what is shown: only servers
// offered to the tenant, only its own containers, only their lines, and no
// host facts.
import { ExportLink } from "./telemetry";
import { ConnectServers, RemoveServerDialog } from "./enrolment";
import { PanelTitle } from "./title";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw, Search } from "lucide-react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { formatDateTime } from "../../lib/datetime";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  StateIcon,
  TableWrap,
} from "../../components/ui";
import { Status, type Tone } from "../../components/workspace";

/** WorkResult is what a write on a container or Stack answers. */
export type WorkResult = {
  id?: string;
  version?: number;
  deployed: boolean;
  error?: string;
  output?: string;
  removedVolumes: string[];
  keptVolumes: string[];
};

/** shortName is a container's name without the tenant's prefix, which is
 * what the tenant typed and types again to remove it. */
export const shortName = (name: string) => name.replace(/^t\d+-/, "");

export type TenantServer = {
  id: string;
  name: string;
  mode: "shared" | "dedicated";
  online: boolean;
  ready: boolean;
  /** What runs there may be changed by this person. */
  canChange: boolean;
  /** The tenant connected it itself. */
  own?: boolean;
};

export type TenantContainer = {
  id: string;
  name: string;
  image: string;
  state: string;
  status: string;
  created: number;
  project: string;
  service: string;
  ports: { private: number; public: number; proto: string }[];
};

export type TenantLogLine = {
  time: number;
  server: string;
  container: string;
  stream: string;
  severity: string;
  body: string;
};

const modeLabels: Record<TenantServer["mode"], string> = {
  shared: "Shared",
  dedicated: "Dedicated",
};

function serverState(s: TenantServer): [Tone, string] {
  if (!s.online) return ["bad", "Offline"];
  if (!s.ready) return ["warn", "Needs an Agent Upgrade"];
  return ["good", "Online"];
}

function containerTone(state: string): Tone {
  if (state === "running") return "good";
  if (state === "restarting" || state === "paused") return "warn";
  if (state === "dead") return "bad";
  return "neutral";
}

const ports = (c: TenantContainer) =>
  c.ports
    .map((p) =>
      p.public
        ? `${p.public}→${p.private}/${p.proto}`
        : `${p.private}/${p.proto}`,
    )
    .join(", ") || "None";

/** The server a search result's address names (search.tsx). */
const serverAt = () =>
  /^#tenant\/servers\?server=([0-9a-f-]+)$/.exec(location.hash)?.[1] ?? "";

/** ServersPanel lists the servers offered to the tenant and, for the one
 * chosen, the tenant's own containers there. canWrite shows the actions
 * (Operators and up, not suspended, not support access); the server checks
 * the same itself. */
export function ServersPanel({
  canWrite = false,
  manage = false,
}: {
  canWrite?: boolean;
  manage?: boolean;
}) {
  const [servers, setServers] = useState<TenantServer[] | null>(null),
    [error, setError] = useState(""),
    [chosen, setChosen] = useState(serverAt),
    [removing, setRemoving] = useState<TenantServer | null>(null);
  const load = () =>
    api<TenantServer[]>("/tenant/servers")
      .then((list) => {
        setServers(list);
        setChosen((c) =>
          list.some((s) => s.id === c) ? c : (list[0]?.id ?? ""),
        );
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    // A search result on this page while it is open.
    const on = () => {
      const id = serverAt();
      if (id) setChosen(id);
    };
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  return (
    <section className="panel tenancy-panel" aria-labelledby="servers-title">
      <PanelTitle id="servers-title">Servers</PanelTitle>
      <p className="help-text">
        The servers your provider offers this tenant. Shared servers run other
        tenants&apos; work too; dedicated ones are yours alone. You see only
        your own containers on them.
      </p>
      {manage && <ConnectServers onChange={() => void load()} />}
      <ErrorBox error={error} />
      {!servers ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : servers.length === 0 ? (
        <Empty title="No Servers">
          Your provider has not offered this tenant a server yet.
        </Empty>
      ) : (
        <>
          <TableWrap label="Servers">
            <table>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Use</th>
                  <th scope="col">State</th>
                  <th scope="col">Containers</th>
                </tr>
              </thead>
              <tbody>
                {servers.map((s) => {
                  const [tone, label] = serverState(s);
                  return (
                    <tr key={s.id}>
                      <th scope="row">{s.name}</th>
                      <td>{s.own ? "Your own" : modeLabels[s.mode]}</td>
                      <td>
                        <Status tone={tone}>{label}</Status>
                      </td>
                      <td>
                        <button
                          type="button"
                          aria-pressed={chosen === s.id}
                          onClick={() => setChosen(s.id)}
                        >
                          Show Containers
                          <span className="sr-only"> on {s.name}</span>
                        </button>{" "}
                        {manage && s.own && (
                          <button
                            type="button"
                            className="danger"
                            onClick={() => setRemoving(s)}
                          >
                            Remove Server
                            <span className="sr-only"> {s.name}</span>
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
          {chosen && (
            <ContainerList
              key={chosen}
              server={servers.find((s) => s.id === chosen)!}
              canWrite={
                canWrite && servers.find((s) => s.id === chosen)!.canChange
              }
            />
          )}
        </>
      )}
      {removing && (
        <RemoveServerDialog
          server={removing}
          onClose={() => setRemoving(null)}
          onDone={() => {
            setRemoving(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

const actionLabels = { start: "Start", stop: "Stop", restart: "Restart" };

function ContainerList({
  server,
  canWrite,
}: {
  server: TenantServer;
  canWrite: boolean;
}) {
  const [list, setList] = useState<TenantContainer[] | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [creating, setCreating] = useState(false),
    [removing, setRemoving] = useState<TenantContainer | null>(null);
  const base = `/tenant/servers/${encodeURIComponent(server.id)}/containers`;
  async function load() {
    setBusy(true);
    try {
      setList(await api<TenantContainer[]>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function act(c: TenantContainer, action: keyof typeof actionLabels) {
    setBusy(true);
    setNotice("");
    try {
      await api(`${base}/${encodeURIComponent(c.id)}/${action}`, "POST");
      setNotice(`${actionLabels[action]}: ${shortName(c.name)} done.`);
      await load();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <div className="tenancy-panel" aria-labelledby="containers-title">
      <div className="tenancy-panel-head">
        <h3 id="containers-title">Your Containers on {server.name}</h3>
        <div className="tenancy-row-actions">
          {canWrite && (
            <button
              type="button"
              className="primary"
              disabled={!server.ready}
              onClick={() => setCreating(true)}
            >
              <Plus size={15} aria-hidden="true" /> New Container
            </button>
          )}
          <button type="button" disabled={busy} onClick={() => void load()}>
            <RefreshCw size={15} aria-hidden="true" /> Refresh
          </button>
        </div>
      </div>
      <ErrorBox error={error} />
      {notice && (
        <p className="help-text" role="status">
          {notice}
        </p>
      )}
      {!list ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : list.length === 0 ? (
        <Empty title="No Containers">
          Your tenant runs no containers on this server.
        </Empty>
      ) : (
        <TableWrap label={"Containers on " + server.name}>
          <table>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Image</th>
                <th scope="col">State</th>
                <th scope="col">Project</th>
                <th scope="col">Ports</th>
                <th scope="col">Created</th>
                {canWrite && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {list.map((c) => (
                <tr key={c.id}>
                  <th scope="row" className="mono">
                    {c.name}
                  </th>
                  <td className="mono">{c.image}</td>
                  <td>
                    <Status tone={containerTone(c.state)}>
                      {c.status || c.state}
                    </Status>
                  </td>
                  <td>
                    {c.project
                      ? c.project + (c.service ? " / " + c.service : "")
                      : "None"}
                  </td>
                  <td className="mono">{ports(c)}</td>
                  <td>{formatDateTime(new Date(c.created * 1000))}</td>
                  {canWrite && (
                    <td>
                      <div className="tenancy-row-actions">
                        {(c.state === "running"
                          ? (["stop", "restart"] as const)
                          : (["start"] as const)
                        ).map((a) => (
                          <button
                            key={a}
                            type="button"
                            disabled={busy}
                            onClick={() => void act(c, a)}
                          >
                            {actionLabels[a]}
                            <span className="sr-only"> {c.name}</span>
                          </button>
                        ))}
                        {!c.project && (
                          <button
                            type="button"
                            className="danger"
                            disabled={busy}
                            onClick={() => setRemoving(c)}
                          >
                            Remove<span className="sr-only"> {c.name}</span>
                          </button>
                        )}
                      </div>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {canWrite && list && list.some((c) => c.project) && (
        <p className="help-text">
          Containers of a Stack are removed with their Stack, on the Stacks tab.
        </p>
      )}
      {creating && (
        <ContainerDialog
          base={base}
          server={server}
          onClose={() => setCreating(false)}
          onDone={(name) => {
            setCreating(false);
            setNotice(`Created and started ${name}.`);
            void load();
          }}
        />
      )}
      {removing && (
        <RemoveDialog
          kind="Container"
          name={shortName(removing.name)}
          path={`${base}/${encodeURIComponent(removing.id)}`}
          onClose={() => setRemoving(null)}
          onDone={(r) => {
            setRemoving(null);
            setNotice(removedNotice(shortName(removing.name), r));
            void load();
          }}
        />
      )}
    </div>
  );
}

/** removedNotice says what a removal took away and what it kept. */
export function removedNotice(name: string, r: WorkResult) {
  let s = `Removed ${name}.`;
  if (r.removedVolumes.length > 0)
    s += ` Removed volumes: ${r.removedVolumes.join(", ")}.`;
  if (r.keptVolumes.length > 0)
    s += ` Kept volumes still in use: ${r.keptVolumes.join(", ")}.`;
  return s;
}

/** RemoveDialog removes a container or a Stack once its name is typed. */
export function RemoveDialog({
  kind,
  name,
  path,
  onClose,
  onDone,
}: {
  kind: "Container" | "Stack";
  name: string;
  path: string;
  onClose: () => void;
  onDone: (r: WorkResult) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [typed, setTyped] = useState("");
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      onDone(
        await api<WorkResult>(path, "DELETE", {
          confirm: typed,
          volumes: f.get("volumes") === "on",
        }),
      );
    } catch (err) {
      errs.fail(err, { confirm: ["name to confirm"] });
      setBusy(false);
    }
  }
  return (
    <Modal title={`Remove ${kind} “${name}”?`} onClose={onClose}>
      <form onSubmit={submit}>
        <div className="tenancy-banner state-surface state-bad">
          <StateIcon state="bad" />
          <span>
            {kind === "Stack"
              ? "This takes its containers and networks down and forgets the Stack. It cannot be undone."
              : "This stops and removes the container. It cannot be undone."}{" "}
            With its volumes, their data is gone for good too; only your
            tenant&apos;s named volumes are removed, and one another container
            still uses is kept.
          </span>
        </div>
        <ErrorBox error={errs.error} stay />
        <label className="check">
          <input type="checkbox" name="volumes" /> Also Remove Its Volumes
        </label>
        <Field label={`Type ${name} to confirm`} {...errs.field("confirm")}>
          <input
            name="confirm"
            required
            autoComplete="off"
            className="mono"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="danger" disabled={busy || typed !== name}>
            Remove {kind}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** splitList reads "a, b" or one item per line. */
const splitList = (v: FormDataEntryValue | null) =>
  String(v ?? "")
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);

/** ContainerDialog creates and starts a container from an image already on
 * the server. Limits are required; the server checks everything again. */
function ContainerDialog({
  base,
  server,
  onClose,
  onDone,
}: {
  base: string;
  server: TenantServer;
  onClose: () => void;
  onDone: (name: string) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const ports = splitList(f.get("ports")).map((p) => {
      const [host, rest = ""] = p.split(":");
      const [container, proto = "tcp"] = rest.split("/");
      return { host: Number(host), container: Number(container), proto };
    });
    const volumes = splitList(f.get("volumes")).map((v) => {
      const [name, target = "", mode] = v.split(":");
      return { name, target, readOnly: mode === "ro" };
    });
    const command = String(f.get("command") ?? "").trim();
    setBusy(true);
    try {
      await api(base, "POST", {
        name: f.get("name"),
        image: f.get("image"),
        memoryMb: Number(f.get("memory")),
        cpus: Number(f.get("cpus")),
        pids: Number(f.get("pids")),
        ports,
        env: String(f.get("env") ?? "")
          .split("\n")
          .map((s) => s.trim())
          .filter(Boolean),
        command: command ? command.split(/\s+/) : [],
        restart: f.get("restart"),
        network: f.get("network"),
        volumes,
      });
      onDone(String(f.get("name")));
    } catch (err) {
      errs.fail(err, {
        name: ["name"],
        image: ["image"],
        memory: ["memory"],
        cpus: ["cpu"],
        pids: ["process"],
        ports: ["port"],
        volumes: ["volume"],
        network: ["network"],
        env: ["environment"],
      });
      setBusy(false);
    }
  }
  return (
    <Modal title={`New Container on ${server.name}`} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={errs.error} stay />
        <Field label="Name" {...errs.field("name")}>
          <input
            name="name"
            required
            maxLength={40}
            pattern="[a-z0-9][a-z0-9_.\-]*"
            autoComplete="off"
            className="mono"
          />
        </Field>
        <Field label="Image" {...errs.field("image")}>
          <input
            name="image"
            required
            maxLength={255}
            placeholder="nginx:1.27"
            className="mono"
          />
        </Field>
        <p className="help-text">
          Use an image already on the server, or one your provider lets you
          pull.
        </p>
        <div className="form-grid">
          <Field label="Memory (MiB)" {...errs.field("memory")}>
            <input
              name="memory"
              type="number"
              min={6}
              required
              defaultValue={256}
            />
          </Field>
          <Field label="CPUs" {...errs.field("cpus")}>
            <input
              name="cpus"
              type="number"
              min={0.01}
              step={0.01}
              required
              defaultValue={0.5}
            />
          </Field>
          <Field label="Processes" {...errs.field("pids")}>
            <input
              name="pids"
              type="number"
              min={1}
              required
              defaultValue={100}
            />
          </Field>
        </div>
        <Field label="Published Ports (optional)" {...errs.field("ports")}>
          <input
            name="ports"
            placeholder="8080:80, 8443:443"
            className="mono"
          />
        </Field>
        <p className="help-text">
          Server port, then container port. Server ports start at 1024.
        </p>
        <Field label="Volumes (optional)" {...errs.field("volumes")}>
          <input name="volumes" placeholder="data:/data" className="mono" />
        </Field>
        <p className="help-text">
          Named volumes and where they appear in the container; add :ro for
          read-only. Missing ones are made for your tenant.
        </p>
        <Field label="Environment (optional)" {...errs.field("env")}>
          <textarea
            name="env"
            rows={3}
            className="mono"
            placeholder="KEY=value"
          />
        </Field>
        <Field label="Command (optional)">
          <input name="command" className="mono" />
        </Field>
        <div className="form-grid">
          <Field label="Restart">
            <select name="restart" defaultValue="unless-stopped">
              <option value="no">Never</option>
              <option value="on-failure">On Failure</option>
              <option value="unless-stopped">Unless Stopped</option>
              <option value="always">Always</option>
            </select>
          </Field>
          <Field label="Network (optional)" {...errs.field("network")}>
            <input name="network" placeholder="default" className="mono" />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Container
          </button>
        </div>
      </form>
    </Modal>
  );
}

const ranges = [
  ["now-15m", "Last 15 Minutes"],
  ["now-1h", "Last Hour"],
  ["now-6h", "Last 6 Hours"],
  ["now-24h", "Last 24 Hours"],
  ["now-7d", "Last 7 Days"],
] as const;

/** LogsPanel searches the lines of the tenant's own containers. */
export function LogsPanel() {
  const [servers, setServers] = useState<TenantServer[]>([]),
    [lines, setLines] = useState<TenantLogLine[] | null>(null),
    [partial, setPartial] = useState(false),
    [error, setError] = useState(""),
    [asked, setAsked] = useState(new URLSearchParams({ from: "now-1h" })),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<TenantServer[]>("/tenant/servers")
      .then(setServers)
      .catch((e) => setError(message(e)));
    void search(new URLSearchParams({ from: "now-1h" }));
  }, []);
  async function search(q: URLSearchParams) {
    setBusy(true);
    setAsked(q);
    try {
      const page = await api<{ lines: TenantLogLine[]; partial: boolean }>(
        "/tenant/logs?" + q.toString(),
      );
      setLines(page.lines);
      setPartial(page.partial);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const q = new URLSearchParams();
    for (const k of ["q", "server", "container", "from"]) {
      const v = String(f.get(k) ?? "").trim();
      if (v) q.set(k, v);
    }
    void search(q);
  }
  const serverName = (id: string) =>
    servers.find((s) => s.id === id)?.name ?? "Unknown";
  return (
    <section className="panel tenancy-panel" aria-labelledby="logs-title">
      <PanelTitle id="logs-title">Logs</PanelTitle>
      <p className="help-text">
        Lines your containers wrote, newest first. Only your own containers are
        read; your provider&apos;s servers and other tenants&apos; containers
        never are.
      </p>
      <form className="tenancy-log-form" onSubmit={submit}>
        <fieldset disabled={busy}>
          <Field label="Text">
            <input name="q" maxLength={2000} placeholder="error" />
          </Field>
          <Field label="Server">
            <select name="server" defaultValue="">
              <option value="">All Servers</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Container">
            <input name="container" maxLength={255} placeholder="web" />
          </Field>
          <Field label="Range">
            <select name="from" defaultValue="now-1h">
              {ranges.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-actions">
            <button className="primary">
              <Search size={16} aria-hidden="true" /> Search Logs
            </button>
            <ExportLink
              signal="logs"
              from={asked.get("from") ?? "now-1h"}
              server={asked.get("server") ?? ""}
              container={asked.get("container") ?? ""}
            />
          </div>
        </fieldset>
      </form>
      <ErrorBox error={error} />
      {partial && (
        <p className="help-text" role="status">
          The search ran out of time; these are the newest lines found.
        </p>
      )}
      {!lines ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : lines.length === 0 ? (
        <Empty title="No Lines">
          None of your containers wrote a matching line in this range, or your
          provider has not turned on log collection.
        </Empty>
      ) : (
        <ol className="tenancy-log-lines" aria-label="Log lines">
          {lines.map((l, i) => (
            <li key={i}>
              <div className="muted small">
                <time dateTime={new Date(l.time / 1e6).toISOString()}>
                  {formatDateTime(new Date(l.time / 1e6))}
                </time>{" "}
                · <span className="mono">{l.container}</span> ·{" "}
                {serverName(l.server)}
                {l.stream === "stderr" ? " · stderr" : ""}
              </div>
              <pre className="mono">{l.body}</pre>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
