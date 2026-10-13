import {
  useEffect,
  useMemo,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { Braces, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status, bytes } from "../../components/workspace";
import {
  base,
  password,
  resources,
  str,
  summary,
  truthy,
  type Ctx,
  type Kind,
  type Message,
  type Row,
} from "./shared";
import { views, type Column, type FieldDef, type View } from "./views";

// fallbackColumns shows a kind without a view by its first scalar fields.
function fallbackColumns(rows: Row[], key?: string): Column[] {
  const fields: string[] = key ? [key] : [];
  for (const r of rows.slice(0, 20))
    for (const [k, v] of Object.entries(r))
      if (
        fields.length < 6 &&
        !fields.includes(k) &&
        (typeof v !== "object" || v === null) &&
        !/pass|secret/i.test(k)
      )
        fields.push(k);
  return fields.map((f) => ({ field: f, label: f.replace(/_/g, " ") }));
}

export function formatValue(v: unknown, c: Column): ReactNode {
  if (v === undefined || v === null || v === "") return "—";
  switch (c.format) {
    case "bool":
      return truthy(v) ? (
        <Status tone="good">Yes</Status>
      ) : (
        <Status tone="neutral">No</Status>
      );
    case "bytes": {
      const n = Number(v);
      return Number.isFinite(n) ? bytes(n) : str(v);
    }
    case "mib": {
      const n = Number(v);
      return Number.isFinite(n) ? bytes(n * 1024 * 1024) : str(v);
    }
    case "percent": {
      const n = Number(v);
      if (!Number.isFinite(n)) return "—";
      return n >= 90 ? (
        <Status tone="bad">{n}%</Status>
      ) : n >= 75 ? (
        <Status tone="warn">{n}%</Status>
      ) : (
        `${n}%`
      );
    }
    case "unix": {
      const n = Number(v);
      if (!Number.isFinite(n) || n <= 0) return str(v) || "—";
      return new Date(n * 1000).toLocaleString();
    }
    case "date": {
      const d = new Date(str(v));
      return isNaN(d.getTime()) ? str(v) : d.toLocaleString();
    }
    case "list":
      return Array.isArray(v)
        ? v
            .map((x) => (typeof x === "object" ? JSON.stringify(x) : str(x)))
            .join(", ")
        : str(v);
    case "mono":
      return <span className="mono">{str(v)}</span>;
  }
  return typeof v === "object" ? JSON.stringify(v) : str(v);
}

// ResourceView lists one kind of mailcow object, with search, add, edit,
// delete and the view's row actions.
export function ResourceView({
  ctx,
  kind,
  forValue = "",
  extra,
}: {
  ctx: Ctx;
  kind: Kind;
  forValue?: string;
  extra?: (row: Row) => ReactNode;
}) {
  const view: View | undefined = views[kind.id];
  const [rows, setRows] = useState<Row[] | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [selected, setSelected] = useState<string[]>([]),
    [editing, setEditing] = useState<Row[] | null | undefined>(undefined),
    [deleting, setDeleting] = useState<string[] | null>(null),
    [raw, setRaw] = useState<Row | null>(null),
    [busy, setBusy] = useState(false);
  const needsFor = !!kind.for && !forValue;
  async function load() {
    if (needsFor) {
      setRows([]);
      return;
    }
    setError("");
    try {
      setRows(await resources<Row[]>(ctx.server, kind.id, forValue));
    } catch (e) {
      setRows([]);
      setError(message(e));
    }
  }
  useEffect(() => {
    setRows(null);
    setSelected([]);
    void load();
  }, [ctx.server.id, kind.id, forValue]);
  const key = (r: Row) => str(r[kind.key || "id"]);
  const q = ctx.query.trim().toLowerCase();
  const shown = useMemo(
    () =>
      (rows ?? []).filter(
        (r) =>
          !q ||
          Object.values(r).some(
            (v) =>
              (typeof v === "string" || typeof v === "number") &&
              String(v).toLowerCase().includes(q),
          ),
      ),
    [rows, q],
  );
  const columns = view?.columns ?? fallbackColumns(rows ?? [], kind.key);
  const selectable = !!kind.key && !!(kind.edit || kind.delete);
  async function act(label: string, attr: Record<string, unknown>) {
    setBusy(true);
    try {
      const res = await api<{ messages: Message[] }>(
        `${base(ctx.server)}/resources/${kind.id}/edit`,
        "POST",
        { items: selected, attr },
      );
      setNotice(`${label}: ${summary(res.messages) || "done"}.`);
      setSelected([]);
      void load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const toggleAll = (on: boolean) => setSelected(on ? shown.map(key) : []);
  return (
    <Panel
      title={view?.title ?? kind.title}
      meta={rows ? `${shown.length} of ${rows.length}` : undefined}
      flush
      action={
        <div className="toolbar mailcow-actions">
          {selected.length > 0 &&
            view?.actions?.map((a) => (
              <button
                key={a.label}
                disabled={busy}
                onClick={() => {
                  if (a.confirm && !confirm(a.confirm)) return;
                  void act(a.label, a.attr);
                }}
              >
                {a.label}
              </button>
            ))}
          {selected.length > 0 &&
            kind.edit &&
            (view?.fields?.length ?? 0) > 0 &&
            (selected.length === 1 || view?.bulkEdit) && (
              <button
                onClick={() =>
                  setEditing(
                    (rows ?? []).filter((r) => selected.includes(key(r))),
                  )
                }
              >
                <Pencil size={16} />
                Edit {selected.length > 1 ? selected.length : ""}
              </button>
            )}
          {selected.length > 0 && kind.delete && (
            <button className="danger" onClick={() => setDeleting(selected)}>
              <Trash2 size={16} />
              Delete {selected.length}
            </button>
          )}
          <button
            className="icon-button"
            aria-label={"Reload " + (view?.title ?? kind.title)}
            onClick={() => void load()}
          >
            <RefreshCw size={16} />
          </button>
          {kind.add && !needsFor && (
            <button onClick={() => setEditing(null)}>
              <Plus size={16} />
              Add
            </button>
          )}
        </div>
      }
    >
      {view?.description && (
        <p className="muted mailcow-pad">{view.description}</p>
      )}
      <ErrorBox error={error} />
      {notice && (
        <p className="notice mailcow-pad" role="status">
          {notice}
        </p>
      )}
      {needsFor && (
        <p className="muted mailcow-pad">Choose a {kind.for} above.</p>
      )}
      {rows === null && <p className="muted mailcow-pad">Loading…</p>}
      {rows && rows.length === 0 && !needsFor && !error && (
        <Empty title={`No ${(view?.title ?? kind.title).toLowerCase()}`}>
          mailcow has none{forValue ? " for " + forValue : ""} yet.
        </Empty>
      )}
      {rows && rows.length > 0 && (
        <div className="table-wrap">
          <table aria-label={view?.title ?? kind.title}>
            <thead>
              <tr>
                {selectable && (
                  <th>
                    <input
                      type="checkbox"
                      aria-label="Select all"
                      checked={
                        shown.length > 0 && selected.length === shown.length
                      }
                      onChange={(e) => toggleAll(e.target.checked)}
                    />
                  </th>
                )}
                {columns.map((c) => (
                  <th key={c.field}>{c.label}</th>
                ))}
                <th>
                  <span className="sr-only">Details</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shown.map((r, i) => {
                const k = key(r);
                return (
                  <tr key={k || i}>
                    {selectable && (
                      <td>
                        <input
                          type="checkbox"
                          aria-label={"Select " + k}
                          checked={selected.includes(k)}
                          onChange={(e) =>
                            setSelected((s) =>
                              e.target.checked
                                ? [...s, k]
                                : s.filter((x) => x !== k),
                            )
                          }
                        />
                      </td>
                    )}
                    {columns.map((c) => (
                      <td key={c.field}>{formatValue(r[c.field], c)}</td>
                    ))}
                    <td className="mailcow-row-actions">
                      {extra?.(r)}
                      <button
                        className="icon-button"
                        aria-label={"Show " + (k || "record") + " as JSON"}
                        onClick={() => setRaw(r)}
                      >
                        <Braces size={16} />
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {editing !== undefined && (
        <ObjectForm
          ctx={ctx}
          kind={kind}
          view={view}
          items={editing}
          forValue={forValue}
          onClose={() => setEditing(undefined)}
          onSaved={(text) => {
            setEditing(undefined);
            setNotice(text);
            setSelected([]);
            void load();
            if (kind.id === "domain" || kind.id === "mailbox")
              ctx.refreshNames();
          }}
        />
      )}
      {deleting && (
        <DeleteDialog
          ctx={ctx}
          kind={kind}
          items={deleting}
          onClose={() => setDeleting(null)}
          onDeleted={(text) => {
            setDeleting(null);
            setNotice(text);
            setSelected([]);
            void load();
            if (kind.id === "domain" || kind.id === "mailbox")
              ctx.refreshNames();
          }}
        />
      )}
      {raw && (
        <Modal title={key(raw) || kind.title} onClose={() => setRaw(null)} wide>
          <pre className="mailcow-json">{JSON.stringify(raw, null, 2)}</pre>
        </Modal>
      )}
    </Panel>
  );
}

type Values = Record<string, string | boolean>;

function initial(fields: FieldDef[], row: Row | null): Values {
  const v: Values = {};
  for (const f of fields) {
    const current = row?.[f.name];
    if (f.type === "bool")
      v[f.name] = row && current !== undefined ? truthy(current) : !!f.default;
    else if (f.type === "password") v[f.name] = "";
    else if (row && current !== undefined && current !== null)
      v[f.name] = Array.isArray(current)
        ? current.join(", ")
        : String(
            f.name === "quota" && typeof current === "number"
              ? Math.round(current / 1048576)
              : current,
          );
    else v[f.name] = f.default !== undefined && !row ? String(f.default) : "";
  }
  return v;
}

// attributes turns form values into mailcow's attributes.
function attributes(
  fields: FieldDef[],
  values: Values,
  editing: boolean,
  repeat: string[] = [],
) {
  const attr: Record<string, unknown> = {};
  for (const f of fields) {
    const v = values[f.name];
    if (f.type === "bool") attr[f.name] = v ? 1 : 0;
    else if (f.type === "password") {
      if (v) {
        attr[f.name] = v;
        if (repeat.includes(f.name)) attr[f.name + "2"] = v;
      }
    } else if (f.type === "list")
      attr[f.name] = String(v)
        .split(/[,\s;]+/)
        .map((s) => s.trim())
        .filter(Boolean);
    else if (f.type === "number") {
      if (v !== "") attr[f.name] = Number(v);
    } else if (v !== "" || editing) attr[f.name] = v;
  }
  return attr;
}

function ObjectForm({
  ctx,
  kind,
  view,
  items,
  forValue,
  onClose,
  onSaved,
}: {
  ctx: Ctx;
  kind: Kind;
  view?: View;
  items: Row[] | null;
  forValue: string;
  onClose: () => void;
  onSaved: (text: string) => void;
}) {
  const editing = items !== null;
  const fields = (view?.fields ?? []).filter((f) =>
    editing ? f.edit !== false : f.add !== false,
  );
  const [values, setValues] = useState<Values>(() =>
    initial(fields, editing && items.length === 1 ? items[0] : null),
  );
  // Several items change only the fields touched.
  const [touched, setTouched] = useState<string[]>([]);
  const [json, setJson] = useState(fields.length === 0 ? "{\n  \n}" : "");
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [shown, setShown] = useState("");
  const set = (name: string, v: string | boolean) => {
    setValues((s) => ({ ...s, [name]: v }));
    setTouched((t) => (t.includes(name) ? t : [...t, name]));
  };
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      let attr: Record<string, unknown>;
      if (json.trim()) attr = JSON.parse(json);
      else {
        const used =
          editing && items.length > 1
            ? fields.filter((f) => touched.includes(f.name))
            : fields;
        attr = attributes(used, values, editing, view?.repeatPassword);
      }
      // Kinds read for a domain or mailbox add for it unless the form names one.
      if (!editing && kind.for && forValue) {
        const field = kind.for === "mailbox" ? "username" : "domain";
        if (attr[field] === undefined || attr[field] === "")
          attr[field] = forValue;
      }
      const res = editing
        ? await api<{ messages: Message[] }>(
            `${base(ctx.server)}/resources/${kind.id}/edit`,
            "POST",
            { items: items.map((r) => str(r[kind.key || "id"])), attr },
          )
        : await api<{ messages: Message[] }>(
            `${base(ctx.server)}/resources/${kind.id}`,
            "POST",
            attr,
          );
      onSaved(summary(res.messages) || (editing ? "Saved." : "Added."));
    } catch (e) {
      setError(
        e instanceof SyntaxError ? "Fix the JSON: " + e.message : message(e),
      );
      setBusy(false);
    }
  }
  const title = editing
    ? items.length === 1
      ? "Edit " + str(items[0][kind.key || "id"])
      : `Edit ${items.length} ${(view?.title ?? kind.title).toLowerCase()}`
    : "Add to " + (view?.title ?? kind.title).toLowerCase();
  return (
    <Modal title={title} onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        {editing && items.length > 1 && (
          <p className="muted">
            Only the fields you change are saved, on every selected item.
          </p>
        )}
        {fields.length > 0 && !json && (
          <div className="mailcow-form">
            {fields.map((f) => (
              <FieldInput
                key={f.name}
                f={f}
                ctx={ctx}
                value={values[f.name]}
                editing={editing}
                onChange={(v) => set(f.name, v)}
                onGenerate={() => {
                  const p = password();
                  set(f.name, p);
                  setShown(p);
                }}
              />
            ))}
          </div>
        )}
        {shown && (
          <p className="notice" role="status">
            Generated password: <span className="mono">{shown}</span> — copy it
            now; it is not shown again.
          </p>
        )}
        {(json || fields.length === 0) && (
          <Field
            label="Attributes (JSON)"
            hint="mailcow's attribute names, as in its API documentation."
          >
            <textarea
              className="mono"
              rows={12}
              value={json}
              onChange={(e) => setJson(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          {fields.length > 0 && (
            <button
              type="button"
              onClick={() =>
                setJson(
                  json
                    ? ""
                    : JSON.stringify(
                        attributes(
                          fields,
                          values,
                          editing,
                          view?.repeatPassword,
                        ),
                        null,
                        2,
                      ),
                )
              }
            >
              {json ? "Use the form" : "Edit as JSON"}
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            {editing ? "Save" : "Add"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function FieldInput({
  f,
  ctx,
  value,
  editing,
  onChange,
  onGenerate,
}: {
  f: FieldDef;
  ctx: Ctx;
  value: string | boolean;
  editing: boolean;
  onChange: (v: string | boolean) => void;
  onGenerate: () => void;
}) {
  const required = f.required && !(editing && f.type === "password");
  if (f.type === "bool")
    return (
      <label className="check mailcow-check">
        <input
          type="checkbox"
          checked={!!value}
          onChange={(e) => onChange(e.target.checked)}
        />
        {f.label}
      </label>
    );
  let input: ReactNode;
  const common = {
    value: String(value ?? ""),
    required,
    onChange: (e: { target: { value: string } }) => onChange(e.target.value),
  };
  switch (f.type) {
    case "select":
      input = (
        <select {...common}>
          {!f.required && <option value="">—</option>}
          {f.options?.map((o) => (
            <option key={o}>{o}</option>
          ))}
        </select>
      );
      break;
    case "domain":
      input = (
        <select {...common}>
          <option value="">Choose a domain</option>
          {ctx.domains.map((d) => (
            <option key={d}>{d}</option>
          ))}
        </select>
      );
      break;
    case "mailbox":
      input = (
        <>
          <input className="mono" list="mailcow-mailboxes" {...common} />
          <datalist id="mailcow-mailboxes">
            {ctx.mailboxes.map((m) => (
              <option key={m} value={m} />
            ))}
          </datalist>
        </>
      );
      break;
    case "textarea":
      input = <textarea className="mono" rows={6} {...common} />;
      break;
    case "number":
      input = <input type="number" {...common} />;
      break;
    case "email":
      input = <input type="email" className="mono" {...common} />;
      break;
    case "password":
      input = (
        <div className="mailcow-inline">
          <input
            type="password"
            autoComplete="new-password"
            placeholder={editing ? "Unchanged" : ""}
            {...common}
          />
          <button type="button" onClick={onGenerate}>
            Generate
          </button>
        </div>
      );
      break;
    default:
      input = (
        <input className={f.type === "list" ? "mono" : undefined} {...common} />
      );
  }
  return (
    <Field label={f.label} hint={f.hint}>
      {input as React.ReactElement}
    </Field>
  );
}

function DeleteDialog({
  ctx,
  kind,
  items,
  onClose,
  onDeleted,
}: {
  ctx: Ctx;
  kind: Kind;
  items: string[];
  onClose: () => void;
  onDeleted: (text: string) => void;
}) {
  const want = items.length === 1 ? items[0] : String(items.length);
  const [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function remove(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const res = await api<{ messages: Message[] }>(
        `${base(ctx.server)}/resources/${kind.id}/delete`,
        "POST",
        { items, confirm: kind.confirm ? typed : "" },
      );
      onDeleted(summary(res.messages) || "Deleted.");
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={`Delete ${items.length === 1 ? items[0] : items.length + " items"}?`}
      onClose={onClose}
    >
      <form onSubmit={remove}>
        <ErrorBox error={error} />
        <p>
          {kind.confirm
            ? `This removes ${items.length === 1 ? "it" : "them"} from mailcow with ${kind.id === "domain" ? "every mailbox and message in it" : "the mail stored there"}. It cannot be undone.`
            : `This removes ${items.length === 1 ? "it" : "them"} from mailcow.`}
        </p>
        {items.length > 1 && (
          <p className="mono muted">
            {items.slice(0, 12).join(", ")}
            {items.length > 12 ? "…" : ""}
          </p>
        )}
        {kind.confirm && (
          <Field label={`Type ${want} to confirm`}>
            <input
              className="mono"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              autoComplete="off"
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="danger"
            type="submit"
            disabled={busy || (kind.confirm && typed.trim() !== want)}
          >
            Delete
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ObjectView shows a settings or status object, with a JSON editor when
// mailcow can change it.
export function ObjectView({
  ctx,
  kind,
  forValue = "",
  title,
}: {
  ctx: Ctx;
  kind: Kind;
  forValue?: string;
  title?: string;
}) {
  const [value, setValue] = useState<unknown>(undefined),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [editing, setEditing] = useState(false);
  const needsFor = !!kind.for && !forValue;
  async function load() {
    if (needsFor) return setValue(undefined);
    setError("");
    try {
      setValue(await resources<unknown>(ctx.server, kind.id, forValue));
    } catch (e) {
      setValue(null);
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [ctx.server.id, kind.id, forValue]);
  const scalars =
    value && typeof value === "object" && !Array.isArray(value)
      ? Object.entries(value as Row).filter(
          ([k, v]) =>
            (typeof v !== "object" || v === null) &&
            !/pass|secret|key$/i.test(k),
        )
      : [];
  return (
    <Panel
      title={title ?? kind.title}
      action={
        <div className="toolbar mailcow-actions">
          <button
            className="icon-button"
            aria-label={"Reload " + kind.title}
            onClick={() => void load()}
          >
            <RefreshCw size={16} />
          </button>
          {kind.edit && !needsFor && value !== undefined && (
            <button onClick={() => setEditing(true)}>
              <Pencil size={16} />
              Edit
            </button>
          )}
        </div>
      }
    >
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {needsFor && <p className="muted">Choose a {kind.for} above.</p>}
      {value === undefined && !needsFor && <p className="muted">Loading…</p>}
      {scalars.length > 0 && (
        <dl className="facts">
          {scalars.map(([k, v]) => (
            <div key={k}>
              <dt>{k.replace(/_/g, " ")}</dt>
              <dd className="mono">
                {v === "" || v === null ? "—" : String(v)}
              </dd>
            </div>
          ))}
        </dl>
      )}
      {value !== undefined && value !== null && (
        <details className="mailcow-details">
          <summary>All fields</summary>
          <pre className="mailcow-json">{JSON.stringify(value, null, 2)}</pre>
        </details>
      )}
      {editing && (
        <JsonEdit
          ctx={ctx}
          kind={kind}
          items={forValue ? [forValue] : kind.id === "fail2ban" ? ["none"] : []}
          start={value}
          onClose={() => setEditing(false)}
          onSaved={(t) => {
            setEditing(false);
            setNotice(t);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function JsonEdit({
  ctx,
  kind,
  items,
  start,
  onClose,
  onSaved,
}: {
  ctx: Ctx;
  kind: Kind;
  items: string[];
  start: unknown;
  onClose: () => void;
  onSaved: (text: string) => void;
}) {
  const [text, setText] = useState(() =>
    JSON.stringify(
      start && typeof start === "object" && !Array.isArray(start)
        ? Object.fromEntries(
            Object.entries(start as Row).filter(
              ([, v]) => typeof v !== "object" || v === null,
            ),
          )
        : {},
      null,
      2,
    ),
  );
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const attr = JSON.parse(text);
      const res = await api<{ messages: Message[] }>(
        `${base(ctx.server)}/resources/${kind.id}/edit`,
        "POST",
        { items, attr },
      );
      onSaved(summary(res.messages) || "Saved.");
    } catch (e) {
      setError(
        e instanceof SyntaxError ? "Fix the JSON: " + e.message : message(e),
      );
      setBusy(false);
    }
  }
  return (
    <Modal title={"Edit " + kind.title.toLowerCase()} onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field
          label="Attributes (JSON)"
          hint="Only the attributes you keep are sent; mailcow keeps the others."
        >
          <textarea
            className="mono"
            rows={16}
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Sub-sections switch between the kinds a tab holds.
export function SubNav({
  label,
  items,
  active,
  onChange,
}: {
  label: string;
  items: { id: string; title: string }[];
  active: string;
  onChange: (id: string) => void;
}) {
  return (
    <div className="segmented mailcow-subnav" role="group" aria-label={label}>
      {items.map((i) => (
        <button
          key={i.id}
          type="button"
          aria-pressed={i.id === active}
          onClick={() => onChange(i.id)}
        >
          {i.title}
        </button>
      ))}
    </div>
  );
}

// ForPicker chooses the domain or mailbox a kind is read for.
export function ForPicker({
  ctx,
  type,
  value,
  onChange,
}: {
  ctx: Ctx;
  type: "domain" | "mailbox";
  value: string;
  onChange: (v: string) => void;
}) {
  const list = type === "domain" ? ctx.domains : ctx.mailboxes;
  return (
    <label className="mailcow-for">
      <span>{type === "domain" ? "Domain" : "Mailbox"}</span>
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Choose…</option>
        {list.map((d) => (
          <option key={d}>{d}</option>
        ))}
      </select>
    </label>
  );
}

// KindSection shows one kind: a list or an object, read for a domain or
// mailbox when it needs one.
export function KindSection({ ctx, kind }: { ctx: Ctx; kind: Kind }) {
  const [forValue, setFor] = useState("");
  useEffect(() => setFor(""), [kind.id, ctx.server.id]);
  return (
    <>
      {kind.for && (
        <ForPicker
          ctx={ctx}
          type={kind.for}
          value={forValue}
          onChange={setFor}
        />
      )}
      {kind.object ? (
        <ObjectView ctx={ctx} kind={kind} forValue={forValue} />
      ) : (
        <ResourceView ctx={ctx} kind={kind} forValue={forValue} />
      )}
    </>
  );
}
