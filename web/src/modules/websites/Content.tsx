import { Enlargeable } from "../../components/DiagramViewer";
import { Button } from "../../components/Button";
import { PageStar } from "../../components/QuickAccessStar";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  ArrowDown,
  ArrowUp,
  FileJson,
  Lock,
  Plus,
  RotateCcw,
  Search,
  Trash2,
} from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import RowMenu from "../../components/RowMenu";
import { api, message } from "../../lib/api";
import { targetTitle } from "../../lib/target";
import { Empty, ErrorBox, Modal } from "../../components/ui";
import type { Site } from "./Sites";
import {
  imageSource,
  type Asset,
  type DraftAsset,
  type SiteAssets,
} from "./Assets";

// Images lets image fields show and choose the site's images.
const Images = createContext<{ site: Site | null; assets: Asset[] }>({
  site: null,
  assets: [],
});

export type FieldSchema = {
  key: string;
  label: string;
  type:
    | "text"
    | "longtext"
    | "number"
    | "boolean"
    | "url"
    | "image"
    | "enum"
    | "object"
    | "list"
    | "json";
  help?: string;
  options?: string[];
  title?: string;
  fields?: FieldSchema[];
  item?: FieldSchema;
  readOnly?: boolean;
};
export type ContentFile = {
  path: string;
  label: string;
  schema: FieldSchema;
  value: unknown;
  source: string;
  error?: string;
};
export type SiteContent = {
  commit: string;
  branch: string;
  files: ContentFile[];
  schema: boolean;
};
export type Operation = {
  op: "set" | "insert" | "remove";
  path: string;
  pointer: string;
  value?: unknown;
  base?: unknown;
};
export type Change = {
  path: string;
  pointer: string;
  op: Operation["op"] | "image" | "code";
  before: unknown;
  after: unknown;
  changed: boolean;
};
export type Draft = {
  baseCommit: string;
  headCommit: string;
  version: number;
  operations: Operation[];
  updatedBy: string;
  updatedAt: string | null;
  files: { path: string; source: string; value: unknown }[];
  changes: Change[];
  assets?: DraftAsset[];
  code?: DraftAsset[];
};

type Json = null | boolean | number | string | Json[] | { [k: string]: Json };
const token = (k: string | number) =>
  String(k).replaceAll("~", "~0").replaceAll("/", "~1");
const tokens = (pointer: string) =>
  pointer
    .split("/")
    .slice(1)
    .map((t) => t.replaceAll("~1", "/").replaceAll("~0", "~"));
export function getAt(doc: unknown, pointer: string): unknown {
  let cur = doc as Json;
  for (const t of tokens(pointer)) {
    if (cur === null || typeof cur !== "object") return undefined;
    cur = Array.isArray(cur) ? cur[Number(t)] : cur[t];
  }
  return cur;
}
// Returns a copy of doc with one operation applied.
function applyOp(doc: unknown, op: Operation): unknown {
  const parts = tokens(op.pointer);
  const root = structuredClone(doc) as Json;
  let parent = root as Json;
  for (const t of parts.slice(0, -1))
    parent = Array.isArray(parent)
      ? (parent as Json[])[Number(t)]
      : (parent as Record<string, Json>)[t];
  const last = parts[parts.length - 1];
  if (Array.isArray(parent)) {
    const i = last === "-" ? parent.length : Number(last);
    if (op.op === "insert") parent.splice(i, 0, op.value as Json);
    else if (op.op === "remove") parent.splice(i, 1);
    else parent[i] = op.value as Json;
  } else if (parent && typeof parent === "object") {
    if (op.op === "remove") delete parent[last];
    else parent[last] = op.value as Json;
  }
  return root;
}

// An empty value of a field's type, for new records.
function blankFor(f: FieldSchema): Json {
  switch (f.type) {
    case "number":
      return 0;
    case "boolean":
      return false;
    case "object":
      return Object.fromEntries(
        (f.fields ?? []).map((x) => [x.key, blankFor(x)]),
      );
    case "list":
      return [];
    case "json":
      return null;
    case "enum":
      return f.options?.[0] ?? "";
    default:
      return "";
  }
}
const display = (v: unknown) =>
  v === undefined || v === null
    ? "empty"
    : typeof v === "string"
      ? v || "empty"
      : JSON.stringify(v);

