// SNMP devices (Observe › Ingestion › Pull Sources): switches, routers,
// UPSs, printers and hosts that Core or an agent reads on a schedule, with
// a look at what a device answers before it is added (snmp.ts).
import { useEffect, useRef, useState } from "react";
import { Plus, RefreshCw, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { currentEdition } from "../../../lib/edition";
import { confirmAction } from "../../../components/ConfirmDialog";
import { HelpTip } from "../../../components/HelpTip";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import { Ago, Panel, Status } from "../../../components/workspace";
import { rowText } from "./broker";
import { LiveForm, StoredSecret, useLiveForm, useLoad } from "./common";
import {
  failed,
  groups,
  newDevice,
  summary,
  type Answer,
  type Oid,
  type SnmpDevice,
} from "./snmp";

const states = {
  off: ["neutral", "Off"],
  waiting: ["unknown", "Not Read Yet"],
  answering: ["good", "Answering"],
  failing: ["bad", "Failing"],
  late: ["warn", "Agent Silent"],
} as const;

function State({ s }: { s: SnmpDevice["status"] }) {
  const [tone, word] = states[s.state] ?? states.waiting;
  return (
    <>
      <Status tone={tone}>{word}</Status>
      {s.error && (
        <span className="ox-detail">
          {s.error}
          {failed(s.failures)}
        </span>
      )}
      {s.state === "late" && (
        <span className="ox-detail">
          The agent has sent nothing for a while. It may be offline, or need an
          upgrade.
        </span>
      )}
      {s.state === "answering" && !!s.notes?.length && (
        <details className="ox-detail">
          <summary>
            {s.notes.length} {s.notes.length === 1 ? "note" : "notes"}
          </summary>
          <ul className="ox-list">
            {s.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </details>
      )}
    </>
  );
}

export function SnmpDevices({ environments }: { environments: Environment[] }) {
  const list = useLoad(() => api<SnmpDevice[]>("/observe/snmp-devices"), [], {
    keys: ["api:/observe/snmp-devices"],
  });
  const [editing, setEditing] = useState<SnmpDevice | "new" | null>(null);
  const [error, setError] = useState("");
  const remove = async (d: SnmpDevice) => {
    if (
      !(await confirmAction({
        title: `Delete SNMP Device “${d.name}”?`,
        body: "It is no longer read. What is stored stays until it ages out.",
        confirmLabel: "Delete SNMP Device",
        danger: true,
      }))
    )
      return;
    api(`/observe/snmp-devices/${d.id}`, "DELETE")
      .then(() => list.reload())
      .catch((e) => setError(message(e)));
  };
  return (
    <Panel
      title="SNMP Devices"
      detail="Read switches, routers, UPSs and printers on a schedule."
      action={
        <button type="button" onClick={() => setEditing("new")}>
          <Plus size={16} aria-hidden="true" /> New SNMP Device
        </button>
      }
      flush
    >
      <ErrorBox error={error || list.error} />
      {list.data && list.data.length === 0 && (
        <p className="panel-note">
          No SNMP devices.{" "}
          <HelpTip as="span" doc="observe">
            {currentEdition().product}, or an agent on the device's network,
            reads its ports, battery or supplies and keeps them as metrics.
          </HelpTip>
        </p>
      )}
      {list.data && list.data.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="SNMP devices"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Device</th>
                <th scope="col">Read By</th>
                <th scope="col">State</th>
                <th scope="col">Last Read</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((d) => (
                <tr key={d.id}>
                  <th scope="row">
                    {d.name}
                    <span className="ox-detail">{summary(d)}</span>
                  </th>
                  <td>
                    {d.reader === "agent"
                      ? `Agent on ${environments.find((e) => e.id === d.agentServer)?.name ?? "a Server that was removed"}`
                      : currentEdition().product}
                  </td>
                  <td>
                    <State s={d.status} />
                  </td>
                  <td>
                    {d.status.lastRead ? (
                      <Ago at={d.status.lastRead} />
                    ) : (
                      "Never"
                    )}
                    {d.status.state === "answering" && (
                      <span className="ox-detail">
                        {d.status.values.toLocaleString()} values
                      </span>
                    )}
                  </td>
                  <td>
                    <div className="button-row">
                      <button
                        type="button"
                        aria-label={`Edit ${d.name}`}
                        onClick={() => setEditing(d)}
                      >
                        Edit
                      </button>
                      <button
                        type="button"
                        aria-label={`Delete ${d.name}`}
                        onClick={() => void remove(d)}
                      >
                        Delete
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && (
        <DeviceForm
          device={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : list.data?.find((x) => x.id === editing.id)
          }
          environments={environments}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void list.reload();
          }}
        />
      )}
    </Panel>
  );
}

const formOf = (d: SnmpDevice) => ({
  d,
  own: d.oids.length > 0,
  community: undefined as string | undefined,
  authPassword: undefined as string | undefined,
  privacyPassword: undefined as string | undefined,
});

function DeviceForm({
  device,
  latest,
  environments,
  onClose,
  onSaved,
}: {
  device: SnmpDevice | null;
  latest: SnmpDevice | null | undefined;
  environments: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [f, setF] = useState(() => formOf(device ?? newDevice()));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const live = useLiveForm(latest, {
    values: f,
    init: formOf,
    apply: setF,
    version: (x) => x.version,
  });
  const { d } = f;
  const set = (x: Partial<SnmpDevice>) => setF({ ...f, d: { ...d, ...x } });
  const setSignIn = (x: Partial<SnmpDevice["signIn"]>) =>
    set({ signIn: { ...d.signIn, ...x } });
  const v3 = d.signIn.version === "3";
  const oids = f.own ? d.oids : [];
  const body = () => ({
    name: d.name,
    address: d.address,
    reader: d.reader,
    agentServer: d.agentServer,
    signIn: d.signIn,
    community: f.community,
    authPassword: f.authPassword,
    privacyPassword: f.privacyPassword,
    groups: d.groups,
    oids: oids.filter((o) => o.oid || o.metric),
    intervalSeconds: d.intervalSeconds,
    allowPrivate: d.allowPrivate,
    environmentId: d.environmentId,
    enabled: d.enabled,
    version: live.base?.version ?? d.version,
  });
  const save = () => {
    setBusy(true);
    setError("");
    (device
      ? api(`/observe/snmp-devices/${device.id}`, "PUT", body())
      : api("/observe/snmp-devices", "POST", body())
    )
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  const reader = d.reader === "agent" ? d.agentServer : "core";
  const read = d.groups.length > 0 || oids.length > 0;
  return (
    <Modal
      title={device ? `Edit ${device.name}` : "New SNMP Device"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <div className="ox-grid">
          <Field label="Name">
            <input
              value={d.name}
              onChange={(e) => set({ name: e.target.value })}
              maxLength={80}
              required
            />
          </Field>
          <Field
            label="Address"
            hint="Port 161 unless you add one, such as 10.0.0.2:1161."
          >
            <input
              className="ox-mono"
              value={d.address}
              onChange={(e) => set({ address: e.target.value })}
              required
            />
          </Field>
          <Field
            label="Read By"
            hint={
              d.reader === "agent"
                ? "Its agent needs Uptime Checks turned on in Change Agent Options."
                : "Choose one that can reach the device on its network."
            }
          >
            <select
              value={reader}
              onChange={(e) =>
                set(
                  e.target.value === "core"
                    ? { reader: "core", agentServer: "" }
                    : { reader: "agent", agentServer: e.target.value },
                )
              }
            >
              <option value="core">{currentEdition().product}</option>
              {environments.length > 0 && (
                <optgroup label="Agent On">
                  {environments.map((e) => (
                    <option key={e.id} value={e.id}>
                      {e.name}
                    </option>
                  ))}
                </optgroup>
              )}
              {d.reader === "agent" &&
                !environments.some((e) => e.id === d.agentServer) && (
                  <option value={d.agentServer}>
                    A Server that was removed
                  </option>
                )}
            </select>
          </Field>
          <Field label="Every (Seconds)">
            <input
              type="number"
              min={10}
              max={86400}
              value={d.intervalSeconds || ""}
              onChange={(e) => set({ intervalSeconds: Number(e.target.value) })}
              required
            />
          </Field>
        </div>
        {d.reader === "core" && (
          <label className="check">
            <input
              type="checkbox"
              checked={d.allowPrivate}
              onChange={(e) => set({ allowPrivate: e.target.checked })}
            />
            Allow private network addresses (needed for a device on your own
            network)
          </label>
        )}
        <fieldset className="ox-mapping">
          <legend>Sign-In</legend>
          <div className="ox-grid">
            <Field label="Version">
              <select
                value={d.signIn.version}
                onChange={(e) => setSignIn({ version: e.target.value })}
              >
                <option value="3">SNMPv3</option>
                <option value="2c">SNMPv2c</option>
                <option value="1">SNMPv1</option>
              </select>
            </Field>
            {v3 ? (
              <>
                <Field label="User">
                  <input
                    value={d.signIn.username ?? ""}
                    autoComplete="off"
                    onChange={(e) => setSignIn({ username: e.target.value })}
                    required
                  />
                </Field>
                <StoredSecret
                  label="Authentication Password"
                  stored={!!device?.auth.authPassword}
                  value={f.authPassword}
                  onChange={(authPassword) => setF({ ...f, authPassword })}
                />
                <Field label="Authentication Protocol">
                  <select
                    value={d.signIn.authProtocol || "sha"}
                    onChange={(e) =>
                      setSignIn({ authProtocol: e.target.value })
                    }
                  >
                    <option value="sha256">SHA-256</option>
                    <option value="sha">SHA-1</option>
                    <option value="md5">MD5</option>
                  </select>
                </Field>
                <StoredSecret
                  label="Privacy Password"
                  stored={!!device?.auth.privacyPassword}
                  value={f.privacyPassword}
                  onChange={(privacyPassword) =>
                    setF({ ...f, privacyPassword })
                  }
                />
                <Field label="Privacy Protocol">
                  <select
                    value={d.signIn.privProtocol || "aes"}
                    onChange={(e) =>
                      setSignIn({ privProtocol: e.target.value })
                    }
                  >
                    <option value="aes">AES-128</option>
                    <option value="des">DES</option>
                  </select>
                </Field>
              </>
            ) : (
              <StoredSecret
                label="Community"
                hint="Sent unencrypted; use SNMPv3 where the device has it."
                stored={!!device?.auth.community}
                value={f.community}
                onChange={(community) => setF({ ...f, community })}
              />
            )}
          </div>
        </fieldset>
        <fieldset className="ox-checks ox-choice">
          <legend>What to Read</legend>
          {groups.map(([id, label, detail]) => (
            <label key={id}>
              <input
                type="checkbox"
                checked={d.groups.includes(id)}
                onChange={(e) =>
                  set({
                    groups: e.target.checked
                      ? [...d.groups, id]
                      : d.groups.filter((g) => g !== id),
                  })
                }
              />
              <span>
                {label}
                <small>{detail}</small>
              </span>
            </label>
          ))}
          <label>
            <input
              type="checkbox"
              checked={f.own}
              onChange={(e) =>
                setF({
                  ...f,
                  own: e.target.checked,
                  d: {
                    ...d,
                    oids: d.oids.length
                      ? d.oids
                      : [{ oid: "", metric: "", type: "gauge" }],
                  },
                })
              }
            />
            <span>
              Your Own OIDs
              <small>Any number the device has</small>
            </span>
          </label>
        </fieldset>
        {f.own && <Oids oids={d.oids} onChange={(oids) => set({ oids })} />}
        <Look
          body={() => ({ ...body(), id: device?.id ?? "" })}
          ready={!!d.address && read && (!v3 || !!d.signIn.username)}
          signature={JSON.stringify([
            d.address,
            reader,
            d.signIn,
            d.groups,
            oids,
          ])}
          onError={setError}
        />
        {d.reader === "core" && (
          <Field
            label="Label Data With Server"
            hint="Only people who may read this Server see the data."
          >
            <select
              value={d.environmentId}
              onChange={(e) => set({ environmentId: e.target.value })}
            >
              <option value="">None (instance level, administrators)</option>
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={d.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          On
        </label>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy || !read}>
            {device ? "Save SNMP Device" : "Add SNMP Device"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Oids({
  oids,
  onChange,
}: {
  oids: Oid[];
  onChange: (o: Oid[]) => void;
}) {
  const setRow = (i: number, o: Partial<Oid>) =>
    onChange(oids.map((x, j) => (j === i ? { ...x, ...o } : x)));
  return (
    <fieldset className="ox-mapping">
      <legend>Your Own OIDs</legend>
      <HelpTip as="p" doc="observe" keep className="ox-detail">
        One value, such as 1.3.6.1.4.1.9.9.13.1.3.1.3.1, or a table's column,
        whose rows get the label index.
      </HelpTip>
      {oids.map((o, i) => (
        <div className="ox-value" key={i}>
          <Field label="OID">
            <input
              className="ox-mono"
              value={o.oid}
              placeholder="1.3.6.1.4.1.9.9.13.1.3.1.3"
              onChange={(e) => setRow(i, { oid: e.target.value })}
              required
            />
          </Field>
          <Field label="Metric Name">
            <input
              className="ox-mono"
              value={o.metric}
              placeholder="device_temperature_celsius"
              onChange={(e) => setRow(i, { metric: e.target.value })}
              required
            />
          </Field>
          <Field label="Type">
            <select
              value={o.type}
              onChange={(e) => setRow(i, { type: e.target.value })}
            >
              <option value="gauge">Gauge</option>
              <option value="counter">Counter</option>
            </select>
          </Field>
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove ${o.metric || "OID " + (i + 1)}`}
            disabled={oids.length === 1}
            onClick={() => onChange(oids.filter((_, j) => j !== i))}
          >
            <Trash2 size={16} />
          </button>
        </div>
      ))}
      <div className="button-row">
        <button
          type="button"
          onClick={() =>
            onChange([...oids, { oid: "", metric: "", type: "gauge" }])
          }
        >
          <Plus size={16} aria-hidden="true" /> Add an OID
        </button>
      </div>
    </fieldset>
  );
}

// Look reads the device once and shows what it answers.
function Look({
  body,
  ready,
  signature,
  onError,
}: {
  body: () => object;
  ready: boolean;
  signature: string;
  onError: (e: string) => void;
}) {
  const [answer, setAnswer] = useState<Answer | null>(null);
  const [reading, setReading] = useState(false);
  const turn = useRef(0);
  // Another device's or table's answer says nothing about this one.
  useEffect(() => {
    turn.current++;
    setAnswer(null);
    setReading(false);
  }, [signature]);
  const read = () => {
    const mine = ++turn.current;
    setReading(true);
    setAnswer(null);
    onError("");
    api<Answer>("/observe/snmp-devices/read", "POST", body())
      .then((a) => mine === turn.current && setAnswer(a))
      .catch((e) => mine === turn.current && onError(message(e)))
      .finally(() => mine === turn.current && setReading(false));
  };
  const note = reading
    ? "Reading the device"
    : answer
      ? `${answer.values.toLocaleString()} ${answer.values === 1 ? "value" : "values"}` +
        (answer.rows.length < answer.values
          ? `, the first ${answer.rows.length} here`
          : "")
      : "Not read yet";
  return (
    <Panel
      title="What the Device Answers"
      className="ox-hear"
      meta={<span role="status">{note}</span>}
      action={
        <button type="button" onClick={read} disabled={reading || !ready}>
          <RefreshCw size={16} aria-hidden="true" />{" "}
          {reading ? "Reading" : answer ? "Read Again" : "Read Now"}
        </button>
      }
      flush
    >
      {answer?.notes.map((n) => (
        <p className="panel-note" key={n}>
          <Status tone="unknown">{n}</Status>
        </p>
      ))}
      {answer && answer.rows.length > 0 && (
        <div
          className="table-scroll ox-answers"
          tabIndex={0}
          role="region"
          aria-label="Values read"
        >
          {answer.rows.map((r, i) => (
            <code className="ox-becomes" key={i}>
              {rowText(r)}
            </code>
          ))}
        </div>
      )}
      {!answer && (
        <p className="panel-note">
          Press Read Now to ask the device once. Nothing is stored.
        </p>
      )}
    </Panel>
  );
}
