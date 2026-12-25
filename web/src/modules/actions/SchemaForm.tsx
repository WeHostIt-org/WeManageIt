import { useEffect, useState } from "react";
import { Plus, X } from "lucide-react";
import { api, failure, message, type ResourcePage } from "../../lib/api";
import { isReference, ReferenceButton } from "../connections/SecretReference";

// InputSchema is the subset of JSON Schema an Action's inputs use.
export type InputSchema = {
  type?: "string" | "number" | "integer" | "boolean" | "object" | "array";
  title?: string;
  description?: string;
  default?: unknown;
  enum?: unknown[];
  format?: string;
  minimum?: number;
  maximum?: number;
  minLength?: number;
  maxLength?: number;
  pattern?: string;
  properties?: Record<string, InputSchema>;
  required?: string[];
  items?: InputSchema;
  "x-wmi-order"?: string[];
  "x-wmi-resource"?: string;
  "x-wmi-inferred"?: boolean;
  "x-wmi-main"?: boolean;
};
export type Values = Record<string, unknown>;

// names lists an object's inputs in order.
export function names(s?: InputSchema | null) {
  const props = Object.keys(s?.properties ?? {});
  const order = (s?.["x-wmi-order"] ?? []).filter((n) => props.includes(n));
  return [...order, ...props.filter((n) => !order.includes(n)).sort()];
}
export const hasInputs = (s?: InputSchema | null) =>
  Object.keys(s?.properties ?? {}).length > 0;

// defaults fills an object's default values.
export function defaults(s?: InputSchema | null, base: Values = {}): Values {
  const out: Values = { ...base };
  for (const n of names(s)) {
    const p = s!.properties![n];
    if (out[n] === undefined && p.default !== undefined) out[n] = p.default;
    if (p.type === "object" && out[n] && typeof out[n] === "object")
      out[n] = defaults(p, out[n] as Values);
  }
  return out;
}

// missing lists required inputs without values, for the form to flag.
export function missing(
  s?: InputSchema | null,
  v: Values = {},
  path = "",
): string[] {
  const out: string[] = [];
  for (const n of names(s)) {
    const p = s!.properties![n];
    const value = v[n];
    const label = path ? path + "." + n : n;
    if (
      (value === undefined || value === "" || value === null) &&
      s!.required?.includes(n)
    )
      out.push(label);
    if (p.type === "object" && value && typeof value === "object")
      out.push(...missing(p, value as Values, label));
  }
  return out;
}

// Options for pickers: Shared configuration names, resources by kind, or
// connection resources of a type (connection:<type>) in the selected
// automation workspace.
const cache = new Map<string, Promise<{ id: string; name: string }[]>>();
let pickerWorkspace = "";
// pickerWorkspaceId is the automation workspace selected in the sidebar.
export const pickerWorkspaceId = () =>
  pickerWorkspace || "00000000-0000-4000-8000-000000000001";
export function setPickerWorkspace(id: string) {
  if (id === pickerWorkspace) return;
  pickerWorkspace = id;
  for (const k of [...cache.keys()])
    if (k.startsWith("connection:")) cache.delete(k);
}
function options(kind: string) {
  if (!cache.has(kind))
    cache.set(
      kind,
      kind === "secret"
        ? api<{ name: string }[]>("/stack-values").then((l) =>
            l.map((v) => ({ id: v.name, name: v.name })),
          )
        : kind.startsWith("connection:")
          ? api<{ name: string }[]>(
              `/connection-resources?type=${encodeURIComponent(kind.slice(11))}` +
                (pickerWorkspace ? "&workspaceId=" + pickerWorkspace : ""),
            ).then((l) => l.map((r) => ({ id: r.name, name: r.name })))
          : api<ResourcePage>(`/resources?kind=${kind}&limit=500`).then((p) =>
              p.items.map((r) => ({ id: r.id, name: r.name })),
            ),
    );
  return cache.get(kind)!;
}
function Picker({
  kind,
  value,
  label,
  onChange,
}: {
  kind: string;
  value: unknown;
  label: string;
  onChange: (v: string) => void;
}) {
  const [list, setList] = useState<{ id: string; name: string }[] | null>(null);
  useEffect(() => {
    void options(kind)
      .then(setList)
      .catch(() => setList([]));
  }, [kind]);
  // A secret input may also be an OpenBao reference, read when it runs.
  if (kind === "secret" && isReference(value))
    return (
      <span className="sr-field">
        <code aria-label={label}>{value}</code>
        <ReferenceButton
          label="Change"
          value={value}
          workspaceId={pickerWorkspaceId()}
          onPick={onChange}
        />
        <button
          type="button"
          className="icon-button"
          aria-label={"Clear " + label}
          onClick={() => onChange("")}
        >
          <X size={16} />
        </button>
      </span>
    );
  const select = (
    <select
      aria-label={label}
      value={typeof value === "string" ? value : ""}
      onChange={(e) => onChange(e.target.value)}
    >
      <option value="">
        {kind === "secret"
          ? "Choose a shared secret"
          : kind.startsWith("connection:")
            ? "Choose a " + kind.slice(11) + " resource"
            : "Choose a " + kind}
      </option>
      {(list ?? []).map((o) => (
        <option key={o.id} value={o.id}>
          {o.name}
        </option>
      ))}
    </select>
  );
  return kind === "secret" ? (
    <span className="sr-field">
      {select}
      <ReferenceButton
        label="OpenBao Secret"
        workspaceId={pickerWorkspaceId()}
        onPick={onChange}
      />
    </span>
  ) : (
    select
  );
}

