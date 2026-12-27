// A Work form (docs/WORK.md, Forms) as the person who fills it in sees it:
// in a project's Forms tab, in the form editor's preview, and on its public
// page.
import { useState } from "react";
import { message } from "../lib/api";
import { ErrorBox, Field } from "../components/ui";
import {
  defaultValues,
  filledFields,
  RequestFields,
  type FormField,
} from "./RequestForm";

export type Asked = {
  summaryLabel: string;
  asks: FormField[];
};

export type Answer = {
  summary: string;
  fields: Record<string, unknown>;
  name?: string;
  email?: string;
  website?: string;
};

export default function AnswerForm({
  form,
  contact = "none",
  preview = false,
  onSend,
}: {
  form: Asked;
  /** Whether to ask who is answering, on a public form. */
  contact?: "none" | "optional" | "required";
  preview?: boolean;
  onSend?: (answer: Answer) => Promise<unknown>;
}) {
  const type = {
    id: "",
    name: "",
    description: "",
    group: "",
    icon: "",
    fields: form.asks,
  };
  const [summary, setSummary] = useState("");
  const [values, setValues] = useState(() => defaultValues(type));
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [website, setWebsite] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function send(e: React.FormEvent) {
    e.preventDefault();
    if (!onSend || busy) return;
    setBusy(true);
    setError("");
    try {
      await onSend({
        summary,
        fields: filledFields(type, values),
        ...(contact === "none" ? {} : { name, email }),
        ...(website ? { website } : {}),
      });
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const optional = contact === "required" ? "" : " (Optional)";
  const body = (
    <>
      <Field label={form.summaryLabel || "Summary"}>
        <input
          value={summary}
          required
          maxLength={255}
          onChange={(e) => setSummary(e.target.value)}
        />
      </Field>
      <RequestFields
        type={type}
        values={values}
        onValues={setValues}
        answers={{}}
        onAnswers={() => {}}
      />
      {contact !== "none" && (
        <>
          <Field label={"Your Name" + optional}>
            <input
              value={name}
              required={contact === "required"}
              maxLength={100}
              autoComplete="name"
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label={"Your Email" + optional}>
            <input
              type="email"
              value={email}
              required={contact === "required"}
              maxLength={254}
              autoComplete="email"
              onChange={(e) => setEmail(e.target.value)}
            />
          </Field>
          {/* Programs that fill in every field give themselves away here. */}
          <label className="sd-trap" aria-hidden="true">
            Website
            <input
              value={website}
              tabIndex={-1}
              autoComplete="off"
              onChange={(e) => setWebsite(e.target.value)}
            />
          </label>
        </>
      )}
    </>
  );
  // A preview is looked at, not sent.
  if (preview) return <div className="sd-form">{body}</div>;
  return (
    <form className="sd-form" onSubmit={send}>
      {body}
      <ErrorBox error={error} />
      <button className="primary" disabled={busy}>
        {busy ? "Sending…" : "Send"}
      </button>
    </form>
  );
}
