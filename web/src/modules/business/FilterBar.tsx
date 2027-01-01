// The filters above the list of companies: its own, and one for each own
// field someone filters by.
import { useState, type ReactNode } from "react";
import { X } from "lucide-react";
import { Choice } from "../../components/Combobox";
import { kinds, type Overview } from "./model";
import type { useAddress } from "./parts";
import { isList, type OwnField } from "./ownfields";

const always = (f: OwnField) =>
  f.inTable && (isList(f.kind) || f.kind === "yesno");

export default function FilterBar({
  at,
  me,
  fields,
  narrow,
  actions,
}: {
  at: ReturnType<typeof useAddress>;
  me?: Overview;
  fields: OwnField[];
  narrow: (change: Record<string, string>) => void;
  actions: ReactNode;
}) {
  const [added, setAdded] = useState<string[]>([]),
    owner = at.get("owner"),
    people = me?.owners ?? [];
  const on = fields.filter(
      (f) => always(f) || at.get("field." + f.id) || added.includes(f.id),
    ),
    more = fields.filter((f) => !on.includes(f));
  return (
    <div className="bz-bar">
      <input
        type="search"
        aria-label="Search companies"
        placeholder="Search name, city or contact"
        value={at.get("q")}
        onChange={(e) => narrow({ q: e.target.value })}
      />
      <select
        aria-label="Kind"
        value={at.get("kind")}
        onChange={(e) => narrow({ kind: e.target.value })}
      >
        <option value="">All Kinds</option>
        {kinds.map(([k, label]) => (
          <option key={k} value={k}>
            {label}
          </option>
        ))}
      </select>
      <select
        aria-label="Health"
        value={at.get("health")}
        onChange={(e) => narrow({ health: e.target.value })}
      >
        <option value="">Any Health</option>
        <option value="risk">At Risk</option>
        <option value="watch">Watch</option>
        <option value="good">Healthy</option>
      </select>
      {people.length > 0 && (
        <div className="bz-owner">
          <Choice
            aria-label="Looked after by"
            value={owner}
            options={[
              { value: "", label: "Looked After by Anyone" },
              { value: "-", label: "Looked After by Nobody" },
              ...people.map((o) => ({ value: o.id, label: o.name })),
            ]}
            onChange={(v) => narrow({ owner: v })}
          />
        </div>
      )}
      {on.map((f) => (
        <OwnFilter
          key={f.id}
          field={f}
          people={people}
          value={at.get("field." + f.id)}
          onChange={(v) => narrow({ ["field." + f.id]: v })}
          onRemove={
            always(f)
              ? undefined
              : () => {
                  setAdded(added.filter((id) => id !== f.id));
                  narrow({ ["field." + f.id]: "" });
                }
          }
        />
      ))}
      {more.length > 0 && (
        <select
          aria-label="Add a filter"
          value=""
          onChange={(e) => setAdded([...added, e.target.value])}
        >
          <option value="">More Filters</option>
          {more.map((f) => (
            <option key={f.id} value={f.id}>
              {f.name}
            </option>
          ))}
        </select>
      )}
      <label className="check">
        <input
          type="checkbox"
          checked={at.get("archived") === "true"}
          onChange={(e) => narrow({ archived: e.target.checked ? "true" : "" })}
        />
        Archived
      </label>
      {actions}
    </div>
  );
}

function OwnFilter({
  field: f,
  people,
  value,
  onChange,
  onRemove,
}: {
  field: OwnField;
  people: { id: string; name: string }[];
  value: string;
  onChange: (value: string) => void;
  onRemove?: () => void;
}) {
  const [low, high = ""] = value === "-" ? [""] : value.split(".."),
    range = f.kind === "number" || f.kind === "date";
  const ends = (a: string, b: string) => onChange(a || b ? `${a}..${b}` : "");
  return (
    <span className="bz-filter">
      {range ? (
        <>
          <span>{f.name}</span>
          {[low, high].map((x, i) => (
            <input
              key={i}
              type={f.kind}
              step="any"
              aria-label={`${f.name}, ${f.kind === "date" ? ["from", "until"][i] : ["at least", "at most"][i]}`}
              value={x}
              onChange={(e) =>
                i ? ends(low, e.target.value) : ends(e.target.value, high)
              }
            />
          ))}
        </>
      ) : f.kind === "text" || f.kind === "link" ? (
        <input
          type="search"
          aria-label={f.name}
          placeholder={f.name}
          value={value === "-" ? "" : value}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : (
        <select
          aria-label={f.name}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        >
          <option value="">{f.name}: Any</option>
          {f.kind === "yesno" ? (
            <>
              <option value="true">{f.name}: Yes</option>
              <option value="false">{f.name}: No</option>
            </>
          ) : (
            <>
              {(f.kind === "person" ? people : f.choices).map((c) => (
                <option key={c.id} value={c.id}>
                  {f.name}: {c.name}
                </option>
              ))}
              <option value="-">{f.name}: Not Filled In</option>
            </>
          )}
        </select>
      )}
      {onRemove && (
        <button
          type="button"
          aria-label={`Remove the filter ${f.name}`}
          onClick={onRemove}
        >
          <X size={16} aria-hidden="true" />
        </button>
      )}
    </span>
  );
}
