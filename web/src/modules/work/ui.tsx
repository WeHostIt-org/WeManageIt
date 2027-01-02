// Work workspace (docs/WORK.md): pieces the pages share.
import { useEffect, useState, type ReactNode } from "react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Badge, Field as FormField, TableWrap } from "../../components/ui";
import { Ago } from "../../components/workspace";
import { PersonMark, TypeMark } from "./marks";
import {
  categoryLabels,
  issueHash,
  priorityLabels,
  workApi,
  type Field,
  type IssueRow,
  type IssueType,
  type Option,
  type Principal,
  type Project,
  type Status,
} from "./model";

/** TabHead is the heading of a project's tab, with its actions. */
export function TabHead({
  title,
  children,
}: {
  title: string;
  children?: ReactNode;
}) {
  return (
    <div className="work-tab-head">
      <h2>{title}</h2>
      {children && <div className="work-actions">{children}</div>}
    </div>
  );
}

export type SettingsSection = { id: string; label: string };

/** SettingsNav is settings by section: links beside the open one, or a
 * list to choose from where there is no room for them. */
export function SettingsNav({
  label,
  sections,
  current,
  hrefOf,
  children,
  footer,
}: {
  label: string;
  sections: SettingsSection[];
  current: string;
  hrefOf: (id: string) => string;
  children: ReactNode;
  /** footer stands under the list of sections. */
  footer?: ReactNode;
}) {
  return (
    <div className="work-settings">
      <nav className="work-settings-nav" aria-label={label}>
        {sections.map((s) => (
          <a
            key={s.id}
            href={hrefOf(s.id)}
            aria-current={s.id === current ? "page" : undefined}
          >
            {s.label}
          </a>
        ))}
        {footer}
      </nav>
      <div className="work-settings-pick">
        <FormField label="Section">
          <select
            value={current}
            onChange={(e) => {
              location.hash = hrefOf(e.target.value);
            }}
          >
            {sections.map((s) => (
              <option key={s.id} value={s.id}>
                {s.label}
              </option>
            ))}
          </select>
        </FormField>
        {footer}
      </div>
      <div className="work-settings-body" key={current}>
        {children}
      </div>
    </div>
  );
}

/** StatusBadge shows an issue's status, with its category for colour-free
 * reading. */
export function StatusBadge({
  row,
}: {
  row: Pick<IssueRow, "statusName" | "statusCategory">;
}) {
  return (
    <span className={"badge work-status " + row.statusCategory}>
      {row.statusName}
      <span className="sr-only"> ({categoryLabels[row.statusCategory]})</span>
    </span>
  );
}

/** IssueKey links to an issue. */
export function IssueKey({ issueKey }: { issueKey: string }) {
  return (
    <a className="work-key" href={issueHash(issueKey)}>
      {issueKey}
    </a>
  );
}

/** IssueRows are issues as lines: type, summary and key, status and who has
 * it. label is what one is to the issue that lists it. */
export function IssueRows({
  rows,
  aside,
  edit,
}: {
  rows: (IssueRow & { label?: string })[];
  /** edit lets a value be changed where it is shown. */
  edit?: (
    row: IssueRow,
    column: "status" | "assignee",
    shown: ReactNode,
  ) => ReactNode;
  aside?: (row: IssueRow) => ReactNode;
}) {
  return (
    <ul className="work-lines">
      {rows.map((r) => (
        <li key={(r.label ?? "") + r.id} data-issue={r.key}>
          <TypeMark icon={r.typeIcon} name={r.typeName} />
          <span className="work-line-main">
            {r.label && <small className="work-muted">{r.label}</small>}
            <span>
              {r.summary} <IssueKey issueKey={r.key} />
            </span>
          </span>
          {both(r, edit)}
          {aside?.(r)}
        </li>
      ))}
    </ul>
  );
}

const both = (
  r: IssueRow,
  edit: Parameters<typeof IssueRows>[0]["edit"] = (_, __, shown) => shown,
) => (
  <>
    {edit(r, "status", <StatusBadge row={r} />)}
    {edit(
      r,
      "assignee",
      <PersonMark id={r.assigneeId} name={r.assigneeName} />,
    )}
  </>
);

/** IssueTable lists issues; their summaries are people's text, shown as
 * text. */
