import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { projectSettingsHash, workHash } from "../../lib/workroute";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  can,
  templates,
  workApi,
  type Project,
  type WorkSettings,
} from "./model";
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
            location.hash = workHash(p.key);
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
            {p.key} · {templates[p.template]?.label ?? p.template} · Lead{" "}
            {p.leadName || "nobody"}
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

function CreateProject({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (p: Project) => void;
}) {
  const [form, setForm] = useState({
    key: "",
    name: "",
    template: "software",
    description: "",
  });
  const [error, setError] = useState("");
  async function create() {
    setError("");
    try {
      onCreated(await api<Project>("/work/projects", "POST", form));
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Create Project" onClose={onClose}>
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={120}
            onChange={(e) => {
              const name = e.target.value;
              const auto = name
                .toUpperCase()
                .replace(/[^A-Z0-9]/g, "")
                .slice(0, 6);
              setForm({
                ...form,
                name,
                key:
                  form.key === "" || form.key === suggest(form.name)
                    ? auto
                    : form.key,
              });
            }}
          />
        </Field>
        <Field
          label="Key"
          required
          hint="2 to 10 capital letters and digits, starting with a letter. Issue keys start with it, and it never changes."
        >
          <input
            value={form.key}
            maxLength={10}
            spellCheck={false}
            onChange={(e) =>
              setForm({ ...form, key: e.target.value.toUpperCase() })
            }
          />
        </Field>
        <Field label="Template">
          <select
            value={form.template}
            onChange={(e) => setForm({ ...form, template: e.target.value })}
          >
            {Object.entries(templates).map(([id, t]) => (
              <option key={id} value={id}>
                {t.label}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <p className="help-text">{templates[form.template]?.hint}</p>
      <Field label="Description">
        <textarea
          value={form.description}
          maxLength={4000}
          onChange={(e) => setForm({ ...form, description: e.target.value })}
        />
      </Field>
      <p className="help-text">
        You lead the project and hold every right in it. Add rules to share it.
      </p>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" onClick={create}>
          Create Project
        </Button>
      </div>
    </Modal>
  );
}

const suggest = (name: string) =>
  name
    .toUpperCase()
    .replace(/[^A-Z0-9]/g, "")
    .slice(0, 6);
