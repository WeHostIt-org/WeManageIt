// A tenant's Email page (docs/TENANTS.md, "Email"): who its emails come
// from, their words, its own mail server, and the key that signs its
// webhooks. Owners and Admins only.
import { useEffect, useState, type FormEvent } from "react";
import { KeyRound } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, TableWrap } from "../../components/ui";
import { CopyValue } from "./brand";
import { Dialog } from "./roles";

export type MailWording = { subject: string; opening: string };
export type TenantMail = {
  senderName: string;
  replyTo: string;
  ownServer: boolean;
  server: {
    host: string;
    port: number;
    security: "starttls" | "tls";
    username: string;
    from: string;
    passwordSet: boolean;
  };
  wording: Record<string, MailWording>;
  signingKey: boolean;
  platformMail: boolean;
  domains: string[];
  version: number;
};

const base = "/tenant/email";

/** The emails with words of the tenant's own, and what each knows. */
export const mailKinds = [
  {
    id: "invitation",
    label: "Invitation",
    standard: "You are invited to {tenant}",
    words: ["tenant", "inviter"],
  },
  {
    id: "page",
    label: "Alert",
    standard: "{title}",
    words: ["tenant", "title"],
  },
];

/** mailInput is what a save sends: everything as it is, with the change. */
export const mailInput = (m: TenantMail, change: Partial<TenantMail> = {}) => {
  const n = { ...m, ...change };
  const { host, port, security, username, from } = n.server;
  return {
    senderName: n.senderName,
    replyTo: n.replyTo,
    ownServer: n.ownServer,
    server: { host, port, security, username, from },
    wording: n.wording,
    version: m.version,
  };
};

