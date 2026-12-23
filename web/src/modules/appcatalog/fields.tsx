import { Field } from "../../components/ui";
import type { Inspection, Variable } from "./types";

/** VariableFields are an app's own settings. keep marks a change of an
 * installed app, where a secret left empty stays as it is. */
export function VariableFields({
  list,
  values,
  keep = false,
  onChange,
}: {
  list: Variable[];
  values: Record<string, string>;
  keep?: boolean;
  onChange: (values: Record<string, string>) => void;
}) {
  const field = (v: Variable) => {
    const value = values[v.name] ?? "",
      set = (x: string) => onChange({ ...values, [v.name]: x });
    if (v.type === "boolean")
      return (
        <label className="check" key={v.name}>
          <input
            type="checkbox"
            checked={value === "true"}
            onChange={(e) => set(e.target.checked ? "true" : "false")}
          />
          {v.label}
        </label>
      );
    const secret = v.type === "secret",
      made = secret && (keep || v.generate > 0);
    const extra = !made
      ? ""
      : keep
        ? "Leave empty to keep the one there is."
        : "Leave empty to have one generated.";
    const required = v.required && !made;
    return (
      <Field
        key={v.name}
        label={v.label}
        hint={[v.description, extra].filter(Boolean).join(" ") || undefined}
        helpDoc="appcatalog"
        required={required}
      >
        {v.type === "select" ? (
          <select value={value} onChange={(e) => set(e.target.value)}>
            {!v.required && <option value="">None</option>}
            {(v.options ?? []).map((o) => (
              <option key={o.value} value={o.value}>
                {o.label || o.value}
              </option>
            ))}
          </select>
        ) : (
          <input
            type={
              secret
                ? "password"
                : v.type === "number" || v.type === "port"
                  ? "number"
                  : "text"
            }
            autoComplete={secret ? "new-password" : "off"}
            required={required}
            value={value}
            onChange={(e) => set(e.target.value)}
          />
        )}
      </Field>
    );
  };
  const main = list.filter((v) => !v.advanced),
    more = list.filter((v) => v.advanced);
  return (
    <>
      {main.length > 0 && <div className="form-grid">{main.map(field)}</div>}
      {more.length > 0 && (
        <details>
          <summary>More Settings</summary>
          <div className="form-grid">{more.map(field)}</div>
        </details>
      )}
    </>
  );
}

/** defaults are the values a form starts with. */
export const defaults = (list: Variable[]) =>
  Object.fromEntries(list.map((v) => [v.name, v.default]));

/** RiskList asks for each risk by itself. */
export function RiskList({
  inspection,
  accepted,
  onChange,
}: {
  inspection: Inspection;
  accepted: string[];
  onChange: (ids: string[]) => void;
}) {
  const risks = inspection.risks.filter((r) => r.level === "danger");
  if (risks.length === 0) return null;
  return (
    <fieldset className="fleet-rules">
      <legend>Risks To Accept</legend>
      <p>
        This app asks for more than containers of its own. Accept each risk only
        if you trust who made the app.
      </p>
      {risks.map((r) => (
        <label className="check" key={r.id}>
          <input
            type="checkbox"
            checked={accepted.includes(r.id)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...accepted, r.id]
                  : accepted.filter((x) => x !== r.id),
              )
            }
          />
          {r.service}: {r.detail}
        </label>
      ))}
    </fieldset>
  );
}
