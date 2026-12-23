import { Field } from "../../components/ui";
import { Status } from "../../components/workspace";
import type { Inspection, Plan, Variable } from "./types";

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

/** Signed says whether an app came with a signature that was checked. */
export function Signed({ signed }: { signed: boolean }) {
  return (
    <Status tone={signed ? "good" : "warn"}>
      {signed ? "Signed" : "Not Signed"}
    </Status>
  );
}

/** RisksAhead says before the review that it will ask for risks. */
export function RisksAhead({ inspection }: { inspection: Inspection }) {
  const n = inspection.risks.filter((r) => r.level === "danger").length;
  if (n === 0) return null;
  return (
    <p className="inline-note">
      This app asks for more than containers of its own. The review lists{" "}
      {n === 1 ? "the risk" : `the ${n} risks`} to accept.
    </p>
  );
}

/** allAccepted says whether every risk of a plan is. */
export const allAccepted = (plan: Plan, ids: string[]) =>
  plan.risks.every((r) => r.accepted || ids.includes(r.id));

/** RiskList asks for each risk of a review by itself, with all it covers. */
export function RiskList({
  risks,
  accepted,
  onChange,
}: {
  risks: Plan["risks"];
  accepted: string[];
  onChange: (ids: string[]) => void;
}) {
  const open = risks.filter((r) => !r.accepted);
  if (open.length === 0) return null;
  return (
    <fieldset className="fleet-rules">
      <legend>Risks To Accept</legend>
      <p>
        This app asks for more than containers of its own. Accept each risk only
        if you trust who made the app.
      </p>
      {open.map((r) => (
        <div key={r.id}>
          <label className="check">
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
          {(r.items ?? []).length > 0 && (
            <ul className="risk-items">
              {(r.items ?? []).map((x) => (
                <li key={x}>
                  <code>{x}</code>
                </li>
              ))}
            </ul>
          )}
        </div>
      ))}
    </fieldset>
  );
}
