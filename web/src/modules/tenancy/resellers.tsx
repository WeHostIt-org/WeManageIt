// Resellers (docs/TENANTS.md, "Resellers"): the platform's Reseller tab on a
// tenant, and the Customers page of a reseller itself.
import { useEffect, useState, type ReactNode } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import {
  bytes,
  Facts,
  ResourceHeader,
  Status,
} from "../../components/workspace";
import { SupportAccess, SuspendTenant } from "./lifecycle";
import { InvitationLink, MembersPanel } from "./panels";
import { MetersTable } from "./quotas";
import { Choices, Dialog } from "./roles";
import { PanelTitle } from "./title";
import {
  statusLabels,
  statusTone,
  type Customer,
  type CustomerAccess,
  type CustomerDetail,
  type Customers,
  type NewInvitation,
  type Plan,
  type Reseller,
  type TenantRecord,
} from "./types";

function CustomerTable({
  customers,
  onOpen,
}: {
  customers: Customer[];
  onOpen: (id: number) => void;
}) {
  return (
    <TableWrap label="Customers">
      <table>
        <thead>
          <tr>
            <th scope="col">Customer</th>
            <th scope="col">Plan</th>
            <th scope="col">Status</th>
            <th scope="col">Members</th>
            <th scope="col">Servers</th>
            <th scope="col">Storage</th>
            <th scope="col">Actions</th>
          </tr>
        </thead>
        <tbody>
          {customers.map((c) => (
            <tr key={c.id}>
              <th scope="row">
                {c.name}
                <div className="muted mono">/t/{c.slug}</div>
              </th>
              <td>{c.planName || "None"}</td>
              <td>
                <Status tone={statusTone(c.status)}>
                  {statusLabels[c.status]}
                </Status>
              </td>
              <td>{c.members}</td>
              <td>{c.servers}</td>
              <td>{bytes(c.storage)}</td>
              <td>
                <button
                  type="button"
                  aria-label={"Open " + c.name}
                  onClick={() => onOpen(c.id)}
                >
                  Open
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

const inUse = (all: Customer[]) =>
  all.filter((c) => c.status !== "archived").length;

/** ResellerPanel is the platform's Reseller tab on a tenant. */
export function ResellerPanel({
  tenant,
  readOnly,
  onOpen,
  onChanged,
}: {
  tenant: TenantRecord;
  readOnly: boolean;
  onOpen: (id: number) => void;
  onChanged: () => void;
}) {
  const base = "/tenants/" + tenant.id;
  const [data, setData] = useState<Reseller | null>(null),
    [plans, setPlans] = useState<Plan[]>([]),
    [resellers, setResellers] = useState<TenantRecord[]>([]),
    [on, setOn] = useState(false),
    [all, setAll] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  function show(r: Reseller) {
    setData(r);
    setOn(r.enabled);
    setAll(r.allPlans);
  }
  useEffect(() => {
    Promise.all([
      api<Reseller>(base + "/reseller"),
      api<Plan[]>("/tenancy/plans").catch(() => []),
      api<TenantRecord[]>("/tenants"),
    ])
      .then(([r, p, t]) => {
        show(r);
        setPlans(p);
        setResellers(t.filter((x) => x.resells && x.id !== tenant.id));
      })
      .catch((e) => setError(message(e)));
  }, [base, tenant.id]);
  async function save(path: string, body: unknown, said: string) {
    setBusy(true);
    setNotice("");
    try {
      show(await api<Reseller>(base + path, "PUT", body));
      setError("");
      setNotice(said);
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  const shown = plans.filter((p) => !p.archived || data.plans.includes(p.id));
  return (
    <>
      <section className="panel tenancy-panel" aria-labelledby="reseller-title">
        <h2 id="reseller-title">Reseller</h2>
        <ErrorBox error={error} />
        {notice && (
          <div className="success" role="status">
            {notice}
          </div>
        )}
        {data.parent ? (
          <p>
            {tenant.name} is a customer of <strong>{data.parent.name}</strong>,
            so it can&apos;t be a reseller itself. What it uses counts toward{" "}
            {data.parent.name}&apos;s limits, and it may reach no more than{" "}
            {data.parent.name} may.
          </p>
        ) : (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const f = new FormData(e.currentTarget);
              void save(
                "/reseller",
                {
                  enabled: on,
                  most: Number(f.get("most") ?? data.most),
                  allPlans: all,
                  plans: all ? [] : f.getAll("plan").map(Number),
                  version: data.version,
                },
                "Reseller settings saved.",
              );
            }}
          >
            <fieldset
              disabled={readOnly || busy}
              aria-labelledby="reseller-title"
            >
              <p className="muted">
                A reseller creates and runs its own customers. Its customers
                can&apos;t be resellers.
              </p>
              <label className="check">
                <input
                  type="checkbox"
                  checked={on}
                  onChange={(e) => setOn(e.target.checked)}
                />{" "}
                {tenant.name} Is a Reseller
              </label>
              {on && (
                <>
                  <Field label="Most Customers">
                    <input
                      name="most"
                      type="number"
                      min={1}
                      max={1000}
                      required
                      defaultValue={data.most}
                    />
                  </Field>
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={all}
                      onChange={(e) => setAll(e.target.checked)}
                    />{" "}
                    It May Give Every Plan, or None
                  </label>
                  {!all && (
                    <Choices
                      legend="Plans It May Give"
                      name="plan"
                      items={shown.map((p) => ({
                        id: String(p.id),
                        label: p.name,
                      }))}
                      chosen={data.plans.map(String)}
                      empty="There are no plans yet. Create one under Tenants, Plans."
                    />
                  )}
                  <p className="muted">
                    Its customers&apos; use counts toward {tenant.name}&apos;s
                    own limits. {tenant.name} sees their status, use, and
                    members, but gets into their data only with support access,
                    like the platform.
                  </p>
                </>
              )}
              <button>Save Reseller</button>
            </fieldset>
          </form>
        )}
      </section>
      {!data.enabled && (data.parent || resellers.length > 0) && (
        <section className="panel tenancy-panel" aria-labelledby="parent-title">
          <h2 id="parent-title">Customer Of</h2>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const id = Number(new FormData(e.currentTarget).get("reseller"));
              void save(
                "/parent",
                { resellerId: id || null },
                id ? "Moved to the reseller." : "No longer a customer of one.",
              );
            }}
          >
            <fieldset
              disabled={readOnly || busy}
              aria-labelledby="parent-title"
            >
              <Field label="Reseller">
                <select
                  key={data.parent?.id ?? 0}
                  name="reseller"
                  defaultValue={data.parent?.id ?? 0}
                >
                  <option value={0}>None</option>
                  {resellers.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name}
                    </option>
                  ))}
                </select>
              </Field>
              <p className="muted">
                Its reseller sees its status, use and members, and may suspend
                it. Moving it ends the former reseller&apos;s support access at
                once.
              </p>
              <button>Save</button>
            </fieldset>
          </form>
        </section>
      )}
      {data.enabled && (
        <section
          className="panel tenancy-panel"
          aria-labelledby="reseller-customers"
        >
          <h2 id="reseller-customers">
            Customers, {inUse(data.customers)} of {data.most}
          </h2>
          {data.customers.length ? (
            <CustomerTable customers={data.customers} onOpen={onOpen} />
          ) : (
            <Empty title="No Customers Yet">
              {tenant.name} creates them on its own Customers page.
            </Empty>
          )}
        </section>
      )}
    </>
  );
}

