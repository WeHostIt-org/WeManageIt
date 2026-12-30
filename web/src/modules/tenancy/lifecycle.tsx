// Suspending a tenant and entering it with support access: the platform's
// staff do both from its page, a reseller from its customer's. base is the
// API path of the tenant.
import { useState, type FormEvent } from "react";
import { Building2 } from "lucide-react";
import { api } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { SupportGrant } from "./types";

export function SuspendTenant<T>({
  tenant,
  base,
  onClose,
  onDone,
}: {
  tenant: { name: string; slug: string };
  base: string;
  onClose: () => void;
  onDone: (t: T) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    try {
      onDone(
        await api<T>(base + "/suspend", "POST", {
          reason: new FormData(e.currentTarget).get("reason"),
        }),
      );
    } catch (err) {
      errs.fail(err, { reason: ["reason"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Suspend “${tenant.name}”?`} onClose={onClose}>
      <form onSubmit={submit}>
        <p>
          From their next click, its members can read but not change anything.
          Its servers and running work keep going. You can resume it at any
          time.
        </p>
        <ErrorBox error={errs.error} stay />
        <Field
          label="Reason"
          hint="Its members see this."
          keepHint
          {...errs.field("reason")}
        >
          <input name="reason" required minLength={5} maxLength={500} />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="danger" disabled={busy}>
            Suspend Tenant
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function SupportAccess({
  tenant,
  base,
  onClose,
}: {
  tenant: { name: string; slug: string };
  base: string;
  onClose: () => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [asked, setAsked] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const g = await api<SupportGrant>(base + "/support", "POST", {
        reason: f.get("reason"),
        minutes: Number(f.get("minutes")),
      });
      if (g.waiting) {
        setAsked(true);
        return;
      }
      await api("/tenancy/switch", "POST", { tenant: tenant.slug });
      location.replace("/");
    } catch (err) {
      errs.fail(err, { reason: ["reason"], minutes: ["minutes"] });
      setBusy(false);
    }
  }
  if (asked)
    return (
      <Modal title={`Support Access to “${tenant.name}”`} onClose={onClose}>
        <p role="status">
          {tenant.name} approves support access itself. Its Owners and Admins
          now see your request. Once one of them approves it, enter the tenant
          with the Tenant switcher in the top bar; your time starts then. The
          request lapses after a day.
        </p>
        <div className="form-actions">
          <button type="button" className="primary" onClick={onClose}>
            Done
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal title={`Support Access to “${tenant.name}”`} onClose={onClose}>
      <form onSubmit={submit}>
        <p>
          You enter the tenant read-only, seeing what its Viewers see, for a
          limited time. Its owners and admins see who entered, why and until
          when in their Activity.
        </p>
        <ErrorBox error={errs.error} stay />
        <Field label="Duration">
          <select name="minutes" defaultValue="60">
            <option value="15">15 Minutes</option>
            <option value="60">1 Hour</option>
            <option value="240">4 Hours</option>
            <option value="480">8 Hours</option>
          </select>
        </Field>
        <Field
          label="Reason"
          hint="The tenant sees this."
          keepHint
          {...errs.field("reason")}
        >
          <input name="reason" required minLength={5} maxLength={500} />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            <Building2 size={16} aria-hidden="true" /> Enter Tenant
          </button>
        </div>
      </form>
    </Modal>
  );
}