export default function EmailPanel({
  readOnly,
  tenant,
}: {
  readOnly: boolean;
  tenant: string;
}) {
  const [m, setM] = useState<TenantMail | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(""),
    [own, setOwn] = useState(false),
    [editing, setEditing] = useState(""),
    [key, setKey] = useState("");
  useEffect(() => {
    api<TenantMail>(base)
      .then((v) => {
        setM(v);
        setOwn(v.ownServer);
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function act(name: string, work: () => Promise<string>) {
    setBusy(name);
    setError("");
    setNotice("");
    try {
      setNotice(await work());
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  if (!m)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p role="status">Loading Email</p>
    );
  const save = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const text = (name: string) => String(f.get(name) ?? "").trim();
    void act("save", async () => {
      const body = mailInput(m, {
        senderName: text("senderName"),
        replyTo: text("replyTo"),
        ownServer: own,
      });
      if (own)
        body.server = {
          host: text("host"),
          port: Number(text("port")),
          security: text("security") as "starttls" | "tls",
          username: text("username"),
          from: text("from"),
        };
      setM(
        await api<TenantMail>(base, "PUT", {
          ...body,
          server: {
            ...body.server,
            ...(own && { password: String(f.get("password") ?? "") }),
          },
        }),
      );
      return "Saved.";
    });
  };
  const test = (kind: string) =>
    act("test-" + kind, async () => {
      const { to } = await api<{ to: string }>(base + "/test", "POST", {
        kind,
      });
      return `Sent to ${to}.`;
    });
  async function newKey() {
    if (
      m!.signingKey &&
      !(await confirmAction({
        title: "Replace the Signing Key?",
        body: "Webhooks are signed with the new key at once. Whatever checks the signature refuses them until it has the new key.",
        confirmLabel: "Replace Signing Key",
        danger: true,
      }))
    )
      return;
    await act("key", async () => {
      const made = await api<{ key: string }>(base + "/signing-key", "POST");
      setKey(made.key);
      setM({ ...m!, signingKey: true });
      return "";
    });
  }
  const edited = mailKinds.find((k) => k.id === editing);
  const mailless = !m.platformMail && !m.ownServer;
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <section className="panel tenancy-panel" aria-labelledby="sender-title">
        <h2 id="sender-title">Sender</h2>
        {mailless && (
          <p className="muted">
            The platform has no mail server set up, so nothing is emailed until
            it has, or until you use your own.
          </p>
        )}
        <form onSubmit={save} key={m.version}>
          <fieldset
            disabled={readOnly || busy === "save"}
            className="tenancy-form-grid"
          >
            <Field label="Sender Name">
              <input
                name="senderName"
                maxLength={60}
                defaultValue={m.senderName}
                placeholder={tenant}
              />
            </Field>
            <Field
              label="Replies Go To (optional)"
              hint={
                m.domains.length
                  ? `An address at ${m.domains.join(", ")}.`
                  : "Verify an email domain on the Sign-In page first."
              }
              keepHint
            >
              <input
                name="replyTo"
                type="email"
                maxLength={254}
                defaultValue={m.replyTo}
                disabled={!m.domains.length && !m.replyTo}
              />
            </Field>
            <Field
              label="Sent Through"
              hint={
                own
                  ? "If your server fails, alerts still go out through the platform's."
                  : "The sender's address is the platform's."
              }
              keepHint
            >
              <select
                value={own ? "own" : "platform"}
                onChange={(e) => setOwn(e.target.value === "own")}
              >
                <option value="platform">The Platform’s Mail Server</option>
                <option value="own">Our Own Mail Server</option>
              </select>
            </Field>
            {own && (
              <>
                <Field label="From Address">
                  <input
                    name="from"
                    type="email"
                    maxLength={254}
                    required
                    defaultValue={m.server.from}
                  />
                </Field>
                <Field label="Server">
                  <input
                    name="host"
                    maxLength={253}
                    required
                    spellCheck={false}
                    placeholder="smtp.example.com"
                    defaultValue={m.server.host}
                  />
                </Field>
                <Field label="Security">
                  <select name="security" defaultValue={m.server.security}>
                    <option value="starttls">STARTTLS</option>
                    <option value="tls">TLS</option>
                  </select>
                </Field>
                <Field label="Port">
                  <input
                    name="port"
                    type="number"
                    min={1}
                    max={65535}
                    required
                    defaultValue={m.server.port}
                  />
                </Field>
                <Field label="User Name (optional)">
                  <input
                    name="username"
                    maxLength={254}
                    autoComplete="off"
                    spellCheck={false}
                    defaultValue={m.server.username}
                  />
                </Field>
                <Field
                  label="Password (optional)"
                  hint={
                    m.server.passwordSet
                      ? "One is stored. Leave this empty to keep it; it is dropped when the server or user name changes."
                      : undefined
                  }
                  keepHint
                >
                  <input
                    name="password"
                    type="password"
                    maxLength={1024}
                    autoComplete="new-password"
                  />
                </Field>
              </>
            )}
          </fieldset>
          {!readOnly && (
            <div className="form-actions">
              <Button
                type="submit"
                className="primary"
                busy={busy === "save"}
                busyLabel="Saving…"
              >
                Save
              </Button>
            </div>
          )}
        </form>
      </section>
      <section className="panel tenancy-panel" aria-labelledby="wording-title">
        <h2 id="wording-title">Wording</h2>
        <p className="muted">
          Each email keeps its message, its link and the line saying who sent
          it.
        </p>
        <TableWrap label="Wording">
          <table>
            <thead>
              <tr>
                <th scope="col">Email</th>
                <th scope="col">Subject</th>
                <th scope="col">Opening</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {mailKinds.map((k) => {
                const w = m.wording[k.id];
                return (
                  <tr key={k.id}>
                    <th scope="row">{k.label}</th>
                    <td>{w?.subject || k.standard}</td>
                    <td>{w?.opening ? "Your own" : "Standard"}</td>
                    <td>
                      {!readOnly && (
                        <div className="tenancy-actions">
                          <button
                            type="button"
                            aria-label={`Edit ${k.label}`}
                            onClick={() => setEditing(k.id)}
                          >
                            Edit
                          </button>
                          <Button
                            type="button"
                            aria-label={`Send me a test ${k.label}`}
                            busy={busy === "test-" + k.id}
                            busyLabel="Sending…"
                            disabled={mailless}
                            onClick={() => void test(k.id)}
                          >
                            Send Me a Test
                          </Button>
                        </div>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </section>
      <section className="panel tenancy-panel" aria-labelledby="hooks-title">
        <div className="tenancy-panel-head">
          <h2 id="hooks-title">Webhooks</h2>
          {!readOnly && (
            <Button
              type="button"
              busy={busy === "key"}
              busyLabel="Creating…"
              onClick={() => void newKey()}
            >
              <KeyRound size={16} aria-hidden="true" />{" "}
              {m.signingKey ? "Replace Signing Key" : "Create Signing Key"}
            </Button>
          )}
        </div>
        <p className="muted">
          Every webhook names this tenant.{" "}
          {m.signingKey
            ? "Each is signed with its own key, in the header X-WMI-Tenant-Signature."
            : "Create a key to sign them, so the receiver can tell yours from anyone else's."}
        </p>
        {key && (
          <div className="success" role="status">
            <p>This key is shown once. Store it where the receiver reads it.</p>
            <CopyValue label="Signing key" value={key} />
          </div>
        )}
      </section>
      {edited && (
        <WordingDialog
          kind={edited}
          value={m.wording[edited.id]}
          onClose={() => setEditing("")}
          onSave={async (w) => {
            const wording = { ...m.wording };
            delete wording[edited.id];
            if (w.subject || w.opening) wording[edited.id] = w;
            setM(await api<TenantMail>(base, "PUT", mailInput(m, { wording })));
            setEditing("");
            setError("");
            setNotice("Saved.");
          }}
        />
      )}
    </>
  );
}

function WordingDialog({
  kind,
  value,
  onClose,
  onSave,
}: {
  kind: (typeof mailKinds)[number];
  value?: MailWording;
  onClose: () => void;
  onSave: (w: MailWording) => Promise<void>;
}) {
  return (
    <Dialog
      title={`${kind.label} Email`}
      submit="Save"
      onClose={onClose}
      onSubmit={(f) =>
        onSave({
          subject: String(f.get("subject") ?? "").trim(),
          opening: String(f.get("opening") ?? "").trim(),
        })
      }
    >
      <p className="muted">
        You can use {kind.words.map((w) => `{${w}}`).join(" and ")}. Empty means
        the standard words.
      </p>
      <Field label="Subject">
        <input
          name="subject"
          maxLength={150}
          defaultValue={value?.subject}
          placeholder={kind.standard}
        />
      </Field>
      <Field label="Opening">
        <textarea
          name="opening"
          rows={4}
          maxLength={1000}
          defaultValue={value?.opening}
        />
      </Field>
    </Dialog>
  );
}
