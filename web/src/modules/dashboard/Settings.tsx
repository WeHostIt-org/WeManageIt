import { useState, type ReactNode } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Field, Modal } from "../../components/ui";
import type { Catalog, Widget } from "./model";
import { newID } from "./model";
import { HelpTip } from "../../components/HelpTip";
import { useList } from "../../lib/liststate";
import type { ProjectList } from "../errors/model";
import type { SiteList } from "../webanalytics/model";

type Config = Record<string, unknown>;
type Folder = {
  name: string;
  links: { title: string; url: string; description?: string }[];
};

const strings = (v: unknown) =>
  (Array.isArray(v) ? v.filter((x) => typeof x === "string") : []) as string[];

// Choices toggles values in a list setting.
function Choices({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string[];
  options: [string, string][];
  onChange: (v: string[]) => void;
}) {
  return (
    <fieldset className="dg-choices">
      <legend>{label}</legend>
      {options.map(([id, words]) => (
        <label key={id}>
          <input
            type="checkbox"
            checked={value.includes(id)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...value, id]
                  : value.filter((v) => v !== id),
              )
            }
          />
          {words}
        </label>
      ))}
      <small>None ticked shows all.</small>
    </fieldset>
  );
}

function NumberField({
  label,
  value,
  min,
  max,
  onChange,
}: {
  label: string;
  value: unknown;
  min: number;
  max: number;
  onChange: (v: number | undefined) => void;
}) {
  return (
    <Field helpDoc="dashboard" label={label} hint={`${min} to ${max}`}>
      <input
        type="number"
        min={min}
        max={max}
        value={typeof value === "number" ? value : ""}
        onChange={(e) =>
          onChange(
            e.target.value === ""
              ? undefined
              : Math.round(Number(e.target.value)),
          )
        }
      />
    </Field>
  );
}

function Check({
  label,
  value,
  fallback,
  onChange,
}: {
  label: string;
  value: unknown;
  fallback: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="dg-check">
      <input
        type="checkbox"
        checked={typeof value === "boolean" ? value : fallback}
        onChange={(e) => onChange(e.target.checked)}
      />
      {label}
    </label>
  );
}

function BookmarksForm({
  c,
  set,
}: {
  c: Config;
  set: (k: string, v: unknown) => void;
}) {
  const folders = (Array.isArray(c.folders) ? c.folders : []) as Folder[];
  const update = (next: Folder[]) => set("folders", next);
  return (
    <div className="dg-bookmark-form">
      {folders.map((f, i) => (
        <fieldset key={i}>
          <legend>Folder {i + 1}</legend>
          <Field label="Folder name">
            <input
              value={f.name ?? ""}
              maxLength={60}
              onChange={(e) =>
                update(
                  folders.map((x, j) =>
                    j === i ? { ...x, name: e.target.value } : x,
                  ),
                )
              }
            />
          </Field>
          {(f.links ?? []).map((l, k) => (
            <div className="dg-link-row" key={k}>
              <Field label="Title">
                <input
                  value={l.title}
                  maxLength={120}
                  onChange={(e) =>
                    update(
                      folders.map((x, j) =>
                        j === i
                          ? {
                              ...x,
                              links: x.links.map((y, n) =>
                                n === k ? { ...y, title: e.target.value } : y,
                              ),
                            }
                          : x,
                      ),
                    )
                  }
                />
              </Field>
              <Field label="Address">
                <input
                  type="url"
                  value={l.url}
                  placeholder="https://"
                  onChange={(e) =>
                    update(
                      folders.map((x, j) =>
                        j === i
                          ? {
                              ...x,
                              links: x.links.map((y, n) =>
                                n === k ? { ...y, url: e.target.value } : y,
                              ),
                            }
                          : x,
                      ),
                    )
                  }
                />
              </Field>
              <button
                type="button"
                className="icon-button"
                aria-label={`Remove ${l.title || "link"}`}
                onClick={() =>
                  update(
                    folders.map((x, j) =>
                      j === i
                        ? { ...x, links: x.links.filter((_, n) => n !== k) }
                        : x,
                    ),
                  )
                }
              >
                <Trash2 size={17} />
              </button>
            </div>
          ))}
          <div className="dg-actions">
            <button
              type="button"
              onClick={() =>
                update(
                  folders.map((x, j) =>
                    j === i
                      ? {
                          ...x,
                          links: [...(x.links ?? []), { title: "", url: "" }],
                        }
                      : x,
                  ),
                )
              }
            >
              <Plus size={16} aria-hidden="true" /> Add Link
            </button>
            <button
              type="button"
              onClick={() => update(folders.filter((_, j) => j !== i))}
            >
              Remove Folder
            </button>
          </div>
        </fieldset>
      ))}
      <button
        type="button"
        onClick={() =>
          update([...folders, { name: "", links: [{ title: "", url: "" }] }])
        }
      >
        <Plus size={16} aria-hidden="true" /> Add Folder
      </button>
      <Check
        label="Open links in a new tab"
        value={c.newTab}
        fallback={true}
        onChange={(v) => set("newTab", v)}
      />
    </div>
  );
}