// FileInput uploads a file into the workspace's storage and passes its
// reference ({ s3: key }) as the input.
function FileInput({
  label,
  value,
  onChange,
}: {
  label: string;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const [state, setState] = useState("");
  const ref = value as { s3?: string } | undefined;
  return (
    <span className="file-input">
      <input
        type="file"
        aria-label={label}
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (!f) return;
          setState("Uploading…");
          const key = `uploads/${Date.now()}-${f.name.replace(/[^A-Za-z0-9._-]/g, "_")}`;
          fetch(
            `/api/workspaces/${pickerWorkspaceId()}/storage/file?key=${encodeURIComponent(key)}`,
            {
              method: "PUT",
              credentials: "same-origin",
              headers: {
                "X-WMI-Request": "1",
                "Content-Type": f.type || "application/octet-stream",
              },
              body: f,
            },
          )
            .then(async (res) => {
              const out = await res.json().catch(() => ({}));
              if (!res.ok)
                throw failure(out.error || res.statusText, out, res.headers);
              onChange(out);
              setState("");
            })
            .catch((err) => setState(message(err)));
        }}
      />
      <small className="muted">
        {state ||
          (ref?.s3
            ? `Stored as ${ref.s3}`
            : "Uploaded to the workspace's storage")}
      </small>
    </span>
  );
}

