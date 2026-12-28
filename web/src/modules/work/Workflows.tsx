import { useEffect, useMemo, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel, Tabs } from "../../components/workspace";
import { ProjectScope } from "./ProjectScope";
import { SettingScope } from "../../components/SettingsSection";
import {
  categoryLabels,
  offered,
  permissionLabels,
  priorities,
  priorityLabels,
  systemFieldLabels,
  usable,
  workApi,
  type Project,
  type Definition,
  type Field as WorkField,
  type IssueType,
  type LinkType,
  type SimulatedStep,
  type Status,
  type Step,
  type Workflow,
  type WorkflowTransition,
} from "./model";

const enc = encodeURIComponent;

const stepLabels: Record<string, string> = {
  who: "Who May Use It",
  field: "Field Value",
  required: "Required Fields",
  links: "Linked Issues Done",
  children: "Child Issues Done",
  freeze: "No Change Freeze",
  review: "Post-Implementation Review Recorded",
  customer_approval: "Customer Approved",
  set_field: "Set a Field",
  assign: "Assign",
  clear_resolution: "Clear the Resolution",
  comment: "Add a Comment",
  create_linked: "Create a Linked Issue",
  update_related: "Change Related Issues",
  notify: "Notify",
  webhook: "Call a Webhook",
  flow: "Run a Flow",
};
const kinds = {
  conditions: ["who", "field"],
  validators: [
    "required",
    "links",
    "children",
    "freeze",
    "review",
    "customer_approval",
  ],
  actions: [
    "set_field",
    "assign",
    "clear_resolution",
    "comment",
    "create_linked",
    "update_related",
    "notify",
    "webhook",
    "flow",
  ],
} as const;
type StepList = keyof typeof kinds;

