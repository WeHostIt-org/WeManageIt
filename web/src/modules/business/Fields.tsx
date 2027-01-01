// The workspace's own fields: the dialog that keeps them, and how a form,
// a page and a table show their values.
import { useState, type ReactNode } from "react";
import { Plus } from "lucide-react";
import { api } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Field, Modal } from "../../components/ui";
import type { Owner, Values } from "./model";
import { EditDialog, Text, maxAge } from "./parts";
import {
  choicesOf,
  fieldKinds,
  isList,
  lostChoices,
  targets,
  valueText,
  type FieldKind,
  type Option,
  type OwnField,
  type OwnFieldInput,
  type Target,
} from "./ownfields";

const useAll = () =>
  useList<{ fields: OwnField[] }>("/business/fields", {
    maxAge,
    isEmpty: (d) => d.fields.length === 0,
  });

/** useFields are the own fields of a kind of record, or undefined while
 * they load. */
export const useFields = (target: Target) =>
  useAll().data?.fields.filter((f) => f.target === target);

/** ValueInput is one value, to write. */
export function ValueInput({
  field: f,
  value,
  people,
  required,
  onChange,
  ...rest
}: {
  field: OwnField;
  value: string;
  people: Option[];
  required?: boolean;
  onChange: (value: string) => void;
  id?: string;
  "aria-label"?: string;
}) {
  switch (f.kind) {
    case "yesno":
      return (
        <select
          {...rest}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        >
          <option value="">No</option>
          <option value="true">Yes</option>
        </select>
      );
    case "one":
      return (
        <select
          {...rest}
          required={required}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        >
          <option value="">Not Filled In</option>
          {f.choices.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
      );
    case "person":
      return (
        <Choice
          {...rest}
          value={value}
          options={[
            { value: "", label: "Nobody" },
            ...people.map((p) => ({ value: p.id, label: p.name })),
            ...(value && !people.some((p) => p.id === value)
              ? [{ value, label: "Someone who left" }]
              : []),
          ]}
          onChange={onChange}
        />
      );
    default:
      return (
        <input
          {...rest}
          type={f.kind === "date" ? "date" : "text"}
          inputMode={f.kind === "number" ? "decimal" : undefined}
          placeholder={f.kind === "link" ? "https://example.com" : undefined}
          required={required}
          maxLength={f.kind === "date" ? undefined : 500}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      );
  }
}

/** OwnInputs is the part of a form with a record's own fields. */
export function OwnInputs({
  fields,
  values,
  people,
  onChange,
}: {
  fields: OwnField[] | undefined;
  values: Values;
  people: Owner[] | Option[];
  onChange: (values: Values) => void;
}) {
  if (!fields?.length) return null;
  const set = (id: string, v: string) => onChange({ ...values, [id]: v });
  return (
    <>
      {fields.some((f) => f.kind !== "many") && (
        <div className="form-grid">
          {fields
            .filter((f) => f.kind !== "many")
            .map((f) => {
              const must = f.required && f.kind !== "yesno";
              return (
                <Field key={f.id} label={f.name} required={must}>
                  <ValueInput
                    field={f}
                    value={values[f.id] ?? ""}
                    people={people}
                    required={must}
                    onChange={(v) => set(f.id, v)}
                  />
                </Field>
              );
            })}
        </div>
      )}
      {fields
        .filter((f) => f.kind === "many")
        .map((f) => {
          const chosen = (values[f.id] ?? "").split(",").filter(Boolean);
          return (
            <fieldset key={f.id} className="bz-share bz-many">
              <legend>{f.name}</legend>
              {f.choices.map((c) => (
                <label key={c.id}>
                  <input
                    type="checkbox"
                    checked={chosen.includes(c.id)}
                    onChange={(e) =>
                      set(
                        f.id,
                        (e.target.checked
                          ? [...chosen, c.id]
                          : chosen.filter((x) => x !== c.id)
                        ).join(","),
                      )
                    }
                  />
                  {c.name}
                </label>
              ))}
            </fieldset>
          );
        })}
    </>
  );
}

/** Value is one value, to read. */
export function Value({
  field: f,
  value,
  people,
}: {
  field: OwnField;
  value: string | undefined;
  people: Option[];
}) {
  const text = valueText(f, value, people);
  if (f.kind === "link" && text)
    return (
      <a href={text} target="_blank" rel="noreferrer">
        {text.replace(/^https?:\/\//, "")}
      </a>
    );
  return <>{text || "—"}</>;
}

/** ownFacts are a record's own fields for a list of facts: only those that
 * say something. */
export const ownFacts = (
  fields: OwnField[] | undefined,
  values: Values,
  people: Option[],
): [string, ReactNode][] =>
  (fields ?? [])
    .filter((f) => values[f.id])
    .map((f) => [
      f.name,
      <Value key={f.id} field={f} value={values[f.id]} people={people} />,
    ]);

const nothing: OwnFieldInput = {
  target: "company",
  name: "",
  kind: "text",
  choices: [],
  inTable: false,
  required: false,
  revision: 0,
};

const named = Object.fromEntries(targets),
  kindNamed = Object.fromEntries(fieldKinds);

/** FieldsDialog lists the own fields of some kinds of records, and adds,
 * changes and deletes them. */
export function FieldsDialog({
  on,
  onClose,
}: {
  on: Target[];
  onClose: () => void;
}) {
  const read = useAll(),
    list = read.data?.fields.filter((f) => on.includes(f.target)) ?? [],
    [editing, setEditing] = useState<OwnField | "new" | null>(null);
  if (editing)
    return (
      <FieldDialog
        field={editing === "new" ? null : editing}
        on={on}
        onClose={() => setEditing(null)}
      />
    );
  return (
    <Modal title="Own Fields" onClose={onClose} medium>
      <p>
        Add what you want to know. Own fields appear in forms, tables, filters,
        imports and exports.
      </p>
      <ListState read={read} loading="Loading fields…" empty={null}>
        {null}
      </ListState>
      {read.data && !list.length && <p className="muted">No fields yet.</p>}
      <ul className="bz-rows">
        {list.map((f) => (
          <li key={f.id}>
            <div>
              <b>{f.name}</b>
              <small>
                {kindNamed[f.kind]}, on {named[f.target]}.{" "}
                {isList(f.kind) &&
                  f.choices
                    .slice(0, 6)
                    .map((c) => c.name)
                    .join(", ") +
                    (f.choices.length > 6
                      ? ` and ${f.choices.length - 6} more. `
                      : ". ")}
                Filled in {f.used} {f.used === 1 ? "time" : "times"}.
              </small>
            </div>
            <button
              type="button"
              aria-label={"Edit " + f.name}
              onClick={() => setEditing(f)}
            >
              Edit
            </button>
          </li>
        ))}
      </ul>
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          onClick={() => setEditing("new")}
        >
          <Plus size={16} aria-hidden="true" />
          Add Field
        </button>
      </div>
    </Modal>
  );
}

function FieldDialog({
  field: f,
  on,
  onClose,
}: {
  field: OwnField | null;
  on: Target[];
  onClose: () => void;
}) {
  const [lines, setLines] = useState(
    f?.choices.map((c) => c.name).join("\n") ?? "",
  );
  return (
    <EditDialog<OwnFieldInput>
      title={f ? "Edit " + f.name : "Add Field"}
      saveLabel={f ? "Save" : "Add Field"}
      start={
        f
          ? {
              target: f.target,
              name: f.name,
              kind: f.kind,
              choices: f.choices,
              inTable: f.inTable,
              required: f.required,
              revision: f.revision,
            }
          : { ...nothing, target: on[0] }
      }
      save={async (v) => {
        const choices = isList(v.kind)
            ? choicesOf(lines, f?.choices ?? [])
            : [],
          lost = lostChoices(f?.choices ?? [], choices);
        if (
          f?.used &&
          lost.length &&
          !(await confirmAction({
            title: "Take Choices Away?",
            body: `${lost.map((c) => c.name).join(", ")} ${lost.length === 1 ? "goes" : "go"} from every record that has ${lost.length === 1 ? "it" : "them"}. This cannot be undone.`,
            confirmLabel: "Take Away",
            danger: true,
          }))
        )
          throw new Error(
            "Nothing was saved. Put the choices back, or save again.",
          );
        const body = { ...v, choices };
        await (f
          ? api("/business/fields/" + f.id, "PUT", body)
          : api("/business/fields", "POST", body));
      }}
      remove={
        f
          ? {
              label: "Delete Field",
              body: f.used
                ? `What ${f.used} ${f.used === 1 ? "record says" : "records say"} in it goes too, and saved lists stop filtering by it. This cannot be undone.`
                : "No record uses it.",
              run: () => api("/business/fields/" + f.id, "DELETE"),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Text
            label="Name"
            required
            max={60}
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <div className="form-grid">
            <Field
              label="Kind"
              hint={f ? "It can hold values, so its kind stays." : undefined}
            >
              <select
                value={v.kind}
                disabled={!!f}
                onChange={(e) => set({ kind: e.target.value as FieldKind })}
              >
                {fieldKinds.map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="On">
              <select
                value={v.target}
                disabled={!!f || on.length === 1}
                onChange={(e) => set({ target: e.target.value as Target })}
              >
                {targets
                  .filter(([t]) => on.includes(t))
                  .map(([t, label]) => (
                    <option key={t} value={t}>
                      {label}
                    </option>
                  ))}
              </select>
            </Field>
          </div>
          {isList(v.kind) && (
            <Text
              label="Choices, One a Line"
              rows={6}
              max={20000}
              required
              value={lines}
              onChange={setLines}
              hint={
                f
                  ? "Writing another name on a line renames that choice everywhere."
                  : undefined
              }
            />
          )}
          {v.target !== "deal" && v.target !== "contact" && (
            <label className="check">
              <input
                type="checkbox"
                checked={v.inTable}
                onChange={(e) => set({ inTable: e.target.checked })}
              />
              Show it as a column in the table
            </label>
          )}
          {v.kind !== "yesno" && (
            <label className="check">
              <input
                type="checkbox"
                checked={v.required}
                onChange={(e) => set({ required: e.target.checked })}
              />
              It has to be filled in
            </label>
          )}
        </>
      )}
    </EditDialog>
  );
}
