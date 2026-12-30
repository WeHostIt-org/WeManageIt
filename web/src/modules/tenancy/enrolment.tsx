// The servers a tenant connects itself (docs/TENANTS.md, "Connect a
// Server"), where the platform allows it: the one-use install command,
// commands not used yet, and removing such a server.
import { useEffect, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { formatDateTime } from "../../lib/datetime";
import { ErrorBox, Field, Modal, StateIcon } from "../../components/ui";
import { CopyValue } from "./brand";
import type { TenantServer } from "./workloads";

type Pending = { id: string; name: string; expiresAt: string };
type Enrolment = { allowed: boolean; pending: Pending[] };
type Command = { id: string; command: string; expiresAt: string };

/** ConnectServers is the button and the unused commands; it shows nothing
 * where the platform does not allow servers of the tenant's own. */
export function ConnectServers({ onChange }: { onChange: () => void }) {
  const [state, setState] = useState<Enrolment | null>(null),
    [error, setError] = useState(""),
    [open, setOpen] = useState(false);
  const load = () =>
    api<Enrolment>("/tenant/servers/enrolment")
      .then((s) => {
        setState(s);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  async function cancel(p: Pending) {
    try {
      await api(
        `/tenant/servers/enrolment/${encodeURIComponent(p.id)}`,
        "DELETE",
      );
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!state?.allowed) return <ErrorBox error={error} />;
  return (
    <>
      <div className="tenancy-row-actions">
        <button type="button" className="primary" onClick={() => setOpen(true)}>
          <Plus size={15} aria-hidden="true" /> Connect a Server
        </button>
      </div>
      <ErrorBox error={error} />
      {state.pending.length > 0 && (
        <ul className="tenancy-list" aria-label="Install commands not used yet">
          {state.pending.map((p) => (
            <li key={p.id} className="tenancy-row-actions">
              <span>
                Waiting for <b>{p.name}</b>, until {formatDateTime(p.expiresAt)}
              </span>
              <button type="button" onClick={() => void cancel(p)}>
                Cancel<span className="sr-only"> {p.name}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {open && (
        <ConnectDialog
          onClose={() => {
            setOpen(false);
            void load();
            onChange();
          }}
        />
      )}
    </>
  );
}

function ConnectDialog({ onClose }: { onClose: () => void }) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [made, setMade] = useState<Command | null>(null);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      setMade(
        await api<Command>("/tenant/servers/enrolment", "POST", {
          name: f.get("name"),
          hours: Number(f.get("hours")),
        }),
      );
    } catch (err) {
      errs.fail(err, { name: ["name"], hours: ["hours"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={made ? "Run This on Your Server" : "Connect a Server"}
      onClose={onClose}
      closeOnBackdrop={!made}
      wide
    >
      {made ? (
        <>
          <p>
            Run this command as root on a Linux server with Docker. It installs
            the agent and connects the server to your tenant only.
          </p>
          <CopyValue label="Install command" value={made.command} />
          <p className="muted">
            It works once, until {formatDateTime(made.expiresAt)}, and is not
            shown again. The server appears in your list within a minute.
          </p>
          <div className="form-actions">
            <button type="button" className="primary" onClick={onClose}>
              Done
            </button>
          </div>
        </>
      ) : (
        <form onSubmit={submit}>
          <ErrorBox error={errs.error} stay />
          <div className="form-grid">
            <Field label="Server Name" {...errs.field("name")}>
              <input name="name" required maxLength={60} autoComplete="off" />
            </Field>
            <Field label="Command Works For" {...errs.field("hours")}>
              <select name="hours" defaultValue="24">
                <option value="1">1 hour</option>
                <option value="24">1 day</option>
                <option value="168">7 days</option>
              </select>
            </Field>
          </div>
          <p className="muted">
            Your provider runs the platform that manages the server: its staff
            can see and change what runs there.
          </p>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary" disabled={busy}>
              Create Install Command
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

/** RemoveServerDialog ends a server the tenant connected itself. */
export function RemoveServerDialog({
  server,
  onClose,
  onDone,
}: {
  server: TenantServer;
  onClose: () => void;
  onDone: () => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [typed, setTyped] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(
        `/tenant/servers/${encodeURIComponent(server.id)}/remove`,
        "POST",
        { confirm: typed },
      );
      onDone();
    } catch (err) {
      errs.fail(err, { confirm: ["name to confirm"] });
      setBusy(false);
    }
  }
  return (
    <Modal title={`Remove Server “${server.name}”?`} onClose={onClose}>
      <form onSubmit={submit}>
        <div className="tenancy-banner state-surface state-bad">
          <StateIcon state="bad" />
          <span>
            The server can no longer be managed here. What runs on it goes on
            running, and the agent stays installed until you remove it there. To
            use the server here again, connect it again.
          </span>
        </div>
        <ErrorBox error={errs.error} stay />
        <Field
          label={`Type ${server.name} to confirm`}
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
          <button className="danger" disabled={busy || typed !== server.name}>
            Remove Server
          </button>
        </div>
      </form>
    </Modal>
  );
}
