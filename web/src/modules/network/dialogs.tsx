import { useDeferredValue, useEffect, useState, type FormEvent } from "react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import {
  effectLabels,
  fieldsText,
  listText,
  optionName,
  parseFields,
  title,
  type Dependant,
  type Kind,
  type KindField,
  type NetObject,
  type Page,
  type Values,
} from "./model";

/** RefSelect chooses an object of another kind. With many of them, a box
 * below it narrows the list. */
export function RefSelect({
  kind,
  value,
  name,
  required,
  none = "None",
  onChange,
  ...rest
}: {
  kind: string;
  value: string;
  /** The name of the object chosen now, shown before the list is read. */
  name?: string;
  required?: boolean;
  none?: string;
  onChange: (id: string) => void;
  id?: string;
  "aria-label"?: string;
  "aria-describedby"?: string;
}) {
  const [q, setQ] = useState("");
  const asked = useDeferredValue(q.trim());
  const read = useList<Page>(
    `/ipam/objects/${kind}?limit=200${asked ? "&q=" + encodeURIComponent(asked) : ""}`,
    { isEmpty: () => false },
  );
  const items = read.data?.items ?? [];
  const many = q !== "" || (read.data?.total ?? 0) > items.length;
  return (
    <>
      <select
        {...rest}
        required={required}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">{required ? "Choose…" : none}</option>
        {value && !items.some((o) => o.id === value) && (
          <option value={value}>{name || "The one chosen now"}</option>
        )}
        {items.map((o) => (
          <option key={o.id} value={o.id}>
            {optionName(o)}
          </option>
        ))}
      </select>
      {many && (
        <input
          type="search"
          aria-label={"Narrow " + kind.replace("-", " ")}
          placeholder="Type to narrow the list"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      )}
    </>
  );
}

const start = (k: Kind, preset: Values): Values => {
  const out: Values = {};
  for (const f of k.fields)
    out[f.key] =
      preset[f.key] ??
      (f.type === "bool"
        ? false
        : f.type === "choice" && !f.default
          ? (f.options?.[0] ?? "")
          : (f.default ?? ""));
  return out;
};

