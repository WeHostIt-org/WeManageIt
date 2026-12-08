import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Panel, Status, type Tone } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";

type Connection = {
  id: string;
  name: string;
  tenantId: string;
  clientId: string;
  subscriptionId: string;
  resourceGroup: string;
  location: string;
  clientSecret?: string;
  hasSecret: boolean;
  version: number;
};
type Port = { port: number; protocol: string };
type Group = {
  id: string;
  name: string;
  resourceGroup: string;
  location: string;
  state: string;
  provisioningState: string;
  restartPolicy: string;
  ip: string;
  fqdn: string;
  ports: Port[];
  containers: {
    name: string;
    image: string;
    cpu: number;
    memoryGb: number;
    ports: Port[];
    state: string;
    detail: string;
    restartCount: number;
    exitCode?: number;
  }[];
  events?: { type: string; name: string; message: string; count: number }[];
  managed: boolean;
};

const blankConnection = (): Connection => ({
  id: "",
  name: "",
  tenantId: "",
  clientId: "",
  subscriptionId: "",
  resourceGroup: "",
  location: "",
  clientSecret: "",
  hasSecret: false,
  version: 0,
});

// tone reads an Azure state in the product's status vocabulary.
function tone(state: string): Tone {
  switch (state.toLowerCase()) {
    case "running":
    case "succeeded":
      return "good";
    case "pending":
    case "creating":
    case "updating":
    case "repairing":
      return "neutral";
    case "stopped":
    case "terminated":
      return "warn";
    case "failed":
      return "bad";
  }
  return "unknown";
}

