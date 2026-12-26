// Shared schemes (docs/WORK.md, Shared Schemes): the settings of one
// project kept under a name and applied to many.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { SettingScope } from "../../components/SettingsSection";
import { workApi, type Project } from "./model";

type SchemeUse = {
  projectId: string;
  projectKey: string;
  name: string;
  behind: boolean;
  appliedBy: string;
  appliedAt: string;
};
type Scheme = {
  id: string;
  name: string;
  description: string;
  parts: { included: string[] };
  revision: number;
  archived: boolean;
  updatedBy: string;
  updatedAt: string;
  uses: SchemeUse[];
};
type Applied = {
  projectKey: string;
  name: string;
  done: boolean;
  problems: string[];
};

const partLabels: Record<string, string> = {
  rights: "Rights",
  notifications: "Notifications",
  workflows: "Workflows",
  screens: "Screens",
};
const enc = encodeURIComponent;

/** Schemes lists shared schemes; administrators only. */
export function Schemes({ admin }: { admin: boolean }) {
  const [list, setList] = useState<Scheme[] | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [editing, setEditing] = useState<Scheme | "new" | null>(null);
  const [applying, setApplying] = useState<Scheme | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    api<Scheme[]>("/work/schemes")
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    if (!admin) return;
    void load();
    workApi
      .projects()
      .then((l) => setProjects(l.filter((p) => !p.archivedAt)))
      .catch((e) => setError(message(e)));
  }, [admin]);
  if (!admin)
    return (
      <Panel title="Shared Schemes">
        <p className="work-note">Only administrators use shared schemes.</p>
      </Panel>
    );
  return (
    <Panel
      title="Shared Schemes"
      action={
        <Button className="primary" onClick={() => setEditing("new")}>
          New Scheme
        </Button>
      }
    >
      <SettingScope
        scope="workspace"
        detail="in the projects a scheme is applied to"
      />
      <p className="help-text">
        A scheme keeps one project&apos;s rights, notifications, workflows and
        screens, to apply to others.
      </p>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading schemes" />
      ) : list.length === 0 ? (
        <p className="work-note">No schemes yet.</p>
      ) : (
        <ul className="work-list">
          {list.map((s) => (
            <li key={s.id}>
              <span className="work-summary">
                <strong>{s.name}</strong>{" "}
                {s.archived && <Badge>Archived</Badge>}{" "}
                <span className="work-muted">
                  {s.parts.included.map((p) => partLabels[p] ?? p).join(", ")}
                  {", changed " + formatDateTime(s.updatedAt)}
                </span>
                {s.description && <p>{s.description}</p>}
                {s.uses.length > 0 && (
                  <p className="work-muted">
                    Used by{" "}
                    {s.uses
                      .map((u) => u.name + (u.behind ? " (Behind)" : ""))
                      .join(", ")}
                  </p>
                )}
              </span>
              {!s.archived && (
                <Button
                  aria-label={`Apply ${s.name}`}
                  onClick={() => setApplying(s)}
                >
                  Apply
                </Button>
              )}
              <button
                type="button"
                aria-label={`Edit ${s.name}`}
                onClick={() => setEditing(s)}
              >
                Edit
              </button>
            </li>
          ))}
        </ul>
      )}
      {editing && (
        <SchemeEditor
          scheme={editing === "new" ? null : editing}
          projects={projects}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {applying && (
        <ApplyScheme
          scheme={applying}
          projects={projects}
          onClose={() => {
            setApplying(null);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function SchemeEditor({
  scheme,
  projects,
  onClose,
  onSaved,
}: {
  scheme: Scheme | null;
  projects: Project[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(scheme?.name ?? "");
  const [description, setDescription] = useState(scheme?.description ?? "");
  const [from, setFrom] = useState("");
  const [include, setInclude] = useState(
    scheme?.parts.included ?? Object.keys(partLabels),
  );
  const [error, setError] = useState("");
  async function save(archived: boolean) {
    setError("");
    const body = {
      name,
      description,
      fromProject: from,
      include: from ? include : [],
      archived,
      revision: scheme?.revision ?? 0,
    };
    try {
      await (scheme
        ? api("/work/schemes/" + enc(scheme.id), "PUT", body)
        : api("/work/schemes", "POST", body));
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={scheme ? "Edit Scheme" : "New Scheme"} onClose={onClose}>
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={name}
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <input
            value={description}
            maxLength={500}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field
          label={scheme ? "Take the Settings Again From" : "Take From Project"}
          required={!scheme}
        >
          <select value={from} onChange={(e) => setFrom(e.target.value)}>
            <option value="">
              {scheme ? "Keep the Settings" : "Choose a project"}
            </option>
            {projects.map((p) => (
              <option key={p.id} value={p.key}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        {from && (
          <fieldset className="work-checks">
            <legend>Include</legend>
            {Object.entries(partLabels).map(([id, label]) => (
              <label key={id} className="check">
                <input
                  type="checkbox"
                  checked={include.includes(id)}
                  onChange={(e) =>
                    setInclude(
                      e.target.checked
                        ? [...include, id]
                        : include.filter((x) => x !== id),
                    )
                  }
                />
                {label}
              </label>
            ))}
          </fieldset>
        )}
      </div>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        {scheme && (
          <Button onClick={() => save(!scheme.archived)}>
            {scheme.archived ? "Restore Scheme" : "Archive Scheme"}
          </Button>
        )}
        <Button
          className="primary"
          disabled={
            !name.trim() ||
            (!scheme && !from) ||
            (!!from && include.length === 0)
          }
          onClick={() => save(scheme?.archived ?? false)}
        >
          Save Scheme
        </Button>
      </div>
    </Modal>
  );
}

/** ApplyScheme picks projects, says what is replaced, and shows what each
 * project took. */
function ApplyScheme({
  scheme,
  projects,
  onClose,
}: {
  scheme: Scheme;
  projects: Project[];
  onClose: () => void;
}) {
  const [picked, setPicked] = useState<string[]>([]);
  const [done, setDone] = useState<Applied[] | null>(null);
  const [error, setError] = useState("");
  return (
    <Modal title={`Apply ${scheme.name}`} onClose={onClose}>
      {done ? (
        <ul className="work-list" role="status">
          {done.map((d) => (
            <li key={d.projectKey}>
              <span className="work-summary">{d.name || d.projectKey}</span>
              <Badge tone={d.done ? "good" : "bad"}>
                {d.done ? "Applied" : "Partly or Not Applied"}
              </Badge>
              {d.problems.length > 0 && <span>{d.problems.join("; ")}</span>}
            </li>
          ))}
        </ul>
      ) : (
        <>
          <p className="work-warning">
            Replaces these settings in every project you choose:{" "}
            {scheme.parts.included
              .map((p) => partLabels[p] ?? p)
              .join(", ")
              .toLowerCase()}
            .
            {scheme.parts.included.includes("workflows") &&
              " Issues whose status a new workflow lacks move to its first status."}
          </p>
          <fieldset className="work-checks">
            <legend>Projects</legend>
            {projects.map((p) => {
              const use = scheme.uses.find((u) => u.projectId === p.id);
              return (
                <label key={p.id} className="check">
                  <input
                    type="checkbox"
                    checked={picked.includes(p.id)}
                    onChange={(e) =>
                      setPicked(
                        e.target.checked
                          ? [...picked, p.id]
                          : picked.filter((x) => x !== p.id),
                      )
                    }
                  />
                  {p.name}
                  {use && (use.behind ? " (Behind)" : " (Uses It)")}
                </label>
              );
            })}
          </fieldset>
        </>
      )}
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          {done ? "Close" : "Cancel"}
        </button>
        {!done && (
          <Button
            className="primary"
            disabled={picked.length === 0 || picked.length > 50}
            onClick={async () => {
              setError("");
              try {
                setDone(
                  await api<Applied[]>(
                    `/work/schemes/${enc(scheme.id)}/apply`,
                    "POST",
                    { projects: picked, confirm: true },
                  ),
                );
              } catch (e) {
                setError(message(e));
              }
            }}
          >
            {picked.length === 1
              ? "Apply to 1 Project"
              : `Apply to ${picked.length} Projects`}
          </Button>
        )}
      </div>
    </Modal>
  );
}
