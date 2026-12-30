// Pieces the plugin page, its blocks and contributed panels share: calling a
// handler, showing its failure, formatting values, row menus and action
// dialogs.
import { useContext, useEffect, useState, type FormEvent } from "react";
import { Copy, Download, ExternalLink, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { confirmAction } from "../../components/ConfirmDialog";
import { Modal } from "../../components/ui";
import { Ago, Status, bytes, type Tone } from "../../components/workspace";
import {
  FieldInputs,
  initial,
  problem,
  type Options,
  type Values,
} from "./Fields";
import type { Action, Column, FileOut } from "./types";
import { ErrorSummary } from "../../components/ErrorSummary";
import { shortError } from "../../lib/errorSummary";
import { noteRead } from "./reads";
import { InTenant } from "../../lib/in-tenant";

// A tenant's pages reach their plugins at the tenant's own addresses. Core
// decides which of the two a session may use; entering or leaving a tenant
// loads the app again.
let root = "/plugins";
export function pluginsOfTenant() {
  root = "/tenant/plugins";
}
/** pluginPath is where Core answers for a plugin. */
export const pluginPath = (id: string) => `${root}/${encodeURIComponent(id)}`;

/** AppLink is a plugin's link to a page of WeManageIt. Inside a tenant those
 * pages are the platform's, so only its words show. */
export function AppLink({ href, label }: { href: string; label: string }) {
  if (useContext(InTenant)) return <>{label}</>;
  return (
    <a href={href} className="plugin-link">
      {label}
    </a>
  );
}

export type Row = Record<string, unknown>;
export type CallResult = { result?: unknown; error?: string; logs?: string };

// call runs a handler, for one of the plugin's connections when it has
// several; a handler's own failure becomes an error with its logs.
// confirmed is what the person typed for the action's confirmText (API 6).
export async function call(
  plugin: string,
  handler: string,
  args: Record<string, unknown> = {},
  connection = "",
  confirmed = "",
) {
  // What the handler did is kept for the connection's status (reads.ts). A
  // refusal of Core's own says nothing about the service, except 409: the
  // handler could not run to its end, such as when its time was up.
  const failed = (e: unknown) => {
    if ((e as { status?: number })?.status === 409)
      noteRead(plugin, connection, handler, message(e));
    throw e;
  };
  const r = await api<CallResult>(
    `${pluginPath(plugin)}/call/${encodeURIComponent(handler)}`,
    "POST",
    {
      args,
      ...(connection ? { connection } : {}),
      ...(confirmed ? { confirmed } : {}),
    },
  ).catch(failed);
  noteRead(plugin, connection, handler, r.error);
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
  const text = message(error);
  const short = shortError(text).whole;
  return (
    <div className="plugin-failure" role="alert">
      <Status tone="bad">{short ? text : "Could not finish this"}</Status>
      {!short && <ErrorSummary text={text} />}
      {logs && (
        <details>
          <summary>Handler Output</summary>
          <pre>{logs}</pre>
        </details>
      )}
      {onRetry && (
        <button type="button" onClick={onRetry}>
          <RefreshCw size={16} aria-hidden="true" />
          Try Again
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
    case "meter": {
      // API 24: { value, max, text }; a value near its max is marked.
      const m = v as { value?: unknown; max?: unknown; text?: unknown };
      const value = Number(m.value),
        max = Number(m.max),
        words = String(m.text ?? (Number.isFinite(value) ? value : "—"));
      if (!Number.isFinite(value) || !(max > 0)) return words;
      const share = Math.min(100, Math.max(0, (value / max) * 100));
      return (
        <span className="plugin-meter">
          <span className="plugin-meter-bar" aria-hidden="true">
            <span
              className={share >= 90 ? "high" : undefined}
              style={{ width: `${share}%` }}
            />
          </span>
          <span className="plugin-meter-words">{words}</span>
        </span>
      );
    }
    case "link": {
      // API 5: an https address or { href, label }; a #… link stays here.
      const o =
        typeof v === "object" ? (v as { href?: unknown; label?: unknown }) : {};
      const href = String(typeof v === "object" ? (o.href ?? "") : v);
      const label = String(o.label ?? href.replace(/^https:\/\//, ""));
      if (/^https:\/\//.test(href))
        return (
          <a
            href={href}
            target="_blank"
            rel="noopener noreferrer"
            className="plugin-link"
          >
            {label}
            <ExternalLink size={14} aria-hidden="true" />
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        );
      if (href.startsWith("#")) return <AppLink href={href} label={label} />;
      return label || "—";
    }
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

// asksNothing is whether an action runs without a dialog of its own.
export const asksNothing = (
  a: Pick<Action, "fields" | "confirm" | "confirmText">,
) => !a.fields?.length && !a.confirm && !a.confirmText;

// confirmDanger asks before a destructive action its plugin gave no question:
// it names the action and what it runs on, the row or else the plugin.
export const confirmDanger = (label: string, on: string) =>
  confirmAction({
    title: on ? `${label}: ${on}?` : `${label}?`,
    body: "It runs as soon as you confirm.",
    confirmLabel: label,
    danger: true,
  });

// confirmWanted is an action's confirmText filled from its input: the
// text the person types before it runs (API 6), or "" when it asks none.
export function confirmWanted(action: Action, input: Record<string, unknown>) {
  if (!action.confirmText) return "";
  return action.confirmText
    .replace(/\{([A-Za-z][A-Za-z0-9_]*)\}/g, (_, k: string) => text(input[k]))
    .trim();
}

export function ActionDialog({
  action,
  subject,
  onClose,
  onRun,
  options,
  row,
  confirmText = "",
}: {
  action: Action;
  subject?: string;
  onClose: () => void;
  onRun: (values: Values, confirmed: string) => Promise<void>;
  // confirmText is what the person must type before the action runs,
  // filled from its input (confirmWanted).
  confirmText?: string;
  // options loads optionsFrom choices with the action's input, such as a
  // row's bound values; without it, the surrounding OptionsContext's.
  options?: Options;
  // row is the row a row action runs on; its values start the fields
  // the action's values name (API 5).
  row?: Row;
}) {
  const [values, setValues] = useState<Values>(() => {
      const start: Record<string, unknown> = {};
      for (const [field, key] of Object.entries(action.values ?? {}))
        start[field] = row?.[key];
      return initial(action.fields, start);
    }),
    [busy, setBusy] = useState(false),
    [typed, setTyped] = useState(""),
    [error, setError] = useState<unknown>(null);
  const confirmed = !confirmText || typed.trim() === confirmText;
  async function submit(e: FormEvent) {
    e.preventDefault();
    const gap = problem(action.fields, values);
    if (gap) return setError(new Error(gap));
    if (!confirmed)
      return setError(new Error(`Type ${confirmText} to confirm`));
    setBusy(true);
    setError(null);
    try {
      await onRun(values, typed.trim());
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  }
  return (
    <Modal
      title={subject ? `${action.label}: ${subject}` : action.label}
      onClose={onClose}
      wide={action.fields?.some((f) => f.type === "list" || f.type === "code")}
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
        {confirmText && (
          <label className="plugin-confirm-text">
            <span>
              Type <code>{confirmText}</code> to confirm
            </span>
            <input
              value={typed}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setTyped(e.target.value)}
            />
          </label>
        )}
        {error !== null && <Failure error={error} />}
        <div className="plugin-dialog-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className={action.danger ? "danger" : "primary"}
            disabled={busy || !confirmed}
          >
            {busy ? "Working…" : action.label}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Secret is a secret a handler returned to show once (API 5).
export type Secret = { label: string; value: string };

export const secretOf = (result: unknown): Secret | null => {
  const s = (result as { secret?: Partial<Secret> } | null)?.secret;
  return s && typeof s.label === "string" && typeof s.value === "string"
    ? { label: s.label, value: s.value }
    : null;
};

// SecretDialog shows a secret once, with Copy: WeManageIt keeps no copy,
// so closing the dialog is the end of it.
export function SecretDialog({
  secret,
  message: note,
  onClose,
}: {
  secret: Secret;
  message?: string;
  onClose: () => void;
}) {
  const [copied, setCopied] = useState(false);
  return (
    <Modal closeOnBackdrop={false} title={secret.label} onClose={onClose}>
      <div className="plugin-secret">
        {note && <p>{note}</p>}
        <Status tone="warn">
          Copy it now: it is shown only once and WeManageIt keeps no copy.
        </Status>
        <label>
          {secret.label}
          <span className="plugin-secret-value">
            <code>{secret.value}</code>
            <button
              type="button"
              onClick={() =>
                void navigator.clipboard
                  ?.writeText(secret.value)
                  .then(() => setCopied(true))
              }
            >
              <Copy size={16} aria-hidden="true" />
              {copied ? "Copied" : "Copy"}
            </button>
          </span>
        </label>
        <div className="plugin-dialog-actions">
          <button type="button" className="primary" onClick={onClose}>
            Done
          </button>
        </div>
      </div>
    </Modal>
  );
}

// TextOutput shows a handler's { text }, such as an export, with Copy and
// Download.
export function TextOutput({
  text: out,
  name,
  type = "text/plain",
}: {
  text: string;
  name: string;
  type?: string;
}) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="plugin-output">
      <div className="plugin-output-tools">
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard?.writeText(out).then(() => setCopied(true))
          }
        >
          <Copy size={16} aria-hidden="true" />
          {copied ? "Copied" : "Copy"}
        </button>
        <button
          type="button"
          onClick={() => {
            const a = document.createElement("a");
            a.href = URL.createObjectURL(new Blob([out], { type }));
            a.download = name;
            a.click();
            URL.revokeObjectURL(a.href);
          }}
        >
          <Download size={16} aria-hidden="true" />
          Download
        </button>
      </div>
      <pre>{out}</pre>
    </div>
  );
}
