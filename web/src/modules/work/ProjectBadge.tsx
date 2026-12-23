import { useEffect, useState } from "react";
import { Star } from "lucide-react";
import { message } from "../../lib/api";
import type { Project } from "./model";
import { starProject } from "./store";
import "./projectbadge.css";

/** badgeText is what fits the badge: a key of up to four characters, or
 * the first three of a longer one. */
export const badgeText = (key: string) =>
  key.length <= 4 ? key : key.slice(0, 3) + "…";

/** ProjectBadge is a project's icon: its key in a box of one size, the same
 * in the sidebar, headers, cards and lists. The name stands beside it. */
export function ProjectBadge({ projectKey }: { projectKey: string }) {
  return (
    <span className="project-badge" title={projectKey} aria-hidden="true">
      {badgeText(projectKey)}
    </span>
  );
}

/** ProjectStar puts a project in the person's own Starred Projects or takes
 * it out. The shape says the state, not the colour alone. */
export function ProjectStar({
  project,
}: {
  project: Pick<Project, "key" | "name" | "starred">;
}) {
  const [busy, setBusy] = useState(false);
  const [starred, setStarred] = useState(project.starred);
  const [error, setError] = useState("");
  useEffect(() => setStarred(project.starred), [project.starred]);
  const label = (starred ? "Unstar " : "Star ") + project.name;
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
            await starProject(project.key, !starred);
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
