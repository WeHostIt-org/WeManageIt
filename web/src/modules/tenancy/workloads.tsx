// A tenant's servers, containers and container logs (docs/TENANTS.md
// "Servers" and "Logs"). The server decides what is shown: only servers
// offered to the tenant, only its own containers, only their lines, and no
// host facts.
import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw, Search } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import { Status, type Tone } from "../../components/workspace";

export type TenantServer = {
  id: string;
  name: string;
  mode: "shared" | "dedicated";
  online: boolean;
  ready: boolean;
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

/** ServersPanel lists the servers offered to the tenant and, for the one
 * chosen, the tenant's own containers there. */
export function ServersPanel() {
  const [servers, setServers] = useState<TenantServer[] | null>(null),
    [error, setError] = useState(""),
    [chosen, setChosen] = useState("");
  useEffect(() => {
    api<TenantServer[]>("/tenant/servers")
      .then((list) => {
        setServers(list);
        if (list.length > 0) setChosen(list[0].id);
      })
      .catch((e) => setError(message(e)));
  }, []);
  return (
    <section className="panel tenancy-panel" aria-labelledby="servers-title">
      <h2 id="servers-title">Servers</h2>
      <p className="help-text">
        The servers your provider offers this tenant. Shared servers run other
        tenants&apos; work too; dedicated ones are yours alone. You see only
        your own containers on them.
      </p>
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
                      <td>{modeLabels[s.mode]}</td>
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
                        </button>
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
            />
          )}
        </>
      )}
    </section>
  );
}

function ContainerList({ server }: { server: TenantServer }) {
  const [list, setList] = useState<TenantContainer[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    setBusy(true);
    try {
      setList(
        await api<TenantContainer[]>(
          `/tenant/servers/${encodeURIComponent(server.id)}/containers`,
        ),
      );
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
  return (
    <div className="tenancy-panel" aria-labelledby="containers-title">
      <div className="tenancy-panel-head">
        <h3 id="containers-title">Your Containers on {server.name}</h3>
        <button type="button" disabled={busy} onClick={() => void load()}>
          <RefreshCw size={15} aria-hidden="true" /> Refresh
        </button>
      </div>
      <ErrorBox error={error} />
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
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </div>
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
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<TenantServer[]>("/tenant/servers")
      .then(setServers)
      .catch((e) => setError(message(e)));
    void search(new URLSearchParams({ from: "now-1h" }));
  }, []);
  async function search(q: URLSearchParams) {
    setBusy(true);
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
      <h2 id="logs-title">Logs</h2>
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