function GroupForm({
  c,
  set,
  catalog,
}: {
  c: Config;
  set: (k: string, v: unknown) => void;
  catalog: Catalog;
}) {
  const children = (Array.isArray(c.children) ? c.children : []) as Widget[];
  const [adding, setAdding] = useState("");
  const options = catalog.widgets.filter((s) => !s.container);
  return (
    <div className="dg-group-form">
      <Field label="Show">
        <select
          value={String(c.mode ?? "tabs")}
          onChange={(e) => set("mode", e.target.value)}
        >
          <option value="tabs">One at a time, behind tabs</option>
          <option value="stack">One above another</option>
        </select>
      </Field>
      <ul className="dg-child-list">
        {children.map((w, i) => (
          <li key={w.id}>
            <Field
              label={`Widget ${i + 1}: ${options.find((s) => s.type === w.type)?.name ?? w.type}`}
            >
              <input
                value={w.title ?? ""}
                placeholder="Tab title"
                maxLength={80}
                onChange={(e) =>
                  set(
                    "children",
                    children.map((x, j) =>
                      j === i ? { ...x, title: e.target.value } : x,
                    ),
                  )
                }
              />
            </Field>
            <button
              type="button"
              className="icon-button"
              aria-label={`Remove widget ${i + 1}`}
              onClick={() =>
                set(
                  "children",
                  children.filter((_, j) => j !== i),
                )
              }
            >
              <Trash2 size={17} />
            </button>
          </li>
        ))}
      </ul>
      {children.length < 8 && (
        <div className="dg-actions">
          <select
            aria-label="Widget to add to the group"
            value={adding}
            onChange={(e) => setAdding(e.target.value)}
          >
            <option value="">Choose a widget…</option>
            {options.map((s) => (
              <option key={s.type} value={s.type}>
                {s.name}
              </option>
            ))}
          </select>
          <button
            type="button"
            disabled={!adding}
            onClick={() => {
              const s = options.find((x) => x.type === adding)!;
              set("children", [
                ...children,
                {
                  id: newID(
                    adding,
                    children.map((x) => x.id),
                  ),
                  type: adding,
                  title: s.name,
                },
              ]);
              setAdding("");
            }}
          >
            Add to Group
          </button>
        </div>
      )}
      <HelpTip as="small" doc="dashboard">
        Each widget in a group keeps its default settings.
      </HelpTip>
    </div>
  );
}

