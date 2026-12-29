// Fields the issue forms share: components, versions, labels, the parent
// and the sprint, each chosen from what the project has.
import { useEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import { api } from "../../lib/api";
import { Choice, Combobox } from "../../components/Combobox";
import { Field } from "../../components/ui";
import { matching } from "../../lib/combobox";
import {
  boardApi,
  searchApi,
  type Component,
  type IssueRow,
  type IssueType,
  type Sprint,
  type Version,
} from "./model";
import { isKey, parentQuery, splitLabels } from "./issueFields";
import { TypeMark } from "./marks";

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
  const [text, setText] = useState("");
  const left = options.filter((o) => !o.archived && !value.includes(o.id));
  return (
    <div className="work-pick-many">
      <Combobox
        id={id}
        aria-describedby={describedBy}
        text={text}
        onText={setText}
        options={matching(
          left.map((o) => ({ value: o.id, label: o.name })),
          text,
        )}
        onPick={(picked) => {
          setText("");
          onChange([...value, picked]);
        }}
        onBlur={() => setText("")}
        pickFirst
        keepOpen
        placeholder={
          left.length === 0 ? "Nothing Left to Add" : "Search to add"
        }
        empty={left.length === 0 ? "Nothing Left to Add" : undefined}
      />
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
  const offered = matching(
    known
      .filter((l) => !value.includes(l))
      .map((l) => ({
        value: l,
        label: l,
        detail: undefined as string | undefined,
      })),
    text,
  );
  if (text && !known.includes(text) && !value.includes(text))
    offered.push({ value: text, label: text, detail: "New label" });
  return (
    <div className="work-pick-many">
      <Combobox
        id={id}
        aria-describedby={describedBy}
        text={text}
        // A space or comma ends a label.
        onText={(next) => (/[\s,]/.test(next) ? add(next) : setText(next))}
        options={offered}
        onPick={add}
        keepOpen
        maxLength={600}
        placeholder="Add a label"
        empty=""
        onKeyDown={(e) => {
          if (e.key === "Enter" && text) {
            e.preventDefault();
            add(text);
          } else if (e.key === "Backspace" && !text && value.length)
            onChange(value.slice(0, -1));
        }}
        onBlur={() => add(text)}
      />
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
  onPick = onChange,
  startOpen,
  "aria-describedby": describedBy,
}: {
  id?: string;
  project: string;
  /** The types that may be the parent. */
  types: IssueType[];
  /** The parent's key, or what is typed so far. */
  value: string;
  onChange: (key: string) => void;
  /** onPick gets the key chosen from the list, or "" for no parent. */
  onPick?: (key: string) => void;
  startOpen?: boolean;
  "aria-describedby"?: string;
}) {
  // What was found, and the search it answers.
  const [found, setFound] = useState<{ for: string; items: IssueRow[] }>({
    for: "",
    items: [],
  });
  // The parent as it was given or chosen: until someone types, the list
  // offers every parent and not only that one.
  const [settled, setSettled] = useState(value);
  const typed = value === settled ? "" : value.trim();
  const names = types.map((t) => t.name).join("\n");
  const query = project && names ? parentQuery(project, types, typed) : "";
  useEffect(() => {
    if (!query) return;
    let current = true;
    const put = (items: IssueRow[]) =>
      current && setFound({ for: query, items });
    const timer = setTimeout(
      () => {
        searchApi
          .search(query, 0, 50)
          .then((p) => put(p.items))
          .catch(() => put([]));
      },
      typed ? 250 : 0,
    );
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [query]);
  const items = query ? found.items : [];
  const key = value.trim().toUpperCase();
  const chosen = items.find((x) => x.key === key);
  return (
    <div className="work-pick-many">
      <Combobox
        id={id}
        aria-describedby={describedBy}
        text={value}
        onText={(text) => {
          setSettled("");
          onChange(isKey(text) ? text.trim().toUpperCase() : text);
        }}
        options={[
          ...(settled && !typed ? [{ value: "", label: "No Parent" }] : []),
          ...items.map((x) => ({
            value: x.key,
            label: x.summary,
            detail: `${x.key} · ${x.statusName}`,
            mark: <TypeMark icon={x.typeIcon} name={x.typeName} />,
          })),
        ]}
        onPick={(picked) => {
          setSettled(picked);
          onPick(picked);
        }}
        selected={settled || undefined}
        search={typed}
        busy={!!query && found.for !== query}
        empty={typed ? "No Matching Issues" : "No Issues to Choose"}
        pickFirst
        startOpen={startOpen}
        maxLength={255}
        placeholder="Search by key or summary"
      />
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
  startOpen,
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
  startOpen?: boolean;
  "aria-describedby"?: string;
}) {
  return (
    <Choice
      id={id}
      aria-describedby={describedBy}
      value={value}
      disabled={disabled}
      startOpen={startOpen}
      onChange={onChange}
      options={[
        { value: "", label: "Backlog" },
        ...(current?.id && !sprints.some((s) => s.id === current.id)
          ? [{ value: current.id, label: current.name }]
          : []),
        ...sprints.map((s) => ({
          value: s.id,
          label: s.name,
          detail: s.state === "active" ? "Active" : undefined,
        })),
      ]}
    />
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