/** Workflows lists the tenant's workflows and opens one to edit. */
/** Workflows lists the shared workflows or, with a project, its own. */
export function Workflows({
  admin,
  project,
  onChange,
}: {
  admin: boolean;
  project?: Project;
  onChange?: () => void;
}) {
  const [all, setList] = useState<Workflow[] | null>(null);
  const owner = project?.id ?? "";
  const list = all && all.filter((w) => w.ownerProjectId === owner);
  const [error, setError] = useState("");
  const [open, setOpen] = useState("");
  const [create, setCreate] = useState<{
    name: string;
    copyFrom: string;
  } | null>(null);
  const load = () =>
    api<Workflow[]>("/work/workflows")
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  async function add() {
    if (!create) return;
    setError("");
    try {
      const w = await api<Workflow>("/work/workflows", "POST", {
        ...create,
        ownerProjectId: owner,
      });
      setCreate(null);
      await load();
      setOpen(w.id);
    } catch (e) {
      setError(message(e));
    }
  }
  if (open)
    return (
      <WorkflowEditor
        id={open}
        onBack={() => {
          setOpen("");
          void load();
          onChange?.();
        }}
      />
    );
  return (
    <Panel
      title={project ? "This Project's Own Workflows" : "Workflows"}
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <button
            type="button"
            onClick={() => setCreate({ name: "", copyFrom: "" })}
          >
            Create Workflow
          </button>
        )
      }
    >
      {project ? (
        <ProjectScope project={project} />
      ) : (
        <SettingScope scope="workspace" detail="in every Work project" />
      )}
      <p className="help-text">
        {project
          ? "A workflow of its own is for this project alone and is changed by its administrators. It moves issues through the shared statuses and the project's own. Publish it, then choose it above."
          : "A workflow is the statuses an issue moves through and the transitions between them. Each project chooses one for each issue type in its Project Settings, under Workflows."}
      </p>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading workflows" />
      ) : (
        <ul className="work-list">
          {list.length === 0 && (
            <li className="muted">
              {project ? "It uses shared workflows only." : "No workflows yet."}
            </li>
          )}
          {list.map((w) => (
            <li key={w.id}>
              <strong>{w.name}</strong>
              {w.published > 0 ? (
                <Badge tone="good">Version {w.published}</Badge>
              ) : (
                <Badge>Not Published</Badge>
              )}
              {w.draft && <Badge tone="warn">Draft</Badge>}
              {w.archived && <Badge>Archived</Badge>}
              {admin && (
                <span className="work-muted">
                  {!project && `${w.projects} projects, `}
                  {w.issues} issues
                </span>
              )}
              {admin && (
                <button type="button" onClick={() => setOpen(w.id)}>
                  Open
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {create && (
        <Modal title="Create Workflow" onClose={() => setCreate(null)}>
          <div className="work-form">
            <Field label="Name" required>
              <input
                value={create.name}
                maxLength={80}
                onChange={(e) => setCreate({ ...create, name: e.target.value })}
              />
            </Field>
            <Field label="Start From">
              <select
                value={create.copyFrom}
                onChange={(e) =>
                  setCreate({ ...create, copyFrom: e.target.value })
                }
              >
                <option value="">To Do, in Progress and Done</option>
                {usable(all ?? [], owner)
                  .filter(
                    (w) => w.published > 0 && (owner || !w.ownerProjectId),
                  )
                  .map((w) => (
                    <option key={w.id} value={w.id}>
                      A copy of {w.name}
                    </option>
                  ))}
              </select>
            </Field>
          </div>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setCreate(null)}>
              Cancel
            </button>
            <Button className="primary" onClick={add}>
              Create Workflow
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

function blankTransition(to: string): WorkflowTransition {
  return {
    id: "",
    name: "",
    from: [],
    global: false,
    to,
    conditions: [],
    validators: [],
    actions: [],
    approval: null,
  };
}

/** WorkflowEditor edits a workflow's draft: its statuses and transitions,
 * shown as a diagram and as text, and publishes it. */
function WorkflowEditor({ id, onBack }: { id: string; onBack: () => void }) {
  const [wf, setWf] = useState<Workflow | null>(null);
  const [draft, setDraft] = useState<Definition | null>(null);
  const [dirty, setDirty] = useState(false);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [error, setError] = useState("");
  const [view, setView] = useState("diagram");
  const [selected, setSelected] = useState("");
  const [edit, setEdit] = useState<{
    index: number;
    t: WorkflowTransition;
  } | null>(null);
  const [publishing, setPublishing] = useState(false);
  const [meta, setMeta] = useState(false);
  const svg = useRef<SVGSVGElement | null>(null);
  const load = () =>
    api<Workflow>("/work/workflows/" + enc(id))
      .then((w) => {
        setWf(w);
        setDraft(w.draft ?? null);
        setDirty(false);
      })
      .catch((e) => setError(message(e)));
  const owner = wf?.ownerProjectId;
  useEffect(() => {
    void load();
  }, [id]);
  useEffect(() => {
    if (owner === undefined) return;
    workApi
      .statuses()
      .then((l) =>
        setStatuses(
          l.filter((s) => !s.ownerProjectId || s.ownerProjectId === owner),
        ),
      )
      .catch(() => {});
  }, [owner]);
  if (!wf)
    return (
      <Panel title="Workflow">
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading the workflow" />}
      </Panel>
    );
  const def = draft ?? wf.definition;
  const editing = !!draft;
  const name = (sid: string) =>
    statuses.find((s) => s.id === sid)?.name ?? "Unknown status";
  function change(d: Definition) {
    setDraft(d);
    setDirty(true);
  }
  async function saveDraft() {
    if (!draft || !wf) return;
    setError("");
    try {
      const w = await api<Workflow>(
        "/work/workflows/" + enc(id) + "/draft",
        "PUT",
        { definition: draft, version: wf.version },
      );
      setWf(w);
      setDraft(w.draft);
      setDirty(false);
    } catch (e) {
      setError(message(e));
    }
  }
  async function discard() {
    setError("");
    try {
      if (wf && wf.draft)
        await api("/work/workflows/" + enc(id) + "/discard", "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  function downloadImage() {
    if (!svg.current) return;
    const clone = svg.current.cloneNode(true) as SVGSVGElement;
    // The page's colours come from tokens; a file needs them written out.
    const src = svg.current.querySelectorAll("*");
    clone.querySelectorAll("*").forEach((el, i) => {
      const cs = getComputedStyle(src[i]);
      for (const p of ["fill", "stroke", "stroke-width", "font-family"])
        (el as SVGElement).style.setProperty(p, cs.getPropertyValue(p));
    });
    clone.setAttribute("xmlns", "http://www.w3.org/2000/svg");
    download(
      new Blob([new XMLSerializer().serializeToString(clone)], {
        type: "image/svg+xml",
      }),
      "workflow.svg",
    );
  }
  return (
    <Panel
      title={wf.name}
      meta={wf.published > 0 ? `Version ${wf.published}` : "Not published yet"}
      action={
        <div className="work-actions">
          <button type="button" onClick={onBack}>
            All Workflows
          </button>
          <button type="button" onClick={() => setMeta(true)}>
            Edit Details
          </button>
        </div>
      }
    >
      {wf.description && <p>{wf.description}</p>}
      <p className="help-text">
        Changes go into a draft. Publishing makes the draft the version every
        issue on this workflow follows at once; issues in statuses it drops move
        to the statuses you choose.
      </p>
      <ErrorBox error={error} />
      <div className="work-actions">
        {!editing ? (
          <Button
            onClick={() => {
              setDraft(structuredClone(wf.definition));
              setDirty(true);
            }}
          >
            Edit Draft
          </Button>
        ) : (
          <>
            <Button disabled={!dirty} onClick={saveDraft}>
              Save Draft
            </Button>
            <Button
              className="primary"
              disabled={dirty}
              onClick={() => setPublishing(true)}
            >
              Publish
            </Button>
            {wf.published > 0 && (
              <Button onClick={discard}>Discard Draft</Button>
            )}
          </>
        )}
        <a
          className="button"
          href={
            "/api/work/workflows/" +
            enc(id) +
            "/export" +
            (editing ? "?draft=true" : "")
          }
          download="workflow.md"
        >
          Download Markdown
        </a>
        <a
          className="button"
          href={
            "/api/work/workflows/" +
            enc(id) +
            "/yaml" +
            (editing ? "?draft=true" : "")
          }
          download="workflow.yaml"
        >
          Download YAML
        </a>
        <Button onClick={downloadImage}>Download Image</Button>
      </div>
      {editing && dirty && (
        <p className="help-text">Save the draft before you publish it.</p>
      )}
      <Tabs
        label="Workflow views"
        active={view}
        onChange={setView}
        tabs={[
          { id: "diagram", label: "Diagram" },
          { id: "text", label: "Text" },
          { id: "simulate", label: "Simulate" },
          { id: "versions", label: "Versions" },
        ]}
      >
        {view === "diagram" && (
          <Diagram
            def={def}
            statuses={statuses}
            selected={selected}
            onSelect={setSelected}
            svgRef={svg}
          />
        )}
        {(view === "diagram" || view === "text") && (
          <TextView
            def={def}
            name={name}
            statuses={statuses}
            only={view === "diagram" ? selected : ""}
            editing={editing}
            onChange={change}
            onEdit={(index) =>
              setEdit({
                index,
                t:
                  index < 0
                    ? blankTransition(def.statuses[0] ?? "")
                    : structuredClone(def.transitions[index]),
              })
            }
          />
        )}
        {view === "simulate" && (
          <Simulate id={id} def={def} draft={editing} name={name} />
        )}
        {view === "versions" && (
          <TableWrap label="Published versions">
            <table>
              <thead>
                <tr>
                  <th>Version</th>
                  <th>Published</th>
                  <th>Issues Moved</th>
                  <th>Note</th>
                </tr>
              </thead>
              <tbody>
                {(wf.versions ?? []).map((v) => (
                  <tr key={v.number}>
                    <td>{v.number}</td>
                    <td>
                      {formatDateTime(v.publishedAt)} by {v.publishedBy}
                    </td>
                    <td>{v.moved}</td>
                    <td>{v.note}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Tabs>
      {edit && draft && (
        <TransitionEditor
          t={edit.t}
          def={draft}
          statuses={statuses}
          onClose={() => setEdit(null)}
          onSave={(t) => {
            const list = [...draft.transitions];
            if (edit.index < 0) list.push(t);
            else list[edit.index] = t;
            change({ ...draft, transitions: list });
            setEdit(null);
          }}
        />
      )}
      {publishing && (
        <Publish
          wf={wf}
          name={name}
          onClose={() => setPublishing(false)}
          onDone={(w) => {
            setPublishing(false);
            setWf(w);
            setDraft(null);
            void load();
          }}
        />
      )}
      {meta && (
        <EditDetails
          wf={wf}
          onClose={() => setMeta(false)}
          onDone={() => {
            setMeta(false);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function download(b: Blob, name: string) {
  const url = URL.createObjectURL(b);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

const NODE_W = 170;
const NODE_H = 44;
const COL_GAP = 90;
const ROW_GAP = 34;

/** Diagram draws the workflow laid out by category: to do, in progress and
 * done in columns. Statuses are buttons: choosing one lists its
 * transitions below. */
function Diagram({
  def,
  statuses,
  selected,
  onSelect,
  svgRef,
}: {
  def: Definition;
  statuses: Status[];
  selected: string;
  onSelect: (id: string) => void;
  svgRef: React.MutableRefObject<SVGSVGElement | null>;
}) {
  const layout = useMemo(() => {
    const cols: Record<string, string[]> = {
      todo: [],
      in_progress: [],
      done: [],
    };
    for (const id of def.statuses) {
      const cat = statuses.find((s) => s.id === id)?.category ?? "todo";
      cols[cat].push(id);
    }
    const pos: Record<string, { x: number; y: number }> = {};
    ["todo", "in_progress", "done"].forEach((cat, c) =>
      cols[cat].forEach((id, r) => {
        pos[id] = {
          x: 20 + c * (NODE_W + COL_GAP),
          y: 40 + r * (NODE_H + ROW_GAP),
        };
      }),
    );
    const rows = Math.max(1, ...Object.values(cols).map((l) => l.length));
    return {
      pos,
      width: 40 + 3 * NODE_W + 2 * COL_GAP,
      height: 60 + rows * (NODE_H + ROW_GAP),
    };
  }, [def, statuses]);
  const name = (id: string) => statuses.find((s) => s.id === id)?.name ?? "?";
  const edges: { from: string; to: string; key: string }[] = [];
  const anyInto = new Set<string>();
  for (const t of def.transitions) {
    if (t.global) anyInto.add(t.to);
    else
      for (const f of t.from) edges.push({ from: f, to: t.to, key: t.id + f });
  }
  return (
    <div className="work-diagram">
      <svg
        ref={svgRef}
        viewBox={`0 0 ${layout.width} ${layout.height}`}
        role="group"
        aria-label="Workflow diagram"
      >
        <defs>
          <marker
            id="work-arrow"
            viewBox="0 0 10 10"
            refX="10"
            refY="5"
            markerWidth="7"
            markerHeight="7"
            orient="auto-start-reverse"
          >
            <path d="M0,0 L10,5 L0,10 z" className="work-edge-head" />
          </marker>
        </defs>
        {["To Do", "In Progress", "Done"].map((l, c) => (
          <text
            key={l}
            x={20 + c * (NODE_W + COL_GAP)}
            y={22}
            className="work-diagram-col"
          >
            {l}
          </text>
        ))}
        {edges.map((e) => {
          const a = layout.pos[e.from];
          const b = layout.pos[e.to];
          if (!a || !b) return null;
          const x1 = a.x + (b.x >= a.x ? NODE_W : 0);
          const x2 = b.x + (b.x > a.x ? 0 : NODE_W);
          const y1 = a.y + NODE_H / 2;
          const y2 = b.y + NODE_H / 2;
          const bend = b.x === a.x ? 40 : 0;
          return (
            <path
              key={e.key}
              d={`M${x1},${y1} C${x1 + (b.x >= a.x ? 40 + bend : -40)},${y1} ${x2 + (b.x > a.x ? -40 : 40 + bend)},${y2} ${x2},${y2}`}
              className={
                "work-edge" +
                (selected && (e.from === selected || e.to === selected)
                  ? " is-on"
                  : "")
              }
              markerEnd="url(#work-arrow)"
            />
          );
        })}
        {def.statuses.map((id) => {
          const p = layout.pos[id];
          if (!p) return null;
          const out = def.transitions.filter(
            (t) => t.global || t.from.includes(id),
          ).length;
          return (
            <g
              key={id}
              tabIndex={0}
              role="button"
              aria-pressed={selected === id}
              aria-label={`${name(id)}: ${out} transitions leave it${id === def.initial ? ", issues start here" : ""}${anyInto.has(id) ? ", reachable from any status" : ""}`}
              className={"work-node" + (selected === id ? " is-on" : "")}
              onClick={() => onSelect(selected === id ? "" : id)}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  onSelect(selected === id ? "" : id);
                }
              }}
            >
              <rect
                x={p.x}
                y={p.y}
                width={NODE_W}
                height={NODE_H}
                rx={8}
                className={id === def.initial ? "is-initial" : ""}
              />
              <text x={p.x + 12} y={p.y + NODE_H / 2 + 5}>
                {name(id).length > 20 ? name(id).slice(0, 19) + "…" : name(id)}
              </text>
              {anyInto.has(id) && (
                <text
                  x={p.x + NODE_W - 10}
                  y={p.y - 6}
                  textAnchor="end"
                  className="work-diagram-any"
                >
                  from any
                </text>
              )}
            </g>
          );
        })}
      </svg>
    </div>
  );
}

/** TextView is the workflow as lists: the same content as the diagram,
 * and where the draft is edited. */
function TextView({
  def,
  name,
  statuses,
  only,
  editing,
  onChange,
  onEdit,
}: {
  def: Definition;
  name: (id: string) => string;
  statuses: Status[];
  only: string;
  editing: boolean;
  onChange: (d: Definition) => void;
  onEdit: (index: number) => void;
}) {
  const [adding, setAdding] = useState("");
  const shown = def.transitions
    .map((t, i) => ({ t, i }))
    .filter(
      ({ t }) => !only || t.global || t.from.includes(only) || t.to === only,
    );
  return (
    <div className="work-workflow-text">
      <h3>Statuses</h3>
      <ul className="work-list">
        {def.statuses.map((sid) => (
          <li key={sid}>
            <strong>{name(sid)}</strong>
            <Badge>
              {categoryLabels[
                statuses.find((s) => s.id === sid)?.category ?? "todo"
              ] ?? ""}
            </Badge>
            {sid === def.initial ? (
              <Badge tone="good">Issues Start Here</Badge>
            ) : (
              editing && (
                <button
                  type="button"
                  onClick={() => onChange({ ...def, initial: sid })}
                >
                  Start Here
                </button>
              )
            )}
            {editing && def.statuses.length > 1 && (
              <button
                type="button"
                onClick={() =>
                  onChange({
                    ...def,
                    statuses: def.statuses.filter((x) => x !== sid),
                    initial: def.initial === sid ? "" : def.initial,
                    transitions: def.transitions
                      .filter((t) => t.to !== sid)
                      .map((t) => ({
                        ...t,
                        from: t.from.filter((f) => f !== sid),
                      }))
                      .filter((t) => t.global || t.from.length > 0),
                  })
                }
              >
                Remove
              </button>
            )}
          </li>
        ))}
      </ul>
      {editing && (
        <div className="work-inline-form">
          <Field label="Add a Status">
            <select value={adding} onChange={(e) => setAdding(e.target.value)}>
              <option value="">Choose a status</option>
              {statuses
                .filter((s) => !s.archived && !def.statuses.includes(s.id))
                .map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
            </select>
          </Field>
          <Button
            disabled={!adding}
            onClick={() => {
              onChange({
                ...def,
                statuses: [...def.statuses, adding],
                initial: def.initial || adding,
              });
              setAdding("");
            }}
          >
            Add Status
          </Button>
        </div>
      )}
      <h3>Reviews</h3>
      {editing ? (
        <label className="checkbox">
          <input
            type="checkbox"
            checked={!!def.reviewBySomeoneElse}
            onChange={(e) =>
              onChange({ ...def, reviewBySomeoneElse: e.target.checked })
            }
          />{" "}
          Review by Someone Else
        </label>
      ) : (
        <p className="work-muted">
          {def.reviewBySomeoneElse
            ? "Someone other than the assignee records the post-implementation review."
            : "The assignee may record the post-implementation review."}
        </p>
      )}
      <h3>
        Transitions
        {only ? ` touching ${name(only)}` : ""}
      </h3>
      {editing && <Button onClick={() => onEdit(-1)}>Add Transition</Button>}
      <TableWrap label="Transitions">
        <table>
          <thead>
            <tr>
              <th>Transition</th>
              <th>From</th>
              <th>To</th>
              <th>Rules</th>
              {editing && <th>Change</th>}
            </tr>
          </thead>
          <tbody>
            {shown.map(({ t, i }) => (
              <tr key={t.id || i}>
                <td>{t.name}</td>
                <td>{t.global ? "Any status" : t.from.map(name).join(", ")}</td>
                <td>{name(t.to)}</td>
                <td>{rulesSummary(t)}</td>
                {editing && (
                  <td>
                    <div className="work-actions">
                      <button type="button" onClick={() => onEdit(i)}>
                        Edit
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          onChange({
                            ...def,
                            transitions: def.transitions.filter(
                              (_, j) => j !== i,
                            ),
                          })
                        }
                      >
                        Remove
                      </button>
                    </div>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </div>
  );
}

function rulesSummary(t: WorkflowTransition) {
  const parts = [
    ...t.conditions.map((s) => stepLabels[s.type] ?? s.type),
    ...t.validators.map((s) => stepLabels[s.type] ?? s.type),
    ...(t.approval ? ["Approval"] : []),
    ...t.actions.map((s) => stepLabels[s.type] ?? s.type),
  ];
  return parts.length ? parts.join(", ") : "None";
}

/** TransitionEditor edits one transition of the draft. */
function TransitionEditor({
  t: initial,
  def,
  statuses,
  onClose,
  onSave,
}: {
  t: WorkflowTransition;
  def: Definition;
  statuses: Status[];
  onClose: () => void;
  onSave: (t: WorkflowTransition) => void;
}) {
  const [t, setT] = useState(initial);
  const [fields, setFields] = useState<WorkField[]>([]);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [linkTypes, setLinkTypes] = useState<LinkType[]>([]);
  useEffect(() => {
    workApi
      .fields()
      .then(setFields)
      .catch(() => {});
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
    workApi
      .linkTypes()
      .then(setLinkTypes)
      .catch(() => {});
  }, []);
  const name = (id: string) => statuses.find((s) => s.id === id)?.name ?? "?";
  const setList = (k: StepList, list: Step[]) => setT({ ...t, [k]: list });
  return (
    <Modal
      title={initial.name ? "Edit Transition" : "Add Transition"}
      onClose={onClose}
    >
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={t.name}
            maxLength={60}
            onChange={(e) => setT({ ...t, name: e.target.value })}
          />
        </Field>
        <Field label="To">
          <select
            value={t.to}
            onChange={(e) => setT({ ...t, to: e.target.value })}
          >
            {def.statuses.map((s) => (
              <option key={s} value={s}>
                {name(s)}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <fieldset className="work-fieldset">
        <legend>From</legend>
        <label className="check">
          <input
            type="checkbox"
            checked={t.global}
            onChange={(e) => setT({ ...t, global: e.target.checked })}
          />
          Any Status
        </label>
        {!t.global &&
          def.statuses.map((s) => (
            <label key={s} className="check">
              <input
                type="checkbox"
                checked={t.from.includes(s)}
                onChange={(e) =>
                  setT({
                    ...t,
                    from: e.target.checked
                      ? [...t.from, s]
                      : t.from.filter((x) => x !== s),
                  })
                }
              />
              {name(s)}
            </label>
          ))}
      </fieldset>
      {(Object.keys(kinds) as StepList[]).map((k) => (
        <fieldset key={k} className="work-fieldset">
          <legend>
            {k === "conditions"
              ? "Conditions"
              : k === "validators"
                ? "Validators"
                : "Actions"}
          </legend>
          <p className="help-text">
            {k === "conditions"
              ? "Who sees the transition. Every condition must hold."
              : k === "validators"
                ? "Checked when someone uses it. Every validator must pass."
                : "Run when it is used, with the rights of the person using it."}
          </p>
          {t[k].map((s, i) => (
            <StepEditor
              key={i}
              step={s}
              fields={fields}
              types={types}
              linkTypes={linkTypes}
              onChange={(s2) =>
                setList(
                  k,
                  t[k].map((x, j) => (j === i ? s2 : x)),
                )
              }
              onRemove={() =>
                setList(
                  k,
                  t[k].filter((_, j) => j !== i),
                )
              }
            />
          ))}
          <select
            aria-label={`Add to ${k}`}
            value=""
            onChange={(e) =>
              e.target.value && setList(k, [...t[k], { type: e.target.value }])
            }
          >
            <option value="">Add…</option>
            {kinds[k].map((x) => (
              <option key={x} value={x}>
                {stepLabels[x]}
              </option>
            ))}
          </select>
        </fieldset>
      ))}
      <fieldset className="work-fieldset">
        <legend>Approval</legend>
        <label className="check">
          <input
            type="checkbox"
            checked={!!t.approval}
            onChange={(e) =>
              setT({
                ...t,
                approval: e.target.checked
                  ? {
                      roles: ["admin", "operator"],
                      groups: [],
                      allowSelf: false,
                      hours: 72,
                    }
                  : null,
              })
            }
          />
          Wait for an Approval
        </label>
        {t.approval && (
          <div className="work-form">
            <Field label="Approved By">
              <select
                value={t.approval.roles.join(",")}
                onChange={(e) =>
                  setT({
                    ...t,
                    approval: {
                      ...t.approval!,
                      roles: e.target.value.split(","),
                    },
                  })
                }
              >
                <option value="admin">Administrators</option>
                <option value="admin,operator">
                  Administrators and Operators
                </option>
                <option value="admin,operator,viewer">Anyone Signed In</option>
              </select>
            </Field>
            <Field label="Hours to Answer">
              <input
                type="number"
                min={1}
                max={336}
                value={t.approval.hours}
                onChange={(e) =>
                  setT({
                    ...t,
                    approval: { ...t.approval!, hours: Number(e.target.value) },
                  })
                }
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={t.approval.allowSelf}
                onChange={(e) =>
                  setT({
                    ...t,
                    approval: { ...t.approval!, allowSelf: e.target.checked },
                  })
                }
              />
              The Person Asking May Approve
            </label>
          </div>
        )}
      </fieldset>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={!t.name.trim() || !t.to || (!t.global && !t.from.length)}
          onClick={() => onSave(t)}
        >
          Keep Transition
        </Button>
      </div>
    </Modal>
  );
}

/** StepEditor edits one condition, validator or action. */
function StepEditor({
  step: s,
  fields,
  types,
  linkTypes,
  onChange,
  onRemove,
}: {
  step: Step;
  fields: WorkField[];
  types: IssueType[];
  linkTypes: LinkType[];
  onChange: (s: Step) => void;
  onRemove: () => void;
}) {
  const fieldOptions = [
    ...Object.entries(systemFieldLabels),
    ...fields
      .filter((f) => !f.archived && f.type !== "calculated")
      .map((f) => ["cf:" + f.id, f.name]),
  ];
  const set = (p: Partial<Step>) => onChange({ ...s, ...p });
  const [groups, setGroups] = useState<{ id: string; name: string }[]>([]);
  const [statuses, setStatuses] = useState<{ id: string; name: string }[]>([]);
  useEffect(() => {
    if (s.type === "who")
      workApi
        .principals()
        .then((p) => setGroups(p.groups))
        .catch(() => {});
    if (s.type === "update_related")
      workApi
        .statuses()
        .then((l) => setStatuses(l.filter((x) => !x.archived)))
        .catch(() => {});
  }, [s.type]);
  const picked = (e: React.ChangeEvent<HTMLSelectElement>) =>
    Array.from(e.target.selectedOptions, (o) => o.value);
  // Fields only project administrators see: others are never told why.
  const restricted = fields
    .filter((f) => f.viewAccess === "administer")
    .map((f) => "cf:" + f.id);
  const setsField =
    s.type === "set_field" ||
    (s.type === "update_related" && s.statusId === undefined);
  const usesRestricted =
    (s.type === "field" && restricted.includes(s.field ?? "")) ||
    (s.type === "required" &&
      (s.fields ?? []).some((f) => restricted.includes(f)));
  const list = (v: string) =>
    v
      .split(",")
      .map((x) => x.trim())
      .filter(Boolean);
  return (
    <div className="work-step">
      <strong>{stepLabels[s.type] ?? s.type}</strong>
      {s.type === "who" && (
        <Field label="Roles">
          <select
            multiple
            value={s.roles ?? []}
            onChange={(e) =>
              set({
                roles: Array.from(e.target.selectedOptions, (o) => o.value),
              })
            }
          >
            <option value="assignee">The Assignee</option>
            <option value="reporter">The Reporter</option>
            <option value="lead">The Project Lead</option>
            <option value="admin">Project Administrators</option>
          </select>
        </Field>
      )}
      {s.type === "who" && (
        <>
          <Field label="Groups">
            <select
              multiple
              value={s.groups ?? []}
              onChange={(e) => set({ groups: picked(e) })}
            >
              {groups.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Rights in the Project">
            <select
              multiple
              value={s.permissions ?? []}
              onChange={(e) => set({ permissions: picked(e) })}
            >
              {Object.entries(permissionLabels).map(([id, l]) => (
                <option key={id} value={id}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <p className="help-text">
            Anyone who fits one of the choices may use it; no choice lets
            everyone.
          </p>
        </>
      )}
      {s.type === "update_related" && (
        <>
          <Field label="Which Issues">
            <select
              value={s.relation ?? ""}
              onChange={(e) => set({ relation: e.target.value })}
            >
              <option value="">Choose which</option>
              <option value="parent">The Parent</option>
              <option value="children">The Children</option>
              <option value="links">Linked Issues</option>
            </select>
          </Field>
          <Field label="Change">
            <select
              value={s.statusId !== undefined ? "status" : "field"}
              onChange={(e) =>
                set(
                  e.target.value === "status"
                    ? { statusId: "", field: undefined, value: undefined }
                    : { statusId: undefined, field: "" },
                )
              }
            >
              <option value="field">Set a Field</option>
              <option value="status">Move to a Status</option>
            </select>
          </Field>
          {s.statusId !== undefined && (
            <Field label="Status">
              <select
                value={s.statusId}
                onChange={(e) => set({ statusId: e.target.value })}
              >
                <option value="">Choose a status</option>
                {statuses.map((x) => (
                  <option key={x.id} value={x.id}>
                    {x.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
        </>
      )}
      {(s.type === "field" || setsField) && (
        <Field label="Field">
          <select
            value={s.field ?? ""}
            onChange={(e) => set({ field: e.target.value })}
          >
            <option value="">Choose a field</option>
            {fieldOptions
              .filter(
                ([id]) =>
                  s.type === "field" ||
                  [
                    "priority",
                    "labels",
                    "dueDate",
                    "remainingEstimate",
                  ].includes(id) ||
                  id.startsWith("cf:"),
              )
              .map(([id, l]) => (
                <option key={id} value={id}>
                  {l}
                </option>
              ))}
          </select>
        </Field>
      )}
      {s.type === "field" && (
        <Field label="Test">
          <select
            value={s.op ?? ""}
            onChange={(e) => set({ op: e.target.value })}
          >
            <option value="">Choose a test</option>
            <option value="eq">Is</option>
            <option value="neq">Is Not</option>
            <option value="set">Has a Value</option>
            <option value="empty">Is Empty</option>
          </select>
        </Field>
      )}
      {((s.type === "field" && (s.op === "eq" || s.op === "neq")) ||
        (setsField && s.field !== "priority")) && (
        <Field label="Value">
          <input
            value={s.value ?? ""}
            maxLength={500}
            onChange={(e) => set({ value: e.target.value })}
          />
        </Field>
      )}
      {setsField && s.field === "priority" && (
        <Field label="Priority">
          <select
            value={s.value ?? ""}
            onChange={(e) => set({ value: e.target.value })}
          >
            <option value="">Choose a priority</option>
            {offered(priorities, s.value).map((p) => (
              <option key={p} value={p}>
                {priorityLabels[p]}
              </option>
            ))}
          </select>
        </Field>
      )}
      {s.type === "required" && (
        <Field label="Fields">
          <select
            multiple
            value={s.fields ?? []}
            onChange={(e) =>
              set({
                fields: Array.from(e.target.selectedOptions, (o) => o.value),
              })
            }
          >
            {fieldOptions.map(([id, l]) => (
              <option key={id} value={id}>
                {l}
              </option>
            ))}
          </select>
        </Field>
      )}
      {usesRestricted && (
        <p className="help-text">
          Only project administrators see this field. It still decides for
          everyone, but others are told only that a field is not available to
          them.
        </p>
      )}
      {(s.type === "links" ||
        s.type === "create_linked" ||
        (s.type === "update_related" && s.relation === "links")) && (
        <Field label="Link Type">
          <select
            value={s.linkTypeId ?? ""}
            onChange={(e) => set({ linkTypeId: e.target.value })}
          >
            <option value="">Choose a link type</option>
            {linkTypes
              .filter((l) => !l.archived)
              .map((l) => (
                <option key={l.id} value={l.id}>
                  {l.name}
                </option>
              ))}
          </select>
        </Field>
      )}
      {(s.type === "links" ||
        (s.type === "update_related" && s.relation === "links")) && (
        <Field label="Direction">
          <select
            value={s.direction ?? ""}
            onChange={(e) => set({ direction: e.target.value })}
          >
            <option value="">Both Ways</option>
            <option value="outward">This Issue to Others</option>
            <option value="inward">Others to This Issue</option>
          </select>
        </Field>
      )}
      {s.type === "freeze" && (
        <Field label="Change Class">
          <select
            value={s.class ?? "other"}
            onChange={(e) => set({ class: e.target.value })}
          >
            {[
              "deploys",
              "updates",
              "remediation",
              "restores",
              "automation",
              "runbooks",
              "other",
            ].map((c) => (
              <option key={c} value={c}>
                {c[0].toUpperCase() + c.slice(1)}
              </option>
            ))}
          </select>
        </Field>
      )}
      {s.type === "assign" && (
        <Field label="Assign To">
          <select
            value={s.to ?? ""}
            onChange={(e) => set({ to: e.target.value })}
          >
            <option value="">Choose who</option>
            <option value="actor">The Person Using It</option>
            <option value="reporter">The Reporter</option>
            <option value="lead">The Project Lead</option>
            <option value="none">Nobody</option>
          </select>
        </Field>
      )}
      {(s.type === "comment" ||
        s.type === "notify" ||
        s.type === "create_linked") && (
        <Field
          label={s.type === "create_linked" ? "Summary" : "Text"}
          hint={
            s.type === "create_linked"
              ? "{key} and {summary} name this issue"
              : undefined
          }
        >
          <input
            value={s.text ?? ""}
            maxLength={500}
            onChange={(e) => set({ text: e.target.value })}
          />
        </Field>
      )}
      {s.type === "create_linked" && (
        <Field label="Issue Type">
          <select
            value={s.typeId ?? ""}
            onChange={(e) => set({ typeId: e.target.value })}
          >
            <option value="">Choose a type</option>
            {types
              .filter((x) => !x.archived && x.level >= 0)
              .map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
          </select>
        </Field>
      )}
      {s.type === "notify" && (
        <Field label="Tell" hint="assignee, reporter, watchers, lead">
          <input
            value={(s.recipients ?? []).join(", ")}
            onChange={(e) => set({ recipients: list(e.target.value) })}
          />
        </Field>
      )}
      {s.type === "webhook" && (
        <Field label="Address" hint="https only; public addresses only">
          <input
            type="url"
            value={s.url ?? ""}
            onChange={(e) => set({ url: e.target.value })}
          />
        </Field>
      )}
      {s.type === "flow" && (
        <Field label="Flow ID">
          <input
            value={s.flowId ?? ""}
            onChange={(e) => set({ flowId: e.target.value.trim() })}
          />
        </Field>
      )}
      <button type="button" onClick={onRemove}>
        Remove
      </button>
    </div>
  );
}

/** Simulate walks a path of statuses through the workflow. */
function Simulate({
  id,
  def,
  draft,
  name,
}: {
  id: string;
  def: Definition;
  draft: boolean;
  name: (id: string) => string;
}) {
  const [path, setPath] = useState<string[]>(def.initial ? [def.initial] : []);
  const [steps, setSteps] = useState<SimulatedStep[] | null>(null);
  const [error, setError] = useState("");
  async function run() {
    setError("");
    try {
      setSteps(
        await api<SimulatedStep[]>(
          "/work/workflows/" + enc(id) + "/simulate",
          "POST",
          { path, draft },
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="work-workflow-text">
      <p className="help-text">
        Choose statuses in order; the simulation says which transition each step
        would use and what it checks.
      </p>
      <p>{path.length ? path.map(name).join(" → ") : "No statuses yet"}</p>
      <div className="work-actions">
        <select
          aria-label="Next Status"
          value=""
          onChange={(e) => e.target.value && setPath([...path, e.target.value])}
        >
          <option value="">Add the Next Status</option>
          {def.statuses.map((s) => (
            <option key={s} value={s}>
              {name(s)}
            </option>
          ))}
        </select>
        <Button onClick={() => setPath(path.slice(0, -1))}>Remove Last</Button>
        <Button className="primary" disabled={path.length < 2} onClick={run}>
          Simulate
        </Button>
      </div>
      <ErrorBox error={error} />
      {steps && (
        <ol className="work-list">
          {steps.map((s, i) => (
            <li key={i}>
              <Badge tone={s.ok ? "good" : "bad"}>
                {s.ok ? "Possible" : "Not Possible"}
              </Badge>
              <span>
                {name(s.from)} → {name(s.to)}
                {s.transition && ` by ${s.transition}`}
              </span>
              {s.notes.length > 0 && (
                <span className="work-muted">{s.notes.join("; ")}</span>
              )}
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}

/** Publish publishes the draft, asking where issues of dropped statuses
 * go. */
function Publish({
  wf,
  name,
  onClose,
  onDone,
}: {
  wf: Workflow;
  name: (id: string) => string;
  onClose: () => void;
  onDone: (w: Workflow) => void;
}) {
  const draft = wf.draft!;
  const dropped = wf.definition.statuses.filter(
    (s) => !draft.statuses.includes(s) && (wf.counts?.[s] ?? 0) > 0,
  );
  const [map, setMap] = useState<Record<string, string>>({});
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  async function publish() {
    setError("");
    try {
      onDone(
        await api<Workflow>(
          "/work/workflows/" + enc(wf.id) + "/publish",
          "POST",
          {
            version: wf.version,
            note,
            statusMap: map,
          },
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Publish Workflow" onClose={onClose}>
      <p>
        Version {wf.published + 1} applies at once to the {wf.issues} issues on
        this workflow.
      </p>
      {dropped.map((s) => (
        <Field key={s} label={`Issues in ${name(s)} (${wf.counts?.[s] ?? 0})`}>
          <select
            value={map[s] ?? draft.initial}
            onChange={(e) => setMap({ ...map, [s]: e.target.value })}
          >
            {draft.statuses.map((d) => (
              <option key={d} value={d}>
                Move to {name(d)}
              </option>
            ))}
          </select>
        </Field>
      ))}
      <Field label="Note">
        <input
          value={note}
          maxLength={500}
          onChange={(e) => setNote(e.target.value)}
        />
      </Field>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" onClick={publish}>
          Publish Version {wf.published + 1}
        </Button>
      </div>
    </Modal>
  );
}

function EditDetails({
  wf,
  onClose,
  onDone,
}: {
  wf: Workflow;
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
    name: wf.name,
    description: wf.description,
    archived: wf.archived,
  });
  const [error, setError] = useState("");
  async function save() {
    setError("");
    try {
      await api("/work/workflows/" + enc(wf.id), "PUT", {
        ...form,
        version: wf.version,
      });
      onDone();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Edit Details" onClose={onClose}>
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={80}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <textarea
            rows={3}
            value={form.description}
            maxLength={1000}
            onChange={(e) => setForm({ ...form, description: e.target.value })}
          />
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={form.archived}
          onChange={(e) => setForm({ ...form, archived: e.target.checked })}
        />
        Archived
      </label>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" onClick={save}>
          Save Details
        </Button>
      </div>
    </Modal>
  );
}
