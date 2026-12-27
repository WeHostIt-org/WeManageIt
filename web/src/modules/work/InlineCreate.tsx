import { useRef, useState } from "react";
import { Plus } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "../../components/Button";
import { can, type Issue, type IssueType, type Project } from "./model";

/** InlineCreate adds issues where it stands, one after another: a board's
 * column, a sprint or the backlog. place puts a new issue there. */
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
  /** level is the level of the type made here: 1 makes epics. */
  level?: number;
  place?: (i: Issue) => Promise<unknown>;
  onCreated: () => Promise<unknown>;
  onError: (e: unknown) => void;
}) {
  const [open, setOpen] = useState(false);
  const [summary, setSummary] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const type = types.find(
    (t) =>
      t.level === level &&
      !t.archived &&
      project.issueTypeIds.includes(t.id) &&
      (typeIds.length === 0 || typeIds.includes(t.id)),
  );
  if (!can(project, "create") || project.archivedAt || !type) return null;
  async function create() {
    if (!summary.trim() || !type) return;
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
      <input
        ref={input}
        autoFocus
        aria-label={`Summary of the New ${type.name}`}
        value={summary}
        maxLength={255}
        onChange={(e) => setSummary(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Escape") return;
          e.preventDefault();
          setOpen(false);
        }}
      />
      <div className="form-actions">
        <button type="button" onClick={() => setOpen(false)}>
          Cancel
        </button>
        <Button className="primary" onClick={create}>
          Create {type.name}
        </Button>
      </div>
    </form>
  ) : (
    <button
      type="button"
      className="work-inline-open"
      aria-label={`Create ${level > 0 ? type.name : "Issue"} in ${where}`}
      onClick={() => setOpen(true)}
    >
      <Plus size={16} aria-hidden="true" />
      Create {level > 0 ? type.name : "Issue"}
    </button>
  );
}
