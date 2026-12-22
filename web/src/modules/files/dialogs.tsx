import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { message, type HostEntry } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { TargetScope, confirmAction } from "../../components/ConfirmDialog";
import { targetTitle } from "../../lib/target";
import { conflict, readFile, writeFile, type Route } from "./api";
import {
  base64Bytes,
  baseName,
  decodeText,
  deleteConfirmation,
  encodeText,
  maxEdit,
} from "./paths";

/** NameDialog asks for one value (a new name, a target folder) and runs
 * submit with it, showing its error and staying open when it fails. */
export function NameDialog({
  title,
  label,
  hint,
  initial = "",
  action,
  check,
  submit,
  onClose,
}: {
  title: string;
  label: string;
  hint?: string;
  initial?: string;
  action: string;
  check?: (value: string) => string;
  submit: (value: string) => Promise<unknown>;
  onClose: () => void;
}) {
  const [value, setValue] = useState(initial),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function go(e: FormEvent) {
    e.preventDefault();
    const problem = check?.(value) ?? "";
    if (problem) return setError(problem);
    setBusy(true);
    setError("");
    try {
      await submit(value.trim());
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={() => !busy && onClose()}>
      <form onSubmit={go}>
        <ErrorBox error={error} />
        <Field helpDoc="files" label={label} hint={hint}>
          <input
            value={value}
            onChange={(e) => setValue(e.target.value)}
            required
            autoFocus
            spellCheck={false}
            autoComplete="off"
            className="mono"
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !value.trim()}>
            {action}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** ConfirmDialog asks before something happens, such as replacing a file
 * an upload would overwrite. */
export function ConfirmDialog({
  title,
  children,
  action,
  danger = false,
  busy = false,
  error = "",
  onConfirm,
  onClose,
}: {
  title: string;
  children: ReactNode;
  action: string;
  danger?: boolean;
  busy?: boolean;
  error?: string;
  onConfirm: () => void;
  onClose: () => void;
}) {
  return (
    <Modal title={title} onClose={() => !busy && onClose()}>
      <ErrorBox error={error} />
      {children}
      <div className="form-actions">
        <button type="button" onClick={onClose} disabled={busy}>
          Cancel
        </button>
        <button
          type="button"
          className={danger ? "danger" : "primary"}
          disabled={busy}
          onClick={onConfirm}
        >
          {action}
        </button>
      </div>
    </Modal>
  );
}

/** DeleteDialog confirms a permanent delete: one file with a click, one
 * folder by typing its name, several items with "delete" when any is a
 * folder. Folders are deleted with everything in them. */
export function DeleteDialog({
  items,
  folder,
  server,
  submit,
  onClose,
}: {
  items: HostEntry[];
  folder: string;
  /** server names the server the files are on. */
  server?: string;
  submit: () => Promise<unknown>;
  onClose: () => void;
}) {
  const [typed, setTyped] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const required = deleteConfirmation(items);
  const ready = !required || typed.trim() === required;
  const one = items.length === 1 ? items[0] : null;
  const target = {
    kind: one ? (one.type === "directory" ? "Folder" : "File") : "Item",
    names: items.map((i) => i.name),
    within: folder,
    on: server,
  };
  async function go(e: FormEvent) {
    e.preventDefault();
    if (!ready) return;
    setBusy(true);
    setError("");
    try {
      await submit();
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={targetTitle("Delete", target)}
      onClose={() => !busy && onClose()}
    >
      <form onSubmit={go}>
        <ErrorBox error={error} />
        <TargetScope target={target} />
        {one ? (
          <p>
            <code>{one.name}</code> in <code>{folder}</code> will be deleted
            permanently
            {one.type === "directory" ? ", with everything in it" : ""}. This
            can&rsquo;t be undone.
          </p>
        ) : (
          <>
            <p>
              These items in <code>{folder}</code> will be deleted permanently
              {items.some((i) => i.type === "directory")
                ? ", folders with everything in them"
                : ""}
              . This can&rsquo;t be undone.
            </p>
            <ul className="file-delete-list">
              {items.map((i) => (
                <li key={i.name} className="mono">
                  {i.name}
                  {i.type === "directory" ? "/" : ""}
                </li>
              ))}
            </ul>
          </>
        )}
        {required && (
          <Field label={`Type ${required} to confirm`}>
            <input
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              autoFocus
              spellCheck={false}
              autoComplete="off"
              className="mono"
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="danger" disabled={busy || !ready}>
            {busy
              ? "Deleting…"
              : one
                ? "Delete " + target.kind
                : `Delete ${items.length} Items`}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** EditDialog opens a text file up to 1 MiB and saves it back, refusing
 * the save (409) when the file changed since it was opened. */
export function EditDialog({
  route,
  path,
  routeLabel,
  onClose,
  onSaved,
}: {
  route: Route;
  path: string;
  routeLabel: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [text, setText] = useState<string | null>(null),
    [opened, setOpened] = useState(""),
    [sha, setSha] = useState(""),
    [refused, setRefused] = useState(""),
    [error, setError] = useState(""),
    [changed, setChanged] = useState(""),
    [busy, setBusy] = useState(false);
  const name = baseName(path);
  async function load() {
    setError("");
    setRefused("");
    setChanged("");
    setText(null);
    try {
      const file = await readFile(route, path);
      if (file.size > maxEdit)
        return setRefused(
          "This file is larger than 1 MiB; download it to change it.",
        );
      const decoded = decodeText(base64Bytes(file.content));
      if (decoded === null)
        return setRefused(
          "This file isn't text (it has NUL bytes or isn't valid UTF-8), so it can't be edited here. Download it instead.",
        );
      setText(decoded);
      setOpened(decoded);
      setSha(file.sha256);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    // A dialog edits one file of one route.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  async function saveFile() {
    if (text === null) return;
    setBusy(true);
    setError("");
    setChanged("");
    try {
      await writeFile(route, path, new Blob([encodeText(text)]), {
        expect: sha,
      });
      onSaved();
      onClose();
    } catch (e) {
      if (conflict(e)) setChanged(message(e));
      else setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const dirty = text !== null && text !== opened;
  const close = async () => {
    if (busy) return;
    if (
      dirty &&
      !(await confirmAction({
        title: `Discard Changes to “${name}”?`,
        confirmLabel: "Discard Changes",
        danger: true,
      }))
    )
      return;
    onClose();
  };
  return (
    <Modal title={"Edit " + name} wide onClose={close}>
      <p className="file-edit-meta muted small">
        <span className="mono">{path}</span> · {routeLabel}
      </p>
      <ErrorBox error={error} />
      {changed && (
        <div className="error" role="alert">
          {changed}.{" "}
          <button
            type="button"
            className="link-button"
            onClick={() => void load()}
          >
            Reload
          </button>
        </div>
      )}
      {refused ? (
        <p className="notice" role="note">
          {refused}
        </p>
      ) : text === null ? (
        !error && <LoadingPlaceholder label="Loading…" />
      ) : (
        <>
          <textarea
            className="mono file-editor"
            aria-label={"Content of " + name}
            value={text}
            onChange={(e) => setText(e.target.value)}
            spellCheck={false}
            autoFocus
            onKeyDown={(e) => {
              if ((e.ctrlKey || e.metaKey) && e.key === "s") {
                e.preventDefault();
                void saveFile();
              }
            }}
          />
          <p className="muted small" role="note">
            Saving replaces the file. If it changed since you opened it,
            you&rsquo;ll be asked to reload.
          </p>
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={close} disabled={busy}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || text === null}
          onClick={() => void saveFile()}
        >
          {busy ? "Saving…" : "Save"}
        </button>
      </div>
    </Modal>
  );
}
