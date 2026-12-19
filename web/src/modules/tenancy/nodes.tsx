// Servers offered to tenants (docs/TENANTS.md "Servers for tenants"): the
// Servers tab of the Tenants page. A server is the platform's until it is
// shared with every tenant or dedicated to one.
import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { formatDateTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { bytes, Status, type Tone } from "../../components/workspace";
import type {
  NodeMode,
  NodeShare,
  NodeShares,
  TenantNode,
  TenantNodeSaved,
  TenantRecord,
} from "./types";

const modeLabel: Record<NodeMode, string> = {
  platform: "Platform Only",
  shared: "Shared",
  dedicated: "Dedicated",
};
const modeTone: Record<NodeMode, Tone> = {
  platform: "neutral",
  shared: "good",
  dedicated: "good",
};

/** NodesPanel is the Servers tab of the Tenants page. */
export function NodesPanel({ tenants }: { tenants: TenantRecord[] }) {
  const [nodes, setNodes] = useState<TenantNode[] | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [editing, setEditing] = useState<TenantNode | null>(null),
    [sharing, setSharing] = useState<TenantNode | null>(null);
  const load = () =>
    api<TenantNode[]>("/tenancy/nodes")
      .then(setNodes)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  return (
    <section className="panel tenancy-panel" aria-labelledby="nodes-title">
      <div className="tenancy-panel-head">
        <h2 id="nodes-title">Servers for Tenants</h2>
      </div>
      <p className="help-text">
        A server takes no tenant work until you offer it, and is dedicated to
        one tenant unless you choose Share Between Tenants. Every tenant is kept
        to its own containers, networks and volumes, with limits, its networks
        fenced off from the server&apos;s own addresses, private ranges and
        cloud metadata, and its logs rotated. Tenant work goes only to servers
        whose agent enforces the tenant rules.
      </p>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {nodes === null ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : nodes.length === 0 ? (
        <Empty title="No Servers Yet">
          Servers with an agent appear here once they are enrolled. Add one from
          Servers, then offer it to tenants here.
        </Empty>
      ) : (
        <TableWrap label="Servers for tenants">
          <table>
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">Offered As</th>
                <th scope="col">Agent</th>
                <th scope="col">Changed</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {nodes.map((n) => (
                <tr key={n.id}>
                  <td>{n.name}</td>
                  <td>
                    <Status tone={modeTone[n.mode]}>{modeLabel[n.mode]}</Status>
                    {n.mode === "dedicated" && (
                      <div className="muted">{n.tenantName}</div>
                    )}
                  </td>
                  <td>
                    <Status tone={n.online ? "good" : "warn"}>
                      {n.online ? "Online" : "Offline"}
                    </Status>
                    {!n.ready && (
                      <div className="muted">Needs an upgrade for tenants</div>
                    )}
                  </td>
                  <td>
                    {n.changedAt ? formatDateTime(n.changedAt) : "Never"}
                    {n.changedBy && <div className="muted">{n.changedBy}</div>}
                  </td>
                  <td>
                    <button
                      type="button"
                      onClick={() => {
                        setNotice("");
                        setEditing(n);
                      }}
                      aria-label={`Change how ${n.name} is offered`}
                    >
                      Change Offer
                    </button>
                    {n.mode === "shared" && (
                      <button
                        type="button"
                        onClick={() => {
                          setNotice("");
                          setSharing(n);
                        }}
                        aria-label={`Tenant shares of ${n.name}`}
                      >
                        Tenant Shares
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {sharing && (
        <SharesDialog
          node={sharing}
          tenants={tenants.filter((t) => t.status !== "archived")}
          onClose={() => setSharing(null)}
        />
      )}
      {editing && (
        <OfferDialog
          node={editing}
          tenants={tenants.filter((t) => t.status !== "archived")}
          onClose={() => setEditing(null)}
          onDone={(r) => {
            setEditing(null);
            setNodes(
              (all) =>
                all?.map((x) => (x.id === r.node.id ? r.node : x)) ?? null,
            );
            setNotice(
              r.remaining.length > 0
                ? `Saved. Containers of ${r.remaining.join(", ")} keep running on ${r.node.name}.`
                : `Saved. ${r.node.name} is now ${modeLabel[r.node.mode].toLowerCase()}.`,
            );
          }}
        />
      )}
    </section>
  );
}

function OfferDialog({
  node,
  tenants,
  onClose,
  onDone,
}: {
  node: TenantNode;
  tenants: TenantRecord[];
  onClose: () => void;
  onDone: (r: TenantNodeSaved) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    // Dedicated to one tenant is the default way to offer a server; sharing
    // it between tenants is an explicit choice.
    [mode, setMode] = useState<NodeMode>(
      node.mode === "platform" ? "dedicated" : node.mode,
    ),
    [tenant, setTenant] = useState(String(node.tenantId ?? "")),
    [confirm, setConfirm] = useState<string | null>(null);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    try {
      onDone(
        await api<TenantNodeSaved>(`/tenancy/nodes/${node.id}`, "PUT", {
          mode,
          tenantId: mode === "dedicated" ? Number(tenant) : null,
          share: mode === "shared",
          version: node.version,
          confirm: confirm ?? "",
        }),
      );
    } catch (err) {
      const body = (err as { body?: { confirm?: boolean } }).body;
      if (body?.confirm && confirm === null) setConfirm("");
      errs.fail(err, { tenant: ["tenant"], confirm: ["name"] });
    } finally {
      setBusy(false);
    }
  }
  const offered = mode !== "platform";
  const choices: { id: "platform" | "offered"; label: string; hint: string }[] =
    [
      {
        id: "platform",
        label: "Platform Only",
        hint: "No tenant work runs here.",
      },
      {
        id: "offered",
        label: "Offered to Tenants",
        hint: "Dedicated to one tenant, or shared between tenants if you choose so below.",
      },
    ];
  return (
    <Modal title={`Offer ${node.name} to Tenants`} onClose={onClose}>
      <form onSubmit={submit} ref={errs.formRef}>
        <ErrorBox error={errs.error} stay />
        <fieldset>
          <legend>Offered As</legend>
          {choices.map((c) => (
            <div key={c.id} className="tenancy-choice">
              <label className="check">
                <input
                  type="radio"
                  name="mode"
                  value={c.id}
                  checked={(c.id === "offered") === offered}
                  onChange={() =>
                    setMode(c.id === "platform" ? "platform" : "dedicated")
                  }
                  aria-describedby={`mode-${c.id}-hint`}
                />{" "}
                {c.label}
              </label>
              <p id={`mode-${c.id}-hint`} className="muted">
                {c.hint}
              </p>
            </div>
          ))}
        </fieldset>
        {offered && (
          <div className="tenancy-choice">
            <label className="check">
              <input
                type="checkbox"
                checked={mode === "shared"}
                onChange={(e) =>
                  setMode(e.target.checked ? "shared" : "dedicated")
                }
                aria-describedby="share-hint"
              />{" "}
              Share Between Tenants
            </label>
            <p id="share-hint" className="muted">
              Every tenant may then run work here. They share one kernel, disk
              and image cache: a container escape reaches every tenant on the
              server. Leave it off to dedicate the server to one tenant.
            </p>
          </div>
        )}
        {mode === "dedicated" && (
          <Field label="Tenant" {...errs.field("tenant")}>
            <select
              name="tenant"
              required
              value={tenant}
              onChange={(e) => setTenant(e.target.value)}
            >
              <option value="" disabled>
                Choose a Tenant
              </option>
              {tenants.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <p className="help-text">
          WeManageIt asks the server&apos;s agent what runs there before it
          saves, so the server must be online.
        </p>
        {confirm !== null && (
          <Field
            label={`Type ${node.name} to confirm`}
            hint="Tenant containers run on this server. They keep running, but their tenant loses the server or its sole use of it."
            keepHint
            {...errs.field("confirm")}
          >
            <input
              name="confirm"
              required
              autoComplete="off"
              className="mono"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className={confirm !== null ? "danger" : "primary"}
            disabled={
              busy ||
              (mode === "dedicated" && !tenant) ||
              (confirm !== null && confirm !== node.name)
            }
          >
            Save Offer
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** shareText says one kind of a share, or "No share". */
function shareText(s: NodeShare | undefined) {
  if (!s) return "No share";
  const parts = [
    s.containers !== null && `${s.containers} containers`,
    s.memory !== null && `${bytes(s.memory)} memory`,
    s.milliCpus !== null && `${s.milliCpus / 1000} CPUs`,
    s.disk !== null && `${bytes(s.disk)} disk`,
  ].filter(Boolean);
  return parts.length ? parts.join(", ") : "No share";
}

const mib = 1 << 20;

/** SharesDialog sets each tenant's share of a shared server. */
function SharesDialog({
  node,
  tenants,
  onClose,
}: {
  node: TenantNode;
  tenants: TenantRecord[];
  onClose: () => void;
}) {
  const errs = useFormErrors();
  const [data, setData] = useState<NodeShares | null>(null),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(""),
    [busy, setBusy] = useState(false),
    [tenant, setTenant] = useState(""),
    [form, setForm] = useState({
      containers: "",
      memory: "",
      cpus: "",
      disk: "",
    });
  const base = `/tenancy/nodes/${node.id}/shares`;
  useEffect(() => {
    api<NodeShares>(base)
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [base]);
  const current = data?.shares.find((s) => String(s.tenantId) === tenant);
  function pick(id: string) {
    setTenant(id);
    setSaved("");
    const s = data?.shares.find((x) => String(x.tenantId) === id);
    const n = (v: number | null | undefined, d = 1) =>
      v === null || v === undefined ? "" : String(v / d);
    setForm({
      containers: n(s?.containers),
      memory: n(s?.memory, mib),
      cpus: n(s?.milliCpus, 1000),
      disk: n(s?.disk, mib),
    });
  }
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    const num = (v: string, times = 1) =>
      v.trim() === "" ? null : Math.round(Number(v) * times);
    try {
      const s = await api<NodeShare>(`${base}/${tenant}`, "PUT", {
        containers: num(form.containers),
        memory: num(form.memory, mib),
        milliCpus: num(form.cpus, 1000),
        disk: num(form.disk, mib),
        version: current?.version ?? 0,
      });
      setData((d) =>
        d
          ? {
              ...d,
              shares: [
                ...d.shares.filter((x) => x.tenantId !== s.tenantId),
                s,
              ].sort((a, b) => a.tenantName.localeCompare(b.tenantName)),
            }
          : d,
      );
      setSaved(`Saved ${s.tenantName}'s share.`);
    } catch (err) {
      errs.fail(err, {
        containers: ["containers"],
        memory: ["memory"],
        cpus: ["milliCpus"],
        disk: ["disk"],
      });
    } finally {
      setBusy(false);
    }
  }
  const field = (
    key: keyof typeof form,
    label: string,
    hint: string,
    step: string,
  ) => (
    <Field label={label} hint={hint} keepHint {...errs.field(key)}>
      <input
        name={key}
        type="number"
        min="0"
        step={step}
        inputMode="decimal"
        value={form[key]}
        onChange={(e) => setForm({ ...form, [key]: e.target.value })}
      />
    </Field>
  );
  return (
    <Modal title={`Tenant Shares of ${node.name}`} onClose={onClose}>
      <p className="help-text">
        A share is the most a tenant may take on this server. Its plan&apos;s
        limit per server still applies, and the lower of the two wins. What a
        tenant leaves unused is not lent to the others. Leave a field empty for
        no share of that kind.
      </p>
      <ErrorBox error={error} />
      {data === null ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : (
        <>
          <TableWrap label="Shares">
            <table>
              <thead>
                <tr>
                  <th scope="col">Tenant</th>
                  <th scope="col">Share</th>
                  <th scope="col">Changed</th>
                </tr>
              </thead>
              <tbody>
                {tenants.map((t) => {
                  const s = data.shares.find((x) => x.tenantId === t.id);
                  return (
                    <tr key={t.id}>
                      <td>{t.name}</td>
                      <td>{shareText(s)}</td>
                      <td>
                        {s?.changedAt ? formatDateTime(s.changedAt) : "Never"}
                        {s?.changedBy && (
                          <div className="muted">{s.changedBy}</div>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
          <form onSubmit={submit} ref={errs.formRef}>
            <ErrorBox error={errs.error} stay />
            {saved && (
              <div className="success" role="status">
                {saved}
              </div>
            )}
            <Field label="Tenant">
              <select
                name="tenant"
                required
                value={tenant}
                onChange={(e) => pick(e.target.value)}
              >
                <option value="" disabled>
                  Choose a Tenant
                </option>
                {tenants.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </select>
            </Field>
            {tenant && (
              <div className="tenancy-share-fields">
                {field("containers", "Containers", "At most 10000.", "1")}
                {field("memory", "Memory (MiB)", "Sum of memory limits.", "1")}
                {field(
                  "cpus",
                  "CPUs",
                  "Sum of CPU limits, such as 1.5.",
                  "0.001",
                )}
                {field("disk", "Disk (MiB)", "Containers and volumes.", "1")}
              </div>
            )}
            <div className="form-actions">
              <button type="button" onClick={onClose}>
                Close
              </button>
              <button className="primary" disabled={busy || !tenant}>
                Save Share
              </button>
            </div>
          </form>
        </>
      )}
    </Modal>
  );
}
