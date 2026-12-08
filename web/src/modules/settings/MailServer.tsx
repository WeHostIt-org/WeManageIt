import { useEffect, useState, type FormEvent } from "react";
import { Mail } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, LiveNotice } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { useFormErrors } from "../../lib/formErrors";
import { currentEdition } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";

type Mail = {
  host: string;
  port: number;
  security: string;
  username: string;
  from: string;
  hasPassword: boolean;
  configured: boolean;
  version: number;
};

// MailServer sets the SMTP server Core sends account email through, such
// as password reset links. Resets also need the public address.
export function MailServer() {
  const [mail, setMail] = useState<Mail | null>(null),
    [saved, setSaved] = useState<Mail | null>(null),
    [password, setPassword] = useState(""),
    [to, setTo] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  // Errors from Core show under the field they name.
  const errs = useFormErrors({
      host: ["SMTP host", "host"],
      port: "port",
      security: ["starttls", "security"],
      username: ["SMTP username", "username"],
      password: ["SMTP password", "password"],
      from: ["sender", "sender address"],
    }),
    error = errs.error,
    setError = errs.setForm;
  function show(m: Mail) {
    setMail(m);
    setSaved(m);
  }
  const load = () => api<Mail>("/authentication/mail").then(show);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  const live = useSettingsCard(
    "mail",
    ["api:/authentication/mail"],
    load,
    password !== "" || JSON.stringify(mail) !== JSON.stringify(saved),
  );
  async function act(fn: () => Promise<void>, done: string) {
    setBusy(true);
    try {
      await fn();
      setNotice(done);
      setError("");
    } catch (e) {
      setNotice("");
      errs.fail(e);
    } finally {
      setBusy(false);
    }
  }
  if (!mail) return <ErrorBox error={error} />;
  const set = (change: Partial<Mail>) => setMail({ ...mail, ...change });
  function save(e: FormEvent) {
    e.preventDefault();
    if (!mail) return;
    void act(async () => {
      show(
        await api<Mail>("/authentication/mail", "PUT", {
          ...mail,
          password,
        }),
      );
      setPassword("");
    }, "Mail server saved.");
  }
  return (
    <section className="panel" aria-label="Mail server">
      <h3>
        <Mail size={20} />
        Mail Server
      </h3>
      <HelpTip className="muted">
        Account email, such as password reset links, is sent through this SMTP
        server.
      </HelpTip>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} stay />
      {notice && <p role="status">{notice}</p>}
      <form ref={errs.formRef} onSubmit={save}>
        <div className="form-grid">
          <Field label="SMTP host" {...errs.field("host")}>
            <input
              value={mail.host}
              onChange={(e) => set({ host: e.target.value })}
              placeholder="smtp.example.com"
            />
          </Field>
          <Field label="Port" {...errs.field("port")}>
            <input
              type="number"
              min={1}
              max={65535}
              value={mail.port}
              onChange={(e) => set({ port: Number(e.target.value) })}
            />
          </Field>
          <Field label="Security" {...errs.field("security")}>
            <select
              value={mail.security}
              onChange={(e) => set({ security: e.target.value })}
            >
              <option value="starttls">STARTTLS</option>
              <option value="tls">TLS</option>
              <option value="none">None (local relay)</option>
            </select>
          </Field>
          <Field label="SMTP username" {...errs.field("username")}>
            <input
              value={mail.username}
              onChange={(e) => set({ username: e.target.value })}
              autoComplete="off"
            />
          </Field>
          <Field
            label="SMTP password"
            {...errs.field("password")}
            hint={
              mail.hasPassword
                ? "Stored. Enter a new one to replace it."
                : undefined
            }
          >
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="new-password"
            />
          </Field>
          <Field
            label="Sender"
            {...errs.field("from")}
            hint={`Such as ${currentEdition().product} <noreply@example.com>.`}
          >
            <input
              value={mail.from}
              onChange={(e) => set({ from: e.target.value })}
            />
          </Field>
        </div>
        <button className="primary" disabled={busy}>
          Save Mail Server
        </button>
      </form>
      {mail.configured && (
        <div className="row">
          <input
            aria-label="Send a test message to"
            type="email"
            placeholder="you@example.com"
            value={to}
            onChange={(e) => setTo(e.target.value)}
          />
          <button
            disabled={busy || !to}
            onClick={() =>
              void act(
                () =>
                  api("/authentication/mail/test", "POST", { to }).then(
                    () => {},
                  ),
                "Test message sent.",
              )
            }
          >
            Send Test Message
          </button>
        </div>
      )}
    </section>
  );
}