const lines = (f: FormData, name: string) =>
  String(f.get(name) ?? "")
    .split("\n")
    .map((s) => s.trim())
    .filter(Boolean);

/** CustomerFields are the fields creating and editing a customer share. */
function CustomerFields({
  own,
  customer,
  access,
}: {
  own: Customers;
  customer?: Customer;
  access: CustomerAccess;
}) {
  const kept = customer?.planId;
  const listed = own.plans.some((p) => p.id === kept);
  return (
    <>
      <Field label="Plan">
        <select name="plan" required defaultValue={kept ?? ""}>
          {own.allPlans ? (
            <option value="">None</option>
          ) : (
            <option value="" disabled>
              Choose a Plan
            </option>
          )}
          {!!kept && !listed && (
            <option value={kept}>{customer?.planName}</option>
          )}
          {own.plans.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Owner Contact (optional)">
        <input
          name="contact"
          maxLength={200}
          defaultValue={customer?.ownerContact}
        />
      </Field>
      {own.access.ownServers && (
        <label className="check">
          <input
            type="checkbox"
            name="ownServers"
            defaultChecked={access.ownServers}
          />{" "}
          May Connect Its Own Servers
        </label>
      )}
      {own.access.pullRegistries.length > 0 && (
        <Field label="Images It May Pull, One per Line">
          <textarea
            name="registries"
            rows={3}
            className="mono"
            spellCheck={false}
            defaultValue={access.pullRegistries.join("\n")}
          />
        </Field>
      )}
      <Field label="Outgoing Addresses It May Reach, One per Line">
        <textarea
          name="hosts"
          rows={3}
          className="mono"
          spellCheck={false}
          defaultValue={access.egressHosts.join("\n")}
        />
      </Field>
      <p className="muted">
        A customer never reaches more than you may yourself. No addresses means
        the same ones as yours.
      </p>
    </>
  );
}

const customerBody = (f: FormData) => ({
  name: f.get("name"),
  ownerContact: f.get("contact"),
  planId: Number(f.get("plan")) || null,
  access: {
    ownServers: f.get("ownServers") === "on",
    pullRegistries: lines(f, "registries"),
    egressHosts: lines(f, "hosts"),
  },
});

/** CustomersPanel is a reseller's Customers page. */
export function CustomersPanel({ readOnly }: { readOnly: boolean }) {
  const [own, setOwn] = useState<Customers | null>(null),
    [open, setOpen] = useState<number | null>(null),
    [creating, setCreating] = useState(false),
    [made, setMade] = useState<NewInvitation | null>(null),
    [error, setError] = useState("");
  const load = () =>
    api<Customers>("/tenant/customers")
      .then((c) => {
        setOwn(c);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  if (!own)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  if (open !== null)
    return (
      <CustomerPage
        id={open}
        own={own}
        readOnly={readOnly}
        onBack={() => {
          setOpen(null);
          void load();
        }}
      />
    );
  const used = inUse(own.customers);
  return (
    <section className="panel tenancy-panel" aria-labelledby="customers-title">
      <div className="tenancy-panel-head">
        <PanelTitle id="customers-title">Customers</PanelTitle>
        {!readOnly && (
          <button
            type="button"
            className="primary"
            disabled={used >= own.most}
            onClick={() => setCreating(true)}
          >
            <Plus size={16} aria-hidden="true" /> Create Customer
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {made && <InvitationLink invitation={made} />}
      <p className="muted">
        {used} of {own.most} customers. What they use counts toward your own
        limits. You see their status, use, and members, but get into their data
        only with support access.
      </p>
      {own.customers.length ? (
        <CustomerTable customers={own.customers} onOpen={setOpen} />
      ) : (
        <Empty title="No Customers Yet">
          Each customer gets a tenant of its own, apart from yours and from the
          others.
        </Empty>
      )}
      {creating && (
        <Dialog
          title="Create Customer"
          submit="Create Customer"
          onClose={() => setCreating(false)}
          onSubmit={async (f) => {
            const r = await api<{ invitation: NewInvitation }>(
              "/tenant/customers",
              "POST",
              { ...customerBody(f), slug: f.get("slug") },
            );
            setMade(r.invitation);
            setCreating(false);
            await load();
          }}
        >
          <Field label="Name">
            <input name="name" required maxLength={200} />
          </Field>
          <Field
            label="Slug"
            hint="3 to 40 lower-case letters, digits and hyphens. It is part of the sign-in address and never changes."
            keepHint
          >
            <input
              name="slug"
              required
              minLength={3}
              maxLength={40}
              pattern="[a-z][a-z0-9\-]*[a-z0-9]"
              className="mono"
            />
          </Field>
          <CustomerFields own={own} access={own.access} />
        </Dialog>
      )}
    </section>
  );
}

function CustomerPage({
  id,
  own,
  readOnly,
  onBack,
}: {
  id: number;
  own: Customers;
  readOnly: boolean;
  onBack: () => void;
}) {
  const base = "/tenant/customers/" + id;
  const [data, setData] = useState<CustomerDetail | null>(null),
    [dialog, setDialog] = useState(""),
    [made, setMade] = useState<NewInvitation | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<CustomerDetail>(base)
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [base]);
  async function run<T>(path: string, done: (r: T) => void) {
    try {
      done(await api<T>(base + path, "POST"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  const c = data.customer,
    archived = c.status === "archived",
    close = () => setDialog("");
  const saved = (d: CustomerDetail) => {
    setData(d);
    close();
  };
  const button = (label: string, what: string, className?: string) => (
    <button type="button" className={className} onClick={() => setDialog(what)}>
      {label}
    </button>
  );
  let actions: ReactNode = null;
  if (!readOnly && !archived)
    actions = (
      <div className="tenancy-actions">
        {button("Edit", "edit")}
        {button("Support Access", "support")}
        {c.status === "suspended"
          ? c.held && (
              <button
                type="button"
                onClick={() => void run<CustomerDetail>("/resume", setData)}
              >
                Resume
              </button>
            )
          : button("Suspend", "suspend")}
        {button("Archive", "archive", "danger")}
      </div>
    );
  return (
    <>
      <ResourceHeader
        crumbs={[{ label: "Customers", onClick: onBack }, { label: c.name }]}
        title={c.name}
        kind="Customer"
        meta={
          <Status tone={statusTone(c.status)}>{statusLabels[c.status]}</Status>
        }
        actions={actions}
      />
      <ErrorBox error={error} />
      {made && <InvitationLink invitation={made} />}
      {c.status === "suspended" && (
        <div className="notice" role="status">
          Suspended: {c.statusReason}. Its members can read but not change
          anything.
          {!c.held &&
            " Your provider suspended it, so only your provider can resume it."}
        </div>
      )}
      {archived && (
        <div className="notice" role="status">
          Archived. Nobody can enter it. Its data is kept
          {c.retainUntil ? " until " + formatDateTime(c.retainUntil) : ""}.
        </div>
      )}
      <section className="panel tenancy-panel" aria-labelledby="cust-details">
        <div className="tenancy-panel-head">
          <h2 id="cust-details">Details</h2>
          {!readOnly && c.status === "active" && c.members === 0 && (
            <button
              type="button"
              onClick={async () => {
                if (
                  await confirmAction({
                    title: "Make a New Invitation Link?",
                    body: "The link you sent before stops working.",
                    confirmLabel: "Make Link",
                  })
                )
                  void run<NewInvitation>("/invitation", setMade);
              }}
            >
              New Owner Link
            </button>
          )}
        </div>
        <Facts
          items={[
            [
              "Sign-in address",
              <span className="mono">
                {location.origin}/t/{c.slug}
              </span>,
            ],
            ["Plan", c.planName || "None"],
            ["Owner contact", c.ownerContact],
            ["Members", String(c.members)],
            ["Created", formatDateTime(c.createdAt)],
          ]}
        />
      </section>
      <section className="panel tenancy-panel" aria-labelledby="cust-usage">
        <h2 id="cust-usage">Usage</h2>
        <MetersTable meters={data.usage} />
      </section>
      {c.members > 0 && (
        <MembersPanel base={base} actorRole="viewer" manage={false} />
      )}
      {dialog === "edit" && (
        <Dialog
          title={`Edit “${c.name}”`}
          submit="Save Customer"
          onClose={close}
          onSubmit={async (f) =>
            saved(
              await api<CustomerDetail>(base, "PUT", {
                ...customerBody(f),
                version: c.version,
              }),
            )
          }
        >
          <Field label="Name">
            <input name="name" required maxLength={200} defaultValue={c.name} />
          </Field>
          <CustomerFields own={own} customer={c} access={data.access} />
        </Dialog>
      )}
      {dialog === "suspend" && (
        <SuspendTenant<CustomerDetail>
          tenant={c}
          base={base}
          onClose={close}
          onDone={saved}
        />
      )}
      {dialog === "support" && (
        <SupportAccess tenant={c} base={base} onClose={close} />
      )}
      {dialog === "archive" && (
        <Dialog
          title={`Archive “${c.name}”?`}
          submit="Archive Customer"
          onClose={close}
          onSubmit={async (f) =>
            saved(
              await api<CustomerDetail>(base + "/archive", "POST", {
                confirm: f.get("confirm"),
                reason: f.get("reason"),
              }),
            )
          }
        >
          <p>
            This can&apos;t be undone. Nobody can enter it again, its Flows stop
            running, and its containers are stopped. Its data is kept for 90
            days.
          </p>
          <Field label="Reason (optional)">
            <input name="reason" maxLength={500} />
          </Field>
          <Field label={`Type ${c.slug} to confirm`}>
            <input
              name="confirm"
              required
              autoComplete="off"
              className="mono"
            />
          </Field>
        </Dialog>
      )}
    </>
  );
}
