// A custom project's set-up (docs/WORK.md, Custom Projects) while Create
// Project edits it, and what is sent to make the project.
import type { FieldType, IssueType, ProjectTemplate, Status } from "./model";

export type NamedType = { name: string; icon: string };
/** id keeps a row's place on the page while its name changes. */
export type CustomStatus = {
  id: number;
  name: string;
  category: Status["category"];
};
export type CustomField = {
  id: number;
  name: string;
  type: FieldType;
  options: string;
};
export type CustomSetup = {
  key: string;
  name: string;
  description: string;
  types: NamedType[];
  statuses: CustomStatus[];
  fields: CustomField[];
  sprints: boolean;
  free: boolean;
  desk: boolean;
  view: string;
};

/** The limits Core sets (customproject.go). */
export const maxStatuses = 20;
export const maxFields = 50;

/** customFieldTypes are those that need no more than a name and choices. */
export const customFieldTypes: FieldType[] = [
  "text",
  "longtext",
  "number",
  "date",
  "datetime",
  "select",
  "multiselect",
  "checkbox",
  "user",
  "group",
  "label",
  "url",
  "money",
  "duration",
];
export const hasChoices = (t: FieldType) =>
  t === "select" || t === "multiselect" || t === "checkbox";

export const startSetup = (): CustomSetup => ({
  key: "",
  name: "",
  description: "",
  types: [{ name: "Task", icon: "square-check" }],
  statuses: [
    { id: 1, name: "To Do", category: "todo" },
    { id: 2, name: "In Progress", category: "in_progress" },
    { id: 3, name: "Done", category: "done" },
  ],
  fields: [],
  sprints: false,
  free: true,
  desk: false,
  view: "board",
});

/** nextId is an ID no row of the list has. */
export const nextId = (rows: { id: number }[]) =>
  Math.max(0, ...rows.map((r) => r.id)) + 1;

/** offeredTypes are the issue types to choose from: those Work has, and those
 * a built-in template would bring. */
export function offeredTypes(
  types: IssueType[],
  templates: ProjectTemplate[],
): NamedType[] {
  const seen = new Set(types.map((t) => t.name.toLowerCase()));
  const out = types
    .filter((t) => !t.archived)
    .map(({ name, icon }) => ({ name, icon }));
  for (const t of templates.flatMap((x) => x.issueTypes)) {
    if (seen.has(t.name.toLowerCase())) continue;
    seen.add(t.name.toLowerCase());
    out.push({ name: t.name, icon: t.icon });
  }
  return out;
}

/** customTabs are the tabs the project will have, to open on. */
export const customTabs = (s: Pick<CustomSetup, "sprints" | "desk">) => [
  "summary",
  "timeline",
  ...(s.sprints ? ["backlog"] : []),
  "board",
  "list",
  "calendar",
  ...(s.desk ? ["queues"] : []),
];

/** withOptions changes options; a project never opens on a tab it lost. */
export function withOptions(
  s: CustomSetup,
  change: Partial<CustomSetup>,
): CustomSetup {
  const next = { ...s, ...change };
  return customTabs(next).includes(next.view)
    ? next
    : { ...next, view: "board" };
}

/** moved puts the row at i one place earlier (-1) or later (1). */
export function moved<T>(rows: T[], i: number, by: -1 | 1): T[] {
  const j = i + by;
  if (j < 0 || j >= rows.length) return rows;
  const out = [...rows];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

const choicesOf = (text: string) => [
  ...new Set(
    text
      .split(/[,\n]/)
      .map((c) => c.trim())
      .filter(Boolean),
  ),
];

/** exampleValue is what a field might hold, for the card on the board. */
export function exampleValue(f: CustomField): string {
  if (hasChoices(f.type)) return choicesOf(f.options)[0] ?? "No choices yet";
  const values: Partial<Record<FieldType, string>> = {
    number: "3",
    date: "12 January",
    datetime: "12 January, 09:00",
    user: "You",
    group: "A group",
    label: "A label",
    url: "example.com",
    money: "250.00",
    duration: "2h",
  };
  return values[f.type] ?? "Some text";
}

/** customInput is the body that makes the project. */
export const customInput = (s: CustomSetup) => ({
  key: s.key,
  name: s.name,
  description: s.description,
  template: "custom",
  custom: {
    issueTypes: s.types,
    statuses: s.statuses.map(({ name, category }) => ({ name, category })),
    fields: s.fields.map(({ name, type, options }) => ({
      name,
      type,
      options: hasChoices(type) ? choicesOf(options) : [],
    })),
    board: s.sprints ? "scrum" : "kanban",
    view: s.view,
    freeMoves: s.free,
    desk: s.desk,
  },
});
