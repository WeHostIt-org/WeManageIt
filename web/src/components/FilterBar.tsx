// FilterBar is a list's search box, a Filters disclosure holding the list's
// own filter fields, removable chips for the filters that are on, a sort, a
// "12 of 30" count and Clear Filters. It knows nothing of what is filtered:
// a list passes its fields as children and its chips, so Containers and
// other lists can use it with their own filters.
import { useId, useState, type ReactNode } from "react";
import { ListFilter, Search, X } from "lucide-react";

export type Chip = { key: string; label: string; remove: () => void };

export default function FilterBar({
  search,
  onSearch,
  searchLabel,
  placeholder,
  chips,
  sort,
  shown,
  total,
  noun,
  onClear,
  children,
  className = "",
}: {
  search: string;
  onSearch: (text: string) => void;
  searchLabel: string;
  placeholder?: string;
  chips: Chip[];
  /** The sort select, with its options. */
  sort?: {
    value: string;
    options: { value: string; label: string }[];
    onChange: (value: string) => void;
  };
  shown: number;
  total: number;
  /** The plural of what is listed, e.g. "Stacks". */
  noun: string;
  onClear: () => void;
  /** The filter fields shown in the Filters panel. */
  children: ReactNode;
  className?: string;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const narrowed = chips.length > 0 || !!search.trim();
  return (
    <div className={"filter-bar " + className}>
      <div className="search">
        <Search size={16} aria-hidden="true" />
        <input
          type="search"
          aria-label={searchLabel}
          placeholder={placeholder}
          value={search}
          onChange={(e) => onSearch(e.target.value)}
        />
      </div>
      <div className="filter-bar-tools">
        <button
          type="button"
          className="filter-bar-toggle"
          aria-expanded={open}
          aria-controls={id + "-panel"}
          onClick={() => setOpen(!open)}
        >
          <ListFilter size={16} aria-hidden="true" />
          Filters
          {chips.length > 0 && (
            <span className="filter-bar-count">
              {chips.length}
              <span className="sr-only"> on</span>
            </span>
          )}
        </button>
        {sort && (
          <label className="filter-bar-sort">
            <span>Sort By</span>
            <select
              aria-label="Sort By"
              value={sort.value}
              onChange={(e) => sort.onChange(e.target.value)}
            >
              {sort.options.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      {open && (
        <div
          className="filter-bar-panel"
          id={id + "-panel"}
          role="group"
          aria-label="Filters"
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              setOpen(false);
              (
                e.currentTarget.parentElement?.querySelector(
                  ".filter-bar-toggle",
                ) as HTMLElement | null
              )?.focus();
            }
          }}
        >
          {children}
        </div>
      )}
      {chips.length > 0 && (
        <ul className="filter-bar-chips" aria-label="Filters on">
          {chips.map((c) => (
            <li key={c.key}>
              <button
                type="button"
                onClick={c.remove}
                aria-label={`Remove filter ${c.label}`}
              >
                {c.label}
                <X size={13} aria-hidden="true" />
              </button>
            </li>
          ))}
        </ul>
      )}
      <p className="filter-bar-summary" aria-live="polite">
        <span>
          {narrowed ? `${shown} of ${total} ${noun}` : `${total} ${noun}`}
        </span>
        {narrowed && (
          <button type="button" className="text-button" onClick={onClear}>
            Clear Filters
          </button>
        )}
      </p>
    </div>
  );
}

/** A group of checkboxes for one multi-select filter, with counts. */
export function CheckGroup({
  legend,
  options,
  value,
  onChange,
}: {
  legend: string;
  options: { value: string; label: string; count?: number }[];
  value: string[];
  onChange: (value: string[]) => void;
}) {
  if (options.length === 0) return null;
  return (
    <fieldset className="filter-field">
      <legend>{legend}</legend>
      {options.map((o) => (
        <label key={o.value} className="filter-check">
          <input
            type="checkbox"
            checked={value.includes(o.value)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...value, o.value]
                  : value.filter((v) => v !== o.value),
              )
            }
          />
          <span>{o.label}</span>
          {o.count !== undefined && <small>{o.count}</small>}
        </label>
      ))}
    </fieldset>
  );
}

/** A single-choice filter as a labelled select; "" is "Any". */
export function SelectFilter({
  label,
  options,
  value,
  onChange,
  any = "Any",
}: {
  label: string;
  options: { value: string; label: string }[];
  value: string;
  onChange: (value: string) => void;
  any?: string;
}) {
  return (
    <label className="filter-field filter-select">
      <span>{label}</span>
      <select
        aria-label={label}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">{any}</option>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </label>
  );
}
