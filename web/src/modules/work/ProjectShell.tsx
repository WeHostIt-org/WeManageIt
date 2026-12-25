import { lazy, Suspense, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { pageVisible, useSectionView } from "../../lib/sections";
import {
  flatTarget,
  workHash,
  workRoute,
  workTabs,
  type WorkTab,
} from "../../lib/workroute";
import type { Page } from "../../lib/workspaces";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox } from "../../components/ui";
import { ResourceHeader, Tabs } from "../../components/workspace";
import {
  boardApi,
  issueFromHash,
  templates,
  workApi,
  type Project,
} from "./model";
import { ProjectBadge, ProjectStar } from "./ProjectBadge";
import { projectsChanged, projectsEvent, useWorkHash } from "./store";
import "./work.css";

const IssueView = lazy(() => import("./IssueView"));
const Summary = lazy(() => import("./Summary"));
const Timeline = lazy(() => import("./Timeline"));
const Backlog = lazy(() => import("./Backlog"));
const Boards = lazy(() => import("./Boards"));
const List = lazy(() => import("./Issues"));
const Calendar = lazy(() => import("./WorkCalendar"));
const Reports = lazy(() => import("./Reports"));
const Queues = lazy(() => import("./ServiceDesk"));
const ProjectSettings = lazy(() => import("./ProjectSettings"));

/** ProjectShell is every page inside a project: its header and tabs over
 * the tab the address names, or one issue. A link from before projects had
 * tabs goes to the project it means. */
export default function ProjectShell({ page }: { page: Page }) {
  const hash = useWorkHash();
  const issue = issueFromHash(hash);
  const route = workRoute(hash);
  if (issue)
    return (
      <Suspense fallback={<LoadingPlaceholder label="Loading the issue" />}>
        <IssueView issueKey={issue} />
      </Suspense>
    );
  if (!route) return <OldLink page={page} hash={hash} />;
  return (
    <ProjectPage
      key={route.key}
      projectKey={route.key}
      tab={route.tab}
      section={route.section}
    />
  );
}

/** OldLink sends #Work boards, #Issues and the like where they go now. */
function OldLink({ page, hash }: { page: Page; hash: string }) {
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    const board = new URLSearchParams(hash.split("?")[1] ?? "").get("board");
    Promise.all([
      workApi.projects(),
      board ? boardApi.list().catch(() => []) : [],
    ])
      .then(([projects, boards]) => {
        if (live) location.replace(flatTarget(page, hash, projects, boards));
      })
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [page, hash]);
  return error ? (
    <ErrorBox error={error} />
  ) : (
    <LoadingPlaceholder label="Opening the project" />
  );
}

function ProjectPage({
  projectKey,
  tab,
  section,
}: {
  projectKey: string;
  tab: WorkTab;
  section: string;
}) {
  const [project, setProject] = useState<Project | null>(null);
  const [missing, setMissing] = useState(false);
  const [error, setError] = useState("");
  const view = useSectionView();
  const load = () =>
    workApi
      .project(projectKey)
      .then((p) => {
        setProject(p);
        setMissing(false);
        setError("");
      })
      .catch((e) => {
        if ((e as { status?: number })?.status === 404) setMissing(true);
        else setError(message(e));
      });
  useEffect(() => {
    void load().then(() =>
      // Work opens on this project next time; losing that is no error.
      api(
        `/work/projects/${encodeURIComponent(projectKey)}/visit`,
        "POST",
      ).catch(() => {}),
    );
    window.addEventListener(projectsEvent, load);
    return () => window.removeEventListener(projectsEvent, load);
  }, [projectKey]);
  useLive(["api:/work/projects"], load);
  if (missing)
    return (
      <Empty
        title="Project Not Found"
        action={
          <a className="button" href="#Work projects">
            View Projects
          </a>
        }
      >
        There is no project {projectKey} that you may browse.
      </Empty>
    );
  if (!project)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the project" />
    );
  const tabs = workTabs.filter(
    (t) =>
      t.id === tab ||
      ((t.id !== "queues" || project.desk) && pageVisible(view, t.page)),
  );
  return (
    <div className="work-page work-project">
      <ResourceHeader
        crumbs={[
          {
            label: "Projects",
            onClick: () => {
              location.hash = "#Work projects";
            },
          },
          { label: project.name },
        ]}
        mark={<ProjectBadge projectKey={project.key} />}
        title={project.name}
        kind={templates[project.template]?.label ?? project.template}
        meta={
          `Key ${project.key} · Lead ${project.leadName || "nobody"}` +
          (project.archivedAt ? " · Archived: its issues are read-only" : "")
        }
        actions={<ProjectStar project={project} />}
      />
      <ErrorBox error={error} />
      <Tabs
        label={`${project.name} pages`}
        active={tab}
        tabs={tabs}
        onChange={(id) => {
          location.hash = workHash(project.key, id as WorkTab);
        }}
      >
        <Suspense fallback={<LoadingPlaceholder label="Opening" />}>
          <div className="work-page">
            {tab === "summary" && <Summary project={project} />}
            {tab === "timeline" && <Timeline project={project} />}
            {tab === "backlog" && <Backlog project={project} />}
            {tab === "board" && <Boards project={project} />}
            {tab === "list" && <List project={project} />}
            {tab === "calendar" && <Calendar project={project} />}
            {tab === "reports" && <Reports project={project} />}
            {tab === "queues" && <Queues project={project} />}
            {tab === "settings" && (
              <ProjectSettings
                project={project}
                section={section}
                onChange={projectsChanged}
              />
            )}
          </div>
        </Suspense>
      </Tabs>
    </div>
  );
}
