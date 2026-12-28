import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Pencil, Pin } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { Badge, ErrorBox, Modal } from "../../components/ui";
import { Ago, Panel } from "../../components/workspace";
import {
  boardApi,
  can,
  dayLabel,
  duration,
  issueHash,
  offered,
  parseDuration,
  priorities,
  priorityLabels,
  resolutionLabels,
  sizeLabels,
  type Field as WorkField,
  type Issue,
  type IssueType,
  type Principal,
  type Project,
} from "./model";
import {
  LabelPicker,
  ParentPicker,
  PickMany,
  SprintPicker,
  type ProjectParts,
} from "./FieldPickers";
import {
  joinable,
  named,
  parentTypes,
  pinnedFirst,
  rowId,
  timeOf,
  typeChoices,
} from "./issueFields";
import { PersonMark, PriorityMark, TypeMark } from "./marks";
import { savePreferences, usePreferences } from "./store";
import { CustomInput, customText } from "./ui";

type Row = {
  /** id tells rows apart: a custom field may be named as another one. */
  id?: string;
  label: string;
  /** shown is the value as people read it; empty shows None. */
  shown: ReactNode;
  empty: boolean;
  /** always keeps a field in sight while it is empty. */
  always?: boolean;
  /** edit draws the control: put sets the value, done saves it too. */
  edit?: (
    value: never,
    put: (v: never) => void,
    done: (v: never) => void,
  ) => ReactNode;
  value?: unknown;
  save?: (value: never) => Promise<void>;
};

/** Details is what an issue's fields hold. A click on a value that the
 * person may change turns it into its control; a choice saves at once, and
 * typed text with Enter or Save. */
