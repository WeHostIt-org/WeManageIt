import {
  lazy,
  Suspense,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type MouseEvent,
} from "react";
import { FolderKanban, Settings2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { usePane } from "../../lib/panes";
import { wikiFromLocation } from "../../lib/wiki";
import { pageVisible, useSectionView } from "../../lib/sections";
import {
  flatTarget,
  workHash,
  workRoute,
  workTabs,
  type WorkTab,
} from "../../lib/workroute";
import {
  detailFromLocation,
  unknownHash,
  type Page,
} from "../../lib/workspaces";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Modal } from "../../components/ui";
import { PageGuide } from "../../components/PageGuide";
import RowMenu from "../../components/RowMenu";
import Splitter from "../../components/Splitter";
import { Tabs } from "../../components/workspace";
import { besideOf, hashWith, linkedIssue, usualPanel } from "./panel";
import { boardApi, issueFromHash, workApi, type Project } from "./model";
import { ProjectBadge, ProjectStar } from "./ProjectBadge";
import {
  projectsChanged,
  projectsEvent,
  usePreferences,
  useWorkHash,
} from "./store";
import "./work.css";

const IssueView = lazy(() => import("./IssueView"));
const Summary = lazy(() => import("./Summary"));
const Timeline = lazy(() => import("./Timeline"));
const Backlog = lazy(() => import("./Backlog"));
const Boards = lazy(() => import("./Boards"));
const List = lazy(() => import("./Issues"));
const Calendar = lazy(() => import("./WorkCalendar"));
const Forms = lazy(() => import("./Forms"));
const Development = lazy(() => import("./Development"));
const Reports = lazy(() => import("./Reports"));
const Queues = lazy(() => import("./ServiceDesk"));
const ProjectSettings = lazy(() => import("./ProjectSettings"));

/** besideFrom is the width a page needs to keep an issue beside it: the
 * same as frame.css's container query (60rem). */
const besideFrom = 960;

/** ProjectShell is every page inside a project: its header and tabs over
 * the tab the address names, or one issue. A link from before projects had
 * tabs goes to the project it means. */
export default function ProjectShell({ page }: { page: Page }) {
  // A guide, a server or an address that names nothing opens over this page,
  // which stays as it was underneath. Reading that address as an old link
  // would send the person straight back here.
  const now = useWorkHash();
  const own = useRef("");
  if (!wikiFromLocation() && !detailFromLocation() && !unknownHash())
    own.current = now;
  const hash = own.current;
  const issue = issueFromHash(hash);
  const route = workRoute(hash);
  if (issue)
    return (
      <Suspense fallback={<LoadingPlaceholder label="Loading the issue" />}>
        <IssueView issueKey={issue} />
      </Suspense>
    );
  if (!route && !hash) return null;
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
  // The issue beside the page, and what had the focus when it was opened.
  const beside = besideOf(useWorkHash());
  const frame = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLElement>(null);
  const opener = useRef("");
  const moveFocus = useRef(false);
  const popup = usePreferences().issueOpens === "popup";
  // The panel's size, in percent: the usual one until the person drags it.
  const [usual, setUsual] = useState(34);
  const ready = !!project;
  useLayoutEffect(() => {
    const el = frame.current;
    if (!el) return;
    const measure = () =>
      setUsual(
        usualPanel(
          el.clientWidth,
          parseFloat(getComputedStyle(document.documentElement).fontSize),
        ),
      );
    measure();
    if (typeof ResizeObserver !== "function") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [ready]);
  const [size, setSize] = usePane("work/issue", usual);
  useEffect(() => {
    if (beside && moveFocus.current)
      panel.current?.focus({ preventScroll: true });
    moveFocus.current = false;
  }, [beside]);
  // A plain click on an issue's link opens it beside the page. Where there
  // is no room, or with a key held, the link opens the issue's own page.
  function openBeside(e: MouseEvent) {
    if (e.defaultPrevented || e.button !== 0) return;
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const link = (e.target as Element).closest("a");
    const key = linkedIssue(link?.getAttribute("href") ?? null);
    if (!key || link?.target || link?.dataset.full !== undefined) return;
    if (tab === "settings" || (frame.current?.clientWidth ?? 0) < besideFrom)
      return;
    e.preventDefault();
    if (!panel.current?.contains(link)) opener.current = key;
    moveFocus.current = true;
    location.hash = hashWith(location.hash, { issue: key });
  }
  function close() {
    location.hash = hashWith(location.hash, { issue: "" });
    const back = opener.current;
    requestAnimationFrame(() =>
      frame.current
        ?.querySelector<HTMLElement>(`a[href="#work/${CSS.escape(back)}"]`)
        ?.focus(),
    );
  }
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
  // Project Settings is in the project's menu, and a tab while it is open.
  const tabs = workTabs.filter(
    (t) =>
      t.id === tab ||
      (t.id !== "settings" &&
        (t.id !== "queues" || project.desk) &&
        pageVisible(view, t.page)),
  );
  return (
    <div
      className="work-frame"
      data-panel={(!popup && beside) || undefined}
      style={{ "--work-panel": size + "cqi" } as CSSProperties}
      ref={frame}
      onClick={openBeside}
    >
      <div className="work-sheet work-page work-project">
        <ProjectHead project={project} />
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
              {tab === "forms" && <Forms project={project} />}
              {tab === "development" && <Development project={project} />}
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
      {beside && popup && (
        <Modal
          title={`Issue ${beside}`}
          wide
          className="work-popup"
          onClose={close}
          // A field saves by itself; text someone is writing does not.
          unsaved={(d) =>
            [...d.querySelectorAll("textarea")].some((t) => t.value.trim())
          }
        >
          <Suspense fallback={<LoadingPlaceholder label="Loading the issue" />}>
            <IssueView issueKey={beside} pane onClose={close} />
          </Suspense>
        </Modal>
      )}
      {beside && !popup && (
        <Splitter
          label="Issue Panel Size"
          value={size}
          min={20}
          max={65}
          floor={360}
          orientation="vertical"
          grow={-1}
          onChange={setSize}
        />
      )}
      {beside && !popup && (
        <aside
          className="work-panel"
          aria-label={`Issue ${beside}`}
          ref={panel}
          tabIndex={-1}
          onKeyDown={(e) => {
            // A field, a menu or a dialog in it has its own Escape.
            if (e.key !== "Escape" || e.defaultPrevented) return;
            if ((e.target as Element).closest("dialog,input,select,textarea"))
              return;
            close();
          }}
        >
          <Suspense fallback={<LoadingPlaceholder label="Loading the issue" />}>
            <IssueView issueKey={beside} pane onClose={close} />
          </Suspense>
        </aside>
      )}
    </div>
  );
}

/** ProjectHead is one row: the project's badge, name, star and menu. */
function ProjectHead({ project }: { project: Project }) {
  return (
    <header className="work-head resource-title" data-tour="page-title">
      <ProjectBadge projectKey={project.key} />
      <h1>{project.name}</h1>
      <PageGuide />
      <ProjectStar project={project} />
      <RowMenu
        label={project.name}
        actions={[
          {
            label: "Project Settings",
            icon: Settings2,
            onSelect: () => {
              location.hash = workHash(project.key, "settings");
            },
          },
          {
            label: "All Projects",
            icon: FolderKanban,
            onSelect: () => {
              location.hash = "#Work projects";
            },
          },
        ]}
      />
      {project.archivedAt && (
        <span className="work-muted">Archived: its issues are read-only</span>
      )}
    </header>
  );
}
