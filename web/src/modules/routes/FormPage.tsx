import { useEffect, useState } from "react";
import { Send } from "lucide-react";
import { message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import SchemaForm, {
  defaults,
  missing,
  type InputSchema,
  type Values,
} from "../actions/SchemaForm";
import { Markdown } from "../actions/ResultView";

// A Flow's Form node, at /form/<path>: anyone with the link, or signed-in
// users, fill it in and each submission starts the Flow. Built like the
// approval page.

type PublicForm = {
  title: string;
  description: string;
  form: InputSchema;
  buttonLabel: string;
  signIn: boolean;
};

export function FormPage() {
  const path = location.pathname
    .split("/")
    .slice(2)
    .map((p) => encodeURIComponent(decodeURIComponent(p)))
    .join("/");
  const [info, setInfo] = useState<PublicForm | null>(null),
    [values, setValues] = useState<Values>({}),
    [sending, setSending] = useState(false),
    [done, setDone] = useState(""),
    [needsSignIn, setNeedsSignIn] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    void (async () => {
      try {
        const res = await fetch("/hooks/forms/" + path);
        const body = await res.json();
        if (!res.ok)
          throw new Error(body.error ?? "This form is not available");
        setInfo(body);
        setValues(defaults(body.form));
        document.title = body.title;
      } catch (e) {
        setError(message(e));
      }
    })();
  }, []);
  async function submit() {
    setError("");
    setSending(true);
    try {
      const res = await fetch("/form/" + path, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: JSON.stringify(values),
      });
      const text = await res.text();
      let body: Record<string, unknown> = {};
      try {
        body = JSON.parse(text);
      } catch {
        body = {};
      }
      if (res.status === 401) {
        setNeedsSignIn(true);
        throw new Error("Sign in to send this form");
      }
      if (!res.ok)
        throw new Error(String(body.error ?? "The form was not sent"));
      if (
        typeof body.redirect === "string" &&
        body.redirect.startsWith("https://")
      ) {
        location.assign(body.redirect);
        return;
      }
      setDone(
        typeof body.message === "string"
          ? body.message
          : "Thank you; your response was sent.",
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setSending(false);
    }
  }
  return (
    <main className="approval-page">
      <div className="brand">
        <span>
          We<span className="brand-manage">Manage</span>
          <span className="brand-it">It</span>
        </span>
      </div>
      <ErrorBox error={error} />
      {!info ? (
        !error && <p>Loading…</p>
      ) : (
        <section className="panel">
          <h1>{info.title}</h1>
          {done ? (
            <p>{done}</p>
          ) : (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void submit();
              }}
            >
              {info.description && <Markdown source={info.description} />}
              {(info.signIn || needsSignIn) && (
                <p className="muted">
                  Only signed-in users may send this form.{" "}
                  <a href="/">Sign in to WeManageIt</a>, then open this link
                  again.
                </p>
              )}
              <SchemaForm
                schema={info.form}
                value={values}
                onChange={setValues}
              />
              <div className="form-actions">
                <button
                  type="submit"
                  disabled={sending || missing(info.form, values).length > 0}
                >
                  <Send size={16} /> {info.buttonLabel}
                </button>
              </div>
            </form>
          )}
        </section>
      )}
    </main>
  );
}