// SiteField chooses a site of Web Analytics.
function SiteField({
  value,
  onChange,
}: {
  value: string;
  onChange: (id: string) => void;
}) {
  const sites = useList<SiteList>("/web-analytics/sites");
  return (
    <Field
      label="Site"
      hint={sites.error ? "The sites could not be loaded." : undefined}
    >
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Choose a site</option>
        {sites.data?.sites.map((s) => (
          <option key={s.id} value={s.id}>
            {s.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

// ProjectField chooses an application of Errors, or all of them.
function ProjectField({
  value,
  onChange,
}: {
  value: string;
  onChange: (id: string) => void;
}) {
  const projects = useList<ProjectList>("/errors/projects");
  return (
    <Field
      label="Application"
      hint={
        projects.error ? "The applications could not be loaded." : undefined
      }
    >
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Every application</option>
        {projects.data?.projects.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

// form draws a widget type's own settings.
function form(
  type: string,
  c: Config,
  set: (k: string, v: unknown) => void,
  catalog: Catalog,
): ReactNode {
  switch (type) {
    case "estate-summary":
      return (
        <Choices
          label="Cells"
          value={strings(c.cells)}
          onChange={(v) => set("cells", v)}
          options={[
            ["environments", "Environments"],
            ["servers", "Servers"],
            ["alerts", "Open alerts"],
            ["updates", "Image updates"],
            ["attention", "Needs attention"],
            ["executions", "Executions (administrators)"],
            ["schedules", "Schedules (administrators)"],
            ["certificates", "Certificates (administrators)"],
            ["backups", "Backups (administrators)"],
          ]}
        />
      );
    case "attention":
      return (
        <>
          <NumberField
            label="Rows"
            value={c.limit}
            min={1}
            max={50}
            onChange={(v) => set("limit", v)}
          />
          <Field label="Show">
            <select
              value={String(c.level ?? "warning")}
              onChange={(e) => set("level", e.target.value)}
            >
              <option value="warning">Warnings and critical items</option>
              <option value="critical">Critical items only</option>
            </select>
          </Field>
        </>
      );
    case "ai-usage":
    case "costs":
    case "work":
    case "incidents":
    case "flow-runs":
    case "schedules":
    case "backups":
    case "estate-health":
      return (
        <>
          <NumberField
            label={
              type === "ai-usage"
                ? "Models"
                : type === "costs"
                  ? "Servers"
                  : "Rows"
            }
            value={c.limit}
            min={1}
            max={
              type === "ai-usage" || type === "costs"
                ? 10
                : type === "estate-health"
                  ? 100
                  : 50
            }
            onChange={(v) => set("limit", v)}
          />
          {type === "schedules" && (
            <NumberField
              label="Hours ahead"
              value={c.hours}
              min={1}
              max={168}
              onChange={(v) => set("hours", v)}
            />
          )}
          {type === "incidents" && (
            <Check
              label="Who is on call"
              value={c.onCall}
              fallback={true}
              onChange={(v) => set("onCall", v)}
            />
          )}
          {type === "flow-runs" && (
            <Check
              label="Only failed runs"
              value={c.failed}
              fallback={false}
              onChange={(v) => set("failed", v)}
            />
          )}
          {(type === "backups" || type === "estate-health") && (
            <Check
              label="Only those with a problem"
              value={c.problems}
              fallback={false}
              onChange={(v) => set("problems", v)}
            />
          )}
        </>
      );
    case "delivery":
      return (
        <NumberField
          label="Days"
          value={c.days}
          min={1}
          max={365}
          onChange={(v) => set("days", v)}
        />
      );
    case "errors":
      return (
        <>
          <ProjectField
            value={String(c.project ?? "")}
            onChange={(v) => set("project", v)}
          />
          <Field label="Order">
            <select
              value={String(c.sort ?? "last")}
              onChange={(e) => set("sort", e.target.value)}
            >
              <option value="last">Last seen</option>
              <option value="first">Newest</option>
              <option value="events">Most events</option>
            </select>
          </Field>
          <NumberField
            label="Rows"
            value={c.limit}
            min={1}
            max={50}
            onChange={(v) => set("limit", v)}
          />
        </>
      );
    case "webanalytics":
      return (
        <>
          <SiteField
            value={String(c.site ?? "")}
            onChange={(v) => set("site", v)}
          />
          <NumberField
            label="Days"
            value={c.days}
            min={1}
            max={365}
            onChange={(v) => set("days", v)}
          />
        </>
      );
    case "recent":
    case "approvals":
      return (
        <>
          <NumberField
            label="Rows"
            value={c.limit}
            min={1}
            max={type === "recent" ? 20 : 50}
            onChange={(v) => set("limit", v)}
          />
          {type === "approvals" && (
            <Check
              label="Only those I may answer"
              value={c.mine}
              fallback={false}
              onChange={(v) => set("mine", v)}
            />
          )}
        </>
      );
    case "servers":
      return (
        <>
          <Field label="Tags" hint="Comma-separated; empty shows every Server">
            <input
              value={strings(c.tags).join(", ")}
              onChange={(e) =>
                set(
                  "tags",
                  e.target.value
                    .split(",")
                    .map((t) => t.trim())
                    .filter(Boolean),
                )
              }
            />
          </Field>
          <Check
            label="Only Servers with a problem"
            value={c.problems}
            fallback={false}
            onChange={(v) => set("problems", v)}
          />
          <NumberField
            label="Rows"
            value={c.limit}
            min={1}
            max={200}
            onChange={(v) => set("limit", v)}
          />
        </>
      );
    case "alerts":
      return (
        <>
          <Choices
            label="Levels"
            value={strings(c.levels)}
            onChange={(v) => set("levels", v)}
            options={[
              ["critical", "Critical"],
              ["warning", "Warning"],
              ["info", "Information"],
            ]}
          />
          <NumberField
            label="Rows"
            value={c.limit}
            min={1}
            max={200}
            onChange={(v) => set("limit", v)}
          />
        </>
      );
    case "monitors":
      return (
        <>
          <Choices
            label="States"
            value={strings(c.states)}
            onChange={(v) => set("states", v)}
            options={[
              ["down", "Down"],
              ["pending", "Pending"],
              ["up", "Up"],
              ["maintenance", "Maintenance"],
              ["paused", "Paused"],
              ["unknown", "Unknown"],
            ]}
          />
          <NumberField
            label="Rows"
            value={c.limit}
            min={1}
            max={200}
            onChange={(v) => set("limit", v)}
          />
          <Check
            label="Show recent checks"
            value={c.beats}
            fallback={true}
            onChange={(v) => set("beats", v)}
          />
        </>
      );
    case "slos":
      return (
        <>
          <Choices
            label="States"
            value={strings(c.states)}
            onChange={(v) => set("states", v)}
            options={[
              ["exhausted", "Exhausted"],
              ["low", "Running Low"],
              ["healthy", "Healthy"],
              ["unknown", "Unknown"],
            ]}
          />
          <NumberField
            label="Rows"
            value={c.limit}
            min={1}
            max={100}
            onChange={(v) => set("limit", v)}
          />
        </>
      );
    case "readiness":
      return (
        <>
          <Field label="Tier">
            <select
              value={typeof c.tier === "string" ? c.tier : ""}
              onChange={(e) => set("tier", e.target.value)}
            >
              <option value="">All Tiers</option>
              {["1", "2", "3", "4"].map((t) => (
                <option key={t} value={t}>
                  Tier {t}
                </option>
              ))}
              <option value="0">No Tier</option>
            </select>
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={c.below === true}
              onChange={(e) => set("below", e.target.checked)}
            />
            Below a rule only
          </label>
          <NumberField
            label="Rows"
            value={c.limit}
            min={1}
            max={100}
            onChange={(v) => set("limit", v)}
          />
        </>
      );
    case "clock":
      return (
        <>
          <Field
            label="Other time zones"
            hint="Comma-separated, such as Europe/Berlin, America/New_York (up to 6)"
            keepHint
          >
            <input
              value={strings(c.zones).join(", ")}
              onChange={(e) =>
                set(
                  "zones",
                  e.target.value
                    .split(",")
                    .map((t) => t.trim())
                    .filter(Boolean),
                )
              }
            />
          </Field>
          <Field label="Clock">
            <select
              value={c.hour12 === true ? "12" : c.hour12 === false ? "24" : ""}
              onChange={(e) =>
                set(
                  "hour12",
                  e.target.value === "" ? undefined : e.target.value === "12",
                )
              }
            >
              <option value="">As my browser shows times</option>
              <option value="24">24-hour</option>
              <option value="12">12-hour</option>
            </select>
          </Field>
          <Check
            label="Show seconds"
            value={c.seconds}
            fallback={false}
            onChange={(v) => set("seconds", v)}
          />
          <Check
            label="Show the date"
            value={c.date}
            fallback={true}
            onChange={(v) => set("date", v)}
          />
        </>
      );
    case "markdown":
    case "notes":
      return (
        <Field
          helpDoc="dashboard"
          label="Text"
          hint="Markdown: # headings, **bold**, *italic*, - lists, [links](https://…) and `code`"
        >
          <textarea
            rows={10}
            maxLength={20000}
            value={String(c.text ?? "")}
            onChange={(e) => set("text", e.target.value)}
          />
        </Field>
      );
    case "bookmarks":
      return <BookmarksForm c={c} set={set} />;
    case "heading":
      return (
        <>
          <Field label="Heading">
            <input
              maxLength={120}
              value={String(c.text ?? "")}
              onChange={(e) => set("text", e.target.value)}
            />
          </Field>
          <Field label="Note">
            <input
              maxLength={240}
              value={String(c.note ?? "")}
              onChange={(e) => set("note", e.target.value)}
            />
          </Field>
          <Field label="Size">
            <select
              value={String(c.level ?? 2)}
              onChange={(e) => set("level", Number(e.target.value))}
            >
              <option value="2">Section</option>
              <option value="3">Subsection</option>
            </select>
          </Field>
        </>
      );
    case "group":
      return <GroupForm c={c} set={set} catalog={catalog} />;
    default:
      return null;
  }
}

// WidgetSettings edits one widget's title and settings.
export default function WidgetSettings({
  widget,
  catalog,
  onClose,
  onSave,
}: {
  widget: Widget;
  catalog: Catalog;
  onClose: () => void;
  onSave: (w: Widget) => void;
}) {
  const [title, setTitle] = useState(widget.title ?? ""),
    [config, setConfig] = useState<Config>(widget.config ?? {});
  const spec = catalog.widgets.find((s) => s.type === widget.type);
  const set = (k: string, v: unknown) =>
    setConfig((c) => {
      const next = { ...c, [k]: v };
      if (v === undefined || (Array.isArray(v) && v.length === 0))
        delete next[k];
      return next;
    });
  return (
    <Modal
      title={`${spec?.name ?? widget.type} Settings`}
      onClose={onClose}
      wide
    >
      <form
        className="dg-settings"
        onSubmit={(e) => {
          e.preventDefault();
          onSave({ ...widget, title: title.trim() || undefined, config });
        }}
      >
        <Field
          helpDoc="dashboard"
          label="Title"
          hint="Empty uses the widget's name; screen readers always get a title"
        >
          <input
            value={title}
            maxLength={80}
            placeholder={spec?.name}
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        {form(widget.type, config, set, catalog)}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Apply
          </button>
        </div>
      </form>
    </Modal>
  );
}
