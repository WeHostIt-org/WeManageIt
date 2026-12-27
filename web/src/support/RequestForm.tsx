// A request type's form: the portal shows it to customers, and Work to the
// staff who raise a request for one.
import { Field } from "../components/ui";
import "./request-form.css";

type Option = { id: string; value: string };
type ShowWhen = { fieldId: string; equals: string };
export type FormField = {
  fieldId: string;
  label: string;
  help: string;
  type: string;
  required: boolean;
  options: Option[];
  default?: unknown;
  showWhen?: ShowWhen;
};
export type RequestType = {
  id: string;
  name: string;
  description: string;
  group: string;
  icon: string;
  fields: FormField[];
  pluginForm?: PluginForm;
};
/** A plugin's questions a request type adds; answers are checked by the
 * plugin and kept as text in the request's description. */
type PluginForm = {
  label: string;
  fields: {
    id: string;
    label: string;
    type: string;
    required?: boolean;
    hint?: string;
    placeholder?: string;
    options?: { value: string; label: string }[];
  }[];
};

/** shown says whether a conditional field shows for the values so far. */
function shown(f: FormField, values: Record<string, unknown>) {
  if (!f.showWhen) return true;
  const v = values[f.showWhen.fieldId];
  const text = Array.isArray(v) ? v.join(",") : v == null ? "" : String(v);
  return text === f.showWhen.equals;
}

/** defaultValues are the values a form opens with. */
export const defaultValues = (type: RequestType) =>
  Object.fromEntries(
    type.fields
      .filter((f) => f.default !== undefined && f.default !== null)
      .map((f) => [f.fieldId, f.default]),
  );

/** filledFields are the values to send: those shown and filled in. */
export const filledFields = (
  type: RequestType,
  values: Record<string, unknown>,
) =>
  Object.fromEntries(
    type.fields
      .filter(
        (f) =>
          shown(f, values) &&
          values[f.fieldId] !== undefined &&
          values[f.fieldId] !== "",
      )
      .map((f) => [f.fieldId, values[f.fieldId]]),
  );

/** RequestFields are a request type's own fields, and its plugin's. */
export function RequestFields({
  type,
  values,
  onValues,
  answers,
  onAnswers,
}: {
  type: RequestType;
  values: Record<string, unknown>;
  onValues: (v: Record<string, unknown>) => void;
  answers: Record<string, unknown>;
  onAnswers: (v: Record<string, unknown>) => void;
}) {
  return (
    <>
      {type.fields
        .filter((f) => shown(f, values))
        .map((f) => (
          <FormInput
            key={f.fieldId}
            field={f}
            value={values[f.fieldId]}
            onChange={(v) => onValues({ ...values, [f.fieldId]: v })}
          />
        ))}
      {type.pluginForm && (
        <fieldset className="sd-form">
          <legend>{type.pluginForm.label}</legend>
          {type.pluginForm.fields.map((f) => {
            const label = f.label + (f.required ? "" : " (Optional)");
            const v = answers[f.id];
            const put = (x: unknown) => onAnswers({ ...answers, [f.id]: x });
            if (f.type === "boolean")
              return (
                <label key={f.id} className="check">
                  <input
                    type="checkbox"
                    checked={v === true}
                    onChange={(e) => put(e.target.checked)}
                  />
                  {f.label}
                </label>
              );
            return (
              <Field key={f.id} label={label} hint={f.hint || undefined}>
                {f.type === "select" ? (
                  <select
                    value={typeof v === "string" ? v : ""}
                    required={f.required}
                    onChange={(e) => put(e.target.value)}
                  >
                    <option value="">Choose</option>
                    {(f.options ?? []).map((o) => (
                      <option key={o.value} value={o.value}>
                        {o.label}
                      </option>
                    ))}
                  </select>
                ) : f.type === "textarea" ? (
                  <textarea
                    rows={4}
                    value={typeof v === "string" ? v : ""}
                    required={f.required}
                    maxLength={2000}
                    placeholder={f.placeholder}
                    onChange={(e) => put(e.target.value)}
                  />
                ) : (
                  <input
                    type={
                      f.type === "number"
                        ? "number"
                        : f.type === "email"
                          ? "email"
                          : f.type === "url"
                            ? "url"
                            : "text"
                    }
                    value={
                      typeof v === "string" || typeof v === "number"
                        ? String(v)
                        : ""
                    }
                    required={f.required}
                    maxLength={2000}
                    placeholder={f.placeholder}
                    onChange={(e) =>
                      put(
                        f.type === "number" && e.target.value !== ""
                          ? Number(e.target.value)
                          : e.target.value,
                      )
                    }
                  />
                )}
              </Field>
            );
          })}
        </fieldset>
      )}
    </>
  );
}

/** FormInput asks one field of a form. */
export function FormInput({
  field: f,
  value,
  onChange,
}: {
  field: FormField;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const label = f.label + (f.required ? "" : " (Optional)");
  const hint = f.help || undefined;
  switch (f.type) {
    case "asset":
    case "select":
      return (
        <Field label={label} hint={hint}>
          <select
            value={(value as string) || ""}
            required={f.required}
            onChange={(e) => onChange(e.target.value)}
          >
            <option value="">Choose</option>
            {f.options.map((o) => (
              <option key={o.id} value={o.id}>
                {o.value}
              </option>
            ))}
          </select>
        </Field>
      );
    case "multiselect":
    case "checkbox": {
      const list = Array.isArray(value) ? (value as string[]) : [];
      return (
        <fieldset className="sd-checks">
          <legend>{label}</legend>
          {hint && <p className="help-text">{hint}</p>}
          {f.options.map((o) => (
            <label key={o.id} className="check">
              <input
                type="checkbox"
                checked={list.includes(o.id)}
                onChange={(e) =>
                  onChange(
                    e.target.checked
                      ? [...list, o.id]
                      : list.filter((x) => x !== o.id),
                  )
                }
              />
              {o.value}
            </label>
          ))}
        </fieldset>
      );
    }
    case "longtext":
      return (
        <Field label={label} hint={hint}>
          <textarea
            rows={4}
            value={(value as string) || ""}
            required={f.required}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
    case "number":
      return (
        <Field label={label} hint={hint}>
          <input
            type="number"
            value={value === undefined ? "" : String(value)}
            required={f.required}
            onChange={(e) =>
              onChange(
                e.target.value === "" ? undefined : Number(e.target.value),
              )
            }
          />
        </Field>
      );
    case "date":
      return (
        <Field label={label} hint={hint}>
          <input
            type="date"
            value={(value as string) || ""}
            required={f.required}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
    default:
      return (
        <Field label={label} hint={hint}>
          <input
            type={f.type === "url" ? "url" : "text"}
            value={(value as string) || ""}
            required={f.required}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
  }
}
