import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { projectSettingsHash, workHash } from "../../lib/workroute";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { can, workApi, type Project, type WorkSettings } from "./model";
import { CreateProject } from "./ProjectTemplates";
import { ProjectBadge, ProjectStar } from "./ProjectBadge";
import { projectsChanged, projectsEvent } from "./store";
import "./work.css";

/** WorkProjects lists the projects the person may browse and creates
 * projects; each opens on its Summary. */
export default function WorkProjects() {
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [archived, setArchived] = useState(false);
  const [settings, setSettings] = useState<WorkSettings | null>(null);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const load = () =>
    workApi
      .projects(archived)
      .then((list) => {
        setProjects(list);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    window.addEventListener(projectsEvent, load);
    return () => window.removeEventListener(projectsEvent, load);
  }, [archived]);
  useLive(["api:/work/projects"], load);
  useEffect(() => {
    workApi
      .settings()
      .then(setSettings)
      .catch(() => {});
  }, []);
  const create = settings?.canCreateProjects && (
    <Button className="primary" onClick={() => setCreating(true)}>
      Create Project
    </Button>
  );
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Projects"
        description="Projects you may browse. Each project has a key, a lead and its own rights; nobody else sees it until its rules say so."
        action={create || undefined}
      />
      <ErrorBox error={error} />
      <label className="check">
        <input
          type="checkbox"
          checked={archived}
          onChange={(e) => setArchived(e.target.checked)}
        />
        Show Archived Projects
      </label>
      {!projects ? (
        !error && <LoadingPlaceholder label="Loading projects" />
      ) : projects.length === 0 ? (
        <Empty
          title={archived ? "No Archived Projects" : "No Projects Yet"}
          action={!archived && create}
        >
          {archived
            ? "Projects you archive show here, read-only, ready to restore."
            : "Projects you create or are given rights in show here."}
        </Empty>
      ) : (
        <ProjectCards projects={projects} />
      )}
      {creating && (
        <CreateProject
          onClose={() => setCreating(false)}
          onCreated={(p) => {
            setCreating(false);
            projectsChanged();
            location.hash = workHash(p.key, p.view);
          }}
        />
      )}
    </div>
  );
}

/** ProjectCards are projects as cards: the badge, the name, what kind it is
 * and how much is open. */
export function ProjectCards({ projects }: { projects: Project[] }) {
  return (
    <ul className="work-grid">
      {projects.map((p) => (
        <li key={p.id} className="work-card">
          <div className="work-card-head">
            <ProjectBadge projectKey={p.key} />
            <h3>
              <a href={workHash(p.key)}>{p.name}</a>
            </h3>
            <ProjectStar project={p} />
          </div>
          <p>
            {p.key} · {p.templateName} · Lead {p.leadName || "nobody"}
          </p>
          {p.description && <p>{p.description}</p>}
          <p>
            {p.open} open of {p.total}
          </p>
          <div className="work-actions">
            <a className="button" href={workHash(p.key, "list")}>
              View Issues
            </a>
            {can(p, "administer") && (
              <a
                className="button"
                href={projectSettingsHash(p.key, "details")}
              >
                Project Settings
              </a>
            )}
          </div>
        </li>
      ))}
    </ul>
  );
}
