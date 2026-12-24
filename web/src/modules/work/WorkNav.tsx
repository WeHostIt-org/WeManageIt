import type { ComponentType } from "react";
import { Plus } from "lucide-react";
import { inWorkSidebar, projectOf, workHash } from "../../lib/workroute";
import { navTitle, type Page } from "../../lib/workspaces";
import { ProjectBadge } from "./ProjectBadge";
import { WorkShortcuts } from "./ShortcutList";
import { useWorkHash, useWorkProjects } from "./store";
import "./projectbadge.css";

type Item = [Page, ComponentType<{ size?: number; "aria-hidden"?: boolean }>];

/** WorkNav is the sidebar in Work: Create Issue, the person's work and
 * projects, the projects they starred, then what spans projects and Work
 * Settings. A project's own pages are its tabs (ProjectShell). */
export function WorkNav({
  pages,
  page,
  collapsed,
  go,
  onCreate,
}: {
  /** pages are the Work pages the person sees, in order. */
  pages: Item[];
  page: Page;
  collapsed: boolean;
  go: (p: Page) => void;
  onCreate: (project: string) => void;
}) {
  const projects = useWorkProjects() ?? [];
  const project = projectOf(useWorkHash());
  const starred = projects.filter((p) => p.starred);
  const inStarred = starred.some((p) => p.key === project);
  const shown = pages.filter(([p]) => inWorkSidebar(p));
  const first: Page[] = ["Your work", "Work projects"];
  // Automation Rules are a section of Work Settings, and a project that is
  // not starred is under Projects.
  const holds = (p: Page) =>
    (p === "Work settings" && page === "Work automation") ||
    (p === "Work projects" && project !== "" && !inStarred);
  const list = (items: Item[], label: string) =>
    items.length > 0 && (
      <nav aria-label={label} className="work-nav">
        {items.map(([p, Icon]) => (
          <button
            key={p}
            type="button"
            title={collapsed ? navTitle(p) : undefined}
            aria-current={p === page ? "page" : holds(p) || undefined}
            className={p === page || holds(p) ? "active" : ""}
            onClick={() => go(p)}
          >
            <Icon size={19} aria-hidden />
            <span className="nav-text">{navTitle(p)}</span>
          </button>
        ))}
      </nav>
    );
  const mayCreate = projects.some((p) => p.can.includes("create"));
  return (
    <>
      <WorkShortcuts
        onCreate={mayCreate ? () => onCreate(project) : undefined}
      />
      {mayCreate && (
        <button
          type="button"
          className="primary work-create"
          title={collapsed ? "Create Issue" : undefined}
          onClick={() => onCreate(project)}
        >
          <Plus size={18} aria-hidden="true" />
          <span className="nav-text">Create Issue</span>
        </button>
      )}
      {list(
        shown.filter(([p]) => first.includes(p)),
        "Main navigation",
      )}
      {starred.length > 0 && (
        <>
          <div className="nav-label work-nav-label">Starred Projects</div>
          <nav aria-label="Starred Projects" className="work-nav">
            {starred.map((p) => (
              <button
                key={p.key}
                type="button"
                title={collapsed ? p.name : undefined}
                aria-current={p.key === project || undefined}
                className={p.key === project ? "active" : ""}
                onClick={() => {
                  location.hash = workHash(p.key);
                }}
              >
                <ProjectBadge projectKey={p.key} />
                <span className="nav-text">{p.name}</span>
              </button>
            ))}
          </nav>
        </>
      )}
      {list(
        shown.filter(([p]) => !first.includes(p) && p !== "Work settings"),
        "Across Projects",
      )}
      {list(
        shown.filter(([p]) => p === "Work settings"),
        "Work Settings",
      )}
    </>
  );
}
