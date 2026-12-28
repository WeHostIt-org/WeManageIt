// Create Custom Project (docs/WORK.md, Custom Projects): the project is set
// up on its own board. Issue types, fields and options stand beside it, and
// each column is a status to name, order and remove.
import { useEffect, useRef, useState } from "react";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  Plus,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  customFieldTypes,
  customInput,
  customTabs,
  exampleValue,
  hasChoices,
  maxFields,
  maxStatuses,
  moved,
  nextId,
  offeredTypes,
  startSetup,
  withOptions,
  type CustomSetup,
  type NamedType,
} from "./custom";
import { keyFor } from "./gallery";
import { TypeMark } from "./marks";
import {
  fieldTypeLabels,
  workApi,
  type FieldType,
  type Project,
  type ProjectTemplate,
  type Status,
} from "./model";
import "./custom.css";

const tabNames: Record<string, string> = {
  summary: "Summary",
  timeline: "Timeline",
  backlog: "Backlog",
  board: "Board",
  list: "List",
  calendar: "Calendar",
  queues: "Queues",
};
const categories: [Status["category"], string][] = [
  ["todo", "To Do"],
  ["in_progress", "In Progress"],
  ["done", "Done"],
];
const newTypeIcons = [
  ["package", "Package"],
  ["flag", "Flag"],
  ["lightbulb", "Light Bulb"],
  ["rocket", "Rocket"],
  ["file-text", "Page"],
  ["shopping-cart", "Cart"],
  ["contact", "Person"],
  ["image", "Picture"],
  ["bug", "Bug"],
  ["bookmark", "Bookmark"],
];

/** CustomProjectChoice opens the custom set-up from the template gallery. */
export function CustomProjectChoice({ onChoose }: { onChoose: () => void }) {
  return (
    <button type="button" className="work-custom-choice" onClick={onChoose}>
      <span className="work-custom-icon" aria-hidden="true">
        <SlidersHorizontal size={20} />
      </span>
      <span>
        <strong>Custom Project</strong>
        <span>
          Choose your own issue types, statuses, fields and options. No workflow
          rules unless you add them.
        </span>
      </span>
      <ArrowRight size={18} aria-hidden="true" />
    </button>
  );
}