export function IssueTable({
  rows,
  label,
  empty,
}: {
  rows: IssueRow[];
  label: string;
  empty?: ReactNode;
}) {
  if (rows.length === 0) return <>{empty}</>;
  return (
    <TableWrap label={label}>
      <table className="work-table">
        <thead>
          <tr>
            <th scope="col">Key</th>
            <th scope="col">Summary</th>
            <th scope="col">Status</th>
            <th scope="col">Priority</th>
            <th scope="col">Assignee</th>
            <th scope="col">Updated</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.id}>
              <td>
                <IssueKey issueKey={r.key} />
              </td>
              <td className="work-summary">
                {r.summary}
                <small className="work-sub">
                  {r.typeName}
                  {r.labels.length > 0 && " · " + r.labels.join(", ")}
                </small>
              </td>
              <td>
                <StatusBadge row={r} />
                {r.flagged && <Badge tone="warn">Flagged</Badge>}
              </td>
              <td>{priorityLabels[r.priority] ?? r.priority}</td>
              <td>{r.assigneeName || "Unassigned"}</td>
              <td>
                <Ago at={r.updatedAt} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** useCatalog loads the tenant's issue types, statuses and fields. */
export function useCatalog() {
  const [types, setTypes] = useState<IssueType[]>([]);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [fields, setFields] = useState<Field[]>([]);
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    Promise.all([
      workApi.types(),
      workApi.statuses(),
      workApi.fields(),
      workApi.projects(),
    ])
      .then(([t, s, f, p]) => {
        setTypes(t);
        setStatuses(s);
        setFields(f);
        setProjects(p);
      })
      .catch((e: unknown) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  return { types, statuses, fields, projects, error, reload: load };
}

/** usePeople loads the people who may browse a project, for assignees. */
export function usePeople(project: string) {
  const [people, setPeople] = useState<Principal[]>([]);
  useEffect(() => {
    if (!project) return setPeople([]);
    workApi
      .principals("", project)
      .then((p) => setPeople(p.people))
      .catch(() => setPeople([]));
  }, [project]);
  return people;
}

const toDate = (v: unknown) => (typeof v === "string" ? v.slice(0, 10) : "");

/** CustomInput edits one custom field's value in the shape Core expects. */
export function CustomInput({
  field,
  value,
  onChange,
  people,
  id,
}: {
  field: Field;
  value: unknown;
  onChange: (v: unknown) => void;
  people: Principal[];
  id?: string;
}) {
  const options = (field.options ?? []).filter(
    (o) => !o.disabled || o.id === value,
  );
  const ids = Array.isArray(value) ? (value as string[]) : [];
  switch (field.type) {
    case "longtext":
      return (
        <textarea
          id={id}
          value={typeof value === "string" ? value : ""}
          maxLength={field.validation.maxLength || 65536}
          onChange={(e) => onChange(e.target.value || null)}
        />
      );
    case "number":
    case "duration":
      return (
        <input
          id={id}
          type="number"
          step={field.type === "duration" ? 1 : "any"}
          min={field.validation.min}
          max={field.validation.max}
          value={typeof value === "number" ? value : ""}
          onChange={(e) =>
            onChange(e.target.value === "" ? null : Number(e.target.value))
          }
        />
      );
    case "date":
      return (
        <input
          id={id}
          type="date"
          value={toDate(value)}
          onChange={(e) => onChange(e.target.value || null)}
        />
      );
    case "datetime":
      return (
        <input
          id={id}
          type="datetime-local"
          value={
            typeof value === "string" && value
              ? new Date(value).toISOString().slice(0, 16)
              : ""
          }
          onChange={(e) =>
            onChange(
              e.target.value ? new Date(e.target.value).toISOString() : null,
            )
          }
        />
      );
    case "select":
      return (
        <select
          id={id}
          value={typeof value === "string" ? value : ""}
          onChange={(e) => onChange(e.target.value || null)}
        >
          <option value="">None</option>
          {options.map((o) => (
            <option key={o.id} value={o.id}>
              {o.value}
            </option>
          ))}
        </select>
      );
    case "multiselect":
    case "checkbox":
      return (
        <div className="work-check-grid" id={id}>
          {options.map((o) => (
            <label key={o.id} className="check">
              <input
                type="checkbox"
                checked={ids.includes(o.id)}
                onChange={(e) => {
                  const next = e.target.checked
                    ? [...ids, o.id]
                    : ids.filter((x) => x !== o.id);
                  onChange(next.length ? next : null);
                }}
              />
              {o.value}
            </label>
          ))}
        </div>
      );
    case "cascading": {
      const v = (value ?? {}) as { parent?: string; child?: string };
      const parent: Option | undefined = options.find((o) => o.id === v.parent);
      return (
        <div className="work-actions" id={id}>
          <select
            aria-label={field.name}
            value={v.parent ?? ""}
            onChange={(e) =>
              onChange(e.target.value ? { parent: e.target.value } : null)
            }
          >
            <option value="">None</option>
            {options.map((o) => (
              <option key={o.id} value={o.id}>
                {o.value}
              </option>
            ))}
          </select>
          {parent?.children && parent.children.length > 0 && (
            <select
              aria-label={field.name + " (second level)"}
              value={v.child ?? ""}
              onChange={(e) =>
                onChange({
                  parent: v.parent,
                  ...(e.target.value ? { child: e.target.value } : {}),
                })
              }
            >
              <option value="">None</option>
              {parent.children
                .filter((c) => !c.disabled)
                .map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.value}
                  </option>
                ))}
            </select>
          )}
        </div>
      );
    }
    case "label":
      return (
        <input
          id={id}
          value={ids.join(" ")}
          placeholder="Separate labels with spaces"
          onChange={(e) => {
            const l = e.target.value.split(/[\s,]+/).filter(Boolean);
            onChange(l.length ? l : null);
          }}
        />
      );
    case "user":
      return (
        <select
          id={id}
          value={typeof value === "string" ? value : ""}
          onChange={(e) => onChange(e.target.value || null)}
        >
          <option value="">Nobody</option>
          {people.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      );
    case "money": {
      const m = (value ?? {}) as { amount?: number; currency?: string };
      return (
        <div className="work-actions" id={id}>
          <input
            type="number"
            step="any"
            aria-label={field.name + " amount"}
            value={m.amount ?? ""}
            onChange={(e) =>
              onChange(
                e.target.value === ""
                  ? null
                  : {
                      amount: Number(e.target.value),
                      currency: m.currency || "USD",
                    },
              )
            }
          />
          <input
            aria-label={field.name + " currency"}
            maxLength={3}
            size={4}
            value={m.currency ?? "USD"}
            onChange={(e) =>
              onChange({
                amount: m.amount ?? 0,
                currency: e.target.value.toUpperCase(),
              })
            }
          />
        </div>
      );
    }
    default:
      return (
        <input
          id={id}
          type={field.type === "url" ? "url" : "text"}
          value={typeof value === "string" ? value : ""}
          maxLength={field.validation.maxLength || 255}
          spellCheck={field.type === "text"}
          onChange={(e) => onChange(e.target.value || null)}
        />
      );
  }
}

/** customText shows a custom field's value as words. */
export function customText(
  field: Field,
  value: unknown,
  people: Principal[],
): string {
  if (value === null || value === undefined) return "";
  const opt = (id: unknown) =>
    (field.options ?? []).find((o) => o.id === id)?.value ?? String(id);
  switch (field.type) {
    case "select":
      return opt(value);
    case "multiselect":
    case "checkbox":
      return (value as string[]).map(opt).join(", ");
    case "cascading": {
      const v = value as { parent: string; child?: string };
      const p = (field.options ?? []).find((o) => o.id === v.parent);
      const c = p?.children?.find((x) => x.id === v.child);
      return [p?.value ?? v.parent, c?.value].filter(Boolean).join(" / ");
    }
    case "label":
      return (value as string[]).join(", ");
    case "user":
      return people.find((p) => p.id === value)?.name ?? String(value);
    case "money": {
      const m = value as { amount: number; currency: string };
      return `${m.amount} ${m.currency}`;
    }
    case "calculated":
      return Number(value).toLocaleString(undefined, {
        maximumFractionDigits: 4,
      });
    case "datetime":
      return formatDateTime(String(value));
    default:
      return typeof value === "string" ? value : JSON.stringify(value);
  }
}