function ConnectionForm({
  connection,
  onClose,
  onSaved,
}: {
  connection: Connection;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [form, setForm] = useState(connection),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<Connection>) => setForm({ ...form, ...patch });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const r = await api<{ id: string }>(
        connection.id
          ? "/aci/connections/" + connection.id
          : "/aci/connections",
        connection.id ? "PUT" : "POST",
        form,
      );
      onSaved(r.id);
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={connection.id ? "Edit Azure Connection" : "Connect Azure"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <HelpTip doc="aci" className="muted">
          Use a service principal (app registration) with the Contributor role,
          or a custom role allowing Microsoft.ContainerInstance, on the resource
          groups you deploy to.
        </HelpTip>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Subscription ID">
            <input
              required
              className="mono"
              value={form.subscriptionId}
              onChange={(e) => set({ subscriptionId: e.target.value })}
            />
          </Field>
          <Field label="Tenant ID">
            <input
              required
              className="mono"
              value={form.tenantId}
              onChange={(e) => set({ tenantId: e.target.value })}
            />
          </Field>
          <Field label="Client (application) ID">
            <input
              required
              className="mono"
              value={form.clientId}
              onChange={(e) => set({ clientId: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="aci"
            label="Client secret"
            hint={
              connection.hasSecret
                ? "Saved; leave empty to keep it."
                : "Stored encrypted and never shown again."
            }
          >
            <input
              type="password"
              autoComplete="new-password"
              required={!connection.hasSecret}
              value={form.clientSecret ?? ""}
              onChange={(e) => set({ clientSecret: e.target.value })}
            />
          </Field>
          <Field
            label="Default resource group"
            hint="For new container groups."
          >
            <input
              value={form.resourceGroup}
              onChange={(e) => set({ resourceGroup: e.target.value })}
            />
          </Field>
          <Field label="Default region" hint="Such as eastus or westeurope.">
            <input
              value={form.location}
              onChange={(e) => set({ location: e.target.value })}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Connection
          </button>
        </div>
      </form>
    </Modal>
  );
}

type Draft = {
  name: string;
  image: string;
  cpu: number;
  memoryGb: number;
  ports: string;
  env: string;
  secrets: string;
};
const blankContainer = (): Draft => ({
  name: "",
  image: "",
  cpu: 1,
  memoryGb: 1.5,
  ports: "",
  env: "",
  secrets: "",
});
function lines(label: string, text: string) {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const at = line.indexOf("=");
    if (at < 1) throw new Error(`Write ${label} as NAME=value: ${line}`);
    out[line.slice(0, at).trim()] = line.slice(at + 1);
  }
  return out;
}

function GroupForm({
  connection,
  onClose,
  onCreated,
}: {
  connection: Connection;
  onClose: () => void;
  onCreated: () => void;
}) {
  const [group, setGroup] = useState({
      name: "",
      resourceGroup: connection.resourceGroup,
      location: connection.location,
      restartPolicy: "Always",
      public: true,
      dnsLabel: "",
    }),
    [containers, setContainers] = useState<Draft[]>([blankContainer()]),
    [registry, setRegistry] = useState({
      server: "",
      username: "",
      password: "",
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const setC = (i: number, patch: Partial<Draft>) =>
    setContainers(containers.map((c, j) => (i === j ? { ...c, ...patch } : c)));
  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/aci/connections/${connection.id}/groups`, "POST", {
        ...group,
        dnsLabel: group.public ? group.dnsLabel : "",
        containers: containers.map((c) => ({
          name: c.name,
          image: c.image,
          cpu: Number(c.cpu),
          memoryGb: Number(c.memoryGb),
          ports: c.ports
            .split(/[\s,]+/)
            .filter(Boolean)
            .map((p) => {
              const [port, protocol] = p.split("/");
              return { port: Number(port), protocol: protocol || "TCP" };
            }),
          env: lines("variables", c.env),
          secrets: lines("secure variables", c.secrets),
        })),
        registry: registry.server ? registry : undefined,
      });
      onCreated();
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="New Container Group" onClose={onClose} wide>
      <form onSubmit={create}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name" hint="Lowercase letters, digits and hyphens.">
            <input
              required
              value={group.name}
              onChange={(e) => setGroup({ ...group, name: e.target.value })}
            />
          </Field>
          <Field label="Resource group">
            <input
              required
              value={group.resourceGroup}
              onChange={(e) =>
                setGroup({ ...group, resourceGroup: e.target.value })
              }
            />
          </Field>
          <Field label="Region">
            <input
              required
              value={group.location}
              onChange={(e) => setGroup({ ...group, location: e.target.value })}
            />
          </Field>
          <Field label="Restart policy">
            <select
              value={group.restartPolicy}
              onChange={(e) =>
                setGroup({ ...group, restartPolicy: e.target.value })
              }
            >
              <option value="Always">Always</option>
              <option value="OnFailure">On failure</option>
              <option value="Never">Never</option>
            </select>
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={group.public}
            onChange={(e) => setGroup({ ...group, public: e.target.checked })}
          />
          Give the group a public IP address with the containers' ports
        </label>
        {group.public && (
          <Field
            label="DNS name label"
            keepHint
            hint="Optional; the group is then reachable at <label>.<region>.azurecontainer.io."
          >
            <input
              value={group.dnsLabel}
              onChange={(e) => setGroup({ ...group, dnsLabel: e.target.value })}
            />
          </Field>
        )}
        {containers.map((c, i) => (
          <fieldset className="aci-container" key={i}>
            <legend>Container {i + 1}</legend>
            <div className="form-grid">
              <Field label="Name">
                <input
                  required
                  value={c.name}
                  onChange={(e) => setC(i, { name: e.target.value })}
                />
              </Field>
              <Field label="Image">
                <input
                  required
                  className="mono"
                  placeholder="mcr.microsoft.com/azuredocs/aci-helloworld"
                  value={c.image}
                  onChange={(e) => setC(i, { image: e.target.value })}
                />
              </Field>
              <Field label="CPU cores" hint="0.1–4">
                <input
                  type="number"
                  step="0.1"
                  min={0.1}
                  max={4}
                  value={c.cpu}
                  onChange={(e) => setC(i, { cpu: Number(e.target.value) })}
                />
              </Field>
              <Field label="Memory (GB)" hint="0.1–16">
                <input
                  type="number"
                  step="0.1"
                  min={0.1}
                  max={16}
                  value={c.memoryGb}
                  onChange={(e) =>
                    setC(i, { memoryGb: Number(e.target.value) })
                  }
                />
              </Field>
              <Field label="Ports" hint="Such as 80, 443 or 53/UDP.">
                <input
                  value={c.ports}
                  onChange={(e) => setC(i, { ports: e.target.value })}
                />
              </Field>
            </div>
            <div className="form-grid">
              <Field label="Variables" hint="NAME=value, one per line.">
                <textarea
                  className="mono"
                  rows={2}
                  value={c.env}
                  onChange={(e) => setC(i, { env: e.target.value })}
                />
              </Field>
              <Field
                helpDoc="aci"
                label="Secure variables"
                hint="Azure keeps these hidden; they are not stored in WeManageIt."
              >
                <textarea
                  className="mono"
                  rows={2}
                  value={c.secrets}
                  onChange={(e) => setC(i, { secrets: e.target.value })}
                />
              </Field>
            </div>
            {containers.length > 1 && (
              <button
                type="button"
                onClick={() =>
                  setContainers(containers.filter((_, j) => j !== i))
                }
              >
                Remove This Container
              </button>
            )}
          </fieldset>
        ))}
        <button
          type="button"
          onClick={() => setContainers([...containers, blankContainer()])}
        >
          <Plus size={16} aria-hidden="true" /> Add a Container
        </button>
        <fieldset className="aci-container">
          <legend>Private registry (optional)</legend>
          <div className="form-grid">
            <Field label="Server" hint="Such as myregistry.azurecr.io.">
              <input
                value={registry.server}
                onChange={(e) =>
                  setRegistry({ ...registry, server: e.target.value })
                }
              />
            </Field>
            <Field label="Username">
              <input
                autoComplete="off"
                value={registry.username}
                onChange={(e) =>
                  setRegistry({ ...registry, username: e.target.value })
                }
              />
            </Field>
            <Field label="Password">
              <input
                type="password"
                autoComplete="new-password"
                value={registry.password}
                onChange={(e) =>
                  setRegistry({ ...registry, password: e.target.value })
                }
              />
            </Field>
          </div>
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Creating…" : "Create Container Group"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// AzureContainers lists and manages Azure Container Instances.
export default function AzureContainers({ user }: { user: User }) {
  const admin = user.role === "admin",
    operator = user.role !== "viewer";
  const [connections, setConnections] = useState<Connection[]>([]),
    [current, setCurrent] = useState(""),
    [groups, setGroups] = useState<Group[] | null>(null),
    [editing, setEditing] = useState<Connection | null>(null),
    [creating, setCreating] = useState(false),
    [detail, setDetail] = useState<Group | null>(null),
    [logs, setLogs] = useState<{
      group: Group;
      container: string;
      text: string;
    } | null>(null),
    [removing, setRemoving] = useState<Group | null>(null),
    [check, setCheck] = useState<{ ok: boolean; message: string } | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const connection = connections.find((c) => c.id === current);
  async function loadConnections(select?: string) {
    try {
      const list = await api<Connection[]>("/aci/connections");
      setConnections(list);
      setCurrent(
        (c) => select || (list.some((x) => x.id === c) ? c : list[0]?.id || ""),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function loadGroups() {
    if (!current) return;
    setGroups(null);
    try {
      setGroups(await api<Group[]>(`/aci/connections/${current}/groups`));
      setError("");
    } catch (e) {
      setGroups([]);
      setError(message(e));
    }
  }
  useEffect(() => {
    void loadConnections();
  }, []);
  useEffect(() => {
    setCheck(null);
    void loadGroups();
  }, [current]);
  const path = (g: Group) =>
    `/aci/connections/${current}/groups/${encodeURIComponent(g.resourceGroup)}/${g.name}`;
  async function act(g: Group, action: "start" | "stop" | "restart") {
    setBusy(true);
    try {
      await api(path(g) + "/" + action, "POST");
      setNotice(
        `Asked Azure to ${action} ${g.name}. Its state updates as Azure applies it.`,
      );
      setError("");
      await loadGroups();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove(g: Group) {
    setBusy(true);
    try {
      await api(path(g), "DELETE");
      setRemoving(null);
      setNotice(`Deleted ${g.name}.`);
      await loadGroups();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function showLogs(g: Group, container: string) {
    setLogs({ group: g, container, text: "Loading…" });
    try {
      const r = await api<{ content: string }>(
        `${path(g)}/containers/${container}/logs?tail=500`,
      );
      setLogs({ group: g, container, text: r.content || "No output yet." });
    } catch (e) {
      setLogs({ group: g, container, text: message(e) });
    }
  }
  return (
    <>
      <SectionTitle
        helpDoc="aci"
        eyebrow="CLOUD CONTAINERS"
        title="Azure Container Instances"
        description="Run containers in Azure without servers to manage, next to the rest of your fleet."
        action={
          admin && (
            <button
              className="primary"
              onClick={() => setEditing(blankConnection())}
            >
              <Plus size={18} />
              Connect Azure
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {connections.length === 0 ? (
        <Empty
          title="No Azure Subscription Connected"
          action={
            admin ? (
              <button
                type="button"
                onClick={() => setEditing(blankConnection())}
              >
                Connect Azure
              </button>
            ) : undefined
          }
        >
          <HelpTip as="span" doc="aci">
            Connect a subscription with a service principal to manage container
            groups and read their logs.
          </HelpTip>
        </Empty>
      ) : (
        <>
          <div className="aci-toolbar">
            <Field label="Subscription">
              <select
                value={current}
                onChange={(e) => setCurrent(e.target.value)}
              >
                {connections.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            </Field>
            <div className="button-row">
              <button type="button" onClick={() => void loadGroups()}>
                <RefreshCw size={16} aria-hidden="true" /> Refresh
              </button>
              {admin && connection && (
                <>
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() =>
                      void api<{ ok: boolean; message: string }>(
                        `/aci/connections/${current}/check`,
                        "POST",
                      )
                        .then(setCheck)
                        .catch((e) => setError(message(e)))
                    }
                  >
                    Check Connection
                  </button>
                  <button
                    type="button"
                    onClick={() =>
                      setEditing({ ...connection, clientSecret: "" })
                    }
                  >
                    Edit Connection
                  </button>
                  <button type="button" onClick={() => setCreating(true)}>
                    <Plus size={16} aria-hidden="true" /> New Container Group
                  </button>
                </>
              )}
            </div>
          </div>
          {check && (
            <p role="status">
              <Status tone={check.ok ? "good" : "bad"}>{check.message}</Status>
            </p>
          )}
          <Panel
            title="Container Groups"
            meta={groups ? `${groups.length} in this subscription` : undefined}
            flush
          >
            {groups === null ? (
              <LoadingPlaceholder label="Loading container groups…" inset />
            ) : groups.length === 0 ? (
              <p className="panel-note">
                No container groups in this subscription yet.
              </p>
            ) : (
              <div
                className="table-scroll"
                tabIndex={0}
                aria-label="Container groups"
              >
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Group</th>
                      <th scope="col">State</th>
                      <th scope="col">Address</th>
                      <th scope="col">Containers</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {groups.map((g) => (
                      <tr key={g.id}>
                        <th scope="row">
                          <button
                            type="button"
                            className="row-link"
                            onClick={() => setDetail(g)}
                          >
                            {g.name}
                          </button>
                          <small className="row-detail">
                            {g.resourceGroup} · {g.location}
                            {g.managed ? " · created here" : ""}
                          </small>
                        </th>
                        <td>
                          <Status tone={tone(g.state)}>
                            {g.state || "Unknown"}
                          </Status>
                        </td>
                        <td className="mono-cell">
                          {g.fqdn || g.ip || "Private"}
                          {g.ports.length > 0 && (
                            <small className="row-detail">
                              {g.ports
                                .map((p) => `${p.port}/${p.protocol}`)
                                .join(", ")}
                            </small>
                          )}
                        </td>
                        <td>
                          {g.containers.map((c) => c.name).join(", ")}
                          <small className="row-detail">
                            {g.containers.reduce((n, c) => n + c.cpu, 0)} cores
                            · {g.containers.reduce((n, c) => n + c.memoryGb, 0)}{" "}
                            GB
                          </small>
                        </td>
                        <td>
                          {operator && (
                            <div className="button-row">
                              {g.state.toLowerCase() === "running" ? (
                                <>
                                  <Button
                                    busyLabel="Restarting…"
                                    type="button"
                                    disabled={busy}
                                    onClick={() => act(g, "restart")}
                                  >
                                    Restart
                                  </Button>
                                  <Button
                                    busyLabel="Stopping…"
                                    type="button"
                                    disabled={busy}
                                    onClick={() => act(g, "stop")}
                                  >
                                    Stop
                                  </Button>
                                </>
                              ) : (
                                <Button
                                  busyLabel="Starting…"
                                  type="button"
                                  disabled={busy}
                                  onClick={() => act(g, "start")}
                                >
                                  Start
                                </Button>
                              )}
                              {admin && (
                                <button
                                  type="button"
                                  onClick={() => setRemoving(g)}
                                >
                                  Delete
                                </button>
                              )}
                            </div>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
        </>
      )}
      {editing && (
        <ConnectionForm
          connection={editing}
          onClose={() => setEditing(null)}
          onSaved={(id) => void loadConnections(id)}
        />
      )}
      {creating && connection && (
        <GroupForm
          connection={connection}
          onClose={() => setCreating(false)}
          onCreated={() => {
            setNotice("Container group created. Azure is starting it.");
            void loadGroups();
          }}
        />
      )}
      {detail && (
        <Modal title={detail.name} onClose={() => setDetail(null)} wide>
          <p className="muted">
            {detail.resourceGroup} · {detail.location} · restart{" "}
            {detail.restartPolicy || "Always"} · provisioning{" "}
            {detail.provisioningState}
          </p>
          <ul className="builder-servers">
            {detail.containers.map((c) => (
              <li key={c.name}>
                <span>
                  <strong>{c.name}</strong> <code>{c.image}</code>
                </span>
                <span>
                  <Status tone={tone(c.state)}>{c.state || "Unknown"}</Status>{" "}
                  <small className="muted">
                    {c.restartCount} restarts
                    {c.exitCode !== undefined ? ` · exit ${c.exitCode}` : ""}
                  </small>
                </span>
                {c.detail && (
                  <small className="builder-detail">{c.detail}</small>
                )}
                <button
                  type="button"
                  onClick={() => void showLogs(detail, c.name)}
                >
                  Logs
                </button>
              </li>
            ))}
          </ul>
          {detail.events && detail.events.length > 0 && (
            <>
              <h3>Events</h3>
              <ul className="builder-servers">
                {detail.events.map((e, i) => (
                  <li key={i}>
                    <span>{e.name}</span>
                    <small className="builder-detail">
                      {e.message}
                      {e.count > 1 ? ` (${e.count} times)` : ""}
                    </small>
                  </li>
                ))}
              </ul>
            </>
          )}
        </Modal>
      )}
      {logs && (
        <Modal
          title={`${logs.group.name} · ${logs.container} · Logs`}
          onClose={() => setLogs(null)}
          wide
        >
          <pre className="log-output">{logs.text}</pre>
        </Modal>
      )}
      {removing && (
        <Modal
          title={`Delete ${removing.name}?`}
          onClose={() => setRemoving(null)}
        >
          <p>
            This deletes the container group and its containers in Azure,
            including any data inside them. It cannot be undone.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setRemoving(null)}>
              Cancel
            </button>
            <Button
              busyLabel="Deleting…"
              className="danger"
              disabled={busy}
              onClick={() => remove(removing)}
            >
              Delete Container Group
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}
