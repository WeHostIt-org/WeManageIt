import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw, Trash2 } from "lucide-react";
import { cachedRead } from "../../lib/pagecache";
import { useScrollMemory } from "../../lib/remember";
import { ListState, ReadStatus } from "../../components/ListState";
import { isEngine, useKnownList, useList } from "../../lib/liststate";
import {
  api,
  message,
  type Container,
  type Environment,
  type User,
} from "../../lib/api";
import {
  AddEnvironment,
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import ActionGroup, { DangerGroup } from "../../components/ActionGroup";
import { TargetScope, confirmAction } from "../../components/ConfirmDialog";
import { CellLine, CellStack } from "../../components/StackedCell";
import { targetTitle } from "../../lib/target";
import { joinShown } from "../../lib/stackedCells";

type Subnet = { subnet: string; gateway?: string; ipRange?: string };
type Network = {
  id: string;
  name: string;
  driver: string;
  scope: string;
  internal: boolean;
  attachable: boolean;
  ipv6: boolean;
  subnets: Subnet[];
  options: Record<string, string>;
  labels: Record<string, string>;
  predefined: boolean;
  containers: { id: string; name: string; ipv4: string; ipv6?: string }[];
  created: string;
};

function pairs(label: string, text: string) {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const at = line.indexOf("=");
    if (at < 1) throw new Error(`Write ${label} as key=value: ${line}`);
    out[line.slice(0, at).trim()] = line.slice(at + 1).trim();
  }
  return out;
}