export function Details({
  issue,
  project,
  people,
  parts,
  types,
  fields,
  onSaved,
}: {
  issue: Issue;
  project: Project | null;
  people: Principal[];
  parts: ProjectParts;
  types: IssueType[];
  /** fields are the custom fields; the issue's own ones are shown. */
  fields: WorkField[];
  onSaved: (i: Issue) => void;
}) {
  const [open, setOpen] = useState("");
  const [all, setAll] = useState(false);
  const [pinning, setPinning] = useState(false);
  const prefs = usePreferences();
  const [error, setError] = useState("");
  const live = !issue.archived && !issue.deletedAt;
  const edits = live && can(issue, "edit_fields");
  const dates = live && can(issue, "schedule");
  const path = "/work/issues/" + encodeURIComponent(issue.key);
  const put = async (change: Record<string, unknown>) =>
    onSaved(
      await api<Issue>(path, "PUT", { revision: issue.revision, ...change }),
    );
  const level = types.find((t) => t.id === issue.typeId)?.level ?? 0;
  // A sub-task needs a parent, which only the Edit form asks for as well.
  const kinds = typeChoices(types, issue.typeId, project).filter(
    (t) => t.level >= 0 || level < 0,
  );
  const parents = parentTypes(types, level, project?.issueTypeIds ?? []);
  const sprints = joinable(parts.sprints, can(issue, "sprints"));
  // An issue leaves a started sprint only by people who manage sprints.
  const sprintFixed =
    !can(issue, "sprints") &&
    parts.sprints.some((s) => s.id === issue.sprintId && s.state === "active");

  /** row types one field's control and its value together. */
  const row = <T,>(r: {
    id?: string;
    label: string;
    shown: ReactNode;
    empty: boolean;
    always?: boolean;
    may?: boolean;
    value: T;
    edit: (value: T, put: (v: T) => void, done: (v: T) => void) => ReactNode;
    save: (v: T) => Promise<void>;
  }): Row =>
    ({
      ...r,
      edit: (r.may ?? edits) ? r.edit : undefined,
    }) as unknown as Row;
  const text = (
    label: string,
    was: string,
    save: (v: string) => Promise<void>,
    decimal = false,
  ) =>
    row<string>({
      label,
      shown: was,
      empty: !was,
      always: label === "Story Points",
      value: was,
      edit: (v, set) => (
        <input
          aria-label={label}
          value={v}
          maxLength={20}
          inputMode={decimal ? "decimal" : undefined}
          onChange={(e) => set(e.target.value)}
        />
      ),
      save,
    });
  const date = (label: string, key: "startDate" | "dueDate") =>
    row<string>({
      label,
      shown: issue[key] ? dayText(issue[key]!) : "",
      empty: !issue[key],
      always: key === "dueDate",
      may: dates,
      value: issue[key] ?? "",
      edit: (v, set) => (
        <input
          aria-label={label}
          type="date"
          value={v}
          min={key === "dueDate" ? issue.startDate || undefined : undefined}
          max={key === "startDate" ? issue.dueDate || undefined : undefined}
          onChange={(e) => set(e.target.value)}
        />
      ),
      save: (v) => put({ [key]: v }),
    });
  const estimate = (
    label: string,
    key: "originalEstimate" | "remainingEstimate",
  ) =>
    text(label, duration(issue[key]), async (v) => {
      const n = v.trim() === "" ? -1 : parseDuration(v);
      if (Number.isNaN(n))
        throw new Error("Write estimates as 1d 2h 30m, 90m or 1.5h.");
      await put({ [key]: n });
    });
  const many = (
    label: string,
    key: "componentIds" | "fixVersionIds" | "affectedVersionIds",
    options: { id: string; name: string; archived: boolean }[],
  ) =>
    row<string[]>({
      label,
      shown: named(issue[key] ?? [], options),
      empty: !issue[key]?.length,
      may: edits && (options.some((o) => !o.archived) || !!issue[key]?.length),
      value: issue[key] ?? [],
      edit: (v, set) => (
        <Named label={label}>
          {(id) => (
            <PickMany id={id} options={options} value={v} onChange={set} />
          )}
        </Named>
      ),
      save: (v) => put({ [key]: v }),
    });
  const read = (label: string, shown: ReactNode, always = false): Row => ({
    label,
    shown,
    empty: !shown,
    always,
  });

  const rows: Row[] = [
    row<string>({
      label: "Assignee",
      shown: (
        <span className="work-who">
          <PersonMark id={issue.assigneeId} name={issue.assigneeName} />
          <span aria-hidden="true">{issue.assigneeName || "Unassigned"}</span>
        </span>
      ),
      empty: false,
      may: live && can(issue, "assign"),
      value: issue.assigneeId,
      edit: (v, _, done) => (
        <select
          aria-label="Assignee"
          value={v}
          onChange={(e) => done(e.target.value)}
        >
          <option value="">Unassigned</option>
          {issue.assigneeId &&
            !people.some((p) => p.id === issue.assigneeId) && (
              <option value={issue.assigneeId}>{issue.assigneeName}</option>
            )}
          {people.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      ),
      save: (assigneeId) => put({ assigneeId }),
    }),
    row<string>({
      label: "Type",
      shown: (
        <span className="work-who">
          <TypeMark icon={issue.typeIcon} name={issue.typeName} />
          <span aria-hidden="true">{issue.typeName}</span>
        </span>
      ),
      empty: false,
      may: edits && kinds.length > 1,
      value: issue.typeId,
      edit: (v, _, done) => (
        <select
          aria-label="Type"
          value={v}
          onChange={(e) => done(e.target.value)}
        >
          {kinds.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name}
            </option>
          ))}
        </select>
      ),
      save: (typeId) => put({ typeId }),
    }),
    row<string>({
      label: "Priority",
      shown: (
        <span className="work-who">
          <PriorityMark priority={issue.priority} />
          <span aria-hidden="true">
            {priorityLabels[issue.priority] ?? issue.priority}
          </span>
        </span>
      ),
      empty: false,
      value: issue.priority as string,
      edit: (v, _, done) => (
        <select
          aria-label="Priority"
          value={v}
          onChange={(e) => done(e.target.value)}
        >
          {offered(priorities, issue.priority).map((x) => (
            <option key={x} value={x}>
              {priorityLabels[x]}
            </option>
          ))}
        </select>
      ),
      save: (priority) => put({ priority }),
    }),
    row<string>({
      label: "Parent",
      shown: issue.parent ? (
        <a href={issueHash(issue.parent.key)}>
          {issue.parent.key} {issue.parent.summary}
        </a>
      ) : (
        ""
      ),
      empty: !issue.parent,
      always: parents.length > 0,
      may: edits && (parents.length > 0 || !!issue.parent),
      value: issue.parent?.key ?? "",
      edit: (v, set, done) => (
        <Named label="Parent">
          {(id) => (
            <ParentPicker
              id={id}
              project={issue.projectKey}
              types={parents}
              value={v}
              onChange={set}
              onPick={done}
              startOpen
            />
          )}
        </Named>
      ),
      save: (parentId) => put({ parentId }),
    }),
    row<string>({
      label: "Sprint",
      shown: issue.sprintName ?? "",
      empty: !issue.sprintId,
      always: level === 0 && sprints.length > 0,
      may:
        dates &&
        level === 0 &&
        !sprintFixed &&
        (sprints.length > 0 || !!issue.sprintId),
      value: issue.sprintId ?? "",
      edit: (v, _, done) => (
        <Named label="Sprint">
          {(id) => (
            <SprintPicker
              id={id}
              sprints={sprints}
              value={v}
              current={{
                id: issue.sprintId ?? "",
                name: issue.sprintName ?? "",
              }}
              onChange={done}
            />
          )}
        </Named>
      ),
      save: async (to) => {
        if (to) await boardApi.sprintIssues(to, { add: [issue.key] });
        else
          await boardApi.sprintIssues(issue.sprintId!, {
            remove: [issue.key],
          });
        onSaved(await api<Issue>(path));
      },
    }),
    text(
      "Story Points",
      issue.storyPoints == null ? "" : String(issue.storyPoints),
      async (v) => {
        const n = v.trim() === "" ? -1 : Number(v);
        if (!Number.isFinite(n) || (n < 0 && n !== -1) || n > 10000)
          throw new Error("Story points are a number from 0 to 10,000.");
        await put({ storyPoints: n });
      },
      true,
    ),
    row<string[]>({
      label: "Labels",
      shown: issue.labels.length > 0 && (
        <span className="work-labels">
          {issue.labels.map((l) => (
            <span key={l} className="work-label">
              {l}
            </span>
          ))}
        </span>
      ),
      empty: issue.labels.length === 0,
      always: true,
      value: issue.labels,
      edit: (v, set) => (
        <Named label="Labels">
          {(id) => <LabelPicker id={id} value={v} onChange={set} />}
        </Named>
      ),
      save: (labels) => put({ labels }),
    }),
    date("Due Date", "dueDate"),
    date("Start Date", "startDate"),
    many("Components", "componentIds", parts.components),
    many("Fix Versions", "fixVersionIds", parts.versions),
    many("Affected Versions", "affectedVersionIds", parts.versions),
    row<string>({
      label: "Size",
      shown: sizeLabels[issue.size ?? ""] ?? "",
      empty: !issue.size,
      value: issue.size ?? "",
      edit: (v, _, done) => (
        <select
          aria-label="Size"
          value={v}
          onChange={(e) => done(e.target.value)}
        >
          <option value="">None</option>
          {Object.entries(sizeLabels).map(([id, l]) => (
            <option key={id} value={id}>
              {l}
            </option>
          ))}
        </select>
      ),
      save: (size) => put({ size }),
    }),
    ...fields
      .filter(
        (f) =>
          issue.fields?.[f.id] !== undefined ||
          (!f.archived &&
            (!f.projectIds?.length || f.projectIds.includes(issue.projectId)) &&
            (!f.typeIds?.length || f.typeIds.includes(issue.typeId))),
      )
      .map((f) => {
        const value = issue.fields?.[f.id] ?? null;
        const shown = customText(f, value, people);
        return row<unknown>({
          id: "cf:" + f.id,
          label: f.name,
          shown,
          empty: !shown,
          may:
            edits &&
            !f.archived &&
            f.type !== "calculated" &&
            (f.editAccess === "edit" || can(issue, "administer")),
          value,
          edit: (v, set) => (
            <Named label={f.name}>
              {(id) => (
                <CustomInput
                  id={id}
                  field={f}
                  value={v}
                  people={people}
                  onChange={set}
                />
              )}
            </Named>
          ),
          save: (v) => put({ fields: { [f.id]: v } }),
        });
      }),
    estimate("Estimate", "originalEstimate"),
    estimate("Remaining", "remainingEstimate"),
    read("Logged", issue.timeSpent ? duration(issue.timeSpent) : ""),
    read(
      "Resolution",
      issue.resolution
        ? (resolutionLabels[issue.resolution as "done"] ?? issue.resolution)
        : "",
    ),
    read("Security Level", issue.securityName ?? ""),
    read(
      "Reporter",
      <>
        {issue.reporterName || "Someone"}
        {issue.reporterCustomer && <Badge>Customer</Badge>}
      </>,
      true,
    ),
    read("Created", <Ago at={issue.createdAt} />, true),
    read("Updated", <Ago at={issue.updatedAt} />, true),
  ];
  const { shown, more } = pinnedFirst(rows, prefs.pinnedFields ?? [], all);
  return (
    <Panel
      title="Details"
      action={
        <button
          type="button"
          className="icon-button"
          aria-label="Pin Fields"
          title="Pin Fields"
          onClick={() => setPinning(true)}
        >
          <Pin size={16} aria-hidden="true" />
        </button>
      }
    >
      <dl className="work-details">
        {shown.map((r) => (
          <DetailRow
            key={rowId(r)}
            row={r}
            open={open === rowId(r)}
            onOpen={(on) => {
              setError("");
              setOpen(on ? rowId(r) : "");
            }}
            onError={setError}
          />
        ))}
      </dl>
      <TimeBar issue={issue} />
      <ErrorBox error={error} />
      {more > 0 && (
        <button
          type="button"
          className="work-quiet"
          aria-expanded={all}
          onClick={() => setAll(!all)}
        >
          {all ? "Hide Empty Fields" : `Show ${more} More Fields`}
        </button>
      )}
      {pinning && <PinFields rows={rows} onClose={() => setPinning(false)} />}
    </Panel>
  );
}

