// Inputs for a plugin's manifest fields: its setup panel, the questions an
// action asks, a form's fields and a table's filters.
import { createContext, useContext, useEffect, useId, useState } from "react";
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

// Options loads a select's options from the plugin handler optionsFrom
// names.
export type Options = (
  handler: string,
) => Promise<{ value: string; label: string }[]>;

// OptionsContext is the options loader for fields drawn below it: a
// plugin's page, a row's detail and a view's blocks provide one that calls
// the handler with their input (the connection and bound values).
export const OptionsContext = createContext<Options | undefined>(undefined);

export function FieldInputs({
  fields,
  values,
  onChange,
  saved = [],
  inline = false,
  options,
}: {
  fields: Field[];
  values: Values;
  onChange: (v: Values) => void;
  saved?: string[];
  inline?: boolean;
  options?: Options;
}) {
  const inherited = useContext(OptionsContext);
  options ??= inherited;
  return (
    <div className={inline ? "plugin-fields inline" : "plugin-fields"}>
      {fields.map((f) => (
        <FieldInput
          key={f.id}
          field={f}
          value={values[f.id] ?? ""}
          saved={saved.includes(f.id)}
          options={options}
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
  options,
  onChange,
}: {
  field: Field;
  value: string;
  saved: boolean;
  options?: Options;
  onChange: (v: string) => void;
}) {
  const id = useId();
  const [loaded, setLoaded] = useState<
      { value: string; label: string }[] | null
    >(null),
    [loadError, setLoadError] = useState("");
  useEffect(() => {
    if (!f.optionsFrom || !options) return;
    let live = true;
    options(f.optionsFrom)
      .then((list) => {
        if (!live) return;
        setLoaded(Array.isArray(list) ? list : []);
        if (!value && f.required && list?.[0]) onChange(list[0].value);
      })
      .catch((e) => live && setLoadError(message(e)));
    return () => {
      live = false;
    };
  }, [f.optionsFrom, options]);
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
  if (f.type === "sharedValue")
    return (
      <SharedValueInput field={f} value={value} onChange={onChange} id={id} />
    );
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
      {f.type === "textarea" || f.type === "certificate" ? (
        <textarea
          {...common}
          className={f.type === "certificate" ? "plugin-pem" : undefined}
          spellCheck={f.type === "certificate" ? false : undefined}
          placeholder={
            common.placeholder ??
            (f.type === "certificate"
              ? "-----BEGIN CERTIFICATE-----"
              : undefined)
          }
          rows={5}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : f.type === "select" ? (
        <select
          {...common}
          disabled={!!f.optionsFrom && !loaded && !loadError}
          onChange={(e) => onChange(e.target.value)}
        >
          {!f.required && <option value="">—</option>}
          {[...(f.options ?? []), ...(loaded ?? [])].map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      ) : (
        <input
          {...common}
          className={f.type === "fingerprint" ? "plugin-pem" : undefined}
          spellCheck={f.type === "fingerprint" ? false : undefined}
          placeholder={
            common.placeholder ??
            (f.type === "fingerprint"
              ? "AB:CD:…, the SHA-256 fingerprint"
              : undefined)
          }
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
      {loadError ? (
        <small id={hint}>The choices could not be read: {loadError}</small>
      ) : (
        f.hint && <small id={hint}>{f.hint}</small>
      )}
    </div>
  );
}

// SharedValueInput names a shared value; Core resolves it whenever a
// handler runs, so the value rotates with the shared value.
function SharedValueInput({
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
  const [names, setNames] = useState<string[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ name: string }[]>("/stack-values")
      .then((all) => setNames(all.map((v) => v.name)))
      .catch((e) => setError(message(e)));
  }, []);
  const known = !value || names?.includes(value);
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
        disabled={!names && !error}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">
          {f.required ? "Choose a shared value" : "None"}
        </option>
        {!known && <option value={value}>{value} (no longer exists)</option>}
        {(names ?? []).map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </select>
      <small id={hint}>
        {error
          ? `Shared values could not be listed: ${error}`
          : (f.hint ??
            "Read from Settings › Shared values each time it is used, so it rotates with your other secrets.")}
      </small>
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
