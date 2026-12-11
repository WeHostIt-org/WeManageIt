// Billing links (phase TN7, docs/BILLING-INTEGRATION.md): platform staff
// link tenants to an outside billing system, read its signals and
// override them; a tenant's members read their own billing status.
// WeManageIt holds no prices, invoices or payment details.
import { useEffect, useState, type FormEvent } from "react";
import { Copy } from "lucide-react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { formatDateTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Facts, Status } from "../../components/workspace";
import {
  billingStatusLabels,
  billingStatusTone,
  statusLabels,
  statusTone,
  type BillingLink,
  type BillingSettings,
  type BillingSignal,
  type NewBillingSecret,
  type OwnBilling,
  type TenantBilling,
} from "./types";

const when = (at?: string) => (at ? formatDateTime(at) : undefined);

const refusedReasons: Record<string, string> = {
  signature: "the signature was not valid",
  timestamp: "the timestamp was missing, stale or in the future",
  size: "the body was larger than 8 KB",
};

/** BillingPanel is the Billing tab of the Tenants page: the integration's
 * settings, its signing secret and every tenant's link. */
export function BillingPanel({ onOpen }: { onOpen: (tenant: number) => void }) {
  const [settings, setSettings] = useState<BillingSettings | null>(null),
    [links, setLinks] = useState<BillingLink[] | null>(null),
    [error, setError] = useState(""),
    [dialog, setDialog] = useState<"settings" | "secret" | null>(null),
    [secret, setSecret] = useState<NewBillingSecret | null>(null);
  useEffect(() => {
    Promise.all([
      api<BillingSettings>("/tenancy/billing"),
      api<BillingLink[]>("/tenancy/billing/links"),
    ])
      .then(([s, l]) => {
        setSettings(s);
        setLinks(l);
      })
      .catch((e) => setError(message(e)));
  }, []);
  return (
    <>
      <section className="panel tenancy-panel">
        <div className="tenancy-panel-head">
          <h2>Billing Integration</h2>
          {settings && (
            <div className="tenancy-actions">
              <button type="button" onClick={() => setDialog("secret")}>
                {settings.secretSet ? "Rotate Secret" : "Make Secret"}
              </button>
              <button type="button" onClick={() => setDialog("settings")}>
                Edit Settings
              </button>
            </div>
          )}
        </div>
        <p className="help-text">
          A billing system you choose prices usage and collects payment. It
          reads usage from the export and reports whether each tenant is paid up
          with signed signals. WeManageIt holds no prices, invoices or payment
          details.
        </p>
        <ErrorBox error={error} />
        {secret && <SecretShown secret={secret} />}
        {!settings ? (
          !error && <p aria-busy="true">Loading…</p>
        ) : (
          <Facts
            items={[
              ["Billing signals", settings.signals ? "On" : "Off"],
              [
                "Automatic suspension",
                settings.autoSuspend
                  ? `On, after ${settings.graceDays} days overdue`
                  : "Off",
              ],
              [
                "Signing secret",
                settings.secretSet
                  ? "Made " + (when(settings.secretSetAt) ?? "")
                  : "Not made yet",
              ],
              ["Previous secret accepted until", when(settings.previousUntil)],
              [
                "Signal address",
                <span className="mono">
                  {location.origin}
                  {settings.endpoint}
                </span>,
              ],
              [
                "Refused before checking",
                settings.refused === 0
                  ? "None"
                  : `${settings.refused}, last ${when(settings.lastRefusedAt) ?? ""}: ${refusedReasons[settings.lastRefusedReason] ?? settings.lastRefusedReason}`,
              ],
            ]}
          />
        )}
      </section>
      <section className="panel tenancy-panel">
        <h2>Tenant Links</h2>
        {!links ? (
          !error && <p aria-busy="true">Loading…</p>
        ) : links.length === 0 ? (
          <Empty title="No Tenants Yet">
            Create a tenant, then link it from its Billing tab.
          </Empty>
        ) : (
          <TableWrap label="Billing links">
            <table className="billing-table">
              <thead>
                <tr>
                  <th scope="col">Tenant</th>
                  <th scope="col">Customer Reference</th>
                  <th scope="col">Billing</th>
                  <th scope="col">Read-Only From</th>
                  <th scope="col">Last Signal</th>
                </tr>
              </thead>
              <tbody>
                {links.map((l) => (
                  <tr key={l.tenantId}>
                    <td>
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => onOpen(l.tenantId)}
                      >
                        {l.name}
                      </button>
                      <div className="muted mono">{l.slug}</div>
                    </td>
                    <td className="mono">
                      {l.linked ? (
                        l.customerRef
                      ) : (
                        <span className="muted">Not linked</span>
                      )}
                    </td>
                    <td>
                      <BillingState link={l} />
                    </td>
                    <td>{when(l.suspendsAt) ?? "None"}</td>
                    <td>{when(l.lastSignalAt) ?? "None"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </section>
      {dialog === "settings" && settings && (
        <SettingsDialog
          settings={settings}
          onClose={() => setDialog(null)}
          onDone={(s) => {
            setDialog(null);
            setSettings(s);
          }}
        />
      )}
      {dialog === "secret" && settings && (
        <SecretDialog
          rotate={settings.secretSet}
          onClose={() => setDialog(null)}
          onDone={(s) => {
            setDialog(null);
            setSecret(s);
            setSettings(s.settings);
          }}
        />
      )}
    </>
  );
}

/** BillingState is a link's status in words, with any hold or billing
 * suspension. */
function BillingState({ link }: { link: BillingLink }) {
  const held =
    link.holdUntil && new Date(link.holdUntil).getTime() > Date.now();
  return (
    <>
      <Status tone={billingStatusTone(link.status)}>
        {billingStatusLabels[link.status]}
      </Status>
      {link.billingSuspended && link.tenantStatus === "suspended" && (
        <div className="help-text">Suspended for billing</div>
      )}
      {held && (
        <div className="help-text">On hold until {when(link.holdUntil)}</div>
      )}
    </>
  );
}

/** SecretShown shows a new signing secret, this once. */
function SecretShown({ secret }: { secret: NewBillingSecret }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="success tenancy-invite-link" role="status">
      <p>
        New signing secret. It is shown once: copy it into your billing system
        now.
        {secret.previousUntil &&
          " The previous secret keeps working until " +
            formatDateTime(secret.previousUntil) +
            "."}
      </p>
      <div className="tenancy-copy">
        <input
          readOnly
          value={secret.secret}
          aria-label="Signing secret"
          className="mono"
          onFocus={(e) => e.currentTarget.select()}
        />
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard
              ?.writeText(secret.secret)
              .then(() => setCopied(true))
              .catch(() => {})
          }
        >
          <Copy size={16} aria-hidden="true" />{" "}
          {copied ? "Copied" : "Copy Secret"}
        </button>
      </div>
    </div>
  );
}

function SecretDialog({
  rotate,
  onClose,
  onDone,
}: {
  rotate: boolean;
  onClose: () => void;
  onDone: (s: NewBillingSecret) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    try {
      onDone(
        await api<NewBillingSecret>("/tenancy/billing/secret", "POST", {}),
      );
    } catch (err) {
      errs.fail(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={rotate ? "Rotate Signing Secret" : "Make Signing Secret"}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={errs.error} stay />
        <p>
          The billing system signs every signal with this secret. It is shown
          once, then kept sealed.
          {rotate &&
            " The current secret keeps working for 24 hours, so you can update the billing system without losing signals."}
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {rotate ? "Rotate Secret" : "Make Secret"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function SettingsDialog({
  settings,
  onClose,
  onDone,
}: {
  settings: BillingSettings;
  onClose: () => void;
  onDone: (s: BillingSettings) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [signals, setSignals] = useState(settings.signals),
    [auto, setAuto] = useState(settings.autoSuspend),
    [grace, setGrace] = useState(String(settings.graceDays));
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    try {
      onDone(
        await api<BillingSettings>("/tenancy/billing", "PUT", {
          signals,
          autoSuspend: auto,
          graceDays: Number(grace),
          version: settings.version,
        }),
      );
    } catch (err) {
      errs.fail(err, { grace: ["grace period"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Billing Settings" onClose={onClose}>
      <form onSubmit={submit} ref={errs.formRef}>
        <ErrorBox error={errs.error} stay />
        <label className="check">
          <input
            type="checkbox"
            checked={signals}
            disabled={!settings.secretSet}
            onChange={(e) => setSignals(e.target.checked)}
          />{" "}
          Billing Signals
        </label>
        <p className="help-text">
          {settings.secretSet
            ? "Accept signed signals from the billing system saying a tenant is current or overdue."
            : "Make the signing secret first."}
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={auto}
            onChange={(e) => setAuto(e.target.checked)}
          />{" "}
          Automatic Suspension
        </label>
        <p className="help-text">
          A tenant still overdue after the grace period becomes read-only, as if
          suspended by hand. Its servers keep running and nothing is deleted.
        </p>
        <Field
          label="Grace Period (days)"
          hint="1 to 90 days from when WeManageIt hears a tenant is overdue."
          keepHint
          {...errs.field("grace")}
        >
          <input
            type="number"
            min={1}
            max={90}
            step={1}
            inputMode="numeric"
            required
            value={grace}
            onChange={(e) => setGrace(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Settings
          </button>
        </div>
      </form>
    </Modal>
  );
}

const outcomeLabels: Record<BillingSignal["outcome"], string> = {
  applied: "Applied",
  unchanged: "Unchanged",
  ignored: "Ignored",
  refused: "Refused",
};

/** TenantBillingPanel is a tenant's Billing tab, for platform staff. */
export function TenantBillingPanel({
  base,
  readOnly,
  onChanged,
}: {
  base: string;
  readOnly: boolean;
  onChanged?: () => void;
}) {
  const [data, setData] = useState<TenantBilling | null>(null),
    [error, setError] = useState(""),
    [dialog, setDialog] = useState<"link" | "override" | null>(null);
  useEffect(() => {
    api<TenantBilling>(base + "/billing")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [base]);
  const held =
    data?.holdUntil && new Date(data.holdUntil).getTime() > Date.now();
  return (
    <section className="panel tenancy-panel">
      <div className="tenancy-panel-head">
        <h2>Billing Link</h2>
        {data && !readOnly && (
          <div className="tenancy-actions">
            {data.linked && (
              <button type="button" onClick={() => setDialog("override")}>
                Override
              </button>
            )}
            <button type="button" onClick={() => setDialog("link")}>
              Edit Link
            </button>
          </div>
        )}
      </div>
      <ErrorBox error={error} />
      {!data ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : !data.linked ? (
        <Empty title="Not Linked">
          Store the billing system&apos;s customer reference for this tenant to
          give it a link ID. Signals name the tenant by that link.
        </Empty>
      ) : (
        <>
          <Facts
            items={[
              [
                "Billing",
                <Status tone={billingStatusTone(data.status)}>
                  {billingStatusLabels[data.status]}
                </Status>,
              ],
              ["Overdue since", when(data.overdueSince)],
              ["Read-only from", when(data.suspendsAt)],
              [
                "Tenant",
                <Status tone={statusTone(data.tenantStatus)}>
                  {statusLabels[data.tenantStatus]}
                  {data.billingSuspended && data.tenantStatus === "suspended"
                    ? " for billing"
                    : ""}
                </Status>,
              ],
              [
                "On hold until",
                held
                  ? when(data.holdUntil) +
                    (data.holdReason ? ": " + data.holdReason : "")
                  : undefined,
              ],
              ["Link ID", <span className="mono">{data.link}</span>],
              [
                "Customer reference",
                <span className="mono">{data.customerRef}</span>,
              ],
              [
                "Subscription reference",
                data.subscriptionRef ? (
                  <span className="mono">{data.subscriptionRef}</span>
                ) : (
                  "None"
                ),
              ],
              ["Plan", data.planName || "None (set it on the Quota tab)"],
              [
                "Changed",
                data.updatedAt
                  ? formatDateTime(data.updatedAt) +
                    (data.updatedBy ? " by " + data.updatedBy : "")
                  : undefined,
              ],
            ]}
          />
          <h3>Latest Signals</h3>
          {data.signals.length === 0 ? (
            <p className="muted">No signals received for this tenant yet.</p>
          ) : (
            <TableWrap label="Latest billing signals">
              <table className="billing-table">
                <thead>
                  <tr>
                    <th scope="col">Received</th>
                    <th scope="col">Status</th>
                    <th scope="col">Outcome</th>
                    <th scope="col">Signal ID</th>
                  </tr>
                </thead>
                <tbody>
                  {data.signals.map((s) => (
                    <tr key={s.signalId}>
                      <td>{formatDateTime(s.receivedAt)}</td>
                      <td>
                        {s.status === "overdue"
                          ? "Overdue"
                          : s.status === "current"
                            ? "Current"
                            : "None"}
                      </td>
                      <td>
                        {outcomeLabels[s.outcome]}
                        {s.detail && (
                          <div className="help-text">{s.detail}</div>
                        )}
                      </td>
                      <td className="mono">{s.signalId}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </>
      )}
      {dialog === "link" && data && (
        <LinkDialog
          base={base}
          link={data}
          onClose={() => setDialog(null)}
          onDone={(b) => {
            setDialog(null);
            setData(b);
          }}
        />
      )}
      {dialog === "override" && data && (
        <OverrideDialog
          base={base}
          link={data}
          onClose={() => setDialog(null)}
          onDone={(b) => {
            setDialog(null);
            setData(b);
            onChanged?.();
          }}
        />
      )}
    </section>
  );
}

const refHint =
  "The billing system's identifier: up to 100 letters, digits, dots, colons, underscores and hyphens. Never a name or an address.";

function LinkDialog({
  base,
  link,
  onClose,
  onDone,
}: {
  base: string;
  link: TenantBilling;
  onClose: () => void;
  onDone: (b: TenantBilling) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      onDone(
        await api<TenantBilling>(base + "/billing", "PUT", {
          customerRef: String(f.get("customer") ?? "").trim(),
          subscriptionRef: String(f.get("subscription") ?? "").trim(),
          version: link.version,
        }),
      );
    } catch (err) {
      errs.fail(err, {
        customer: ["customer"],
        subscription: ["subscription"],
      });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Edit Billing Link" onClose={onClose}>
      <form onSubmit={submit} ref={errs.formRef}>
        <ErrorBox error={errs.error} stay />
        <Field
          label="Customer Reference"
          hint={refHint}
          keepHint
          {...errs.field("customer")}
        >
          <input
            name="customer"
            required
            maxLength={100}
            pattern="[A-Za-z0-9._:\-]+"
            className="mono"
            defaultValue={link.customerRef}
            autoComplete="off"
          />
        </Field>
        <Field
          label="Subscription Reference (optional)"
          {...errs.field("subscription")}
        >
          <input
            name="subscription"
            maxLength={100}
            pattern="[A-Za-z0-9._:\-]*"
            className="mono"
            defaultValue={link.subscriptionRef}
            autoComplete="off"
          />
        </Field>
        <p className="help-text">
          {link.linked
            ? "Signals must name these references exactly. The link ID stays the same."
            : "Saving gives the tenant a link ID, which never changes. Store it in the billing system next to the customer."}
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Link
          </button>
        </div>
      </form>
    </Modal>
  );
}

function OverrideDialog({
  base,
  link,
  onClose,
  onDone,
}: {
  base: string;
  link: TenantBilling;
  onClose: () => void;
  onDone: (b: TenantBilling) => void;
}) {
  const errs = useFormErrors();
  const held =
    !!link.holdUntil && new Date(link.holdUntil).getTime() > Date.now();
  const [busy, setBusy] = useState(false),
    [action, setAction] = useState<"hold" | "release" | "current">(
      link.status === "overdue" ? "hold" : held ? "release" : "hold",
    );
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      onDone(
        await api<TenantBilling>(base + "/billing/override", "POST", {
          action,
          days: action === "hold" ? Number(f.get("days")) : 0,
          reason: String(f.get("reason") ?? "").trim(),
        }),
      );
    } catch (err) {
      errs.fail(err, { days: ["days"], reason: ["reason"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Override Billing" onClose={onClose}>
      <form onSubmit={submit} ref={errs.formRef}>
        <ErrorBox error={errs.error} stay />
        <fieldset className="billing-actions">
          <legend>Action</legend>
          <label className="check">
            <input
              type="radio"
              name="action"
              checked={action === "hold"}
              onChange={() => setAction("hold")}
            />{" "}
            Hold
          </label>
          <p className="help-text">
            Postpone automatic suspension, and resume the tenant now if billing
            suspended it.
          </p>
          {held && (
            <>
              <label className="check">
                <input
                  type="radio"
                  name="action"
                  checked={action === "release"}
                  onChange={() => setAction("release")}
                />{" "}
                End Hold
              </label>
              <p className="help-text">
                Automatic suspension applies again from the next check.
              </p>
            </>
          )}
          <label className="check">
            <input
              type="radio"
              name="action"
              checked={action === "current"}
              onChange={() => setAction("current")}
            />{" "}
            Mark Current
          </label>
          <p className="help-text">
            End the overdue period, and resume the tenant if billing suspended
            it.
          </p>
        </fieldset>
        {action === "hold" && (
          <Field label="Days" {...errs.field("days")}>
            <input
              name="days"
              type="number"
              min={1}
              max={90}
              step={1}
              inputMode="numeric"
              required
              defaultValue={7}
            />
          </Field>
        )}
        <Field
          label="Reason"
          hint="5 to 500 characters. Recorded in the platform's and the tenant's Activity."
          keepHint
          {...errs.field("reason")}
        >
          <textarea name="reason" required minLength={5} maxLength={500} />
        </Field>
        <p className="help-text">
          A suspension made by hand for another reason is never lifted here.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {action === "hold"
              ? "Hold"
              : action === "release"
                ? "End Hold"
                : "Mark Current"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** OwnBillingPanel is the Billing tab of the tenant view, read-only. */
export function OwnBillingPanel() {
  const [data, setData] = useState<OwnBilling | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<OwnBilling>("/tenant/billing")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, []);
  return (
    <section className="panel tenancy-panel">
      <h2>Billing</h2>
      <ErrorBox error={error} />
      {!data ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : (
        <>
          {data.suspendedForBilling && (
            <div className="notice" role="status">
              This tenant is read-only because payment is overdue. Its servers
              keep running and nothing is deleted. Contact your provider to
              restore it.
            </div>
          )}
          {!data.suspendedForBilling && data.readOnlyFrom && (
            <div className="notice" role="status">
              Payment is overdue. Unless your provider hears from your billing
              system first, this tenant becomes read-only on{" "}
              {formatDateTime(data.readOnlyFrom)}. Its servers keep running.
            </div>
          )}
          <Facts
            items={[
              ["Plan", data.plan || "None"],
              [
                "Billing",
                data.status === "none" ? (
                  "Not handled through WeManageIt"
                ) : (
                  <Status tone={billingStatusTone(data.status)}>
                    {billingStatusLabels[data.status]}
                  </Status>
                ),
              ],
              ["Overdue since", when(data.overdueSince)],
            ]}
          />
          <p className="help-text">
            Invoices and payments are handled by your provider&apos;s billing
            system, not here.
          </p>
        </>
      )}
    </section>
  );
}
