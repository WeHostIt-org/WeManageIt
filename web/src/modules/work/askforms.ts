// A project's forms (docs/WORK.md, Forms): what a form can ask, and how its
// questions look to the person who fills it in.
import type { FormField } from "../../support/RequestForm";
import type { Field, Option, RequestField } from "./model";

export type Contact = "none" | "optional" | "required";

export type WorkForm = {
  id: string;
  projectId: string;
  name: string;
  description: string;
  typeId: string;
  summaryLabel: string;
  fields: RequestField[];
  thanks: string;
  open: boolean;
  contact: Contact;
  publicLink?: string;
  public: boolean;
  publicBy?: string;
  publicAt?: string;
  answers: number;
  version: number;
  updatedAt: string;
  asks: FormField[];
};

/** Something a form can ask: a custom field, or one of the issue's own. */
export type Askable = {
  id: string;
  name: string;
  type: string;
  options: Option[];
};

/** The custom field types a form can ask; assets stay with the people of the
 * project. */
const askedTypes = [
  "text",
  "longtext",
  "url",
  "number",
  "date",
  "select",
  "multiselect",
  "checkbox",
];

/** askable lists what a form that opens issues of a type can ask, the
 * issue's own fields first. */
export function askable(
  project: string,
  type: string,
  fields: Field[],
  priorities: Option[],
  components: Option[],
): Askable[] {
  return [
    { id: "description", name: "Description", type: "longtext", options: [] },
    {
      id: "priority",
      name: "Priority",
      type: "select",
      options: priorities,
    },
    { id: "dueDate", name: "Due Date", type: "date", options: [] },
    {
      id: "components",
      name: "Components",
      type: "multiselect",
      options: components,
    },
    ...fields
      .filter(
        (f) =>
          askedTypes.includes(f.type) &&
          !f.archived &&
          (!f.projectIds?.length || f.projectIds.includes(project)) &&
          (!f.typeIds?.length || f.typeIds.includes(type)),
      )
      .map((f) => ({
        id: f.id,
        name: f.name,
        type: f.type,
        options: (f.options ?? []).filter((o) => !o.disabled),
      })),
  ];
}

/** asksOf are the questions as they look when filled in. */
export const asksOf = (fields: RequestField[], can: Askable[]): FormField[] =>
  fields.flatMap((x) => {
    const f = can.find((c) => c.id === x.fieldId);
    if (!f || x.hidden) return [];
    return [
      {
        fieldId: f.id,
        label: x.label || f.name,
        help: x.help,
        type: f.type,
        required: x.required,
        options: f.options,
        default: x.default,
        showWhen: x.showWhen ?? undefined,
      },
    ];
  });

/** moved puts a question one place up or down. One shown depending on
 * another stays below it: otherwise its condition goes. */
export function moved(list: RequestField[], i: number, by: 1 | -1) {
  const next = [...list];
  [next[i], next[i + by]] = [next[i + by], next[i]];
  return settled(next);
}

/** settled drops conditions on questions that are no longer above. */
export const settled = (list: RequestField[]): RequestField[] =>
  list.map((x, i) =>
    x.showWhen &&
    !list.slice(0, i).some((y) => y.fieldId === x.showWhen!.fieldId)
      ? { ...x, showWhen: null }
      : x,
  );

/** formProblem says what stops a form from being saved, or nothing. */
export function formProblem(
  f: { name: string; typeId: string; fields: RequestField[] },
  can: Askable[],
): string {
  if (!f.name.trim()) return "Name the form.";
  if (!f.typeId) return "Choose the issue type the form opens.";
  for (const x of f.fields) {
    const name = x.label || can.find((c) => c.id === x.fieldId)?.name;
    if (!name)
      return "Remove the question whose field this issue type does not have.";
    if (x.hidden && (x.default === undefined || x.default === ""))
      return `Give “${name}” a value: people do not see it, so they cannot fill it in.`;
    if (x.showWhen && !x.showWhen.equals)
      return `Say which answer shows “${name}”.`;
  }
  return "";
}
