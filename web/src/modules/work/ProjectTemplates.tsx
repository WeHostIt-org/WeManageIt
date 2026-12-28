// Create Project (docs/WORK.md): a gallery of templates, what each brings,
// then the project's name and key; and saving a project as a template.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { startSetup, type CustomSetup } from "./custom";
import { CustomProject, CustomProjectChoice } from "./CustomProject";
import { TypeMark } from "./marks";
import { can, type Project, type ProjectTemplate } from "./model";
import { findTemplates, groupsOf, keyFor } from "./gallery";

const path = "/work/project-templates";

const noTemplates: ProjectTemplate[] = [];

const viewNames: Record<string, string> = {
  backlog: "Backlog",
  board: "Board",
  list: "List",
  timeline: "Timeline",
  calendar: "Calendar",
  queues: "Queues",
};

export function CreateProject({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (p: Project) => void;
}) {
  const [list, setList] = useState<ProjectTemplate[] | null>(null);
  const [chosen, setChosen] = useState<ProjectTemplate | null>(null);
  const [custom, setCustom] = useState(false);
  // The set-up is kept while the person looks at the templates again.
  const [setup, setSetup] = useState<CustomSetup>(startSetup);
  const [group, setGroup] = useState("");
  const [words, setWords] = useState("");
  const [error, setError] = useState("");
  const load = () =>
    api<ProjectTemplate[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  async function remove(t: ProjectTemplate) {
    const sure = await confirmAction({
      title: `Remove Template “${t.name}”?`,
      body: "Projects made from it stay as they are.",
      confirmLabel: "Remove Template",
      danger: true,
    });
    if (!sure) return;
    setError("");
    try {
      await api(path + "/" + t.id, "DELETE");
      setGroup("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (custom)
    return (
      <CustomProject
        key="custom"
        templates={list ?? noTemplates}
        setup={setup}
        onChange={setSetup}
        onBack={() => setCustom(false)}
        onClose={onClose}
        onCreated={onCreated}
      />
    );
  if (chosen)
    return (
      <NameProject
        key="name"
        template={chosen}
        onBack={() => setChosen(null)}
        onClose={onClose}
        onCreated={onCreated}
      />
    );
  const groups = groupsOf(list ?? []);
  const found = findTemplates(list ?? [], group, words);
  return (
    <Modal key="pick" wide title="Create Project" onClose={onClose}>
      <p className="work-note">
        Choose what the project is for, or set it up yourself. You can change
        all of it later.
      </p>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading templates" />
      ) : (
        <div className="work-gallery">
          <div className="work-gallery-side">
            <input
              type="search"
              value={words}
              placeholder="Find a Template"
              aria-label="Find a template"
              onChange={(e) => setWords(e.target.value)}
            />
            <div role="group" aria-label="Kind of work">
              {["", ...groups].map((g) => (
                <button
                  key={g}
                  type="button"
                  aria-pressed={g === group}
                  onClick={() => setGroup(g)}
                >
                  {g || "All Templates"}
                </button>
              ))}
            </div>
          </div>
          <div className="work-gallery-main" aria-live="polite">
            <CustomProjectChoice onChoose={() => setCustom(true)} />
            {found.length === 0 && (
              <p className="work-note">
                No template fits. Try other words, or make a Custom Project.
              </p>
            )}
            {groupsOf(found).map((g) => (
              <section key={g} aria-label={g}>
                <h3>{g}</h3>
                <ul>
                  {found
                    .filter((t) => t.group === g)
                    .map((t) => (
                      <li key={t.id}>
                        <button
                          type="button"
                          className="work-template"
                          onClick={() => setChosen(t)}
                        >
                          <span className="work-template-name">
                            <TemplateMark template={t} />
                            <strong>{t.name}</strong>
                          </span>
                          <span>
                            {t.description ||
                              (t.savedBy && "Saved by " + t.savedBy)}
                          </span>
                        </button>
                        {t.canRemove && (
                          <button
                            type="button"
                            className="link"
                            aria-label={"Remove template " + t.name}
                            onClick={() => void remove(t)}
                          >
                            Remove
                          </button>
                        )}
                      </li>
                    ))}
                </ul>
              </section>
            ))}
          </div>
        </div>
      )}
    </Modal>
  );
}

function NameProject({
  template: t,
  onBack,
  onClose,
  onCreated,
}: {
  template: ProjectTemplate;
  onBack: () => void;
  onClose: () => void;
  onCreated: (p: Project) => void;
}) {
  const [form, setForm] = useState({ key: "", name: "", description: "" });
  const [error, setError] = useState("");
  async function create() {
    setError("");
    try {
      onCreated(
        await api<Project>("/work/projects", "POST", {
          ...form,
          template: t.id,
        }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal wide title={"Create Project: " + t.name} onClose={onClose}>
      <form
        className="work-new-project"
        onSubmit={(e) => {
          e.preventDefault();
          void create();
        }}
      >
        <div>
          <Field label="Name" required>
            <input
              value={form.name}
              maxLength={120}
              autoFocus
              onChange={(e) => {
                const name = e.target.value;
                setForm({
                  ...form,
                  name,
                  key:
                    form.key === "" || form.key === keyFor(form.name)
                      ? keyFor(name)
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
          <Field label="Description">
            <textarea
              value={form.description}
              maxLength={2000}
              onChange={(e) =>
                setForm({ ...form, description: e.target.value })
              }
            />
          </Field>
          <p className="work-note">
            You lead the project and hold every right in it. Add rules to share
            it.
          </p>
        </div>
        <TemplatePreview template={t} />
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onBack}>
            Change Template
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button type="submit" className="primary">
            Create Project
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** TemplateMark is the icon of the type that says most about a template:
 * not the epics above its work. */
function TemplateMark({ template: t }: { template: ProjectTemplate }) {
  const type =
    t.issueTypes.find((x) => !["Epic", "Initiative"].includes(x.name)) ??
    t.issueTypes[0];
  return (
    type && (
      <span aria-hidden="true">
        <TypeMark {...type} />
      </span>
    )
  );
}

/** TemplatePreview is what a template sets up: its board's columns, issue
 * types, fields and request types. */
function TemplatePreview({ template: t }: { template: ProjectTemplate }) {
  return (
    <section
      className="work-preview"
      aria-label={"What " + t.name + " sets up"}
    >
      {t.description && <p>{t.description}</p>}
      <h3>{t.board === "scrum" ? "Scrum Board" : "Kanban Board"}</h3>
      <ol className="work-preview-board">
        {t.statuses.map((s) => (
          <li key={s.name}>
            <span className={"badge work-status " + s.category}>{s.name}</span>
          </li>
        ))}
      </ol>
      <h3>Issue Types</h3>
      <ul className="work-preview-list">
        {t.issueTypes.map((x) => (
          <li key={x.name}>
            <TypeMark icon={x.icon} name={x.name} />
            <span aria-hidden="true">{x.name}</span>
          </li>
        ))}
      </ul>
      {t.fields.length > 0 && (
        <>
          <h3>Extra Fields</h3>
          <p>{t.fields.join(", ")}</p>
        </>
      )}
      {t.desk && (
        <>
          <h3>Support Portal</h3>
          <p>
            {t.requests.length > 0
              ? "People ask through these forms: " + t.requests.join(", ") + "."
              : "On, without forms yet."}
          </p>
        </>
      )}
      <p className="work-note">
        Opens on {viewNames[t.view] ?? "Summary"} the first time.
      </p>
    </section>
  );
}

/** SaveAsTemplate offers a project's set-up to the next project. */
export function SaveAsTemplate({ project }: { project: Project }) {
  const [open, setOpen] = useState(false);
  const [form, setForm] = useState({ name: "", description: "" });
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  if (!can(project, "administer")) return null;
  async function save() {
    setError("");
    try {
      const t = await api<ProjectTemplate>(path, "POST", {
        project: project.key,
        ...form,
      });
      setOpen(false);
      setSaved(`Saved. Create Project offers ${t.name}.`);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <Button
        onClick={() => {
          setSaved("");
          setError("");
          setForm({ name: project.name, description: "" });
          setOpen(true);
        }}
      >
        Save as Template
      </Button>
      <span className="work-note" role="status">
        {saved}
      </span>
      {open && (
        <Modal title="Save as Template" onClose={() => setOpen(false)}>
          <p className="work-note">
            Keeps the issue types, workflows, boards, screens, fields,
            components, request forms and notices. Issues, people and rights are
            left out. Everyone who may create projects can use it.
          </p>
          <Field label="Name" required>
            <input
              value={form.name}
              maxLength={80}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
          </Field>
          <Field label="Description">
            <textarea
              value={form.description}
              maxLength={500}
              onChange={(e) =>
                setForm({ ...form, description: e.target.value })
              }
            />
          </Field>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setOpen(false)}>
              Cancel
            </button>
            <Button className="primary" onClick={save}>
              Save Template
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}
