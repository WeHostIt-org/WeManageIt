// Bulk Change: one change made to every issue a search finds, or to the
// chosen ones, each with the person's own rights.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  can,
  priorities,
  priorityLabels,
  resolutionLabels,
  resolutions,
  searchApi,
  type BulkResult,
  type Component,
  type IssuePage,
  type Version,
} from "./model";
import { CustomInput, useCatalog, usePeople } from "./ui";

const most = 200;
const words = (s: string) =>
  s
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter(Boolean);

const empty = {
  priority: "",
  assignee: "",
  add: "",
  remove: "",
  startDate: "",
  dueDate: "",
  points: "",
  component: "",
  version: "",
  field: "",
  status: "",
  resolution: "done",
  flag: "",
  watch: "",
  moveTo: "",
  end: "",
};

/** bulkText says what a bulk change did. */
export const bulkText = (r: BulkResult) =>
  `Changed ${r.changed.length} ${r.changed.length === 1 ? "issue" : "issues"}` +
  (r.failed.length
    ? `; ${r.failed.length} not changed: ` +
      r.failed
        .slice(0, 5)
        .map((f) => `${f.key} (${f.message})`)
        .join(", ")
    : ".");

export function BulkChange({
  wql,
  keys,
  page,
  onClose,
  onDone,
}: {
  /** The search whose results change, unless keys names the issues. */
  wql: string;
  keys?: string[];
  page: IssuePage;
  onClose: () => void;
  onDone: (r: BulkResult) => void;
}) {
  const catalog = useCatalog();
  const total = keys?.length ?? page.total;
  const [form, setForm] = useState(empty);
  const [value, setValue] = useState<unknown>(null);
  const [error, setError] = useState("");
  const [sure, setSure] = useState(false);
  const [components, setComponents] = useState<Component[]>([]);
  const [versions, setVersions] = useState<Version[]>([]);
  const set = (p: Partial<typeof empty>) => {
    setSure(false);
    setForm({ ...form, ...p });
  };
  // People, components and versions are a project's: they are offered when
  // the issues shown are all of one.
  const shown = keys
    ? page.items.filter((i) => keys.includes(i.key))
    : page.items;
  const one = shown.every((i) => i.projectId === shown[0]?.projectId)
    ? (catalog.projects ?? []).find((p) => p.id === shown[0]?.projectId)
    : undefined;
  const people = usePeople(one?.key ?? "");
  useEffect(() => {
    if (!one) return;
    const base = "/work/projects/" + encodeURIComponent(one.key);
    api<Component[]>(base + "/components")
      .then(setComponents)
      .catch(() => {});
    api<Version[]>(base + "/versions")
      .then(setVersions)
      .catch(() => {});
  }, [one?.key]);
  const fields = catalog.fields.filter(
    (f) =>
      !f.archived &&
      f.type !== "plugin" &&
      f.type !== "calculated" &&
      (!f.projectIds?.length || (one && f.projectIds.includes(one.id))),
  );
  const field = fields.find((f) => f.id === form.field);
  const status = catalog.statuses.find((s) => s.id === form.status);
  const chosen =
    Object.entries(form).some(([k, v]) => k !== "resolution" && v !== "") &&
    (!field || value !== undefined);
  const list = (v: string) => (v === "none" ? [] : v ? [v] : undefined);
  const date = (v: string) => v || undefined;
  async function change() {
    const points = form.points === "" ? undefined : Number(form.points);
    if (points !== undefined && !(points >= 0 && points <= 10000)) {
      setError("Story points are a number from 0 to 10,000.");
      return;
    }
    // What takes issues out of sight is said twice.
    if ((form.end || form.moveTo) && !sure) {
      setSure(true);
      return;
    }
    setError("");
    try {
      onDone(
        await searchApi.bulk({
          ...(keys ? { keys } : { wql }),
          priority: form.priority || undefined,
          assigneeId: form.assignee === "none" ? "" : date(form.assignee),
          addLabels: words(form.add),
          removeLabels: words(form.remove),
          startDate: date(form.startDate),
          dueDate: date(form.dueDate),
          storyPoints: points,
          componentIds: list(form.component),
          fixVersionIds: list(form.version),
          fields: field ? { [field.id]: value } : undefined,
          statusId: form.status || undefined,
          resolution: status?.category === "done" ? form.resolution : undefined,
          flagged: form.flag ? form.flag === "yes" : undefined,
          watch: (form.watch || undefined) as "watch" | "unwatch" | undefined,
          moveTo: form.moveTo || undefined,
          end: (form.end || undefined) as "archive" | "trash" | undefined,
        }),
      );
    } catch (e) {
      setSure(false);
      setError(message(e));
    }
  }
  const pick = (
    label: string,
    key: keyof typeof empty,
    options: [string, string][],
    keep = "Keep",
  ) => (
    <Field label={label}>
      <select
        value={form[key]}
        onChange={(e) => set({ [key]: e.target.value })}
      >
        <option value="">{keep}</option>
        {options.map(([v, l]) => (
          <option key={v} value={v}>
            {l}
          </option>
        ))}
      </select>
    </Field>
  );
  return (
    <Modal title="Bulk Change" onClose={onClose} wide>
      <p className="help-text">
        Changes{" "}
        {total > most ? "at most 200 issues at once: narrow the search" : ""}
        {total <= most && `${total} ${total === 1 ? "issue" : "issues"}`}, one
        by one with your rights. Issues that cannot change are listed.
      </p>
      <div className="work-form">
        {pick(
          "Status",
          "status",
          catalog.statuses
            .filter((s) => !s.archived)
            .map((s) => [s.id, s.name]),
        )}
        {status?.category === "done" && (
          <Field label="Resolution">
            <select
              value={form.resolution}
              onChange={(e) => set({ resolution: e.target.value })}
            >
              {resolutions.map((k) => (
                <option key={k} value={k}>
                  {resolutionLabels[k]}
                </option>
              ))}
            </select>
          </Field>
        )}
        {pick(
          "Priority",
          "priority",
          priorities.map((p): [string, string] => [p, priorityLabels[p]]),
        )}
        {pick("Assignee", "assignee", [
          ["none", "Nobody"],
          ...people.map((p): [string, string] => [p.id, p.name]),
        ])}
        <Field label="Add Labels" hint="Separated by spaces or commas.">
          <input
            value={form.add}
            maxLength={500}
            onChange={(e) => set({ add: e.target.value })}
          />
        </Field>
        <Field label="Remove Labels">
          <input
            value={form.remove}
            maxLength={500}
            onChange={(e) => set({ remove: e.target.value })}
          />
        </Field>
        <Field label="Start Date">
          <input
            type="date"
            value={form.startDate}
            onChange={(e) => set({ startDate: e.target.value })}
          />
        </Field>
        <Field label="Due Date">
          <input
            type="date"
            value={form.dueDate}
            onChange={(e) => set({ dueDate: e.target.value })}
          />
        </Field>
        <Field label="Story Points">
          <input
            type="number"
            min={0}
            max={10000}
            step="any"
            value={form.points}
            onChange={(e) => set({ points: e.target.value })}
          />
        </Field>
        {components.length > 0 &&
          pick("Component", "component", [
            ["none", "None"],
            ...components
              .filter((c) => !c.archived)
              .map((c): [string, string] => [c.id, c.name]),
          ])}
        {versions.length > 0 &&
          pick("Fix Version", "version", [
            ["none", "None"],
            ...versions
              .filter((c) => !c.archived)
              .map((c): [string, string] => [c.id, c.name]),
          ])}
        <Field label="Custom Field">
          <select
            value={form.field}
            onChange={(e) => {
              setValue(null);
              set({ field: e.target.value });
            }}
          >
            <option value="">Keep</option>
            {fields.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </Field>
        {field && (
          <Field label={field.name} hint="Empty clears it.">
            <CustomInput
              field={field}
              value={value}
              people={people}
              onChange={setValue}
            />
          </Field>
        )}
        {pick("Flag", "flag", [
          ["yes", "Add Flag"],
          ["no", "Remove Flag"],
        ])}
        {pick("Watch", "watch", [
          ["watch", "Watch"],
          ["unwatch", "Stop Watching"],
        ])}
        {pick(
          "Move to Project",
          "moveTo",
          (catalog.projects ?? [])
            .filter(
              (p) => p.id !== one?.id && !p.archivedAt && can(p, "create"),
            )
            .map((p) => [p.key, `${p.key} · ${p.name}`]),
        )}
        {pick(
          "Afterwards",
          "end",
          [
            ["archive", "Archive"],
            ["trash", "Move to Trash"],
          ],
          "Keep",
        )}
      </div>
      {sure && (
        <p role="alert">
          {form.moveTo &&
            "Moved issues get new keys and lose components, versions and fields the other project does not have. "}
          {form.end === "trash" &&
            "Issues in the trash can be restored by people with Delete Issues. "}
          {form.end === "archive" &&
            "Archived issues leave lists, boards and searches, and can be brought back. "}
          Choose Confirm Change to go on.
        </p>
      )}
      <ErrorBox error={error || catalog.error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className={form.end === "trash" ? "danger" : "primary"}
          disabled={total > most || total === 0 || !chosen}
          onClick={change}
        >
          {sure ? "Confirm Change" : "Change Issues"}
        </Button>
      </div>
    </Modal>
  );
}
