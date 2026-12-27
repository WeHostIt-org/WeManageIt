// Fields the issue forms share: components, versions, labels, the parent
// and the sprint, each chosen from what the project has.
import { useEffect, useId, useRef, useState } from "react";
import { X } from "lucide-react";
import { api } from "../../lib/api";
import { Field } from "../../components/ui";
import {
  boardApi,
  searchApi,
  type Component,
  type IssueType,
  type Sprint,
  type Version,
} from "./model";
import { isKey, parentQuery, splitLabels } from "./issueFields";

export type ProjectParts = {
  components: Component[];
  versions: Version[];
  /** The sprints of the project's scrum boards that are not closed. */
  sprints: Sprint[];
};

const noParts: ProjectParts = { components: [], versions: [], sprints: [] };

/** useParts loads the components, versions and sprints of a project.
 * project may change; what it answers is always the present one's. */
export function useParts(project: string): ProjectParts {
  const [parts, setParts] = useState({ project: "", ...noParts });
  useEffect(() => {
    if (!project) return;
    let current = true;
    const put = (p: Partial<ProjectParts>) =>
      current &&
      setParts((was) => ({
        ...(was.project === project ? was : { project, ...noParts }),
        ...p,
      }));
    const base = "/work/projects/" + encodeURIComponent(project);
    api<Component[]>(base + "/components")
      .then((components) => put({ components }))
      .catch(() => {});
    api<Version[]>(base + "/versions")
      .then((versions) => put({ versions }))
      .catch(() => {});
    boardApi
      .list(project)
      .then((boards) =>
        Promise.all(
          boards
            .filter((b) => b.kind === "scrum" && !b.archived)
            .map((b) => boardApi.sprints(b.id)),
        ),
      )
      .then((lists) =>
        put({ sprints: lists.flat().filter((s) => s.state !== "closed") }),
      )
      .catch(() => {});
    return () => {
      current = false;
    };
  }, [project]);
  return parts.project === project ? parts : noParts;
}

/** Chosen lists what is picked, each with a button that takes it off. */
function Chosen({
  items,
  onRemove,
}: {
  items: { id: string; name: string }[];
  onRemove: (id: string) => void;
}) {
  if (items.length === 0) return null;
  return (
    <ul className="work-chosen">
      {items.map((x) => (
        <li key={x.id}>
          <span>{x.name}</span>
          <button
            type="button"
            className="icon-button"
            aria-label={"Remove " + x.name}
            onClick={() => onRemove(x.id)}
          >
            <X size={14} aria-hidden="true" />
          </button>
        </li>
      ))}
    </ul>
  );
}

/** PickMany chooses several of a project's components or versions. An
 * archived one stays while it is chosen and is not offered again. */
export function PickMany({
  id,
  options,
  value,
  onChange,
  "aria-describedby": describedBy,
}: {
  id?: string;
  options: { id: string; name: string; archived: boolean }[];
  value: string[];
  onChange: (ids: string[]) => void;
  "aria-describedby"?: string;
}) {
  const left = options.filter((o) => !o.archived && !value.includes(o.id));
  return (
    <div className="work-pick-many">
      <select
        id={id}
        aria-describedby={describedBy}
        value=""
        onChange={(e) => e.target.value && onChange([...value, e.target.value])}
      >
        <option value="">
          {left.length === 0 ? "Nothing Left to Add" : "Add"}
        </option>
        {left.map((o) => (
          <option key={o.id} value={o.id}>
            {o.name}
          </option>
        ))}
      </select>
      <Chosen
        items={value.map((v) => ({
          id: v,
          name: options.find((o) => o.id === v)?.name ?? "Unknown",
        }))}
        onRemove={(gone) => onChange(value.filter((v) => v !== gone))}
      />
    </div>
  );
}