export function CustomProject({
  templates,
  setup: s,
  onChange,
  onBack,
  onClose,
  onCreated,
}: {
  templates: ProjectTemplate[];
  setup: CustomSetup;
  onChange: (s: CustomSetup) => void;
  onBack: () => void;
  onClose: () => void;
  onCreated: (p: Project) => void;
}) {
  const [types, setTypes] = useState<NamedType[]>(() =>
    offeredTypes([], templates),
  );
  const [admin, setAdmin] = useState(false);
  const [error, setError] = useState("");
  const [asking, setAsking] = useState(false);
  // focus is the row whose name takes focus once it is on the page.
  const focus = useRef("");
  const root = useRef<HTMLFormElement>(null);
  useEffect(() => {
    workApi
      .types()
      .then((l) => setTypes(offeredTypes(l, templates)))
      .catch((e) => setError(message(e)));
    workApi
      .settings()
      .then((x) => setAdmin(x.canAdminister))
      .catch(() => {});
  }, [templates]);
  useEffect(() => {
    if (!focus.current) return;
    root.current
      ?.querySelector<HTMLElement>(`[data-row="${focus.current}"]`)
      ?.focus();
    focus.current = "";
  });
  const set = (change: Partial<CustomSetup>) => onChange({ ...s, ...change });
  const chosen = (t: NamedType) => s.types.some((x) => x.name === t.name);
  // Types made here are not Work's yet.
  const all = [
    ...types,
    ...s.types.filter((t) => !types.some((x) => x.name === t.name)),
  ];

  async function close() {
    if (asking) return;
    if (JSON.stringify(s) !== JSON.stringify(startSetup())) {
      setAsking(true);
      const sure = await confirmAction({
        title: "Discard This Project?",
        body: "What you have set up here is not kept.",
        confirmLabel: "Discard",
        danger: true,
      });
      setAsking(false);
      if (!sure) return;
    }
    onClose();
  }
  async function create() {
    setError("");
    try {
      onCreated(await api<Project>("/work/projects", "POST", customInput(s)));
    } catch (e) {
      setError(message(e));
    }
  }
  const count = (n: number, one: string, many: string) =>
    `${n} ${n === 1 ? one : many}`;

  return (
    <Modal
      wide
      title="Create Custom Project"
      onClose={() => void close()}
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        // The browser would close the dialog before the question is answered.
        e.preventDefault();
        void close();
      }}
    >
      <form
        ref={root}
        className="work-custom"
        onSubmit={(e) => {
          e.preventDefault();
          void create();
        }}
      >
        <div className="work-custom-side">
          <div>
            <div className="work-custom-names">
              <Field label="Name" required>
                <input
                  value={s.name}
                  maxLength={120}
                  required
                  autoFocus
                  onChange={(e) => {
                    const name = e.target.value;
                    set({
                      name,
                      key:
                        s.key === "" || s.key === keyFor(s.name)
                          ? keyFor(name)
                          : s.key,
                    });
                  }}
                />
              </Field>
              <Field label="Key" required>
                <input
                  value={s.key}
                  maxLength={10}
                  required
                  spellCheck={false}
                  onChange={(e) => set({ key: e.target.value.toUpperCase() })}
                />
              </Field>
            </div>
            <p className="work-note">
              Issue numbers start with the key, such as {s.key || "KEY"}-1. The
              key never changes.
            </p>
            <Field label="Description">
              <textarea
                value={s.description}
                maxLength={2000}
                rows={2}
                onChange={(e) => set({ description: e.target.value })}
              />
            </Field>
          </div>
          <section aria-label="Issue types">
            <h3>Issue Types</h3>
            <div className="work-custom-types">
              {all.map((t) => (
                <button
                  key={t.name}
                  type="button"
                  aria-pressed={chosen(t)}
                  onClick={() =>
                    set({
                      types: chosen(t)
                        ? s.types.filter((x) => x.name !== t.name)
                        : [...s.types, t],
                    })
                  }
                >
                  <span aria-hidden="true">
                    <TypeMark {...t} />
                  </span>
                  {t.name}
                  {chosen(t) && <Check size={15} aria-hidden="true" />}
                </button>
              ))}
            </div>
            {admin && (
              <NewType
                taken={all}
                onAdd={(t) => set({ types: [...s.types, t] })}
              />
            )}
          </section>
          <section aria-label="Fields">
            <h3>Fields</h3>
            {s.fields.length === 0 && (
              <p className="work-note">
                Extra details each issue holds, such as a cost or a place.
              </p>
            )}
            {s.fields.map((f) => {
              const change = (c: Partial<typeof f>) =>
                set({
                  fields: s.fields.map((x) =>
                    x.id === f.id ? { ...x, ...c } : x,
                  ),
                });
              return (
                <div key={f.id} className="work-custom-field">
                  <input
                    data-row={"field-" + f.id}
                    value={f.name}
                    maxLength={80}
                    required
                    placeholder="Field Name"
                    aria-label="Field name"
                    onChange={(e) => change({ name: e.target.value })}
                  />
                  <div>
                    <select
                      value={f.type}
                      aria-label={`Type of ${f.name || "the field"}`}
                      onChange={(e) =>
                        change({ type: e.target.value as FieldType })
                      }
                    >
                      {customFieldTypes.map((t) => (
                        <option key={t} value={t}>
                          {fieldTypeLabels[t]}
                        </option>
                      ))}
                    </select>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Remove ${f.name || "the field"}`}
                      onClick={() =>
                        set({ fields: s.fields.filter((x) => x.id !== f.id) })
                      }
                    >
                      <Trash2 size={16} aria-hidden="true" />
                    </button>
                  </div>
                  {hasChoices(f.type) && (
                    <input
                      value={f.options}
                      required
                      placeholder="Choices, with Commas Between"
                      aria-label={`Choices of ${f.name || "the field"}, with commas between`}
                      onChange={(e) => change({ options: e.target.value })}
                    />
                  )}
                </div>
              );
            })}
            {s.fields.length < maxFields && (
              <Button
                className="work-quiet"
                onClick={() => {
                  const id = nextId(s.fields);
                  focus.current = "field-" + id;
                  set({
                    fields: [
                      ...s.fields,
                      { id, name: "", type: "text", options: "" },
                    ],
                  });
                }}
              >
                <Plus size={16} aria-hidden="true" />
                Add Field
              </Button>
            )}
          </section>
          <section aria-label="Options">
            <h3>Options</h3>
            <Field label="Opens On">
              <select
                value={s.view}
                onChange={(e) => set({ view: e.target.value })}
              >
                {customTabs(s).map((t) => (
                  <option key={t} value={t}>
                    {tabNames[t]}
                  </option>
                ))}
              </select>
            </Field>
            <Option
              label="Move Freely"
              hint="Any card can go to any status, with no workflow rules."
              checked={s.free}
              onChange={(free) => set({ free })}
            />
            <Option
              label="Sprints"
              hint="Plan work in sprints from a backlog."
              checked={s.sprints}
              onChange={(sprints) => onChange(withOptions(s, { sprints }))}
            />
            <Option
              label="Support Portal"
              hint="People can send requests to this project."
              checked={s.desk}
              onChange={(desk) => onChange(withOptions(s, { desk }))}
            />
          </section>
        </div>
        <div className="work-custom-board">
          <p className="work-note">
            Each column is a status. New issues start in the first.
          </p>
          <div className="work-custom-columns" role="group" aria-label="Board">
            {s.statuses.map((x, i) => {
              const name = x.name || "this status";
              const change = (c: Partial<typeof x>) =>
                set({
                  statuses: s.statuses.map((y) =>
                    y.id === x.id ? { ...y, ...c } : y,
                  ),
                });
              const move = (by: -1 | 1) => {
                // The button at the end it reached is off and loses focus.
                const to = i + by;
                if (to === 0 || to === s.statuses.length - 1)
                  focus.current = "status-" + x.id;
                set({ statuses: moved(s.statuses, i, by) });
              };
              return (
                <div
                  key={x.id}
                  className="work-custom-column"
                  role="group"
                  aria-label={x.name || "New status"}
                >
                  <input
                    data-row={"status-" + x.id}
                    value={x.name}
                    maxLength={60}
                    required
                    placeholder="Status Name"
                    aria-label="Status name"
                    onChange={(e) => change({ name: e.target.value })}
                  />
                  <select
                    value={x.category}
                    aria-label={`What ${name} counts as`}
                    onChange={(e) =>
                      change({ category: e.target.value as Status["category"] })
                    }
                  >
                    {categories.map(([id, label]) => (
                      <option key={id} value={id}>
                        Counts as {label}
                      </option>
                    ))}
                  </select>
                  {i === 0 && <ExampleCard setup={s} />}
                  <div className="work-custom-tools">
                    <button
                      type="button"
                      className="icon-button"
                      disabled={i === 0}
                      aria-label={`Move ${name} earlier`}
                      onClick={() => move(-1)}
                    >
                      <ArrowLeft size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      disabled={i === s.statuses.length - 1}
                      aria-label={`Move ${name} later`}
                      onClick={() => move(1)}
                    >
                      <ArrowRight size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      disabled={s.statuses.length === 1}
                      aria-label={`Remove ${name}`}
                      onClick={() =>
                        set({
                          statuses: s.statuses.filter((y) => y.id !== x.id),
                        })
                      }
                    >
                      <Trash2 size={16} aria-hidden="true" />
                    </button>
                  </div>
                </div>
              );
            })}
            {s.statuses.length < maxStatuses && (
              <button
                type="button"
                className="work-custom-add"
                onClick={() => {
                  const id = nextId(s.statuses);
                  focus.current = "status-" + id;
                  set({
                    statuses: [
                      ...s.statuses,
                      { id, name: "", category: "in_progress" },
                    ],
                  });
                }}
              >
                <Plus size={18} aria-hidden="true" />
                Add Status
              </button>
            )}
          </div>
        </div>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onBack}>
            Change Template
          </button>
          <span className="work-note">
            {count(s.types.length, "issue type", "issue types")},{" "}
            {count(s.statuses.length, "status", "statuses")},{" "}
            {count(s.fields.length, "field", "fields")}
          </span>
          <Button
            type="submit"
            className="primary"
            disabled={s.types.length === 0}
          >
            Create Project
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function Option({
  label,
  hint,
  checked,
  onChange,
}: {
  label: string;
  hint: string;
  checked: boolean;
  onChange: (on: boolean) => void;
}) {
  return (
    <label className="work-custom-option">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>
        <strong>{label}</strong>
        <span>{hint}</span>
      </span>
    </label>
  );
}

/** ExampleCard shows what an issue of the project looks like on its board. */
function ExampleCard({ setup: s }: { setup: CustomSetup }) {
  const type = s.types[0];
  const fields = s.fields.filter((f) => f.name.trim());
  return (
    <div className="work-custom-card">
      <strong>Example {type?.name ?? "Issue"}</strong>
      {fields.length > 0 && (
        <dl>
          {fields.map((f) => (
            <div key={f.id}>
              <dt>{f.name}</dt>
              <dd>{exampleValue(f)}</dd>
            </div>
          ))}
        </dl>
      )}
      <span className="work-custom-key">
        {type && (
          <span aria-hidden="true">
            <TypeMark {...type} />
          </span>
        )}
        {s.key || "KEY"}-1
      </span>
    </div>
  );
}

/** NewType names an issue type Work does not have (administrators). */
function NewType({
  taken,
  onAdd,
}: {
  taken: NamedType[];
  onAdd: (t: NamedType) => void;
}) {
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [icon, setIcon] = useState(newTypeIcons[0][0]);
  const there = taken.some(
    (t) => t.name.toLowerCase() === name.trim().toLowerCase(),
  );
  const add = () => {
    if (!name.trim() || there) return;
    onAdd({ name: name.trim(), icon });
    setName("");
    setOpen(false);
  };
  if (!open)
    return (
      <Button className="work-quiet" onClick={() => setOpen(true)}>
        <Plus size={16} aria-hidden="true" />
        New Type
      </Button>
    );
  return (
    <div className="work-custom-new">
      <Field
        label="Type Name"
        error={there ? "This type is in the list above." : undefined}
      >
        <input
          value={name}
          maxLength={60}
          autoFocus
          onChange={(e) => setName(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            // Enter adds the type; it does not create the project.
            e.preventDefault();
            add();
          }}
        />
      </Field>
      <div className="work-custom-icons" role="group" aria-label="Icon">
        {newTypeIcons.map(([id, label]) => (
          <button
            key={id}
            type="button"
            aria-label={label}
            aria-pressed={icon === id}
            onClick={() => setIcon(id)}
          >
            <span aria-hidden="true">
              <TypeMark icon={id} name={label} />
            </span>
          </button>
        ))}
      </div>
      <div className="work-actions">
        <Button onClick={add} disabled={!name.trim() || there}>
          Add Type
        </Button>
        <button type="button" onClick={() => setOpen(false)}>
          Cancel
        </button>
      </div>
    </div>
  );
}
