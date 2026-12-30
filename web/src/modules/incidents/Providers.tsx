import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Plus, Send } from "lucide-react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message } from "../../lib/api";
import { KindFields, type Kind } from "../alerts/KindFields";

export type PagingProvider = {
  id: string;
  name: string;
  scope: string;
  channel: "email" | "sms";
  kind: string;
  enabled: boolean;
  configured: string[];
  lastSentAt: string | null;
  lastError: string;
  version: number;
};

const channelWord = { email: "Email", sms: "SMS" };

/** channelOf is what a kind sends. */
export const channelOf = (k: Pick<Kind, "group">) =>
  k.group === "sms" ? "sms" : "email";

/** PagingProviders are the mail server and SMS service pages go out
 * through. */
export function PagingProviders() {
  const [list, setList] = useState<PagingProvider[] | null>(null);
  const [kinds, setKinds] = useState<Kind[]>([]);
  const [editing, setEditing] = useState<PagingProvider | "new" | null>(null);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api<PagingProvider[]>("/incident-providers")
      .then(setList)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    load();
    api<Kind[]>("/incident-providers/kinds")
      .then(setKinds)
      .catch((e) => setError(message(e)));
  }, [load]);
  async function test(p: PagingProvider) {
    setError("");
    setNote("");
    try {
      const r = await api<{ ok: boolean; message: string }>(
        `/incident-providers/${p.id}/test`,
        "POST",
      );
      setNote(
        r.ok
          ? `${p.name} sent a test to your own ${channelWord[p.channel]} contact method.`
          : `${p.name}: ${r.message}`,
      );
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(p: PagingProvider) {
    if (
      !(await confirmAction({
        title: `Delete ${p.name}?`,
        body: `Pages by ${channelWord[p.channel]} stop until another provider sends them.`,
        confirmLabel: "Delete Provider",
        danger: true,
      }))
    )
      return;
    try {
      await api("/incident-providers/" + p.id, "DELETE");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Email and SMS"
      action={
        <button
          type="button"
          disabled={kinds.length === 0}
          onClick={() => setEditing("new")}
        >
          <Plus size={16} aria-hidden="true" /> Add Provider
        </button>
      }
      flush
    >
      <ErrorBox error={error} />
      {note && (
        <p className="inc-pad" role="status">
          {note}
        </p>
      )}
      <ul className="inc-list">
        {list?.length === 0 && (
          <li>
            Pages by email and SMS need a provider. Push and chat go out without
            one.
          </li>
        )}
        {list?.map((p) => (
          <li key={p.id}>
            <strong>{p.name}</strong>
            <span className="kind-tag">{channelWord[p.channel]}</span>
            <small>
              {kinds.find((k) => k.name === p.kind)?.label ?? p.kind}
              {p.lastSentAt && (
                <>
                  {" "}
                  · last sent <Ago at={p.lastSentAt} />
                </>
              )}
            </small>
            {!p.enabled && <Status tone="neutral">Off</Status>}
            {p.lastError && <Status tone="bad">{p.lastError}</Status>}
            <span className="inc-actions">
              <button type="button" onClick={() => test(p)}>
                <Send size={14} aria-hidden="true" /> Test
              </button>
              <button type="button" onClick={() => setEditing(p)}>
                Edit
              </button>
              <button
                type="button"
                className="danger"
                onClick={() => remove(p)}
              >
                Delete
              </button>
            </span>
          </li>
        ))}
      </ul>
      {editing && (
        <ProviderEditor
          provider={editing === "new" ? null : editing}
          kinds={kinds}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            load();
          }}
        />
      )}
    </Panel>
  );
}

function ProviderEditor({
  provider,
  kinds,
  onClose,
  onSaved,
}: {
  provider: PagingProvider | null;
  kinds: Kind[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(provider?.name ?? "");
  const [kind, setKind] = useState(provider?.kind ?? "email");
  const [enabled, setEnabled] = useState(provider?.enabled ?? true);
  const [mail, setMail] = useState({
    host: "",
    port: 587,
    security: "starttls",
    username: "",
    password: "",
    from: "",
  });
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const info = kinds.find((k) => k.name === kind);
  const same = provider?.kind === kind;
  const set = (v: Partial<typeof mail>) => setMail({ ...mail, ...v });
  const kept = same ? "Stored; leave empty to keep it" : undefined;
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!info) return;
    setBusy(true);
    try {
      await api(
        "/incident-providers" + (provider ? "/" + provider.id : ""),
        provider ? "PUT" : "POST",
        {
          name,
          scope: "instance",
          channel: channelOf(info),
          kind,
          enabled,
          version: provider?.version,
          destination: kind === "email" ? mail : { fields },
        },
      );
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={provider ? `Edit ${provider.name}` : "Add a Provider"}
      onClose={onClose}
    >
      <form className="inc-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Service">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            {(["email", "sms"] as const).map((c) => (
              <optgroup key={c} label={channelWord[c]}>
                {kinds
                  .filter((k) => channelOf(k) === c)
                  .map((k) => (
                    <option key={k.name} value={k.name}>
                      {k.label}
                    </option>
                  ))}
              </optgroup>
            ))}
          </select>
        </Field>
        {kind === "email" ? (
          <div className="form-grid">
            <Field label="SMTP host" keepHint hint={kept}>
              <input
                required={!same}
                value={mail.host}
                placeholder="smtp.example.org"
                onChange={(e) => set({ host: e.target.value })}
              />
            </Field>
            <Field label="Port">
              <input
                type="number"
                min={1}
                max={65535}
                value={mail.port}
                onChange={(e) => set({ port: Number(e.target.value) })}
              />
            </Field>
            <Field label="Security">
              <select
                value={mail.security}
                onChange={(e) => set({ security: e.target.value })}
              >
                <option value="starttls">STARTTLS (usually 587)</option>
                <option value="tls">TLS (usually 465)</option>
              </select>
            </Field>
            <Field label="User name" keepHint hint={kept ?? "Optional"}>
              <input
                value={mail.username}
                onChange={(e) => set({ username: e.target.value })}
              />
            </Field>
            <Field label="Password" keepHint hint={kept ?? "Optional"}>
              <input
                type="password"
                autoComplete="off"
                value={mail.password}
                onChange={(e) => set({ password: e.target.value })}
              />
            </Field>
            <Field label="From" keepHint hint={kept}>
              <input
                required={!same}
                value={mail.from}
                placeholder="On-Call <pages@example.org>"
                onChange={(e) => set({ from: e.target.value })}
              />
            </Field>
          </div>
        ) : (
          info && (
            <KindFields
              kind={info}
              values={fields}
              configured={
                same
                  ? (provider?.configured ?? []).map((k) => "fields." + k)
                  : []
              }
              onChange={setFields}
            />
          )
        )}
        <label className="inc-check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />{" "}
          Send pages through it
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {provider ? "Save" : "Add"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