type Save = "saved" | "saving" | "unsaved" | "failed";

// Content edits a site's content files in forms. Changes collect in the
// site's shared draft, saved as you type; nothing is published here.
export default function Content({
  site,
  onReview,
  file: focus,
}: {
  site: Site;
  onReview?: () => void;
  // file is a content file to open first.
  file?: string;
}) {
  const [content, setContent] = useState<SiteContent | null>(null),
    [values, setValues] = useState<Record<string, unknown>>({}),
    [ops, setOps] = useState<Operation[]>([]),
    [version, setVersion] = useState(0),
    [base, setBase] = useState(""),
    [head, setHead] = useState(""),
    [updatedBy, setUpdatedBy] = useState(""),
    [file, setFile] = useState(""),
    [save, setSave] = useState<Save>("saved"),
    [error, setError] = useState(""),
    [conflict, setConflict] = useState(false),
    [confirm, setConfirm] = useState(false),
    [loading, setLoading] = useState(true);
  const timer = useRef<number>(undefined),
    latest = useRef({ ops, version, base });
  latest.current = { ops, version, base };

  const [images, setImages] = useState<Asset[]>([]);
  useEffect(() => {
    // Images load after the form; fields work without them.
    api<SiteAssets>(`/websites/sites/${site.id}/assets`)
      .then((a) => setImages(a.assets))
      .catch(() => setImages([]));
  }, [site.id]);
  async function load() {
    setLoading(true);
    try {
      const [c, d] = await Promise.all([
        api<SiteContent>(`/websites/sites/${site.id}/content`),
        api<Draft>(`/websites/sites/${site.id}/draft`),
      ]);
      const v: Record<string, unknown> = {};
      for (const f of c.files) v[f.path] = f.value;
      for (const f of d.files) v[f.path] = f.value;
      setContent(c);
      setValues(v);
      setOps(d.operations);
      setVersion(d.version);
      setBase(d.baseCommit);
      setHead(d.headCommit);
      setUpdatedBy(d.updatedBy);
      setFile((old) =>
        focus && c.files.some((f) => f.path === focus)
          ? focus
          : c.files.some((f) => f.path === old)
            ? old
            : (c.files[0]?.path ?? ""),
      );
      setSave("saved");
      setConflict(false);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
    return () => window.clearTimeout(timer.current);
  }, [site.id]);

  async function persist() {
    const { ops, version, base } = latest.current;
    setSave("saving");
    try {
      const d = await api<Draft>(`/websites/sites/${site.id}/draft`, "PUT", {
        version,
        baseCommit: base,
        operations: ops,
      });
      setVersion(d.version);
      setHead(d.headCommit);
      setUpdatedBy(d.updatedBy);
      // Keep edits made while this save was in flight.
      setSave(latest.current.ops === ops ? "saved" : "unsaved");
      if (latest.current.ops !== ops) schedule();
      setError("");
    } catch (e) {
      setSave("failed");
      const text = message(e);
      if (text.includes("Someone else changed")) setConflict(true);
      setError(text);
    }
  }
  function schedule() {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => void persist(), 700);
  }
  function change(op: Operation) {
    if (conflict) return;
    setValues((v) => ({ ...v, [op.path]: applyOp(v[op.path], op) }));
    setOps((list) => {
      // A value set back to what is live is no longer a change, unless
      // records in the file moved and pointers no longer line up.
      const moved = list.some((o) => o.path === op.path && o.op !== "set");
      const live = content?.files.find((f) => f.path === op.path)?.value;
      if (
        op.op === "set" &&
        !moved &&
        JSON.stringify(getAt(live, op.pointer)) === JSON.stringify(op.value)
      )
        return list.filter(
          (o) => !(o.path === op.path && o.pointer === op.pointer),
        );
      const last = list[list.length - 1];
      // Typing into one field updates its pending change.
      if (
        op.op === "set" &&
        last?.op === "set" &&
        last.path === op.path &&
        last.pointer === op.pointer
      )
        return [...list.slice(0, -1), { ...op, base: last.base }];
      return [...list, op];
    });
    setSave("unsaved");
    schedule();
  }
  async function discardFile(path: string) {
    if (
      !(await confirmAction({
        title: `Discard Changes to “${path}”?`,
        body: `${changedPaths[path]} unpublished change${changedPaths[path] === 1 ? "" : "s"} to this file on ${site.name} are removed for everyone. The live site is not affected.`,
        confirmLabel: "Discard Changes",
        danger: true,
      }))
    )
      return;
    // Edits made while the question was open are kept.
    const kept = latest.current.ops.filter((o) => o.path !== path);
    setOps(kept);
    latest.current = { ...latest.current, ops: kept };
    const original = content?.files.find((f) => f.path === path)?.value;
    setValues((v) => ({ ...v, [path]: original }));
    await persist();
  }
  async function discardAll() {
    try {
      await api(`/websites/sites/${site.id}/draft`, "DELETE");
      setConfirm(false);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function rebase() {
    try {
      await api<Draft>(`/websites/sites/${site.id}/draft/rebase`, "POST", {
        version,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }

  const changedPaths = useMemo(() => {
    const out: Record<string, number> = {};
    for (const o of ops) out[o.path] = (out[o.path] ?? 0) + 1;
    return out;
  }, [ops]);
  const live = useMemo(() => {
    const out: Record<string, unknown> = {};
    for (const f of content?.files ?? []) out[f.path] = f.value;
    return out;
  }, [content]);

  if (loading && !content)
    return (
      <LoadingPlaceholder label="Reading the site's content…" kind="detail" />
    );
  if (!content)
    return (
      <>
        <ContentHeader site={site} />
        <ErrorBox error={error} />
      </>
    );
  const current = content.files.find((f) => f.path === file);
  const total = ops.length;
  const status = {
    saved: total ? "Saved" : "No changes",
    saving: "Saving…",
    unsaved: "Unsaved changes",
    failed: "Not saved",
  }[save];
  return (
    <Images.Provider value={{ site, assets: images }}>
      <div className="content-editor">
        <ContentHeader
          site={site}
          meta={
            <>
              Draft on{" "}
              <code>
                {content.branch} @ {base.slice(0, 7)}
              </code>
              {" · "}
              {total
                ? `${total} unpublished change${total > 1 ? "s" : ""}`
                : "no changes"}
              {updatedBy && total ? ` · last edit by ${updatedBy}` : ""}
              {total > 0 && " · "}
              {(total > 0 || save !== "saved") && (
                <span
                  role="status"
                  className={
                    save === "failed" ? "save-state failed" : "save-state"
                  }
                >
                  {status}
                </span>
              )}
            </>
          }
          actions={
            <ActionGroup
              target={site.name}
              variant="header"
              main={
                onReview
                  ? [
                      {
                        label: `Review ${total || ""} Change${total === 1 ? "" : "s"}`,
                        primary: true,
                        disabled: !total || save !== "saved",
                        onSelect: onReview,
                      },
                    ]
                  : []
              }
              more={[
                {
                  label: "Discard Draft",
                  icon: RotateCcw,
                  danger: true,
                  disabled: !total || save === "saving",
                  reason: total ? undefined : "There are no changes",
                  onSelect: () => setConfirm(true),
                },
              ]}
            />
          }
        />
        <ErrorBox error={error} />
        {conflict && (
          <div className="notice notice-row">
            <span>
              Someone else saved this draft while you were editing. Reload to
              see their changes, then make yours again.
            </span>
            <button onClick={() => void load()}>Reload</button>
          </div>
        )}
        {total > 0 && head && base && head !== base && !conflict && (
          <div className="notice notice-row">
            <span>
              The site changed since this draft started ({base.slice(0, 7)} →{" "}
              {head.slice(0, 7)}). Move the draft to the latest version before
              publishing.
            </span>
            <Button busyLabel="Updating…" onClick={() => rebase()}>
              Update Draft
            </Button>
          </div>
        )}
        {content.files.length === 0 ? (
          <Empty title="No Content Files">
            {`No JSON files in ${site.contentDir} on ${content.branch}. Check the content directory in the site's connection, or move the site's content into files first.`}
          </Empty>
        ) : (
          <div className="content-layout">
            <nav className="content-files panel" aria-label="Content files">
              {content.files.map((f) => (
                <button
                  key={f.path}
                  aria-current={f.path === file ? "true" : undefined}
                  onClick={() => setFile(f.path)}
                >
                  <FileJson size={18} />
                  <span>
                    <strong>{f.label}</strong>
                    <small>{f.path}</small>
                  </span>
                  {changedPaths[f.path] ? (
                    <span
                      className="nav-count"
                      aria-label={`${changedPaths[f.path]} changes`}
                    >
                      {changedPaths[f.path]}
                    </span>
                  ) : null}
                </button>
              ))}
            </nav>
            {current && (
              <section
                className="panel content-form"
                aria-labelledby="content-file"
              >
                <div className="panel-heading">
                  <h2 id="content-file">{current.label}</h2>
                  <code className="muted">
                    {site.contentDir}/{current.path}
                  </code>
                  {changedPaths[current.path] ? (
                    <button onClick={() => void discardFile(current.path)}>
                      <RotateCcw size={16} />
                      Discard Changes to This File
                    </button>
                  ) : null}
                </div>
                {current.error ? (
                  <p className="error" role="alert">
                    {current.error}. Fix the file in the repository or edit it
                    as code.
                  </p>
                ) : (
                  <FieldEditor
                    field={current.schema}
                    pointer=""
                    value={values[current.path]}
                    live={live[current.path]}
                    changed={ops
                      .filter((o) => o.path === current.path)
                      .map((o) => o.pointer)}
                    onChange={(o) => change({ ...o, path: current.path })}
                    root
                  />
                )}
              </section>
            )}
          </div>
        )}
        {confirm && (
          <Modal
            title={`Discard the Draft of “${site.name}”?`}
            onClose={() => setConfirm(false)}
          >
            <p>
              All {total} unpublished change{total === 1 ? "" : "s"} on{" "}
              {site.name} are removed for everyone working on the site. The live
              site is not affected.
            </p>
            <div className="form-actions">
              <button onClick={() => setConfirm(false)}>Keep Editing</button>
              <button className="danger" onClick={() => void discardAll()}>
                Discard Draft
              </button>
            </div>
          </Modal>
        )}
      </div>
    </Images.Provider>
  );
}

function ContentHeader({
  site,
  meta,
  actions,
}: {
  site: Site;
  meta?: React.ReactNode;
  actions?: React.ReactNode;
}) {
  return (
    <div className="section-title content-title">
      <div>
        <div className="title-with-star">
          <h1>Content</h1>
          <PageStar />
        </div>
        <p>{meta ?? `The content files of ${site.name}.`}</p>
      </div>
      {actions && <div className="button-row">{actions}</div>}
    </div>
  );
}

type EditorProps = {
  field: FieldSchema;
  pointer: string;
  value: unknown;
  live: unknown;
  changed: string[];
  onChange: (op: Omit<Operation, "path">) => void;
  root?: boolean;
};

const isChanged = (changed: string[], pointer: string) =>
  changed.some((p) => p === pointer || p.startsWith(pointer + "/"));

function FieldEditor(props: EditorProps) {
  const { field, pointer, value, root } = props;
  if (field.type === "object")
    return root ? (
      <div className="content-fields">
        {(field.fields ?? []).map((f) => (
          <FieldEditor
            {...props}
            key={f.key}
            field={f}
            pointer={pointer + "/" + token(f.key)}
            value={(value as Record<string, unknown>)?.[f.key]}
            live={(props.live as Record<string, unknown>)?.[f.key]}
            root={false}
          />
        ))}
      </div>
    ) : (
      <fieldset className="content-group">
        <legend>
          {field.label}
          {isChanged(props.changed, pointer) && <ChangedTag />}
        </legend>
        {(field.fields ?? []).map((f) => (
          <FieldEditor
            {...props}
            key={f.key}
            field={f}
            pointer={pointer + "/" + token(f.key)}
            value={(value as Record<string, unknown>)?.[f.key]}
            live={(props.live as Record<string, unknown>)?.[f.key]}
          />
        ))}
      </fieldset>
    );
  if (field.type === "list" && field.item?.type === "object")
    return <RecordList {...props} />;
  if (field.type === "list") return <ScalarList {...props} />;
  return <Scalar {...props} />;
}

function ChangedTag() {
  return <span className="tag-changed">Changed</span>;
}
function ReadOnlyTag() {
  return (
    <span className="tag-read-only">
      <Lock size={12} aria-hidden />
      Read-Only
    </span>
  );
}

function Scalar({
  field,
  pointer,
  value,
  live,
  changed,
  onChange,
}: EditorProps) {
  const [text, setText] = useState(
    field.type === "json" ? JSON.stringify(value ?? null, null, 2) : "",
  );
  const [invalid, setInvalid] = useState("");
  const id = "f" + pointer.replaceAll(/[^A-Za-z0-9]/g, "-");
  const dirty = changed.includes(pointer);
  const set = (v: unknown) =>
    onChange({ op: "set", pointer, value: v, base: undefined });
  let input: React.ReactNode;
  switch (field.type) {
    case "longtext":
      input = (
        <textarea
          id={id}
          rows={Math.min(8, Math.max(3, String(value ?? "").length / 70 + 1))}
          value={String(value ?? "")}
          disabled={field.readOnly}
          onChange={(e) => set(e.target.value)}
        />
      );
      break;
    case "number":
      input = (
        <input
          id={id}
          type="number"
          step="any"
          value={value === null || value === undefined ? "" : Number(value)}
          disabled={field.readOnly}
          onChange={(e) => e.target.value !== "" && set(Number(e.target.value))}
        />
      );
      break;
    case "boolean":
      input = (
        <label className="content-check">
          <input
            id={id}
            type="checkbox"
            checked={Boolean(value)}
            disabled={field.readOnly}
            onChange={(e) => set(e.target.checked)}
          />
          {value ? "Yes" : "No"}
        </label>
      );
      break;
    case "enum":
      input = (
        <select
          id={id}
          value={String(value ?? "")}
          disabled={field.readOnly}
          onChange={(e) => set(e.target.value)}
        >
          {!field.options?.includes(String(value ?? "")) && (
            <option value={String(value ?? "")}>{display(value)}</option>
          )}
          {field.options?.map((o) => (
            <option key={o} value={o}>
              {o}
            </option>
          ))}
        </select>
      );
      break;
    case "json":
      input = (
        <textarea
          id={id}
          className="mono"
          rows={Math.min(10, text.split("\n").length + 1)}
          value={text}
          disabled={field.readOnly}
          onChange={(e) => {
            setText(e.target.value);
            try {
              const parsed = JSON.parse(e.target.value);
              setInvalid("");
              set(parsed);
            } catch {
              setInvalid("Not valid JSON yet; the last valid value is kept.");
            }
          }}
        />
      );
      break;
    case "image":
      input = (
        <ImageInput
          id={id}
          value={String(value ?? "")}
          readOnly={field.readOnly}
          onChange={set}
        />
      );
      break;
    default:
      input = (
        <input
          id={id}
          className={field.type === "url" ? "mono" : ""}
          value={String(value ?? "")}
          disabled={field.readOnly}
          onChange={(e) => set(e.target.value)}
        />
      );
  }
  return (
    <div className={"field content-field" + (dirty ? " is-changed" : "")}>
      <label htmlFor={id}>
        {field.label}
        {field.readOnly && <ReadOnlyTag />}
        {dirty && <ChangedTag />}
      </label>
      {input}
      {invalid && (
        <small className="error-text" role="alert">
          {invalid}
        </small>
      )}
      {field.help && <small>{field.help}</small>}
      {dirty && (
        <small className="was">
          Live: <span>{display(live)}</span>
        </small>
      )}
    </div>
  );
}

function ScalarList({ field, pointer, value, onChange, changed }: EditorProps) {
  const items = Array.isArray(value) ? value : [];
  const item = field.item ?? { key: "*", label: "Item", type: "text" };
  return (
    <fieldset className="content-group">
      <legend>
        {field.label}
        {isChanged(changed, pointer) && <ChangedTag />}
      </legend>
      {items.map((v, i) => (
        <div className="content-scalar-row" key={i}>
          <input
            aria-label={`${field.label} ${i + 1}`}
            value={typeof v === "string" ? v : JSON.stringify(v)}
            disabled={field.readOnly}
            onChange={(e) =>
              onChange({
                op: "set",
                pointer: `${pointer}/${i}`,
                value:
                  item.type === "number"
                    ? Number(e.target.value)
                    : e.target.value,
              })
            }
          />
          <button
            type="button"
            aria-label={`Remove ${field.label} ${i + 1}`}
            disabled={field.readOnly}
            onClick={() =>
              onChange({ op: "remove", pointer: `${pointer}/${i}` })
            }
          >
            <Trash2 size={16} aria-hidden="true" />
            Remove
          </button>
        </div>
      ))}
      <button
        disabled={field.readOnly}
        onClick={() =>
          onChange({
            op: "insert",
            pointer: `${pointer}/-`,
            value: blankFor(item),
          })
        }
      >
        <Plus size={16} />
        Add {item.label.toLowerCase()}
      </button>
    </fieldset>
  );
}

function RecordList(props: EditorProps) {
  const { field, pointer, value, live, changed, onChange } = props;
  const records = Array.isArray(value)
    ? (value as Record<string, unknown>[])
    : [];
  const liveRecords = Array.isArray(live)
    ? (live as Record<string, unknown>[])
    : [];
  const item = field.item!;
  const [query, setQuery] = useState(""),
    [open, setOpen] = useState<number | null>(null);
  const titleKey = field.title;
  const title = (r: Record<string, unknown>, i: number) =>
    (titleKey &&
      typeof r?.[titleKey] === "string" &&
      (r[titleKey] as string)) ||
    `${item.label} ${i + 1}`;
  const shown = records
    .map((r, i) => ({ r, i }))
    .filter(({ r, i }) =>
      title(r, i).toLowerCase().includes(query.toLowerCase()),
    );
  const summary = (item.fields ?? [])
    .filter(
      (f) => f.key !== titleKey && ["text", "enum", "number"].includes(f.type),
    )
    .slice(0, 2);
  function move(i: number, to: number) {
    const record = records[i];
    onChange({ op: "remove", pointer: `${pointer}/${i}` });
    onChange({ op: "insert", pointer: `${pointer}/${to}`, value: record });
    setOpen(to);
  }
  return (
    <section className="content-records" aria-label={field.label}>
      <div className="content-records-head">
        <h3>
          {field.label} <span className="muted">{records.length}</span>
          {isChanged(changed, pointer) && <ChangedTag />}
        </h3>
        {records.length > 8 && (
          <label className="content-search">
            <Search size={16} />
            <span className="sr-only">Find {field.label.toLowerCase()}</span>
            <input
              type="search"
              placeholder={`Find ${field.label.toLowerCase()}`}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
        )}
        <button
          disabled={field.readOnly}
          onClick={() => {
            onChange({
              op: "insert",
              pointer: `${pointer}/-`,
              value: blankFor(item),
            });
            setOpen(records.length);
            setQuery("");
          }}
        >
          <Plus size={18} />
          Add {item.label === "Item" ? "Record" : item.label.toLowerCase()}
        </button>
      </div>
      <ul className="content-record-list">
        {shown.map(({ r, i }) => {
          const p = `${pointer}/${i}`,
            expanded = open === i;
          return (
            <li key={i} className={expanded ? "open" : undefined}>
              <div className="content-record-row">
                <button
                  className="content-record-toggle"
                  aria-expanded={expanded}
                  onClick={() => setOpen(expanded ? null : i)}
                >
                  <strong>{title(r, i)}</strong>
                  {summary.map((f) => (
                    <span key={f.key} className="muted">
                      {display(r?.[f.key])}
                    </span>
                  ))}
                  {isChanged(changed, p) && <ChangedTag />}
                </button>
                <div className="content-record-actions">
                  <RowMenu
                    label={title(r, i)}
                    actions={[
                      {
                        label: "Move Up",
                        icon: ArrowUp,
                        disabled: i === 0 || field.readOnly,
                        onSelect: () => move(i, i - 1),
                      },
                      {
                        label: "Move Down",
                        icon: ArrowDown,
                        disabled: i === records.length - 1 || field.readOnly,
                        onSelect: () => move(i, i + 1),
                      },
                      {
                        label: "Remove",
                        icon: Trash2,
                        danger: true,
                        disabled: field.readOnly,
                        onSelect: async () => {
                          if (
                            !(await confirmAction({
                              title: targetTitle("Remove", {
                                kind:
                                  item.label === "Item" ? "Record" : item.label,
                                names: [title(r, i)],
                              }),
                              body: `It is taken out of ${field.label} in the draft. The live site changes when the draft is published.`,
                              confirmLabel: "Remove",
                              danger: true,
                            }))
                          )
                            return;
                          onChange({ op: "remove", pointer: p });
                          setOpen(null);
                        },
                      },
                    ]}
                  />
                </div>
              </div>
              {expanded && (
                <div className="content-record-form">
                  {(item.fields ?? []).map((f) => (
                    <FieldEditor
                      {...props}
                      key={f.key}
                      field={f}
                      pointer={`${p}/${token(f.key)}`}
                      value={r?.[f.key]}
                      live={liveRecords[i]?.[f.key]}
                      root={false}
                    />
                  ))}
                </div>
              )}
            </li>
          );
        })}
        {shown.length === 0 && (
          <li className="muted content-empty">
            {records.length
              ? `Nothing matches “${query}”.`
              : `No ${field.label.toLowerCase()} yet.`}
          </li>
        )}
      </ul>
    </section>
  );
}

// ImageInput shows the image a field names and lets editors pick another
// of the site's images or type a path.
function ImageInput({
  id,
  value,
  readOnly,
  onChange,
}: {
  id: string;
  value: string;
  readOnly?: boolean;
  onChange: (v: string) => void;
}) {
  const { site, assets } = useContext(Images);
  const [picking, setPicking] = useState(false),
    [query, setQuery] = useState("");
  const current = assets.find((a) => a.url === value || a.path === value);
  return (
    <div className="image-input">
      {site && current ? (
        <Enlargeable
          src={imageSource(site, current.path, current.draft)}
          alt=""
          name={current.path}
          width={104}
          height={65}
        />
      ) : (
        <span className="image-missing" aria-hidden="true" />
      )}
      <div className="image-input-fields">
        <input
          id={id}
          className="mono"
          value={value}
          disabled={readOnly}
          onChange={(e) => onChange(e.target.value)}
        />
        {!readOnly && assets.length > 0 && (
          <button type="button" onClick={() => setPicking(true)}>
            Choose Image
          </button>
        )}
        {value && !current && assets.length > 0 && (
          <small className="muted">Not one of the site's images.</small>
        )}
      </div>
      {picking && site && (
        <Modal title="Choose an Image" onClose={() => setPicking(false)} wide>
          <label className="content-search">
            <Search size={16} />
            <span className="sr-only">Find images</span>
            <input
              type="search"
              autoFocus
              placeholder="Find images"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          <div className="asset-grid picker-grid">
            {assets
              .filter((a) => a.path.toLowerCase().includes(query.toLowerCase()))
              .map((a) => (
                <button
                  key={a.path}
                  className="asset-card"
                  aria-pressed={a === current}
                  onClick={() => {
                    onChange(a.url);
                    setPicking(false);
                  }}
                >
                  <img
                    src={imageSource(site, a.path, a.draft)}
                    alt=""
                    width={160}
                    height={100}
                    loading="lazy"
                  />
                  <span>
                    <strong>{a.path.split("/").pop()}</strong>
                    <small>{a.url}</small>
                  </span>
                </button>
              ))}
          </div>
        </Modal>
      )}
    </div>
  );
}