/** PinFields chooses the details this person sees first, on every issue. */
function PinFields({ rows, onClose }: { rows: Row[]; onClose: () => void }) {
  const prefs = usePreferences();
  const [pins, setPins] = useState(prefs.pinnedFields ?? []);
  const [error, setError] = useState("");
  return (
    <Modal title="Pin Fields" onClose={onClose}>
      <p className="help-text">
        Pinned fields come first on every issue you open, also while they are
        empty. Only you see them this way.
      </p>
      <div className="work-form">
        {rows.map((r) => {
          const id = rowId(r);
          return (
            <label key={id} className="check">
              <input
                type="checkbox"
                checked={pins.includes(id)}
                onChange={(e) =>
                  setPins(
                    e.target.checked
                      ? [...pins, id]
                      : pins.filter((x) => x !== id),
                  )
                }
              />
              {r.label}
            </label>
          );
        })}
      </div>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          onClick={async () => {
            setError("");
            try {
              await savePreferences({ ...prefs, pinnedFields: pins });
              onClose();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Save
        </Button>
      </div>
    </Modal>
  );
}

/** TimeBar shows the logged work against what was planned. */
function TimeBar({ issue }: { issue: Issue }) {
  const { whole, left, over } = timeOf(issue);
  if (!whole) return null;
  return (
    <div className="work-time">
      <progress
        className="work-done-bar"
        aria-label="Logged work"
        max={whole}
        value={Math.min(issue.timeSpent, whole)}
      />
      <p className="work-muted">
        {duration(issue.timeSpent) || "Nothing"} logged
        {left > 0 && `, ${duration(left)} left`}
        {over > 0 && `, ${duration(over)} over the estimate`}
      </p>
    </div>
  );
}

function DetailRow({
  row: r,
  open,
  onOpen,
  onError,
}: {
  row: Row;
  open: boolean;
  onOpen: (on: boolean) => void;
  onError: (e: string) => void;
}) {
  const [value, setValue] = useState(r.value as never);
  const [busy, setBusy] = useState(false);
  const editor = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    setValue(r.value as never);
    editor.current
      ?.querySelector<HTMLElement>("input,select,textarea")
      ?.focus();
  }, [open]);
  const back = () => {
    onOpen(false);
    requestAnimationFrame(() => button.current?.focus());
  };
  async function save(v: never) {
    if (JSON.stringify(v) === JSON.stringify(r.value)) return back();
    onError("");
    setBusy(true);
    try {
      await r.save!(v);
      back();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const shown = r.empty ? <span className="work-muted">None</span> : r.shown;
  // A control that saves on its own choice needs no Save button.
  const choice = !!open && !!r.edit && !r.id && isChoice(r.label);
  return (
    <div>
      <dt>{r.label}</dt>
      <dd>
        {!r.edit ? (
          shown
        ) : open ? (
          <div
            ref={editor}
            className="work-detail-edit"
            aria-busy={busy || undefined}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                back();
              }
              if (
                e.key === "Enter" &&
                (e.target as Element).matches("input:not([list],[role])")
              ) {
                e.preventDefault();
                void save(value);
              }
            }}
          >
            {r.edit(
              value,
              setValue as never,
              ((v: never) => {
                setValue(v);
                void save(v);
              }) as never,
            )}
            <div className="work-actions">
              {!choice && (
                <Button
                  className="primary"
                  aria-label={`Save ${r.label}`}
                  onClick={() => save(value)}
                >
                  Save
                </Button>
              )}
              <button type="button" onClick={back}>
                Cancel
              </button>
            </div>
          </div>
        ) : (
          // The pencil is the button; a click on the value does the same.
          <span
            className="work-detail"
            onClick={(e) =>
              !(e.target as Element).closest("a,button") && onOpen(true)
            }
          >
            {shown}
            <button
              ref={button}
              type="button"
              aria-label={`Edit ${r.label}`}
              title={`Edit ${r.label}`}
              onClick={() => onOpen(true)}
            >
              <Pencil size={14} aria-hidden="true" />
            </button>
          </span>
        )}
      </dd>
    </div>
  );
}

const dayText = (day: string) =>
  dayLabel(day, { year: "numeric", month: "short", day: "numeric" });

/** Named gives a picker its name for screen readers: the row shows it. */
function Named({
  label,
  children,
}: {
  label: string;
  children: (id: string) => ReactNode;
}) {
  const id = useId();
  return (
    <>
      <label className="sr-only" htmlFor={id}>
        {label}
      </label>
      {children(id)}
    </>
  );
}

const isChoice = (label: string) =>
  ["Assignee", "Parent", "Priority", "Sprint", "Size"].includes(label);
