import { Field } from "./ui";
import "./section-filter.css";

// SectionFilter is the search and workspace choice over a table of
// workspaces and pages (lib/sectionFilter); set is its "only what is set"
// box.
export function SectionFilter({
  query,
  workspace,
  workspaces,
  only,
  onlyLabel,
  shown,
  onChange,
}: {
  query: string;
  workspace: string;
  workspaces: { key: string; title: string }[];
  only: boolean;
  onlyLabel: string;
  /** How many rows are left, said while something is filtered. */
  shown: number;
  onChange: (next: {
    query?: string;
    workspace?: string;
    only?: boolean;
  }) => void;
}) {
  const filtered = !!(query.trim() || workspace || only);
  return (
    <div className="section-filter" role="search">
      <Field label="Search Sections">
        <input
          type="search"
          value={query}
          placeholder="A page or workspace"
          onChange={(e) => onChange({ query: e.target.value })}
        />
      </Field>
      <Field label="In Workspace">
        <select
          value={workspace}
          onChange={(e) => onChange({ workspace: e.target.value })}
        >
          <option value="">Every Workspace</option>
          {workspaces.map((w) => (
            <option key={w.key} value={w.key}>
              {w.title}
            </option>
          ))}
        </select>
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={only}
          onChange={(e) => onChange({ only: e.target.checked })}
        />
        {onlyLabel}
      </label>
      <span role="status" className="muted">
        {filtered && (shown === 1 ? "1 section" : `${shown} sections`)}
      </span>
      {filtered && (
        <button
          type="button"
          onClick={() => onChange({ query: "", workspace: "", only: false })}
        >
          Clear Filters
        </button>
      )}
    </div>
  );
}
