// What the Business pages share: what the person may do here, the address
// each page keeps, and its forms.
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { pageHash, queryIn, type Overview, type Page } from "./model";

export const maxAge = 30_000;
export const changed = () => invalidateCached("/business");

/** useMe is what the person may do here. */
export const useMe = () =>
  useList<Overview>("/business", { maxAge: 60_000, isEmpty: () => false });

/** NoRight stands in for a page the person may not read. */
export function NoRight({ what, right }: { what: string; right: string }) {
  return (
    <Empty title={"You Cannot See " + what}>
      Ask an administrator for the {right} right.
    </Empty>
  );
}

/** useAddress keeps what a page shows in its address. set replaces it, and
 * go adds a step to go back to. */
export function useAddress(page: Page) {
  const [q, setQ] = useState(() => queryIn(location.hash, page));
  useEffect(() => {
    const read = () => {
      if (location.hash.split("?")[0] === pageHash(page))
        setQ(queryIn(location.hash, page));
    };
    addEventListener("hashchange", read);
    return () => removeEventListener("hashchange", read);
  }, [page]);
  return {
    get: (key: string) => q.get(key) ?? "",
    all: () => Object.fromEntries(q) as Record<string, string>,
    set: (change: Record<string, string>) => {
      history.replaceState(
        null,
        "",
        pageHash(page, { ...Object.fromEntries(q), ...change }),
      );
      setQ(queryIn(location.hash, page));
    },
    go: (query: Record<string, string>) => {
      location.hash = pageHash(page, query);
    },
  };
}

/** saveFile asks for a file and gives it to the browser to keep. */
export async function saveFile(path: string, body?: unknown) {
  const response = await fetch("/api" + path, {
    method: body === undefined ? "GET" : "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!response.ok) {
    const no = await response.json().catch(() => ({}));
    throw new Error(no.error || `The file was not made (${response.status})`);
  }
  const url = URL.createObjectURL(await response.blob()),
    a = document.createElement("a");
  a.href = url;
  a.download =
    /filename="([^"]+)"/.exec(
      response.headers.get("Content-Disposition") ?? "",
    )?.[1] ?? "business.csv";
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** EditDialog edits a copy of something and saves it whole. */
export function EditDialog<T>({
  title,
  start,
  save,
  remove,
  saveLabel = "Save",
  onClose,
  children,
}: {
  title: string;
  start: T;
  save: (v: T) => Promise<unknown>;
  /** remove also takes the question to ask first. */
  remove?: { label: string; body: string; run: () => Promise<unknown> };
  saveLabel?: string;
  onClose: () => void;
  children: (v: T, set: (change: Partial<T>) => void) => ReactNode;
}) {
  const [v, setV] = useState(start),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const run = async (work: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    try {
      await work();
      changed();
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  };
  return (
    <Modal title={title} onClose={onClose} medium>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void run(() => save(v));
        }}
      >
        {children(v, (change) => setV((now) => ({ ...now, ...change })))}
        <ErrorBox error={error} />
        <div className="form-actions">
          {remove && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={async () => {
                if (
                  await confirmAction({
                    title: remove.label + "?",
                    body: remove.body,
                    confirmLabel: remove.label,
                    danger: true,
                  })
                )
                  void run(remove.run);
              }}
            >
              {remove.label}
            </button>
          )}
          <button type="submit" className="primary" disabled={busy}>
            {saveLabel}
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function Text({
  label,
  value,
  onChange,
  rows,
  max = 120,
  hint,
  required,
  disabled,
  type = "text",
  placeholder,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** rows makes it a box of several lines. */
  rows?: number;
  max?: number;
  hint?: string;
  required?: boolean;
  disabled?: boolean;
  type?: string;
  placeholder?: string;
}) {
  const props = {
    value,
    required,
    disabled,
    placeholder,
    maxLength: type === "date" ? undefined : max,
    onChange: (e: { target: { value: string } }) => onChange(e.target.value),
  };
  return (
    <Field label={label} hint={hint} required={required}>
      {rows ? (
        <textarea rows={rows} {...props} />
      ) : (
        <input type={type} {...props} />
      )}
    </Field>
  );
}
