import type { ComponentType } from "react";
import {
  Columns3,
  LayoutDashboard,
  ListFilter,
  Plus,
  type LucideIcon,
} from "lucide-react";
import { inWorkSidebar, projectOf, workHash } from "../../lib/workroute";
import { navTitle, type Page } from "../../lib/workspaces";
import { ProjectBadge } from "./ProjectBadge";
import { WorkShortcuts } from "./ShortcutList";
import { markHash, useMarks, useWorkHash, useWorkProjects } from "./store";
import type { Mark, Project } from "./model";
import { useWorkNeeds } from "./useNeeds";
import "./projectbadge.css";
import "./frame.css";

type Item = [Page, ComponentType<{ size?: number; "aria-hidden"?: boolean }>];

/** recentShown is how many projects the sidebar lists under Recent. */
const recentShown = 4;

/** WorkCreateButton is Create Issue in the header, beside the search, for
 * someone who may create in at least one project. */
export function WorkCreateButton({
  onCreate,
}: {
  onCreate: (project: string) => void;
}) {
  const projects = useWorkProjects() ?? [];
  const project = projectOf(useWorkHash());
  if (!projects.some((p) => p.can.includes("create"))) return null;
  return (
    <button
      type="button"
      className="primary head-create"
      aria-label="Create Issue"
      title="Create Issue"
      onClick={() => onCreate(project)}
    >
      <Plus size={18} aria-hidden="true" />
      <span>Create</span>
    </button>
  );
}

const markIcons: Record<Mark["kind"], LucideIcon> = {
  board: Columns3,
  filter: ListFilter,
  dashboard: LayoutDashboard,
};

/** WorkNav is the sidebar in Work: Home and Projects, the projects the
 * person starred and opened lately, then what spans projects and Work
 * Settings. A project's own pages are its tabs (ProjectShell). */
export function WorkNav({
  pages,
  page,
  collapsed,
  createHere,
  approvals,
  go,
  openAt,
  onCreate,
}: {
  /** pages are the Work pages the person sees, in order. */
  pages: Item[];
  page: Page;
  collapsed: boolean;
  /** createHere puts Create Issue here: the classic header has no room. */
  createHere: boolean;
  /** approvals: the person can open Approvals. */
  approvals: boolean;
  /** go and openAt open a page or an address from its start. */
  go: (p: Page) => void;
  openAt: (hash: string) => void;
  onCreate: (project: string) => void;
}) {
  const projects = useWorkProjects() ?? [];
  const waiting = useWorkNeeds(approvals).needs.length;
  const project = projectOf(useWorkHash());
  const starred = projects.filter((p) => p.starred);
  const recent = projects
    .filter((p) => p.viewedAt && !p.starred && !p.archivedAt)
    .sort((a, b) => Date.parse(b.viewedAt!) - Date.parse(a.viewedAt!))
    .slice(0, recentShown);
  const marks = useMarks().filter((m) => m.starred);
  const listed = [...starred, ...recent].some((p) => p.key === project);
  const shown = pages.filter(([p]) => inWorkSidebar(p));
  const first: Page[] = ["Your work", "Work projects"];
  // Automation Rules are a section of Work Settings, and a project that is
  // not listed is under Projects.
  const holds = (p: Page) =>
    (p === "Work settings" && page === "Work automation") ||
    (p === "Work projects" && project !== "" && !listed);
  const list = (items: Item[], label: string, heading = false) =>
    items.length > 0 && (
      <>
        {heading && <div className="nav-label work-nav-label">{label}</div>}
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
              {p === "Your work" && waiting > 0 && (
                <span className="nav-count">
                  {waiting}
                  <span className="sr-only"> need you</span>
                </span>
              )}
            </button>
          ))}
        </nav>
      </>
    );
  const projectList = (items: Project[], label: string) =>
    items.length > 0 && (
      <>
        <div className="nav-label work-nav-label">{label}</div>
        <nav aria-label={label} className="work-nav">
          {items.map((p) => (
            <button
              key={p.key}
              type="button"
              title={collapsed ? p.name : undefined}
              aria-current={p.key === project || undefined}
              className={p.key === project ? "active" : ""}
              onClick={() => openAt(workHash(p.key))}
            >
              <ProjectBadge projectKey={p.key} />
              <span className="nav-text">{p.name}</span>
            </button>
          ))}
        </nav>
      </>
    );
  const mayCreate = projects.some((p) => p.can.includes("create"));
  return (
    <>
      <WorkShortcuts
        onCreate={mayCreate ? () => onCreate(project) : undefined}
      />
      {createHere && mayCreate && (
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
      {projectList(starred, "Starred Projects")}
      {marks.length > 0 && (
        <>
          <div className="nav-label work-nav-label">Starred Views</div>
          <nav aria-label="Starred Views" className="work-nav">
            {marks.map((m) => {
              const Icon = markIcons[m.kind];
              return (
                <button
                  key={m.kind + m.id}
                  type="button"
                  title={collapsed ? m.name : undefined}
                  onClick={() => openAt(markHash(m))}
                >
                  {m.projectKey ? (
                    <ProjectBadge projectKey={m.projectKey} />
                  ) : (
                    <Icon size={19} aria-hidden="true" />
                  )}
                  <span className="nav-text">
                    {m.name}
                    {m.projectKey && (
                      <span className="sr-only"> in {m.projectKey}</span>
                    )}
                  </span>
                </button>
              );
            })}
          </nav>
        </>
      )}
      {projectList(recent, "Recent Projects")}
      {list(
        shown.filter(([p]) => !first.includes(p) && p !== "Work settings"),
        "Across Projects",
        true,
      )}
      {list(
        shown.filter(([p]) => p === "Work settings"),
        "Work Settings",
      )}
    </>
  );
}
