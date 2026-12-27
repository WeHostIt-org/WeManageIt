import { useEffect, useState } from "react";
import { Star } from "lucide-react";
import { message } from "../../lib/api";
import type { Mark, Project } from "./model";
import { tintOf } from "./tints";
import { starItem, starProject, useMarks } from "./store";
import "./projectbadge.css";
import "./marks.css";

/** badgeText is what fits the badge: a key of up to five characters, or
 * the first four of a longer one. */
export const badgeText = (key: string) =>
  key.length <= 5 ? key : key.slice(0, 4) + "…";

/** ProjectBadge is a project's icon: its key in a box of one size, the same
 * in the sidebar, headers, cards and lists. The name stands beside it. */
export function ProjectBadge({ projectKey }: { projectKey: string }) {
  return (
    <span
      className={"project-badge tint-" + tintOf(projectKey)}
      title={projectKey}
      aria-hidden="true"
    >
      {badgeText(projectKey)}
    </span>
  );
}

/** ProjectStar puts a project in the person's own Starred Projects or takes
 * it out. */
export function ProjectStar({
  project,
}: {
  project: Pick<Project, "key" | "name" | "starred">;
}) {
  return (
    <StarButton
      name={project.name}
      starred={project.starred}
      onStar={(on) => starProject(project.key, on)}
    />
  );
}

/** ItemStar stars a board, filter or dashboard. */
export function ItemStar({
  kind,
  id,
  name,
}: {
  kind: Mark["kind"];
  id: string;
  name: string;
}) {
  const starred = useMarks().some(
    (m) => m.kind === kind && m.id === id && m.starred,
  );
  return (
    <StarButton
      key={id}
      name={name}
      starred={starred}
      onStar={(on) => starItem(kind, id, on)}
    />
  );
}

/** MarkedOptions are a picker's options with the starred ones first. */
export function MarkedOptions({
  kind,
  items,
}: {
  kind: Mark["kind"];
  items: { id: string; label: string }[];
}) {
  const marks = useMarks();
  const starred = items.filter((i) =>
    marks.some((m) => m.kind === kind && m.id === i.id && m.starred),
  );
  const options = (list: typeof items) =>
    list.map((i) => (
      <option key={i.id} value={i.id}>
        {i.label}
      </option>
    ));
  if (starred.length === 0) return <>{options(items)}</>;
  const rest = items.filter((i) => !starred.includes(i));
  return (
    <>
      <optgroup label="Starred">{options(starred)}</optgroup>
      {rest.length > 0 && <optgroup label="Others">{options(rest)}</optgroup>}
    </>
  );
}

/** StarButton is the star itself. The shape says the state, not the colour
 * alone. */
function StarButton({
  name,
  starred: saved,
  onStar,
}: {
  name: string;
  starred: boolean;
  onStar: (on: boolean) => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [starred, setStarred] = useState(saved);
  const [error, setError] = useState("");
  useEffect(() => setStarred(saved), [saved]);
  const label = (starred ? "Unstar " : "Star ") + name;
  return (
    <span className="project-star">
      <button
        type="button"
        className={"page-star" + (starred ? " starred" : "")}
        aria-label={label}
        title={label}
        aria-busy={busy || undefined}
        onClick={async () => {
          if (busy) return;
          setBusy(true);
          setError("");
          try {
            await onStar(!starred);
            setStarred(!starred);
          } catch (e) {
            setError(message(e));
          } finally {
            setBusy(false);
          }
        }}
      >
        <Star
          size={20}
          aria-hidden="true"
          fill={starred ? "currentColor" : "none"}
          strokeWidth={starred ? 1.5 : 2}
        />
      </button>
      {error && (
        <span className="page-star-error" role="alert">
          {error}
        </span>
      )}
    </span>
  );
}