function CreateNetwork({
  base,
  onClose,
  onCreated,
}: {
  base: string;
  onClose: () => void;
  onCreated: (warning: string) => void;
}) {
  const [form, setForm] = useState({
      name: "",
      driver: "bridge",
      internal: false,
      attachable: false,
      ipv6: false,
      subnet: "",
      gateway: "",
      ipRange: "",
    }),
    [options, setOptions] = useState(""),
    [labels, setLabels] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const created = await api<{ warning: string }>(base, "POST", {
        name: form.name,
        driver: form.driver,
        internal: form.internal,
        attachable: form.attachable,
        ipv6: form.ipv6,
        subnets: form.subnet
          ? [
              {
                subnet: form.subnet,
                gateway: form.gateway,
                ipRange: form.ipRange,
              },
            ]
          : [],
        options: pairs("driver options", options),
        labels: pairs("labels", labels),
      });
      onCreated(created.warning);
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Network" onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Network name">
            <input
              required
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="containers"
            label="Driver"
            hint="macvlan and ipvlan need a parent interface option; overlay needs Swarm."
          >
            <input
              list="network-drivers"
              value={form.driver}
              onChange={(e) => set({ driver: e.target.value })}
            />
          </Field>
          <datalist id="network-drivers">
            {["bridge", "macvlan", "ipvlan", "overlay"].map((d) => (
              <option key={d} value={d} />
            ))}
          </datalist>
        </div>
        <div className="form-grid">
          <Field label="Subnet" hint="Optional CIDR, such as 172.30.0.0/16.">
            <input
              value={form.subnet}
              onChange={(e) => set({ subnet: e.target.value })}
            />
          </Field>
          <Field label="Gateway">
            <input
              value={form.gateway}
              disabled={!form.subnet}
              onChange={(e) => set({ gateway: e.target.value })}
            />
          </Field>
          <Field
            label="IP range"
            hint="Addresses Docker assigns, inside the subnet."
          >
            <input
              value={form.ipRange}
              disabled={!form.subnet}
              onChange={(e) => set({ ipRange: e.target.value })}
            />
          </Field>
        </div>
        <div className="button-row">
          {(
            [
              ["internal", "Internal (no outside access)"],
              ["attachable", "Attachable"],
              ["ipv6", "IPv6"],
            ] as const
          ).map(([key, label]) => (
            <label className="check" key={key}>
              <input
                type="checkbox"
                checked={form[key]}
                onChange={(e) => set({ [key]: e.target.checked })}
              />
              {label}
            </label>
          ))}
        </div>
        <div className="form-grid">
          <Field
            label="Driver options"
            hint="key=value, one per line, such as parent=eth0."
          >
            <textarea
              className="mono"
              rows={3}
              value={options}
              onChange={(e) => setOptions(e.target.value)}
            />
          </Field>
          <Field label="Labels" hint="key=value, one per line.">
            <textarea
              className="mono"
              rows={3}
              value={labels}
              onChange={(e) => setLabels(e.target.value)}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Network
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Networks lists, creates and removes Docker networks and connects
// containers to them.
export default function Networks({
  environments,
  selected,
  onSelect,
  user,
  onConnect,
}: {
  environments: Environment[];
  selected: string;
  onSelect: (id: string) => void;
  user: User;
  // onConnect opens Add Environment, for those who may add one.
  onConnect?: () => void;
}) {
  const admin = user.role === "admin";
  const base = `/environments/${selected}/networks`;
  const [containers, setContainers] = useState<Container[]>([]),
    [creating, setCreating] = useState(false),
    [viewing, setViewing] = useState<Network | null>(null),
    [connecting, setConnecting] = useState<Network | null>(null),
    [connection, setConnection] = useState({
      container: "",
      aliases: "",
      ipv4: "",
    }),
    [removing, setRemoving] = useState<Network | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  // The page cache shows the last list at once and reads it again when the
  // Server's networks change (lib/pagecache.ts).
  const list = useList<Network[]>(selected ? base : null);
  // No engines here may only mean the app has not read them yet.
  const known = useKnownList(environments, "/environments", isEngine);
  const networks = list.data ?? [],
    load = list.reload;
  useScrollMemory("networks:" + selected, networks.length > 0);
  useEffect(
    () =>
      setViewing((v) =>
        v ? (networks.find((n) => n.id === v.id) ?? null) : null,
      ),
    [list.data],
  );
  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true);
    try {
      await fn();
      if (done) setNotice(done);
      setError("");
      await load();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
    }
  }
  const serverName = environments.find((e) => e.id === selected)?.name;
  const removal = {
    kind: "Network",
    names: removing ? [removing.name] : [],
    on: serverName,
  };
  async function prune() {
    if (
      !(await confirmAction({
        title: `Remove Unused Networks${serverName ? " on " + serverName : ""}?`,
        body: "Every network no container uses is deleted. Networks that Docker defines stay.",
        confirmLabel: "Remove Unused Networks",
        danger: true,
      }))
    )
      return;
    void act(async () => {
      const r = await api<{ removed: string[] }>(base + "/prune", "POST");
      setNotice(
        r.removed.length
          ? `Removed ${r.removed.join(", ")}.`
          : "No unused networks.",
      );
    }, "");
  }
  async function openConnect(n: Network) {
    setConnecting(n);
    setConnection({ container: "", aliases: "", ipv4: "" });
    try {
      const list = await cachedRead<Container[]>(
        `/environments/${selected}/containers`,
      );
      setContainers(list);
      setConnection((c) => ({
        ...c,
        container: list[0]?.Names[0]?.replace(/^\//, "") ?? "",
      }));
    } catch (e) {
      setError(message(e));
    }
  }
  if (known.phase !== "loaded")
    return (
      <>
        <SectionTitle
          helpDoc="containers"
          eyebrow="NETWORKING"
          title="Networks"
          description="How your containers reach each other and the outside world."
        />
        <ListState
          read={known}
          loading="Loading environments…"
          empty={
            <Empty
              title="Connect an Environment First"
              action={
                onConnect && <AddEnvironment onClick={onConnect} primary />
              }
            >
              No Docker engine is connected yet.
            </Empty>
          }
        />
      </>
    );
  return (
    <>
      <SectionTitle
        helpDoc="containers"
        eyebrow="NETWORKING"
        title="Networks"
        description="How your containers reach each other and the outside world."
        action={
          admin && (
            <div className="button-row">
              <button className="primary" onClick={() => setCreating(true)}>
                <Plus size={18} />
                Create Network
              </button>
              <DangerGroup>
                <button
                  className="danger"
                  disabled={busy}
                  onClick={() => void prune()}
                >
                  Remove Unused
                </button>
              </DangerGroup>
            </div>
          )
        }
      />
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
        <button
          aria-label="Refresh networks"
          disabled={list.phase === "loading"}
          onClick={() => void load()}
        >
          <RefreshCw size={17} />
        </button>
      </div>
      <ErrorBox error={error} />
      <ReadStatus read={list} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <TableWrap>
        <table aria-label="Networks">
          <thead>
            <tr>
              <th>Network</th>
              <th>Driver</th>
              <th>Containers</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            {networks.map((n) => (
              <tr key={n.id}>
                <td>
                  <strong>{n.name}</strong>
                  <CellLine label="ID" mono>
                    {n.id.slice(0, 12)}
                  </CellLine>
                </td>
                <td>
                  <CellStack
                    primary={n.driver}
                    lines={[
                      {
                        label: "Options",
                        value: joinShown([
                          n.scope,
                          n.predefined && "predefined",
                          n.internal && "internal",
                          n.attachable && "attachable",
                          n.ipv6 && "IPv6",
                        ]),
                      },
                      {
                        label: "Subnet",
                        value: n.subnets.map((s) => s.subnet).join(", "),
                        mono: true,
                      },
                    ]}
                  />
                </td>
                <td>
                  {n.containers.length ? (
                    <Badge tone="good">{n.containers.length} attached</Badge>
                  ) : (
                    <Badge>Unused</Badge>
                  )}
                </td>
                <td>
                  <ActionGroup
                    target={n.name}
                    main={[
                      { label: "Details", onSelect: () => setViewing(n) },
                      ...(admin && !["host", "none"].includes(n.name)
                        ? [{ label: "Connect", onSelect: () => openConnect(n) }]
                        : []),
                    ]}
                    more={
                      admin && !n.predefined
                        ? [
                            {
                              label: "Remove",
                              icon: Trash2,
                              danger: true,
                              onSelect: () => setRemoving(n),
                            },
                          ]
                        : []
                    }
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        <ListState
          read={list}
          status={false}
          loading={
            <LoadingPlaceholder
              label="Loading networks…"
              headers={false}
              inset
            />
          }
          empty={
            <Empty title="No Networks">
              Docker's bridge, host and none networks appear once the engine
              answers.
            </Empty>
          }
        />
      </TableWrap>
      {creating && (
        <CreateNetwork
          base={base}
          onClose={() => setCreating(false)}
          onCreated={(warning) => {
            setNotice(
              warning ? `Network created. ${warning}` : "Network created.",
            );
            void load();
          }}
        />
      )}
      {viewing && (
        <Modal
          title={`Network ${viewing.name}`}
          onClose={() => setViewing(null)}
          wide
        >
          <dl className="network-facts">
            <dt>Driver</dt>
            <dd>
              {viewing.driver} · {viewing.scope}
            </dd>
            <dt>Subnets</dt>
            <dd className="mono">
              {viewing.subnets
                .map(
                  (s) =>
                    s.subnet +
                    (s.gateway ? ` via ${s.gateway}` : "") +
                    (s.ipRange ? ` (range ${s.ipRange})` : ""),
                )
                .join(", ") || "—"}
            </dd>
            <dt>Options</dt>
            <dd className="mono">
              {Object.entries(viewing.options)
                .map(([k, v]) => `${k}=${v}`)
                .join(", ") || "—"}
            </dd>
            <dt>Labels</dt>
            <dd className="mono">
              {Object.entries(viewing.labels)
                .map(([k, v]) => `${k}=${v}`)
                .join(", ") || "—"}
            </dd>
          </dl>
          <table aria-label="Attached containers">
            <thead>
              <tr>
                <th>Container</th>
                <th>Address</th>
                {admin && <th />}
              </tr>
            </thead>
            <tbody>
              {viewing.containers.map((c) => (
                <tr key={c.id}>
                  <td>{c.name}</td>
                  <td className="mono">
                    {[c.ipv4, c.ipv6].filter(Boolean).join(", ")}
                  </td>
                  {admin && (
                    <td>
                      <button
                        disabled={busy}
                        onClick={() =>
                          void act(
                            () =>
                              api(
                                base + "/" + viewing.id + "/disconnect",
                                "POST",
                                {
                                  container: c.name,
                                  force: true,
                                },
                              ),
                            `Disconnected ${c.name} from ${viewing.name}.`,
                          )
                        }
                      >
                        Disconnect
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
          {viewing.containers.length === 0 && (
            <p className="muted">No containers are attached.</p>
          )}
        </Modal>
      )}
      {connecting && (
        <Modal
          title={`Connect to ${connecting.name}`}
          onClose={() => setConnecting(null)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void act(
                () =>
                  api(base + "/" + connecting.id + "/connect", "POST", {
                    container: connection.container,
                    aliases: connection.aliases.split(/[,\s]+/).filter(Boolean),
                    ipv4: connection.ipv4,
                  }),
                `Connected ${connection.container} to ${connecting.name}.`,
              ).then((ok) => ok && setConnecting(null));
            }}
          >
            <Field label="Container">
              <select
                value={connection.container}
                onChange={(e) =>
                  setConnection({ ...connection, container: e.target.value })
                }
              >
                {containers.map((c) => {
                  const name = c.Names[0]?.replace(/^\//, "") ?? c.Id;
                  return (
                    <option key={c.Id} value={name}>
                      {name}
                    </option>
                  );
                })}
              </select>
            </Field>
            <Field
              helpDoc="containers"
              label="Aliases"
              hint="Other names the container answers to on this network."
            >
              <input
                value={connection.aliases}
                onChange={(e) =>
                  setConnection({ ...connection, aliases: e.target.value })
                }
              />
            </Field>
            <Field
              label="IPv4 address"
              hint="Optional; must be inside the network's subnet."
            >
              <input
                value={connection.ipv4}
                onChange={(e) =>
                  setConnection({ ...connection, ipv4: e.target.value })
                }
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setConnecting(null)}>
                Cancel
              </button>
              <button
                className="primary"
                disabled={busy || !connection.container}
              >
                Connect
              </button>
            </div>
          </form>
        </Modal>
      )}
      {removing && (
        <Modal
          title={targetTitle("Remove", removal)}
          onClose={() => setRemoving(null)}
        >
          <TargetScope target={removal} />
          <p>
            {removing.containers.length
              ? `${removing.containers.length} container(s) are attached; disconnect them first.`
              : "No containers use this network."}
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void act(
                  () => api(base + "/" + removing.id, "DELETE"),
                  `Removed ${removing.name}.`,
                ).then(() => setRemoving(null))
              }
            >
              Remove Network
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
