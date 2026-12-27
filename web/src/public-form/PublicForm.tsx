import { useEffect, useRef, useState } from "react";
import { failure, message } from "../lib/api";
import { LoadingPlaceholder } from "../components/Skeleton";
import { ErrorBox } from "../components/ui";
import AnswerForm, { type Answer, type Asked } from "../support/AnswerForm";

type Form = Asked & {
  name: string;
  description: string;
  contact: "none" | "optional" | "required";
};

/** ask reads or sends the form. It carries no session: the page is the same
 * for everyone who has the link. */
async function ask<T>(key: string, answer?: Answer): Promise<T> {
  const r = await fetch("/public/api/forms/" + encodeURIComponent(key), {
    method: answer ? "POST" : "GET",
    credentials: "omit",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: answer && JSON.stringify(answer),
  });
  const data = await r.json().catch(() => ({}));
  if (!r.ok)
    throw failure(data.error || "The form did not load", data, r.headers);
  return data as T;
}

export default function PublicForm({ formKey }: { formKey: string }) {
  const [form, setForm] = useState<Form | null>(null);
  const [error, setError] = useState("");
  const [thanks, setThanks] = useState<string | null>(null);
  const [round, setRound] = useState(0);
  const said = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    ask<Form>(formKey)
      .then((f) => {
        setForm(f);
        document.title = f.name;
      })
      .catch((e) => setError(message(e)));
  }, [formKey]);
  useEffect(() => {
    if (thanks !== null) said.current?.focus();
  }, [thanks]);
  return (
    <main className="pf-page">
      <div className="pf-sheet">
        {error ? (
          <>
            <h1>This Form Is Not Open</h1>
            <p className="pf-lead">
              It may have closed, or its link may have changed. Ask the person
              who gave you the link.
            </p>
            <ErrorBox error={error} />
          </>
        ) : !form ? (
          <LoadingPlaceholder label="Loading the form" />
        ) : thanks !== null ? (
          <>
            <h1 ref={said} tabIndex={-1}>
              Sent
            </h1>
            <p className="pf-lead">
              {thanks || "Thank you. Your answers were sent."}
            </p>
            <button
              type="button"
              onClick={() => {
                setThanks(null);
                setRound(round + 1);
              }}
            >
              Send Another
            </button>
          </>
        ) : (
          <>
            <h1>{form.name}</h1>
            {form.description && <p className="pf-lead">{form.description}</p>}
            <AnswerForm
              key={round}
              form={form}
              contact={form.contact}
              onSend={async (a) =>
                setThanks((await ask<{ thanks: string }>(formKey, a)).thanks)
              }
            />
          </>
        )}
      </div>
    </main>
  );
}
