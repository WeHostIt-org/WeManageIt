import { useState, type FormEvent } from "react";
import { Plus, Server, ArrowUpRight, Pencil, Trash2 } from "lucide-react";
import { api, message, type Environment, type Health } from "../../lib/api";
import {
  Modal,
  Field,
  ErrorBox,
  Empty,
  Badge,
  SectionTitle,
} from "../../components/ui";
export function EnvironmentForm({
  existing,
  onClose,
  onSaved,
}: {
  existing?: Environment;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [endpoint, setEndpoint] = useState(
      existing?.endpoint || "unix:///var/run/docker.sock",
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [replaceTLS, setReplaceTLS] = useState(false);
  const remote = endpoint.startsWith("https:");
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api(
        existing
          ? (existing.endpoint.startsWith("agent://")
              ? "/agents/"
              : "/environments/") + existing.id
          : "/environments",
        existing ? "PUT" : "POST",
        {
          name: f.get("name"),
          ...(endpoint.startsWith("agent://") ? {} : { endpoint }),
          tags: String(f.get("tags"))
            .split(",")
            .map((x) => x.trim())
            .filter(Boolean),
          ...(remote && (!existing?.hasTLS || replaceTLS)
            ? {
                tls: {
                  ca: f.get("ca"),
                  certificate: f.get("certificate"),
                  key: f.get("key"),
                },
              }
            : {}),
        },
      );
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={existing ? "Edit environment" : "Connect an environment"}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Environment name">
          <input
            name="name"
            placeholder="Production · Toronto"
            defaultValue={existing?.name}
            required
            maxLength={80}
          />
        </Field>
        <Field
          label="Docker endpoint"
          hint={
            endpoint.startsWith("agent://")
              ? "Managed by an outbound agent. Connection identity cannot be changed."
              : "Use the mounted local socket or an HTTPS Docker API secured with client certificates."
          }
        >
          <input
            disabled={endpoint.startsWith("agent://")}
            value={endpoint}
            onChange={(e) => setEndpoint(e.target.value)}
            required
          />
        </Field>
        <Field label="Tags" hint="Separate tags with commas.">
          <input
            name="tags"
            placeholder="production, toronto"
            defaultValue={existing?.tags.join(", ")}
          />
        </Field>
        {remote && existing?.hasTLS && (
          <label className="check">
            <input
              type="checkbox"
              checked={replaceTLS}
              onChange={(e) => setReplaceTLS(e.target.checked)}
            />
            Replace saved TLS credentials
          </label>
        )}
        {remote && (!existing?.hasTLS || replaceTLS) && (
          <>
            <Field label="CA certificate (PEM)">
              <textarea name="ca" rows={3} required spellCheck={false} />
            </Field>
            <Field label="Client certificate (PEM)">
              <textarea
                name="certificate"
                rows={3}
                required
                spellCheck={false}
              />
            </Field>
            <Field
              label="Client private key (PEM)"
              hint="Encrypted at rest and never returned through the API."
            >
              <textarea name="key" rows={3} required spellCheck={false} />
            </Field>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save environment"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
export default function Environments({
  environments,
  health,
  failures,
  admin,
  onRefresh,
  onSelect,
}: {
  environments: Environment[];
  health: Record<string, Health>;
  failures: Record<string, string>;
  admin: boolean;
  onRefresh: () => void;
  onSelect: (id: string) => void;
}) {
  const [edit, setEdit] = useState<Environment | true | null>(null),
    [remove, setRemove] = useState<Environment | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function forget() {
    if (!remove) return;
    setBusy(true);
    try {
      await api("/environments/" + remove.id, "DELETE");
      setRemove(null);
      onRefresh();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SectionTitle
        eyebrow="YOUR FLEET"
        title="Environments"
        description="A clear view of every engine you manage."
        action={
          admin && (
            <button className="primary" onClick={() => setEdit(true)}>
              <Plus size={18} />
              Connect environment
            </button>
          )
        }
      />
      <div className="card-grid">
        {environments.map((e) => (
          <article className="environment-card" key={e.id}>
            <div className="card-top">
              <span className="tile-icon">
                <Server size={21} />
              </span>
              <Badge
                tone={
                  health[e.id] ? "good" : failures[e.id] ? "bad" : "neutral"
                }
              >
                {health[e.id]
                  ? "Connected"
                  : failures[e.id]
                    ? "Unreachable"
                    : "Checking"}
              </Badge>
            </div>
            <h3>{e.name}</h3>
            <p className="mono endpoint">{e.endpoint}</p>
            <div className="tags">
              {e.tags.map((t) => (
                <span key={t}>{t}</span>
              ))}
            </div>
            {health[e.id] ? (
              <div className="env-facts">
                <span>
                  <b>{health[e.id].running}</b> running
                </span>
                <span>
                  <b>{health[e.id].cpus}</b> CPUs
                </span>
                <span>
                  <b>{Math.round(health[e.id].memory / 1073741824)}</b> GB RAM
                </span>
              </div>
            ) : (
              <p className="connection-error">
                {failures[e.id] || "Contacting Docker engine…"}
              </p>
            )}
            <div className="card-bottom">
              <button className="text-button" onClick={() => onSelect(e.id)}>
                View containers
                <ArrowUpRight size={16} />
              </button>
              {admin && (
                <div className="button-row">
                  <button
                    className="icon-button"
                    title="Edit environment"
                    aria-label={"Edit " + e.name}
                    onClick={() => setEdit(e)}
                  >
                    <Pencil size={16} />
                  </button>
                  <button
                    className="icon-button"
                    title="Forget environment"
                    aria-label={"Forget " + e.name}
                    onClick={() => {
                      setError("");
                      setRemove(e);
                    }}
                  >
                    <Trash2 size={16} />
                  </button>
                </div>
              )}
            </div>
          </article>
        ))}
      </div>
      {environments.length === 0 && (
        <Empty
          title="Your first connection starts here"
          action={
            admin && (
              <button className="primary" onClick={() => setEdit(true)}>
                <Plus size={17} />
                Connect environment
              </button>
            )
          }
        >
          Connect a Docker engine to see its containers, health, and
          configuration.
        </Empty>
      )}
      {edit && (
        <EnvironmentForm
          existing={edit === true ? undefined : edit}
          onClose={() => setEdit(null)}
          onSaved={onRefresh}
        />
      )}
      {remove && (
        <Modal title="Forget this environment?" onClose={() => setRemove(null)}>
          <p>
            This removes <strong>{remove.name}</strong> from WeManageIt. Its
            containers remain on the engine. Saved stacks must be removed first.
            Accepted executions keep their connection snapshot; cancel them in
            Executions first if you do not want them to run.
          </p>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button className="danger" disabled={busy} onClick={forget}>
              Forget environment
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
