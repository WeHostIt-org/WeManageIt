// Log inputs (docs/FIREWALL.md#log-inputs): firewalls that only send logs.
// Their lines arrive through Observe, and an input says which lines they are
// and how to read them. For administrators.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message, type Environment } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  labelsText,
  mappingLists,
  parseLabels,
  type LogMapping,
} from "./logmapping";
import { listText, parseList } from "./rulesets";

type LogInput = {
  id: string;
  name: string;
  template: string;
  labels: Record<string, string>;
  mapping: LogMapping;
  environmentId: string;
  server: string;
  enabled: boolean;
  allowed: boolean;
  revision: number;
  lines: number;
  events: number;
  unread: number;
  lost: number;
  lastLineAt?: string;
};

type Template = {
  id: string;
  name: string;
  hint: string;
  mapping: LogMapping;
};

type View = {
  inputs: LogInput[];
  templates: Template[];
  sourceOn: boolean;
  observe: boolean;
};

type PreviewLine = {
  line: string;
  read: boolean;
  why: string;
  record: {
    source: string;
    destination: string;
    port: number;
    proto: string;
    action: string;
    rule: string;
  };
};

function InputDialog({
  input,
  view,
  onClose,
  onSaved,
}: {
  input: LogInput | null;
  view: View;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [f, setF] = useState({
      name: input?.name ?? "",
      template: input?.template ?? view.templates[0]?.id ?? "",
      environmentId: input?.environmentId ?? "",
      enabled: input?.enabled ?? true,
      allowed: input?.allowed ?? false,
    }),
    [labels, setLabels] = useState(labelsText(input?.labels ?? {})),
    [mapping, setMapping] = useState<LogMapping>(
      input?.mapping ?? view.templates[0]?.mapping ?? {},
    ),
    [pasted, setPasted] = useState(""),
    [preview, setPreview] = useState<PreviewLine[] | null>(null),
    [servers, setServers] = useState<Environment[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }));
  const template = view.templates.find((t) => t.id === f.template);
  useEffect(() => {
    api<Environment[]>("/environments")
      .then(setServers)
      .catch(() => setServers([]));
  }, []);
  async function run(step: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await step();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const check = () =>
    run(async () => {
      const lines = pasted.split("\n").filter((l) => l.trim());
      setPreview(
        await api<PreviewLine[]>("/firewall/log-inputs/preview", "POST", {
          template: f.template,
          mapping,
          ...(lines.length ? { lines } : { labels: parseLabels(labels) }),
        }),
      );
    });
  const save = (e: FormEvent) => {
    e.preventDefault();
    void run(async () => {
      const body = {
        ...f,
        labels: parseLabels(labels),
        mapping,
        revision: input?.revision ?? 0,
      };
      if (input) await api(`/firewall/log-inputs/${input.id}`, "PUT", body);
      else await api("/firewall/log-inputs", "POST", body);
      onSaved();
    });
  };
  return (
    <Modal
      title={input ? `Edit ${input.name}` : "New Log Input"}
      onClose={onClose}
      wide
    >
      <ErrorBox error={error} />
      <form onSubmit={save}>
        <div className="form-grid">
          <Field label="Name" required>
            <input
              value={f.name}
              maxLength={80}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Product" hint={template?.hint} keepHint>
            <select
              value={f.template}
              onChange={(e) => {
                const t = view.templates.find((x) => x.id === e.target.value);
                set({ template: e.target.value });
                setMapping(t?.mapping ?? {});
                setPreview(null);
              }}
            >
              {view.templates.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Lines With These Labels"
            hint="name=value, comma-separated, such as host=fw-1. A line belongs to the first input it fits."
            keepHint
            required
          >
            <input
              value={labels}
              spellCheck={false}
              onChange={(e) => setLabels(e.target.value)}
            />
          </Field>
          <Field
            label="Server"
            hint="Events without a Server are shown to administrators only."
            keepHint
          >
            <select
              value={f.environmentId}
              onChange={(e) => set({ environmentId: e.target.value })}
            >
              <option value="">The Line's Own, or None</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={f.allowed}
            onChange={(e) => set({ allowed: e.target.checked })}
          />{" "}
          Keep Allowed Traffic Too
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={f.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />{" "}
          Read These Lines
        </label>
        <details>
          <summary>Field Names</summary>
          <p className="help-text">
            The product fills these in. Names are tried in order; the first with
            a value counts.
          </p>
          <div className="form-grid">
            {mappingLists.map(([key, label]) => (
              <Field label={label} key={key}>
                <input
                  defaultValue={listText(mapping[key])}
                  key={f.template + key}
                  spellCheck={false}
                  onChange={(e) =>
                    setMapping((m) => ({
                      ...m,
                      [key]: parseList(e.target.value),
                    }))
                  }
                />
              </Field>
            ))}
          </div>
        </details>
        <h3>What Would Be Kept</h3>
        <Field
          label="Paste Log Lines"
          hint={
            view.observe
              ? "Empty reads the newest lines with these labels."
              : "Observe is not installed, so paste some lines to try this out."
          }
          keepHint
        >
          <textarea
            rows={3}
            value={pasted}
            spellCheck={false}
            onChange={(e) => setPasted(e.target.value)}
          />
        </Field>
        <button type="button" disabled={busy} onClick={() => void check()}>
          Try It
        </button>
        <div aria-live="polite" className="fw-preview">
          {preview?.length === 0 && (
            <p className="panel-note">
              No line with these labels arrived in the last day.
            </p>
          )}
          {!!preview?.length && (
            <div className="table-scroll">
              <table aria-label="How the lines read">
                <thead>
                  <tr>
                    <th>Result</th>
                    <th>From</th>
                    <th>To</th>
                    <th>Rule</th>
                    <th>Line</th>
                  </tr>
                </thead>
                <tbody>
                  {preview.map((p, i) => (
                    <tr key={i}>
                      <td>
                        {!p.read ? (
                          <>
                            <Status tone="neutral">Left Out</Status>
                            <div className="muted">{p.why}</div>
                          </>
                        ) : p.record.action === "block" ? (
                          <Status tone="bad">Blocked</Status>
                        ) : (
                          <>
                            <Status tone="good">Allowed</Status>
                            {!f.allowed && (
                              <div className="muted">Not kept</div>
                            )}
                          </>
                        )}
                      </td>
                      <td>
                        <code>{p.record.source || "-"}</code>
                      </td>
                      <td>
                        <code>
                          {p.record.destination || "-"}
                          {p.record.port > 0 && ` port ${p.record.port}`}
                        </code>
                      </td>
                      <td>{p.record.rule || "-"}</td>
                      <td>
                        <code className="wrap-anywhere">{p.line}</code>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
        <div className="form-actions sticky-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !f.name.trim() || !labels.trim()}
          >
            {busy ? "Working…" : "Save Log Input"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** LogInputsTab lists the appliances whose logs count as events. */
export function LogInputsTab() {
  const [view, setView] = useState<View | null>(null),
    [editing, setEditing] = useState<LogInput | "new" | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setView(await api<View>("/firewall/log-inputs"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
    // The counts move without an event.
    const t = setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 15000);
    return () => clearInterval(t);
  }, [load]);
  useLive(["api:/firewall/log-inputs"], load);
  async function remove(i: LogInput) {
    if (
      !(await confirmAction({
        title: `Delete “${i.name}”?`,
        body: "Its lines stop counting as firewall events. Events already kept stay, and so do the lines in Observe.",
        confirmLabel: "Delete",
      }))
    )
      return;
    try {
      await api(`/firewall/log-inputs/${i.id}`, "DELETE");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading log inputs…" kind="card" />
    );
  return (
    <>
      <ErrorBox error={error} />
      {!view.observe && (
        <p className="notice warning" role="note">
          Observe is not installed. Lines arrive through it, so an input reads
          nothing until it is.
        </p>
      )}
      {!view.sourceOn && (
        <p className="notice warning" role="note">
          Log inputs are off under Event Sources in the firewall settings.
        </p>
      )}
      <div className="toolbar">
        <button
          type="button"
          className="primary"
          onClick={() => setEditing("new")}
        >
          <Plus size={16} aria-hidden="true" /> New Log Input
        </button>
      </div>
      {view.inputs.length === 0 ? (
        <Empty title="No Log Inputs Yet">
          For firewalls that only send logs, such as Fortinet, Sophos or Palo
          Alto. Send their syslog to Observe, then say here which lines are
          theirs.
        </Empty>
      ) : (
        <Panel
          title="Log Inputs"
          detail="Lines from firewalls that only send logs, counted as firewall events."
          flush
        >
          <div className="table-scroll">
            <table aria-label="Log inputs">
              <thead>
                <tr>
                  <th>Input</th>
                  <th>Product</th>
                  <th>State</th>
                  <th>Lines</th>
                  <th>Events</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {view.inputs.map((i) => (
                  <tr key={i.id}>
                    <td>
                      {i.name}
                      <div className="muted">
                        <code>{labelsText(i.labels)}</code>
                      </div>
                      {i.server && <div className="muted">{i.server}</div>}
                    </td>
                    <td>
                      {view.templates.find((t) => t.id === i.template)?.name ??
                        i.template}
                    </td>
                    <td>
                      {!i.enabled ? (
                        <Status tone="neutral">Off</Status>
                      ) : i.lastLineAt ? (
                        <Status tone="good">Receiving</Status>
                      ) : (
                        <Status tone="warn">Nothing Yet</Status>
                      )}
                      {i.lastLineAt && (
                        <div className="muted">
                          Last line <Ago at={i.lastLineAt} />
                        </div>
                      )}
                    </td>
                    <td>
                      {i.lines.toLocaleString()}
                      {i.unread > 0 && (
                        <div className="muted">
                          {i.unread.toLocaleString()} not about traffic
                        </div>
                      )}
                      {i.lost > 0 && (
                        <div className="muted">
                          {i.lost.toLocaleString()} came too fast
                        </div>
                      )}
                    </td>
                    <td>{i.events.toLocaleString()}</td>
                    <td className="nowrap">
                      <button type="button" onClick={() => setEditing(i)}>
                        Edit
                      </button>{" "}
                      <button type="button" onClick={() => void remove(i)}>
                        Delete
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && (
        <InputDialog
          input={editing === "new" ? null : editing}
          view={view}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </>
  );
}