/** ObjectDialog adds an object of a kind, or edits one. */
export function ObjectDialog({
  kind,
  object,
  preset = {},
  presetNames = {},
  onClose,
  onSaved,
}: {
  kind: Kind;
  object?: NetObject;
  /** Values a new object starts with, and the names of those it refers to. */
  preset?: Values;
  presetNames?: Record<string, string>;
  onClose: () => void;
  onSaved: (o: NetObject) => void;
}) {
  const [values, setValues] = useState<Values>(() =>
      start(kind, object?.values ?? preset),
    ),
    [description, setDescription] = useState(object?.description ?? ""),
    [tags, setTags] = useState(object?.tags.join(", ") ?? ""),
    [fields, setFields] = useState(fieldsText(object?.fields ?? {})),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const set = (key: string, v: string | boolean) =>
    setValues((old) => ({ ...old, [key]: v }));
  async function submit(e: FormEvent) {
    e.preventDefault();
    const custom = parseFields(fields);
    if (typeof custom === "string") {
      setError(custom);
      return;
    }
    setBusy(true);
    setError("");
    try {
      onSaved(
        await api<NetObject>(
          `/ipam/objects/${kind.key}${object ? "/" + object.id : ""}`,
          object ? "PUT" : "POST",
          {
            values,
            description,
            tags: listText(tags),
            fields: custom,
            version: object?.version ?? 0,
          },
        ),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const control = (f: KindField) => {
    const v = values[f.key];
    const text = v === null || v === undefined ? "" : String(v);
    if (f.type === "ref")
      return (
        <RefSelect
          kind={f.ref!}
          value={text}
          name={object?.refs[f.key]?.name ?? presetNames[f.key]}
          required={f.required}
          none={f.key === "routingDomain" ? "Global" : "None"}
          onChange={(id) => set(f.key, id)}
        />
      );
    if (f.type === "choice")
      return (
        <select value={text} onChange={(e) => set(f.key, e.target.value)}>
          {f.options!.map((o) => (
            <option key={o} value={o}>
              {title(o)}
            </option>
          ))}
        </select>
      );
    if (f.type === "number")
      return (
        <input
          type="number"
          required={f.required}
          min={f.min}
          max={f.max}
          value={text}
          onChange={(e) => set(f.key, e.target.value)}
        />
      );
    return (
      <input
        className={
          ["cidr", "ip", "mac", "dns"].includes(f.type) ? "mono" : undefined
        }
        required={f.required}
        maxLength={300}
        value={text}
        onChange={(e) => set(f.key, e.target.value)}
      />
    );
  };
  return (
    <Modal
      title={(object ? "Edit " : "Add ") + kind.singular}
      onClose={onClose}
      medium
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <div className="form-grid">
          {kind.fields
            .filter((f) => f.type !== "bool")
            .map((f) => (
              <Field
                key={f.key}
                label={title(f.label)}
                hint={f.help}
                required={f.required}
              >
                {control(f)}
              </Field>
            ))}
        </div>
        {kind.fields
          .filter((f) => f.type === "bool")
          .map((f) => (
            <label className="check" key={f.key}>
              <input
                type="checkbox"
                checked={values[f.key] === true}
                onChange={(e) => set(f.key, e.target.checked)}
              />
              {title(f.label)}
            </label>
          ))}
        <Field label="Description">
          <textarea
            rows={2}
            maxLength={4000}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field label="Tags" hint="Separated by commas.">
          <input value={tags} onChange={(e) => setTags(e.target.value)} />
        </Field>
        <Field
          label="Custom Fields"
          hint="One per line, such as Owner: Team A."
        >
          <textarea
            rows={2}
            value={fields}
            onChange={(e) => setFields(e.target.value)}
          />
        </Field>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Save {kind.singular}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

const kindNames: Record<string, string> = {
  server: "Server",
  "firewall-rule": "Firewall",
  "dns-record": "DNS Record",
};

/** DeleteDialog lists what depends on an object before it goes. */
export function DeleteDialog({
  kind,
  kinds,
  object,
  onClose,
  onDeleted,
}: {
  kind: Kind;
  kinds: Kind[];
  object: NetObject;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const [uses, setUses] = useState<Dependant[] | null>(null),
    [typed, setTyped] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const path = `/ipam/objects/${kind.key}/${object.id}`;
  useEffect(() => {
    let live = true;
    api<Dependant[]>(path + "/dependants")
      .then((l) => live && setUses(l))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [path]);
  const blocked = !!uses?.some((u) => u.effect === "blocks");
  const ask = !!uses?.length && !blocked;
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(
        `${path}?confirm=${encodeURIComponent(ask ? typed.trim() : "")}`,
        "DELETE",
      );
      onDeleted();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const name = (k: string) =>
    kindNames[k] ?? kinds.find((x) => x.key === k)?.singular ?? k;
  return (
    <Modal
      title={`Delete ${kind.singular} ${object.name}`}
      onClose={onClose}
      medium
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        {!uses && !error && <p role="status">Looking for what uses it…</p>}
        {uses?.length === 0 && <p>Nothing else names it.</p>}
        {!!uses?.length && (
          <>
            <p>
              {blocked
                ? "It still holds prefixes, ranges or addresses. Move or delete them first."
                : `${uses.length} other ${uses.length === 1 ? "thing names" : "things name"} it.`}
            </p>
            <ul className="net-uses" aria-label="What uses it" tabIndex={0}>
              {uses.map((u, i) => (
                <li key={i}>
                  <strong>{u.name}</strong>
                  <span className="muted">
                    {name(u.kind)}. {effectLabels[u.effect]}.
                  </span>
                </li>
              ))}
            </ul>
          </>
        )}
        {ask && (
          <Field label={`Type ${object.name} to Confirm`}>
            <input
              className="mono"
              autoComplete="off"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
            />
          </Field>
        )}
        <div className="button-row">
          <button
            className="danger"
            type="submit"
            disabled={
              busy || !uses || blocked || (ask && typed.trim() !== object.name)
            }
          >
            Delete {kind.singular}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