export function Input({
  name,
  schema,
  value,
  required,
  onChange,
}: {
  name: string;
  schema: InputSchema;
  value: unknown;
  required: boolean;
  onChange: (v: unknown) => void;
}) {
  const label = (schema.title || name) + (required ? " *" : "");
  const control = (() => {
    if (schema["x-wmi-resource"])
      return (
        <Picker
          kind={schema["x-wmi-resource"]}
          value={value}
          label={label}
          onChange={(v) => onChange(v || undefined)}
        />
      );
    if (schema.format === "file")
      return <FileInput label={label} value={value} onChange={onChange} />;
    if (schema.enum?.length)
      return (
        <select
          aria-label={label}
          value={value === undefined ? "" : JSON.stringify(value)}
          onChange={(e) =>
            onChange(e.target.value ? JSON.parse(e.target.value) : undefined)
          }
        >
          <option value="">Choose…</option>
          {schema.enum.map((o) => (
            <option key={JSON.stringify(o)} value={JSON.stringify(o)}>
              {String(o)}
            </option>
          ))}
        </select>
      );
    switch (schema.type) {
      case "boolean":
        return (
          <label className="check">
            <input
              type="checkbox"
              aria-label={label}
              checked={value === true}
              onChange={(e) => onChange(e.target.checked)}
            />
            {schema.title || name}
          </label>
        );
      case "number":
      case "integer":
        return (
          <input
            type="number"
            aria-label={label}
            step={schema.type === "integer" ? 1 : "any"}
            min={schema.minimum}
            max={schema.maximum}
            value={typeof value === "number" ? value : ""}
            onChange={(e) =>
              onChange(
                e.target.value === "" ? undefined : Number(e.target.value),
              )
            }
          />
        );
      case "object":
        return (
          <fieldset className="schema-object">
            <legend>{label}</legend>
            <SchemaFields
              schema={schema}
              value={(value as Values) ?? {}}
              onChange={(v) => onChange(v)}
            />
          </fieldset>
        );
      case "array": {
        const list = Array.isArray(value) ? value : [];
        const item = schema.items ?? { type: "string" };
        return (
          <fieldset className="schema-list">
            <legend>{label}</legend>
            {list.map((v, i) => (
              <div className="schema-list-row" key={i}>
                <Input
                  name={`${name} ${i + 1}`}
                  schema={item}
                  value={v}
                  required={false}
                  onChange={(next) => {
                    const copy = [...list];
                    copy[i] = next;
                    onChange(copy);
                  }}
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Remove ${name} ${i + 1}`}
                  onClick={() => onChange(list.filter((_, j) => j !== i))}
                >
                  <X size={16} />
                </button>
              </div>
            ))}
            <button
              type="button"
              onClick={() =>
                onChange([
                  ...list,
                  item.type === "object"
                    ? {}
                    : item.type === "number" || item.type === "integer"
                      ? 0
                      : item.type === "boolean"
                        ? false
                        : "",
                ])
              }
            >
              <Plus size={16} />
              Add to {schema.title || name}
            </button>
          </fieldset>
        );
      }
    }
    const text =
      typeof value === "string"
        ? value
        : value === undefined
          ? ""
          : String(value);
    const set = (v: string) => onChange(v === "" ? undefined : v);
    if (schema.format === "textarea" || schema.format === "code")
      return (
        <textarea
          aria-label={label}
          className={schema.format === "code" ? "actions-arguments" : ""}
          rows={4}
          value={text}
          onChange={(e) => set(e.target.value)}
        />
      );
    const type =
      {
        date: "date",
        "date-time": "datetime-local",
        time: "time",
        email: "email",
        uri: "url",
        password: "password",
      }[schema.format ?? ""] ?? "text";
    return (
      <input
        type={type}
        aria-label={label}
        value={text}
        maxLength={schema.maxLength}
        onChange={(e) => set(e.target.value)}
      />
    );
  })();
  if (
    (schema.type === "object" && schema.format !== "file") ||
    schema.type === "array" ||
    schema.type === "boolean"
  )
    return (
      <div className="field">
        {control}
        {schema.description && <small>{schema.description}</small>}
      </div>
    );
  return (
    <div className="field">
      <label>
        <span className="field-label">{label}</span>
        {control}
      </label>
      {schema.description && <small>{schema.description}</small>}
    </div>
  );
}

function SchemaFields({
  schema,
  value,
  onChange,
}: {
  schema: InputSchema;
  value: Values;
  onChange: (v: Values) => void;
}) {
  return (
    <>
      {names(schema).map((n) => (
        <Input
          key={n}
          name={n}
          schema={schema.properties![n]}
          value={value[n]}
          required={schema.required?.includes(n) ?? false}
          onChange={(v) => {
            const next = { ...value };
            if (v === undefined) delete next[n];
            else next[n] = v;
            onChange(next);
          }}
        />
      ))}
    </>
  );
}

// SchemaForm is the generated form for an Action's inputs, with the same
// values as JSON. Inputs the schema does not declare stay in the JSON.
export default function SchemaForm({
  schema,
  value,
  onChange,
}: {
  schema?: InputSchema | null;
  value: Values;
  onChange: (v: Values) => void;
}) {
  const [json, setJson] = useState(!hasInputs(schema)),
    [text, setText] = useState(JSON.stringify(value, null, 2)),
    [error, setError] = useState("");
  useEffect(() => {
    if (!json) setText(JSON.stringify(value, null, 2));
  }, [value, json]);
  const gaps = missing(schema, value);
  return (
    <div className="schema-form">
      {hasInputs(schema) && (
        <div className="segmented" role="group" aria-label="Inputs view">
          <button
            type="button"
            aria-pressed={!json}
            onClick={() => {
              if (json) {
                try {
                  onChange(JSON.parse(text || "{}"));
                  setError("");
                } catch {
                  setError("Fix the JSON before switching to the form");
                  return;
                }
              }
              setJson(false);
            }}
          >
            Form
          </button>
          <button
            type="button"
            aria-pressed={json}
            onClick={() => setJson(true)}
          >
            JSON
          </button>
        </div>
      )}
      {json ? (
        <label className="field">
          <span className="field-label">Arguments (JSON)</span>
          <textarea
            className="actions-arguments"
            rows={6}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              try {
                const v = JSON.parse(e.target.value || "{}");
                if (!v || typeof v !== "object" || Array.isArray(v))
                  throw new Error();
                setError("");
                onChange(v);
              } catch {
                setError("Arguments must be a JSON object");
              }
            }}
          />
        </label>
      ) : (
        <SchemaFields schema={schema!} value={value} onChange={onChange} />
      )}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {!json && gaps.length > 0 && (
        <p className="muted small">Required: {gaps.join(", ")}</p>
      )}
    </div>
  );
}
