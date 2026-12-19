// Servers offered to tenants (docs/TENANTS.md "Servers for tenants"): the
// Servers tab of the Tenants page. A server is the platform's until it is
// shared with every tenant or dedicated to one.
import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { formatDateTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Status, type Tone } from "../../components/workspace";
import type {
  NodeMode,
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
    [editing, setEditing] = useState<TenantNode | null>(null);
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
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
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
