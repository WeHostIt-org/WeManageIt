import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { Send } from "lucide-react";
import { message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import SchemaForm, {
  defaults,
  missing,
  type InputSchema,
  type Values,
} from "../actions/SchemaForm";
import { Markdown } from "../actions/ResultView";

// A Flow's Form node, at /form/<path>: anyone with the link, or signed-in
// users, fill it in and each submission starts the Flow. Built like the
// approval page. File fields are sent with the other fields as multipart
// form data, at most 32 MiB in all; other values go as JSON text.

const maxUpload = 32 << 20;

// split takes the form's file fields out of its schema, for inputs of
// their own: the schema form uploads files to Storage, which people
// sending a form cannot.
export function splitFiles(form: InputSchema): {
  rest: InputSchema;
  files: {
    name: string;
    title: string;
    description?: string;
    required: boolean;
  }[];
} {
  const props = form.properties ?? {};
  const files = Object.keys(props)
    .filter((n) => props[n].format === "file")
    .map((n) => ({
      name: n,
      title: props[n].title || n,
      description: props[n].description,
      required: !!form.required?.includes(n),
    }));
  if (!files.length) return { rest: form, files };
  const keep = Object.fromEntries(
    Object.entries(props).filter(([, v]) => v.format !== "file"),
  );
  return {
    rest: {
      ...form,
      properties: keep,
      required: form.required?.filter((n) => n in keep),
      "x-wmi-order": form["x-wmi-order"]?.filter((n) => n in keep),
    },
    files,
  };
}

// multipartBody is a submission with files: each value as text (JSON for
// anything but text), then the files.
export function multipartBody(values: Values, chosen: Record<string, File>) {
  const body = new FormData();
  for (const [k, v] of Object.entries(values))
    if (v !== undefined)
      body.append(k, typeof v === "string" ? v : JSON.stringify(v));
  for (const [k, f] of Object.entries(chosen)) body.append(k, f, f.name);
  return body;
}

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
    [error, setError] = useState(""),
    [chosen, setChosen] = useState<Record<string, File>>({});
  const parts = info ? splitFiles(info.form) : null;
  const total = Object.values(chosen).reduce((n, f) => n + f.size, 0);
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
      const res = await fetch(
        "/form/" + path,
        parts?.files.length
          ? {
              method: "POST",
              headers: { "X-WMI-Request": "1" },
              body: multipartBody(values, chosen),
            }
          : {
              method: "POST",
              headers: {
                "Content-Type": "application/json",
                "X-WMI-Request": "1",
              },
              body: JSON.stringify(values),
            },
      );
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
        !error && <LoadingPlaceholder label="Loading…" />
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
                schema={parts!.rest}
                value={values}
                onChange={setValues}
              />
              {parts!.files.map((f) => (
                <Field
                  helpDoc="routes"
                  key={f.name}
                  label={f.title + (f.required ? " (required)" : "")}
                  hint={f.description}
                >
                  <input
                    type="file"
                    required={f.required}
                    onChange={(e) => {
                      const file = e.target.files?.[0];
                      const next = { ...chosen };
                      if (file) next[f.name] = file;
                      else delete next[f.name];
                      setChosen(next);
                    }}
                  />
                </Field>
              ))}
              {total > maxUpload && (
                <p className="error small" role="alert">
                  The files come to more than 32 MiB; choose smaller ones.
                </p>
              )}
              <div className="form-actions">
                <button
                  type="submit"
                  disabled={
                    sending ||
                    missing(parts!.rest, values).length > 0 ||
                    parts!.files.some((f) => f.required && !chosen[f.name]) ||
                    total > maxUpload
                  }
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
