// Pieces the plugin page, its blocks and contributed panels share: calling a
// handler, showing its failure, formatting values, row menus and action
// dialogs.
import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { Modal } from "../../components/ui";
import { Ago, Status, bytes, type Tone } from "../../components/workspace";
import {
  FieldInputs,
  initial,
  missing,
  type Options,
  type Values,
} from "./Fields";
import type { Action, Column, FileOut } from "./types";

export type Row = Record<string, unknown>;
export type CallResult = { result?: unknown; error?: string; logs?: string };

// call runs a handler, for one of the plugin's connections when it has
// several; a handler's own failure becomes an error with its logs.
export async function call(
  plugin: string,
  handler: string,
  args: Record<string, unknown> = {},
  connection = "",
) {
  const r = await api<CallResult>(
    `/plugins/${encodeURIComponent(plugin)}/call/${encodeURIComponent(handler)}`,
    "POST",
    connection ? { args, connection } : { args },
  );
  if (r.error) {
    const e = new Error(r.error) as Error & { logs?: string };
    e.logs = r.logs;
    throw e;
  }
  return r.result;
}

export function Failure({
  error,
  onRetry,
}: {
  error: unknown;
  onRetry?: () => void;
}) {
  const logs = (error as { logs?: string })?.logs;
  return (
    <div className="plugin-failure" role="alert">
      <Status tone="bad">{message(error)}</Status>
      {logs && (
        <details>
          <summary>Handler output</summary>
          <pre>{logs}</pre>
        </details>
      )}
      {onRetry && (
        <button type="button" onClick={onRetry}>
          <RefreshCw size={16} aria-hidden="true" />
          Try again
        </button>
      )}
    </div>
  );
}

// format shows a value by its column's format. Unknown values are a dash,
// never zero.
export function format(c: Column, v: unknown) {
  if (v === null || v === undefined || v === "") return "—";
  switch (c.format) {
    case "bytes":
      return bytes(Number(v));
    case "number":
      return Number.isFinite(Number(v))
        ? Number(v).toLocaleString()
        : String(v);
    case "date": {
      const d = new Date(String(v));
      return isNaN(d.getTime()) ? String(v) : <Ago at={d} />;
    }
    case "bool":
      return v === true || v === "true" || v === 1 ? "Yes" : "No";
    case "list":
      return Array.isArray(v) ? (v.length ? v.join(", ") : "—") : String(v);
    case "mono":
      return (
        <code>{typeof v === "object" ? JSON.stringify(v) : String(v)}</code>
      );
    case "status": {
      const s = String(v).replace(/^./, (x) => x.toUpperCase());
      const tone: Tone =
        ((c.tones?.[String(v)] ?? c.tones?.[s]) as Tone) ??
        (s === "Unknown" ? "unknown" : "neutral");
      return <Status tone={tone}>{s}</Status>;
    }
  }
  return typeof v === "object" ? JSON.stringify(v) : String(v);
}

// saveFile offers a file a handler returned (API 4), as Core checked it,
// as a download; it says whether the result held one.
export function saveFile(result: unknown) {
  const f = (result as { file?: FileOut } | null)?.file;
  if (!f || typeof f.base64 !== "string") return false;
  const bytes = Uint8Array.from(atob(f.base64), (c) => c.charCodeAt(0));
  const a = document.createElement("a");
  a.href = URL.createObjectURL(
    new Blob([bytes], { type: f.type || "application/octet-stream" }),
  );
  a.download = f.name || "download";
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  return true;
}

export const text = (v: unknown) =>
  v === null || v === undefined
    ? ""
    : Array.isArray(v)
      ? v.join(" ")
      : typeof v === "object"
        ? JSON.stringify(v)
        : String(v);

export function ActionDialog({
  action,
  subject,
  onClose,
  onRun,
  options,
}: {
  action: Action;
  subject?: string;
  onClose: () => void;
  onRun: (values: Values) => Promise<void>;
  // options loads optionsFrom choices with the action's input, such as a
  // row's bound values; without it, the surrounding OptionsContext's.
  options?: Options;
}) {
  const [values, setValues] = useState<Values>(() => initial(action.fields)),
    [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const gap = missing(action.fields, values);
    if (gap) return setError(new Error(`${gap.label} is required`));
    setBusy(true);
    setError(null);
    try {
      await onRun(values);
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  }
  return (
    <Modal
      title={subject ? `${action.label}: ${subject}` : action.label}
      onClose={onClose}
    >
      <form className="plugin-action" onSubmit={submit}>
        {action.confirm && <p>{action.confirm}</p>}
        {action.fields && action.fields.length > 0 && (
          <FieldInputs
            fields={action.fields}
            values={values}
            onChange={setValues}
            options={options}
          />
        )}
        {error !== null && <Failure error={error} />}
        <div className="plugin-dialog-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className={action.danger ? "danger" : "primary"}
            disabled={busy}
          >
            {busy ? "Working…" : action.label}
          </button>
        </div>
      </form>
    </Modal>
  );
}
