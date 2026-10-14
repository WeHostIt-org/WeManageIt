// Inputs for a plugin's manifest fields: its setup panel, the questions an
// action asks, a form's fields and a table's filters.
import { useEffect, useId, useState } from "react";
import { api, message, type Environment } from "../../lib/api";
import type { Field } from "./types";

export type Values = Record<string, string>;

export function initial(fields: Field[] | null | undefined, base: Values = {}) {
  const out: Values = {};
  for (const f of fields ?? []) {
    if (base[f.id] !== undefined) out[f.id] = base[f.id];
    else if (f.default !== undefined && f.default !== null)
      out[f.id] = String(f.default);
    else out[f.id] = f.type === "boolean" ? "false" : "";
  }
  return out;
}

// missing names the first required field without a value.
export function missing(
  fields: Field[] | null | undefined,
  v: Values,
  saved: string[] = [],
) {
  return (fields ?? []).find(
    (f) =>
      f.required &&
      f.type !== "boolean" &&
      !(v[f.id] ?? "").trim() &&
      !(f.type === "secret" && saved.includes(f.id)),
  );
}

// toArgs gives handlers numbers and booleans as such.
export function toArgs(fields: Field[] | null | undefined, v: Values) {
  const out: Record<string, unknown> = {};
  for (const f of fields ?? []) {
    const raw = v[f.id] ?? "";
    if (f.type === "number") out[f.id] = raw === "" ? null : Number(raw);
    else if (f.type === "boolean") out[f.id] = raw === "true";
    else out[f.id] = raw;
  }
  return out;
}

export function FieldInputs({
  fields,
  values,
  onChange,
  saved = [],
  inline = false,
}: {
  fields: Field[];
  values: Values;
  onChange: (v: Values) => void;
  saved?: string[];
  inline?: boolean;
}) {
  return (
    <div className={inline ? "plugin-fields inline" : "plugin-fields"}>
      {fields.map((f) => (
        <FieldInput
          key={f.id}
          field={f}
          value={values[f.id] ?? ""}
          saved={saved.includes(f.id)}
          onChange={(v) => onChange({ ...values, [f.id]: v })}
        />
      ))}
    </div>
  );
}

function FieldInput({
  field: f,
  value,
  saved,
  onChange,
}: {
  field: Field;
  value: string;
  saved: boolean;
  onChange: (v: string) => void;
}) {
  const id = useId();
  const hint = f.hint ? id + "-hint" : undefined;
  if (f.type === "boolean")
    return (
      <div className="field plugin-check">
        <label htmlFor={id}>
          <input
            id={id}
            type="checkbox"
            checked={value === "true"}
            aria-describedby={hint}
            onChange={(e) => onChange(e.target.checked ? "true" : "false")}
          />
          {f.label}
        </label>
        {f.hint && <small id={hint}>{f.hint}</small>}
      </div>
    );
  if (f.type === "agent")
    return <AgentInput field={f} value={value} onChange={onChange} id={id} />;
  const common = {
    id,
    "aria-describedby": hint,
    required: f.required && !(f.type === "secret" && saved),
    value,
    placeholder:
      f.type === "secret" && saved
        ? "Saved. Leave blank to keep it."
        : f.placeholder,
  };
  return (
    <div className="field">
      <label htmlFor={id}>
        {f.label}
        {f.required && !(f.type === "secret" && saved) && (
          <span className="plugin-required"> (required)</span>
        )}
      </label>
      {f.type === "textarea" ? (
        <textarea
          {...common}
          rows={5}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : f.type === "select" ? (
        <select {...common} onChange={(e) => onChange(e.target.value)}>
          {!f.required && <option value="">—</option>}
          {(f.options ?? []).map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      ) : (
        <input
          {...common}
          type={
            f.type === "secret"
              ? "password"
              : f.type === "number"
                ? "number"
                : f.type === "email"
                  ? "email"
                  : f.type === "url"
                    ? "url"
                    : "text"
          }
          autoComplete={f.type === "secret" ? "new-password" : "off"}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
      {f.hint && <small id={hint}>{f.hint}</small>}
    </div>
  );
}

// AgentInput chooses an agent-managed server, whose agent relays the
// plugin's requests to hosts only it can reach.
function AgentInput({
  field: f,
  value,
  onChange,
  id,
}: {
  field: Field;
  value: string;
  onChange: (v: string) => void;
  id: string;
}) {
  const hint = id + "-hint";
  const [servers, setServers] = useState<Environment[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Environment[]>("/environments")
      .then((all) =>
        setServers(all.filter((e) => e.endpoint.startsWith("agent://"))),
      )
      .catch((e) => setError(message(e)));
  }, []);
  const known = !value || servers?.some((e) => e.id === value);
  return (
    <div className="field">
      <label htmlFor={id}>
        {f.label}
        {f.required && <span className="plugin-required"> (required)</span>}
      </label>
      <select
        id={id}
        aria-describedby={hint}
        required={f.required}
        value={value}
        disabled={!servers && !error}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">
          {f.required
            ? "Choose a server"
            : "None: reach hosts directly from Core"}
        </option>
        {!known && (
          <option value={value}>A server that no longer exists</option>
        )}
        {(servers ?? []).map((e) => (
          <option key={e.id} value={e.id}>
            {e.name}
          </option>
        ))}
      </select>
      <small id={hint}>
        {error
          ? `Servers could not be listed: ${error}`
          : servers && servers.length === 0
            ? "No server is managed by an agent yet. Add one under Infrastructure."
            : (f.hint ??
              "Requests go through this server's agent, which must run with -plugin-relay.")}
      </small>
    </div>
  );
}
