// Tenants (Security & access): platform staff turn tenancy on, create
// tenants and run their lifecycle (docs/TENANTS.md).
import { useEffect, useState, type FormEvent } from "react";
import { Building2, Plus, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { formatDateTime } from "../../lib/datetime";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  StateIcon,
  TableWrap,
} from "../../components/ui";
import {
  Ago,
  Facts,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import {
  ActivityPanel,
  AddMemberDialog,
  InvitationLink,
  InvitationsPanel,
  MembersPanel,
} from "./panels";
import { PlatformSectionsPanel } from "./open";
import { DataPanel, ErasePanel, HealthPanel, ImportTenant } from "./data";
import { DomainsPanel } from "./brand";
import { ReachPanel } from "./limits";
import { SupportAccess, SuspendTenant } from "./lifecycle";
import { ResellerPanel } from "./resellers";
import { PluginsPanel } from "./pluginAccess";
import { PlansPanel, QuotaPanel, UsageOverviewPanel } from "./quotas";
import { NodesPanel } from "./nodes";
import { BillingPanel, TenantBillingPanel } from "./billing";
import {
  statusLabels,
  statusTone,
  type NewInvitation,
  type TenancySettings,
  type TenantRecord,
} from "./types";
import "./tenancy.css";

export default function Tenants() {
  const [settings, setSettings] = useState<TenancySettings | null>(null),
    [tenants, setTenants] = useState<TenantRecord[] | null>(null),
    [error, setError] = useState(""),
    [creating, setCreating] = useState(false),
    [importing, setImporting] = useState(false),
    [created, setCreated] = useState<NewInvitation | null>(null),
    [view, setView] = useState("tenants"),
    [open, setOpen] = useState<number | null>(() => {
      const id = Number(
        new URLSearchParams(location.hash.split("?")[1]).get("tenant"),
      );
      return id > 1 ? id : null;
    });
  const load = async () => {
    try {
      const [s, t] = await Promise.all([
        api<TenancySettings>("/tenancy/settings"),
        api<TenantRecord[]>("/tenants"),
      ]);
      setSettings(s);
      setTenants(t);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  };
  useEffect(() => {
    void load();
  }, []);
  async function toggle(enabled: boolean) {
    if (!settings) return;
    try {
      setSettings(
        await api<TenancySettings>("/tenancy/settings", "PUT", {
          enabled,
          version: settings.version,
        }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const current = tenants?.find((t) => t.id === open);
  if (current)
    return (
      <TenantDetail
        key={current.id}
        tenant={current}
        onOpen={(id) => {
          setOpen(id);
          void load();
        }}
        onBack={() => {
          setOpen(null);
          void load();
        }}
        onChanged={(t) =>
          setTenants((all) => all?.map((x) => (x.id === t.id ? t : x)) ?? null)
        }
      />
    );
  return (
    <div className="page tenancy-page">
      <SectionTitle
        eyebrow="Security & access"
        title="Tenants"
        helpDoc="tenancy"
        description="Serve several customers or teams from this installation. Each tenant has its own people, sign-in address, security policy and activity, and never sees another."
        action={
          settings?.enabled ? (
            <div className="tenancy-actions">
              <button type="button" onClick={() => setImporting(true)}>
                <Upload size={18} aria-hidden="true" /> Import a Tenant
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => setCreating(true)}
              >
                <Plus size={18} aria-hidden="true" /> Create Tenant
              </button>
            </div>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      {settings && (
        <section
          className={
            "panel tenancy-switch state-surface " +
            (settings.enabled ? "state-good" : "state-warn")
          }
          aria-labelledby="tenancy-switch"
        >
          <StateIcon state={settings.enabled ? "good" : "warn"} />
          <div>
            <h2 id="tenancy-switch">
              Tenancy Is {settings.enabled ? "On" : "Off"}
            </h2>
            <p>
              {settings.enabled
                ? "You can create tenants. Turning it off stops new tenants; existing tenants and their members stay as they are."
                : "Nothing changes for anyone until you turn it on and create a tenant."}
            </p>
            {!settings.appRoleReady && settings.appRoleProblem && (
              <p className="help-text">
                Database role for later isolation: {settings.appRoleProblem}
              </p>
            )}
          </div>
          <button
            type="button"
            className={settings.enabled ? undefined : "primary"}
            onClick={() => void toggle(!settings.enabled)}
          >
            {settings.enabled ? "Turn Off Tenancy" : "Turn On Tenancy"}
          </button>
        </section>
      )}
      {created && <InvitationLink invitation={created} />}
      <Tabs
        label="Tenants"
        active={view}
        onChange={setView}
        tabs={[
          { id: "tenants", label: "Tenants", badge: tenants?.length },
          { id: "plans", label: "Plans" },
          { id: "usage", label: "Usage" },
          { id: "billing", label: "Billing" },
          { id: "servers", label: "Servers" },
        ]}
      >
        {view === "billing" && <BillingPanel onOpen={setOpen} />}
        {view === "plans" && <PlansPanel />}
        {view === "servers" && <NodesPanel tenants={tenants ?? []} />}
        {view === "usage" && <UsageOverviewPanel onOpen={setOpen} />}
        {view === "tenants" &&
          (tenants === null ? (
            !error && <p aria-busy="true">Loading…</p>
          ) : tenants.length === 0 ? (
            <Empty
              title="No Tenants Yet"
              action={
                settings?.enabled ? (
                  <button
                    type="button"
                    className="primary"
                    onClick={() => setCreating(true)}
                  >
                    Create Tenant
                  </button>
                ) : undefined
              }
            >
              {settings?.enabled
                ? "Create a tenant for each customer or team. Its first owner gets an invitation link."
                : "Turn tenancy on to create the first tenant."}
            </Empty>
          ) : (
            <TableWrap label="Tenants">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Tenant</th>
                    <th scope="col">Status</th>
                    <th scope="col">Members</th>
                    <th scope="col">Open Invitations</th>
                    <th scope="col">Support Access</th>
                    <th scope="col">Created</th>
                  </tr>
                </thead>
                <tbody>
                  {tenants.map((t) => (
                    <tr key={t.id}>
                      <td>
                        <button
                          type="button"
                          className="link-button"
                          onClick={() => setOpen(t.id)}
                        >
                          {t.name}
                        </button>
                        <div className="muted mono">/t/{t.slug}</div>
                        {(t.resells || t.reseller) && (
                          <div className="muted">
                            {t.resells
                              ? "Reseller"
                              : "Customer of " + t.reseller}
                          </div>
                        )}
                      </td>
                      <td>
                        <Status tone={statusTone(t.status)}>
                          {statusLabels[t.status]}
                        </Status>
                      </td>
                      <td>{t.usage.members}</td>
                      <td>{t.usage.pendingInvitations}</td>
                      <td>{t.usage.openSupport ? "Open" : "None"}</td>
                      <td>
                        <Ago at={t.createdAt} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          ))}
      </Tabs>
      {importing && (
        <ImportTenant
          onClose={() => setImporting(false)}
          onDone={() => {
            setImporting(false);
            void load();
          }}
        />
      )}
      {creating && (
        <CreateTenant
          onClose={() => setCreating(false)}
          onDone={(t, invitation) => {
            setCreating(false);
            setCreated(invitation ?? null);
            setTenants((all) => [...(all ?? []), t]);
          }}
        />
      )}
    </div>
  );
}

function CreateTenant({
  onClose,
  onDone,
}: {
  onClose: () => void;
  onDone: (t: TenantRecord, i?: NewInvitation) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [slug, setSlug] = useState(""),
    [touched, setTouched] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const r = await api<{ tenant: TenantRecord; invitation?: NewInvitation }>(
        "/tenants",
        "POST",
        {
          name: f.get("name"),
          slug: f.get("slug"),
          ownerContact: f.get("contact"),
          externalRef: f.get("ref"),
          ownerInvitation: f.get("invite") === "on",
          invitationDays: 7,
        },
      );
      onDone(r.tenant, r.invitation);
    } catch (err) {
      errs.fail(err, {
        slug: ["slug"],
        name: ["name"],
        contact: ["owner contact"],
        ref: ["external reference"],
      });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Tenant" onClose={onClose}>
      <form onSubmit={submit} ref={errs.formRef}>
        <ErrorBox error={errs.error} stay />
        <Field label="Name" {...errs.field("name")}>
          <input
            name="name"
            required
            maxLength={200}
            onChange={(e) => {
              if (!touched)
                setSlug(
                  e.target.value
                    .toLowerCase()
                    .normalize("NFKD")
                    .replace(/[^a-z0-9]+/g, "-")
                    .replace(/^[^a-z]+|-+$/g, "")
                    .slice(0, 40),
                );
            }}
          />
        </Field>
        <Field
          label="Slug"
          hint="3 to 40 lower-case letters, digits and hyphens. It never changes."
          keepHint
          {...errs.field("slug")}
        >
          <input
            name="slug"
            required
            minLength={3}
            maxLength={40}
            pattern="[a-z][a-z0-9\-]*[a-z0-9]"
            value={slug}
            className="mono"
            onChange={(e) => {
              setTouched(true);
              setSlug(e.target.value.toLowerCase());
            }}
          />
        </Field>
        <p className="muted">
          Sign-in address: <span className="mono">/t/{slug || "<slug>"}</span>
        </p>
        <Field label="Owner contact (optional)" {...errs.field("contact")}>
          <input name="contact" maxLength={200} />
        </Field>
        <Field label="External reference (optional)" {...errs.field("ref")}>
          <input name="ref" maxLength={200} />
        </Field>
        <label className="check">
          <input type="checkbox" name="invite" defaultChecked /> Invite the
          First Owner
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Tenant
          </button>
        </div>
      </form>
    </Modal>
  );
}

type Dialog = "suspend" | "archive" | "support" | "edit" | "member" | null;

function TenantDetail({
  tenant,
  onBack,
  onOpen,
  onChanged,
}: {
  tenant: TenantRecord;
  onBack: () => void;
  onOpen: (id: number) => void;
  onChanged: (t: TenantRecord) => void;
}) {
  const [tab, setTab] = useState("overview"),
    [dialog, setDialog] = useState<Dialog>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [members, setMembers] = useState(0);
  const base = "/tenants/" + tenant.id;
  const archived = tenant.status === "archived";
  async function resume() {
    try {
      onChanged(await api<TenantRecord>(base + "/resume", "POST"));
      setNotice("Resumed. Members can make changes again.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="page tenancy-page">
      <ResourceHeader
        crumbs={[{ label: "Tenants", onClick: onBack }, { label: tenant.name }]}
        title={tenant.name}
        kind="Tenant"
        meta={
          <Status tone={statusTone(tenant.status)}>
            {statusLabels[tenant.status]}
          </Status>
        }
        actions={
          <div className="tenancy-actions">
            {!archived && (
              <button type="button" onClick={() => setDialog("support")}>
                Support Access
              </button>
            )}
            {tenant.status === "suspended" ? (
              <button type="button" onClick={() => void resume()}>
                Resume
              </button>
            ) : (
              !archived && (
                <button type="button" onClick={() => setDialog("suspend")}>
                  Suspend
                </button>
              )
            )}
            {!archived && (
              <button
                type="button"
                className="danger"
                onClick={() => setDialog("archive")}
              >
                Archive
              </button>
            )}
          </div>
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {tenant.status === "suspended" && (
        <div className="tenancy-banner state-surface state-warn" role="status">
          <StateIcon state="warn" /> Suspended
          {tenant.statusChangedBy ? " by " + tenant.statusChangedBy : ""}
          {tenant.statusChangedAt
            ? " " + formatDateTime(tenant.statusChangedAt)
            : ""}
          : {tenant.statusReason}. Members can read but not change anything; its
          servers keep running.
        </div>
      )}
      {archived && tenant.erasedAt && (
        <div className="notice" role="status">
          Erased {formatDateTime(tenant.erasedAt)}. Nothing of it is left but
          its name and slug, which is never given to another tenant.
        </div>
      )}
      {archived && !tenant.erasedAt && (
        <div className="notice" role="status">
          Archived. Nobody can enter it. Its data is kept
          {tenant.retainUntil
            ? " until " + formatDateTime(tenant.retainUntil)
            : ""}
          , and its slug is never given to another tenant.
        </div>
      )}
      <Tabs
        label="Tenant"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "overview", label: "Overview" },
          { id: "members", label: "Members", badge: tenant.usage.members },
          {
            id: "invitations",
            label: "Invitations",
            badge: tenant.usage.pendingInvitations,
          },
          { id: "activity", label: "Activity" },
          { id: "sections", label: "Sections" },
          { id: "quota", label: "Limits and Access" },
          { id: "billing", label: "Billing" },
          { id: "domains", label: "Domains" },
          { id: "reseller", label: "Reseller" },
        ]}
      >
        {tab === "overview" && !archived && <HealthPanel base={base} />}
        {tab === "overview" && (
          <section className="panel tenancy-panel">
            <div className="tenancy-panel-head">
              <h2>Details</h2>
              {!archived && (
                <button type="button" onClick={() => setDialog("edit")}>
                  Edit Details
                </button>
              )}
            </div>
            <Facts
              items={[
                ["Name", tenant.name],
                ["Slug", <span className="mono">{tenant.slug}</span>],
                [
                  "Sign-in address",
                  <span className="mono">
                    {location.origin}/t/{tenant.slug}
                  </span>,
                ],
                ["Owner contact", tenant.ownerContact],
                ["External reference", tenant.externalRef],
                [
                  "Reseller",
                  tenant.resells ? "Is one itself" : tenant.reseller || "None",
                ],
                ["Members", String(tenant.usage.members)],
                ["Signed-in sessions", String(tenant.usage.activeSessions)],
                [
                  "Created",
                  formatDateTime(tenant.createdAt) +
                    (tenant.createdBy ? " by " + tenant.createdBy : ""),
                ],
              ]}
            />
          </section>
        )}
        {tab === "overview" && !tenant.erasedAt && (
          <DataPanel base={base} full />
        )}
        {tab === "overview" && (
          <ErasePanel
            tenant={tenant}
            base={base}
            onErased={() =>
              void api<TenantRecord>(base)
                .then(onChanged)
                .catch(() => {})
            }
          />
        )}
        {tab === "members" && (
          <MembersPanel
            key={members}
            base={base}
            actorRole="platform"
            manage={!archived}
            onAdd={() => setDialog("member")}
          />
        )}
        {tab === "invitations" && (
          <InvitationsPanel
            base={base}
            actorRole="platform"
            writable={tenant.status === "active"}
          />
        )}
        {tab === "activity" && <ActivityPanel base={base} />}
        {tab === "sections" && (
          <PlatformSectionsPanel base={base} readOnly={archived} />
        )}
        {tab === "quota" && (
          <>
            <QuotaPanel base={base} readOnly={archived} />
            <ReachPanel base={base} readOnly={archived} />
            <PluginsPanel
              base={base}
              tenant={tenant.name}
              readOnly={archived}
            />
          </>
        )}
        {tab === "billing" && (
          <TenantBillingPanel
            base={base}
            readOnly={archived}
            onChanged={() =>
              void api<TenantRecord>(base)
                .then(onChanged)
                .catch(() => {})
            }
          />
        )}
        {tab === "domains" && <DomainsPanel base={base} readOnly={archived} />}
        {tab === "reseller" && (
          <ResellerPanel
            tenant={tenant}
            readOnly={archived}
            onOpen={onOpen}
            onChanged={() =>
              void api<TenantRecord>(base)
                .then(onChanged)
                .catch(() => {})
            }
          />
        )}
      </Tabs>
      {dialog === "member" && (
        <AddMemberDialog
          base={base}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            setMembers((n) => n + 1);
          }}
        />
      )}
      {dialog === "edit" && (
        <EditTenant
          tenant={tenant}
          onClose={() => setDialog(null)}
          onDone={(t) => {
            setDialog(null);
            onChanged(t);
          }}
        />
      )}
      {dialog === "suspend" && (
        <SuspendTenant<TenantRecord>
          tenant={tenant}
          base={base}
          onClose={() => setDialog(null)}
          onDone={(t) => {
            setDialog(null);
            onChanged(t);
          }}
        />
      )}
      {dialog === "archive" && (
        <ArchiveTenant
          tenant={tenant}
          onClose={() => setDialog(null)}
          onDone={(t) => {
            setDialog(null);
            onChanged(t);
          }}
        />
      )}
      {dialog === "support" && (
        <SupportAccess
          tenant={tenant}
          base={base}
          onClose={() => setDialog(null)}
        />
      )}
    </div>
  );
}

function EditTenant({
  tenant,
  onClose,
  onDone,
}: {
  tenant: TenantRecord;
  onClose: () => void;
  onDone: (t: TenantRecord) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      onDone(
        await api<TenantRecord>("/tenants/" + tenant.id, "PUT", {
          name: f.get("name"),
          ownerContact: f.get("contact"),
          externalRef: f.get("ref"),
          version: tenant.version,
        }),
      );
    } catch (err) {
      errs.fail(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Edit Tenant Details" onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={errs.error} stay />
        <Field label="Name">
          <input
            name="name"
            required
            maxLength={200}
            defaultValue={tenant.name}
          />
        </Field>
        <Field label="Owner contact (optional)">
          <input
            name="contact"
            maxLength={200}
            defaultValue={tenant.ownerContact}
          />
        </Field>
        <Field label="External reference (optional)">
          <input name="ref" maxLength={200} defaultValue={tenant.externalRef} />
        </Field>
        <p className="help-text">
          The slug, <span className="mono">{tenant.slug}</span>, never changes.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Details
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ArchiveTenant({
  tenant,
  onClose,
  onDone,
}: {
  tenant: TenantRecord;
  onClose: () => void;
  onDone: (t: TenantRecord) => void;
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
        await api<TenantRecord>(`/tenants/${tenant.id}/archive`, "POST", {
          confirm: f.get("confirm"),
          retentionDays: Number(f.get("days")),
          reason: f.get("reason"),
        }),
      );
    } catch (err) {
      errs.fail(err, { confirm: ["slug"], days: ["days"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Archive “${tenant.name}”?`} onClose={onClose}>
      <form onSubmit={submit}>
        <div className="tenancy-banner state-surface state-bad">
          <StateIcon state="bad" /> This cannot be undone. Nobody can enter the
          tenant again, its invitations are revoked, support access ends and its
          members leave it. Its Flows stop running and its containers are
          stopped on every server. Nothing is deleted: its Flows, containers,
          volumes and Stacks are kept.
        </div>
        <ErrorBox error={errs.error} stay />
        <Field label="Keep its data for (days)" {...errs.field("days")}>
          <input
            name="days"
            type="number"
            min={30}
            max={3650}
            defaultValue={90}
            required
          />
        </Field>
        <Field label="Reason (optional)">
          <input name="reason" maxLength={500} />
        </Field>
        <Field
          label={`Type ${tenant.slug} to confirm`}
          {...errs.field("confirm")}
        >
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
          <button className="danger" disabled={busy || typed !== tenant.slug}>
            Archive Tenant
          </button>
        </div>
      </form>
    </Modal>
  );
}