/** LabelPicker writes labels one by one, offering those in use. */
export function LabelPicker({
  id,
  value,
  onChange,
  "aria-describedby": describedBy,
}: {
  id?: string;
  value: string[];
  onChange: (labels: string[]) => void;
  "aria-describedby"?: string;
}) {
  const [text, setText] = useState("");
  const [known, setKnown] = useState<string[]>([]);
  const listId = useId();
  useEffect(() => {
    const timer = setTimeout(() => {
      const q = "labels = " + text.replace(/[^\w.:/+-]/g, "");
      searchApi
        .suggest(q, q.length)
        .then((s) =>
          setKnown(s.kind === "value" ? s.items.map((i) => i.label) : []),
        )
        .catch(() => {});
    }, 250);
    return () => clearTimeout(timer);
  }, [text]);
  function add(from: string) {
    const next = [...new Set([...value, ...splitLabels(from)])];
    setText("");
    if (next.length !== value.length) onChange(next);
  }
  return (
    <div className="work-pick-many">
      <input
        id={id}
        aria-describedby={describedBy}
        list={listId}
        value={text}
        maxLength={600}
        spellCheck={false}
        autoComplete="off"
        placeholder="Add a label"
        onChange={(e) => {
          const next = e.target.value;
          // A space or comma ends a label, and so does choosing one.
          if (
            /[\s,]/.test(next) ||
            (known.includes(next) && next.length > text.length + 1)
          )
            add(next);
          else setText(next);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && text) {
            e.preventDefault();
            add(text);
          } else if (e.key === "Backspace" && !text && value.length)
            onChange(value.slice(0, -1));
        }}
        onBlur={() => add(text)}
      />
      <datalist id={listId}>
        {known
          .filter((l) => !value.includes(l))
          .map((l) => (
            <option key={l} value={l} />
          ))}
      </datalist>
      <Chosen
        items={value.map((l) => ({ id: l, name: l }))}
        onRemove={(gone) => onChange(value.filter((l) => l !== gone))}
      />
    </div>
  );
}

/** ParentPicker finds the issue one level above by its key or summary. */
export function ParentPicker({
  id,
  project,
  types,
  value,
  onChange,
  "aria-describedby": describedBy,
}: {
  id?: string;
  project: string;
  /** The types that may be the parent. */
  types: IssueType[];
  /** The parent's key, or what is typed so far. */
  value: string;
  onChange: (key: string) => void;
  "aria-describedby"?: string;
}) {
  const [found, setFound] = useState<{ key: string; summary: string }[]>([]);
  const listId = useId();
  const typed = isKey(value) ? "" : value;
  const names = types.map((t) => t.name).join("\n");
  useEffect(() => {
    if (!project || !names) return setFound([]);
    let current = true;
    const timer = setTimeout(
      () => {
        searchApi
          .search(parentQuery(project, types, typed), 0, 50)
          .then((p) => current && setFound(p.items))
          .catch(() => current && setFound([]));
      },
      typed ? 250 : 0,
    );
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [project, names, typed]);
  const chosen = found.find((x) => x.key === value.trim().toUpperCase());
  return (
    <div className="work-pick-many">
      <input
        id={id}
        aria-describedby={describedBy}
        list={listId}
        value={value}
        maxLength={255}
        spellCheck={false}
        autoComplete="off"
        placeholder="Search by key or summary"
        onChange={(e) =>
          onChange(
            isKey(e.target.value)
              ? e.target.value.trim().toUpperCase()
              : e.target.value,
          )
        }
      />
      <datalist id={listId}>
        {found.map((x) => (
          <option key={x.key} value={x.key}>
            {x.summary}
          </option>
        ))}
      </datalist>
      {chosen && <small className="work-muted">{chosen.summary}</small>}
    </div>
  );
}

/** SprintPicker puts an issue in a sprint, or in the backlog. */
export function SprintPicker({
  id,
  sprints,
  value,
  current,
  onChange,
  disabled,
  "aria-describedby": describedBy,
}: {
  id?: string;
  /** The sprints the person may choose. */
  sprints: Sprint[];
  value: string;
  /** The sprint the issue is in, which may be closed. */
  current?: { id: string; name: string };
  onChange: (id: string) => void;
  disabled?: boolean;
  "aria-describedby"?: string;
}) {
  return (
    <select
      id={id}
      aria-describedby={describedBy}
      value={value}
      disabled={disabled}
      onChange={(e) => onChange(e.target.value)}
    >
      <option value="">Backlog</option>
      {current?.id && !sprints.some((s) => s.id === current.id) && (
        <option value={current.id}>{current.name}</option>
      )}
      {sprints.map((s) => (
        <option key={s.id} value={s.id}>
          {s.name}
          {s.state === "active" ? " (Active)" : ""}
        </option>
      ))}
    </select>
  );
}

/** FilePicker holds the files to attach once the issue exists. */
export function FilePicker({
  files,
  onChange,
}: {
  files: File[];
  onChange: (files: File[]) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <Field label="Attachments">
      <div className="work-pick-many">
        <input
          ref={input}
          type="file"
          multiple
          hidden
          aria-label="Files to attach"
          onChange={(e) => {
            onChange([...files, ...Array.from(e.target.files ?? [])]);
            e.target.value = "";
          }}
        />
        <div>
          <button type="button" onClick={() => input.current?.click()}>
            Choose Files
          </button>
        </div>
        <Chosen
          items={files.map((f, i) => ({ id: String(i), name: f.name }))}
          onRemove={(gone) =>
            onChange(files.filter((_, i) => String(i) !== gone))
          }
        />
      </div>
    </Field>
  );
}
