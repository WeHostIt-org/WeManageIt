import { useId, useRef, useState } from "react";
import { Plus } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "../../components/Button";
import { can, type Issue, type IssueType, type Project } from "./model";

/** InlineCreate adds issues where it stands, one after another: a board's
 * column, a sprint or the backlog. The person chooses the type, which stays for
 * the next ones; a place with only one type asks nothing. place puts a new
 * issue there. */
export function InlineCreate({
  project,
  types,
  typeIds,
  where,
  fields,
  level = 0,
  place,
  onCreated,
  onError,
}: {
  project: Project;
  types: IssueType[];
  /** typeIds are the board's types; none is all of the project's. */
  typeIds: string[];
  /** where names the place, for people who do not see it. */
  where: string;
  /** fields are what the place says of its issues, such as an assignee. */
  fields?: Record<string, unknown>;
  /** level is the level of the types made here: 1 makes epics. */
  level?: number;
  place?: (i: Issue) => Promise<unknown>;
  onCreated: () => Promise<unknown>;
  onError: (e: unknown) => void;
}) {
  const [open, setOpen] = useState(false);
  const [summary, setSummary] = useState("");
  const [typeId, setTypeId] = useState("");
  const [missing, setMissing] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const select = useRef<HTMLSelectElement>(null);
  const problem = useId();
  const choices = types.filter(
    (t) =>
      t.level === level &&
      !t.archived &&
      project.issueTypeIds.includes(t.id) &&
      (typeIds.length === 0 || typeIds.includes(t.id)),
  );
  if (!can(project, "create") || project.archivedAt || !choices.length)
    return null;
  const only = choices.length === 1 ? choices[0] : undefined;
  const type = only ?? choices.find((t) => t.id === typeId);
  // An epic is named where only epics are made.
  const named = level > 0 && only ? only.name : "Issue";
  function close() {
    setOpen(false);
    setTypeId("");
    setMissing(false);
  }
  async function create() {
    if (!type) {
      setMissing(true);
      select.current?.focus();
      return;
    }
    if (!summary.trim()) return input.current?.focus();
    let made = false;
    let refused: unknown;
    try {
      const is = await api<Issue>("/work/issues", "POST", {
        ...fields,
        projectId: project.key,
        typeId: type.id,
        summary: summary.trim(),
      });
      made = true;
      await place?.(is);
    } catch (e) {
      refused = e;
    }
    // An issue that could not be put here exists all the same.
    if (made) {
      setSummary("");
      input.current?.focus();
      await onCreated();
    }
    // Said last: loading the page again clears what it said before.
    if (refused) onError(refused);
  }
  return open ? (
    <form
      className="work-inline-create"
      onSubmit={(e) => {
        e.preventDefault();
        void create();
      }}
    >
      {!only && (
        <select
          ref={select}
          autoFocus
          aria-label="Type"
          aria-invalid={missing}
          aria-describedby={missing ? problem : undefined}
          value={type?.id ?? ""}
          onChange={(e) => {
            setTypeId(e.target.value);
            setMissing(false);
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") close();
          }}
        >
          {!type && <option value="">Choose a Type</option>}
          {choices.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name}
            </option>
          ))}
        </select>
      )}
      {missing && (
        <p id={problem} role="alert">
          Choose a type.
        </p>
      )}
      <input
        ref={input}
        autoFocus={!!only}
        placeholder="Summary"
        aria-label={`Summary of the New ${type?.name ?? "Issue"}`}
        value={summary}
        maxLength={255}
        onChange={(e) => setSummary(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Escape") return;
          e.preventDefault();
          close();
        }}
      />
      <div className="form-actions">
        <button type="button" onClick={close}>
          Cancel
        </button>
        <Button className="primary" onClick={create}>
          Create {type?.name ?? "Issue"}
        </Button>
      </div>
    </form>
  ) : (
    <button
      type="button"
      className="work-inline-open"
      aria-label={`Create ${named} in ${where}`}
      onClick={() => setOpen(true)}
    >
      <Plus size={16} aria-hidden="true" />
      Create {named}
    </button>
  );
}
