import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
// Dashboard settings (design §10.3): General, Variables, Annotations,
// Links, Versions, Permissions and the JSON model. Changes are made to a
// copy and saved together; versions restore and folder permissions save
// on their own.
import { useEffect, useMemo, useState } from "react";
import { ArrowDown, ArrowUp, Eye, Plus, RotateCcw, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { currentEdition } from "../../lib/edition";
import { Field, Modal } from "../../components/ui";
import { Ago, Tabs } from "../../components/workspace";
import type { Layouts } from "../../components/grid/layout";
import {
  loadFolderPermissions,
  loadFolders,
  loadVersion,
  loadVersions,
  restoreVersion,
  saveFolderPermissions,
  type AnnotationQuery,
  type Dashboard,
  type DashboardLink,
  type DashboardVersion,
  type Folder,
  type FolderPermission,
  type Variable,
} from "./model";
import { loadDatasources, type Datasource } from "./obsapi";
import {
  dependencies,
  loadOptions,
  newVariable,
  order,
  queryText,
  variableTypes,
} from "./variables";
import { lineDiff, hunks } from "./diff";
import { refreshChoices, timeZones } from "./time";
import { HelpTip } from "../../components/HelpTip";
import { Look } from "./DashboardLook";

const paletteNames = [
  "blue",
  "green",
  "yellow",
  "orange",
  "red",
  "purple",
  "teal",
  "gray",
];

// convertColumns scales the wide layouts between 12 and 24 columns.
export function convertColumns(
  layouts: Layouts,
  from: number,
  to: number,
): Layouts {
  if (from === to) return layouts;
  const f = to / from;
  const out: Layouts = { ...layouts };
  for (const bp of ["lg", "xl"] as const) {
    const l = layouts[bp];
    if (!l) continue;
    out[bp] = l.map((it) => ({
      ...it,
      x: Math.round(it.x * f),
      w: Math.max(1, Math.round(it.w * f)),
    }));
  }
  return out;
}

function move<T>(list: T[], i: number, by: number): T[] {
  const j = i + by;
  if (j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

type Props = {
  board: Dashboard;
  range: { from: number; to: number };
  onClose: () => void;
  // onSave saves the changed dashboard; it answers an error to show.
  onSave: (d: Dashboard) => Promise<string | void>;
  onRestored: (d: Dashboard) => void;
};

export default function DashboardSettings({
  board,
  range,
  onClose,
  onSave,
  onRestored,
}: Props) {
  const [tab, setTab] = useState("general");
  const [draft, setDraft] = useState<Dashboard>(board);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [note, setNote] = useState("");
  const [folders, setFolders] = useState<Folder[]>([]);
  const [sources, setSources] = useState<Datasource[]>([]);
  useEffect(() => {
    loadFolders()
      .then(setFolders)
      .catch(() => setFolders([]));
    loadDatasources()
      .then(setSources)
      .catch(() => setSources([]));
  }, []);
  useEffect(() => setDraft(board), [board]);
  const changed = JSON.stringify(draft) !== JSON.stringify(board);
  const set = <K extends keyof Dashboard>(k: K, v: Dashboard[K]) =>
    setDraft((d) => ({ ...d, [k]: v }));
  const save = async (d = draft) => {
    setSaving(true);
    setError("");
    const problem = await onSave(d);
    setSaving(false);
    if (problem) setError(problem);
    else setNote("Dashboard saved.");
  };
  return (
    <div
      className="dg-settings-page"
      role="region"
      aria-label={`Settings for ${board.name}`}
    >
      <header className="dg-settings-head">
        <h2>Dashboard Settings</h2>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            {changed ? "Close Without Saving" : "Close"}
          </button>
          <button
            type="button"
            className="primary"
            disabled={!changed || saving || !board.canEdit}
            onClick={() => void save()}
          >
            {saving ? "Saving…" : "Save Dashboard"}
          </button>
        </div>
      </header>
      {!board.canEdit && (
        <p className="dg-note">
          You may view this dashboard but not change it.
        </p>
      )}
      {board.provisionedFrom && (
        <p className="dg-note">
          This dashboard is provisioned from {board.provisionedFrom}; copy it to
          make changes.
        </p>
      )}
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <p className="sr-only" aria-live="polite">
        {note}
      </p>
      <Tabs
        label="Settings"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "general", label: "General" },
          { id: "look", label: "Look" },
          {
            id: "variables",
            label: `Variables ${draft.variables?.length ?? 0}`,
          },
          {
            id: "annotations",
            label: `Annotations ${draft.annotations?.length ?? 0}`,
          },
          { id: "links", label: `Links ${draft.links?.length ?? 0}` },
          { id: "versions", label: "Versions" },
          { id: "permissions", label: "Permissions" },
          { id: "json", label: "JSON Model" },
        ]}
      >
        {tab === "general" && (
          <General draft={draft} set={set} folders={folders} />
        )}
        {tab === "look" && <Look draft={draft} set={set} />}
        {tab === "variables" && (
          <Variables
            value={draft.variables ?? []}
            onChange={(v) => set("variables", v)}
            sources={sources}
            range={range}
            dashboard={draft.name}
          />
        )}
        {tab === "annotations" && (
          <Annotations
            value={draft.annotations ?? []}
            onChange={(v) => set("annotations", v)}
            sources={sources}
          />
        )}
        {tab === "links" && (
          <Links value={draft.links ?? []} onChange={(v) => set("links", v)} />
        )}
        {tab === "versions" && (
          <Versions board={board} onRestored={onRestored} />
        )}
        {tab === "permissions" && (
          <Permissions board={board} folders={folders} />
        )}
        {tab === "json" && (
          <JsonModel
            board={draft}
            onSave={(d) => save(d)}
            canEdit={board.canEdit}
          />
        )}
      </Tabs>
    </div>
  );
}

function General({
  draft,
  set,
  folders,
}: {
  draft: Dashboard;
  set: <K extends keyof Dashboard>(k: K, v: Dashboard[K]) => void;
  folders: Folder[];
}) {
  const t = draft.time ?? {};
  const setTime = (k: string, v: unknown) => {
    const next = { ...t, [k]: v } as Record<string, unknown>;
    if (v === undefined || v === "") delete next[k];
    set("time", next);
  };
  const zones = useMemo(() => timeZones(), []);
  const [tags, setTags] = useState((draft.tags ?? []).join(", "));
  const columns = draft.columns ?? 12;
  return (
    <div className="dg-form-grid">
      <Field label="Name">
        <input
          value={draft.name}
          maxLength={60}
          required
          onChange={(e) => set("name", e.target.value)}
        />
      </Field>
      <Field label="Description">
        <input
          value={draft.description}
          maxLength={240}
          onChange={(e) => set("description", e.target.value)}
        />
      </Field>
      <Field label="Tags" hint="Comma separated">
        <input
          value={tags}
          onChange={(e) => {
            setTags(e.target.value);
            set(
              "tags",
              e.target.value
                .split(",")
                .map((s) => s.trim())
                .filter(Boolean),
            );
          }}
        />
      </Field>
      <Field
        helpDoc="dashboard"
        label="Folder"
        hint="Folder permissions decide who else may see or edit it"
      >
        <select
          value={draft.folderId ?? ""}
          onChange={(e) => set("folderId", e.target.value)}
        >
          <option value="">No folder (only you and admins)</option>
          {folders
            .filter(
              (f) =>
                f.access === "edit" ||
                f.access === "admin" ||
                f.id === draft.folderId,
            )
            .map((f) => (
              <option key={f.id} value={f.id}>
                {folderPath(folders, f.id)}
              </option>
            ))}
        </select>
      </Field>
      <fieldset className="dg-choices">
        <legend>Grid width on wide screens</legend>
        {[12, 24].map((n) => (
          <label key={n}>
            <input
              type="radio"
              name="dg-columns"
              checked={columns === n}
              onChange={() => {
                set("layouts", convertColumns(draft.layouts, columns, n));
                set("columns", n as 12 | 24);
              }}
            />
            {n} columns
            {n === 24 ? " (Grafana's grid; imported dashboards use it)" : ""}
          </label>
        ))}
      </fieldset>
      <label className="check">
        <input
          type="checkbox"
          checked={!!draft.keepColours}
          onChange={(e) => set("keepColours", e.target.checked)}
        />
        Keep original colours
        <HelpTip as="small" doc="dashboard" className="row-detail">
          For wall screens: imported colours are not mapped to the
          contrast-checked palette.
        </HelpTip>
        <small className="row-detail">Some may be hard to read.</small>
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={draft.compact}
          onChange={(e) => set("compact", e.target.checked)}
        />{" "}
        Pull widgets up to fill gaps
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={draft.locked}
          onChange={(e) => set("locked", e.target.checked)}
        />{" "}
        Lock the layout
      </label>
      <h3>Time Options</h3>
      <Field label="Default time range from" hint="now-6h, now-1d/d, or a date">
        <input
          value={t.from ?? ""}
          placeholder="now-6h"
          onChange={(e) => setTime("from", e.target.value)}
        />
      </Field>
      <Field label="Default time range to">
        <input
          value={t.to ?? ""}
          placeholder="now"
          onChange={(e) => setTime("to", e.target.value)}
        />
      </Field>
      <Field label="Time zone">
        <select
          value={t.timezone ?? "browser"}
          onChange={(e) =>
            setTime(
              "timezone",
              e.target.value === "browser" ? undefined : e.target.value,
            )
          }
        >
          <option value="browser">Each viewer's zone</option>
          <option value="utc">UTC</option>
          {zones.map((z) => (
            <option key={z}>{z}</option>
          ))}
        </select>
      </Field>
      <Field label="Week starts on">
        <select
          value={t.weekStart ?? ""}
          onChange={(e) => setTime("weekStart", e.target.value)}
        >
          <option value="">Each viewer's setting</option>
          {["sunday", "monday", "saturday"].map((d) => (
            <option key={d} value={d}>
              {d[0].toUpperCase() + d.slice(1)}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Fiscal year starts in">
        <select
          value={t.fiscalYearStartMonth ?? 0}
          onChange={(e) =>
            setTime("fiscalYearStartMonth", Number(e.target.value) || undefined)
          }
        >
          {[
            "January",
            "February",
            "March",
            "April",
            "May",
            "June",
            "July",
            "August",
            "September",
            "October",
            "November",
            "December",
          ].map((m, i) => (
            <option key={m} value={i}>
              {m}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Auto refresh">
        <select
          value={t.refresh ?? ""}
          onChange={(e) => setTime("refresh", e.target.value)}
        >
          {refreshChoices.map((c) => (
            <option key={c} value={c}>
              {c ? `Every ${c}` : "Off"}
            </option>
          ))}
        </select>
      </Field>
      <Field
        label="Refresh choices"
        hint="Comma separated, for example 10s, 1m, 5m; at least 5s"
        keepHint
      >
        <input
          value={(t.refreshIntervals ?? []).join(", ")}
          onChange={(e) =>
            setTime(
              "refreshIntervals",
              e.target.value
                .split(",")
                .map((s) => s.trim())
                .filter(Boolean),
            )
          }
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={!!t.hidePicker}
          onChange={(e) => setTime("hidePicker", e.target.checked || undefined)}
        />{" "}
        Hide the time picker
      </label>
      {draft.provenance && (
        <p className="dg-note">
          Imported from{" "}
          {String(
            (draft.provenance as { source?: string }).source ?? "Grafana",
          )}
          {(draft.provenance as { importedAt?: string }).importedAt ? (
            <>
              {" "}
              ·{" "}
              <Ago
                at={String(
                  (draft.provenance as { importedAt?: string }).importedAt,
                )}
              />
            </>
          ) : null}
        </p>
      )}
    </div>
  );
}

export function folderPath(folders: Folder[], id: string): string {
  const out: string[] = [];
  let cur = folders.find((f) => f.id === id);
  for (let i = 0; cur && i < 10; i++) {
    out.unshift(cur.title);
    cur = folders.find((f) => f.id === cur!.parentId);
  }
  return out.join(" / ");
}

// ---- Variables ----

const sorts: [number, string][] = [
  [0, "Disabled"],
  [1, "Alphabetical (A to Z)"],
  [2, "Alphabetical (Z to A)"],
  [3, "Numerical (ascending)"],
  [4, "Numerical (descending)"],
  [5, "Alphabetical, ignoring case (A to Z)"],
  [6, "Alphabetical, ignoring case (Z to A)"],
];

function Variables({
  value,
  onChange,
  sources,
  range,
  dashboard,
}: {
  value: Variable[];
  onChange: (v: Variable[]) => void;
  sources: Datasource[];
  range: { from: number; to: number };
  dashboard: string;
}) {
  const [editing, setEditing] = useState<number | null>(null);
  const [adding, setAdding] = useState(false);
  const { cycles } = order(value);
  if (editing !== null && value[editing])
    return (
      <VariableForm
        v={value[editing]}
        all={value}
        sources={sources}
        range={range}
        dashboard={dashboard}
        onDone={() => setEditing(null)}
        onChange={(v) => onChange(value.map((x, i) => (i === editing ? v : x)))}
      />
    );
  return (
    <div className="dg-settings-list">
      {cycles.length > 0 && (
        <p className="inline-error" role="alert">
          These variables use each other in a loop, so they cannot be worked
          out: {cycles.join("; ")}
        </p>
      )}
      {value.length === 0 ? (
        <p className="dg-note">
          No variables.{" "}
          <HelpTip as="span" doc="dashboard">
            Pick a server, a service or an interval at the top and every panel
            follows.
          </HelpTip>
        </p>
      ) : (
        <table>
          <caption className="sr-only">Variables, in order</caption>
          <thead>
            <tr>
              <th scope="col">Variable</th>
              <th scope="col">Type</th>
              <th scope="col">Uses</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {value.map((v, i) => (
              <tr key={v.name + i}>
                <th scope="row">
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setEditing(i)}
                  >
                    ${v.name}
                  </button>
                  {v.label && <small className="row-detail">{v.label}</small>}
                </th>
                <td>
                  {variableTypes.find((t) => t.id === v.type)?.name ?? v.type}
                </td>
                <td>
                  {dependencies(v)
                    .filter((d) => value.some((x) => x.name === d))
                    .map((d) => "$" + d)
                    .join(", ") || "None"}
                </td>
                <td className="dg-row-actions">
                  <button
                    type="button"
                    aria-label={`Move ${v.name} up`}
                    disabled={i === 0}
                    onClick={() => onChange(move(value, i, -1))}
                  >
                    <ArrowUp size={15} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    aria-label={`Move ${v.name} down`}
                    disabled={i === value.length - 1}
                    onClick={() => onChange(move(value, i, 1))}
                  >
                    <ArrowDown size={15} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    onClick={() =>
                      onChange([
                        ...value.slice(0, i + 1),
                        { ...v, name: v.name + "_copy" },
                        ...value.slice(i + 1),
                      ])
                    }
                  >
                    Duplicate
                  </button>
                  <button
                    type="button"
                    className="danger"
                    onClick={() => onChange(value.filter((_, j) => j !== i))}
                  >
                    <Trash2 size={15} aria-hidden="true" /> Remove
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {adding ? (
        <ul className="dg-type-list">
          {variableTypes.map((t) => (
            <li key={t.id}>
              <button
                type="button"
                onClick={() => {
                  onChange([
                    ...value,
                    newVariable(
                      t.id,
                      value.map((x) => x.name),
                    ),
                  ]);
                  setAdding(false);
                  setEditing(value.length);
                }}
              >
                <strong>{t.name}</strong>
                <span>{t.description}</span>
              </button>
            </li>
          ))}
          <li>
            <button type="button" onClick={() => setAdding(false)}>
              Cancel
            </button>
          </li>
        </ul>
      ) : (
        <button type="button" onClick={() => setAdding(true)}>
          <Plus size={15} aria-hidden="true" /> Add Variable
        </button>
      )}
    </div>
  );
}

function VariableForm({
  v,
  all,
  sources,
  range,
  dashboard,
  onChange,
  onDone,
}: {
  v: Variable;
  all: Variable[];
  sources: Datasource[];
  range: { from: number; to: number };
  dashboard: string;
  onChange: (v: Variable) => void;
  onDone: () => void;
}) {
  const [preview, setPreview] = useState<{
    values?: string[];
    error?: string;
  } | null>(null);
  const set = <K extends keyof Variable>(k: K, val: Variable[K]) =>
    onChange({ ...v, [k]: val });
  const nameOK =
    /^[A-Za-z0-9_]{1,64}$/.test(v.name) &&
    !all.some((x) => x !== v && x.name === v.name);
  const ds =
    typeof v.datasource === "string" ? v.datasource : (v.datasource?.uid ?? "");
  const run = () =>
    loadOptions(v, { range, vars: all, dashboard })
      .then((o) =>
        setPreview({
          values: o.map((x) =>
            x.text === x.value ? x.text : `${x.text} (${x.value})`,
          ),
        }),
      )
      .catch((e) => setPreview({ error: message(e) }));
  const usesSource = v.type === "query" || v.type === "adhoc";
  const listy =
    v.type === "query" || v.type === "custom" || v.type === "datasource";
  return (
    <div className="dg-var-form">
      <button type="button" onClick={onDone}>
        ← All Variables
      </button>
      <h3>
        {variableTypes.find((t) => t.id === v.type)?.name} Variable ${v.name}
      </h3>
      <div className="dg-form-grid">
        <Field
          label="Name"
          hint="Letters, digits and underscores; queries use it as $name"
          keepHint
        >
          <input
            value={v.name}
            aria-invalid={!nameOK || undefined}
            onChange={(e) => set("name", e.target.value)}
          />
        </Field>
        {!nameOK && (
          <p className="inline-error">
            The name must be up to 64 letters, digits and underscores, and not
            used by another variable.
          </p>
        )}
        <Field
          helpDoc="dashboard"
          label="Label"
          hint="Shown beside the picker; empty uses the name"
        >
          <input
            value={v.label ?? ""}
            onChange={(e) => set("label", e.target.value || undefined)}
          />
        </Field>
        <Field label="Description">
          <input
            value={v.description ?? ""}
            onChange={(e) => set("description", e.target.value || undefined)}
          />
        </Field>
        <Field label="Show">
          <select
            value={v.hide ?? 0}
            onChange={(e) => set("hide", Number(e.target.value))}
          >
            <option value={0}>Label and value</option>
            <option value={1}>Value only</option>
            <option value={2}>Nothing (hidden)</option>
          </select>
        </Field>
        {usesSource && (
          <Field label="Data source">
            <select
              value={ds}
              onChange={(e) =>
                set(
                  "datasource",
                  e.target.value
                    ? {
                        uid: e.target.value,
                        type: sources.find((s) => s.uid === e.target.value)
                          ?.kind,
                      }
                    : null,
                )
              }
            >
              <option value="">Default data source</option>
              {sources.map((s) => (
                <option key={s.uid} value={s.uid}>
                  {s.name}
                </option>
              ))}
              {ds && !sources.some((s) => s.uid === ds) && (
                <option value={ds}>{ds}</option>
              )}
            </select>
          </Field>
        )}
        {v.type === "query" && (
          <>
            <Field
              helpDoc="dashboard"
              label="Query"
              hint="label_values(metric, label), label_values(label), label_names(), metrics(regex), query_result(expr), or the source's own query"
            >
              <textarea
                rows={3}
                value={queryText(v)}
                onChange={(e) => set("query", e.target.value)}
              />
            </Field>
            <Field
              helpDoc="dashboard"
              label="Regex"
              hint="Filters values; a capture group (or named groups text and value) picks part of each"
            >
              <input
                value={v.regex ?? ""}
                placeholder="/.*-(?<value>.*)/"
                onChange={(e) => set("regex", e.target.value || undefined)}
              />
            </Field>
            <Field label="Sort">
              <select
                value={v.sort ?? 0}
                onChange={(e) => set("sort", Number(e.target.value))}
              >
                {sorts.map(([n, w]) => (
                  <option key={n} value={n}>
                    {w}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Refresh">
              <select
                value={v.refresh ?? 1}
                onChange={(e) => set("refresh", Number(e.target.value))}
              >
                <option value={1}>When the dashboard loads</option>
                <option value={2}>When the time range changes</option>
              </select>
            </Field>
          </>
        )}
        {v.type === "custom" && (
          <Field
            label="Values"
            hint="Comma separated; write text : value to show other words"
            keepHint
          >
            <textarea
              rows={3}
              value={queryText(v)}
              onChange={(e) => set("query", e.target.value)}
            />
          </Field>
        )}
        {v.type === "textbox" && (
          <Field label="Default value">
            <input
              value={queryText(v)}
              onChange={(e) => set("query", e.target.value)}
            />
          </Field>
        )}
        {v.type === "constant" && (
          <Field label="Value" hint="Hidden from viewers; queries use it">
            <input
              value={queryText(v)}
              onChange={(e) => set("query", e.target.value)}
            />
          </Field>
        )}
        {v.type === "datasource" && (
          <>
            <Field
              helpDoc="dashboard"
              label="Kind of data source"
              hint="prometheus, loki, postgres…; empty offers every data source"
            >
              <input
                value={queryText(v)}
                list="dg-ds-kinds"
                onChange={(e) => set("query", e.target.value)}
              />
            </Field>
            <datalist id="dg-ds-kinds">
              {[...new Set(sources.map((s) => s.kind))].map((k) => (
                <option key={k} value={k} />
              ))}
            </datalist>
            <Field label="Name filter (regex)">
              <input
                value={v.regex ?? ""}
                onChange={(e) => set("regex", e.target.value || undefined)}
              />
            </Field>
          </>
        )}
        {v.type === "interval" && (
          <>
            <Field
              label="Intervals"
              hint="Comma separated, for example 1m, 10m, 1h"
            >
              <input
                value={queryText(v)}
                onChange={(e) => set("query", e.target.value)}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={!!v.auto}
                onChange={(e) => set("auto", e.target.checked)}
              />{" "}
              Offer “auto”, worked out from the time range
            </label>
            {v.auto && (
              <>
                <Field
                  helpDoc="dashboard"
                  label="Steps for auto"
                  hint="How many intervals fit in the time range"
                >
                  <input
                    type="number"
                    min={1}
                    max={1000}
                    value={v.auto_count ?? 30}
                    onChange={(e) => set("auto_count", Number(e.target.value))}
                  />
                </Field>
                <Field label="Smallest auto interval">
                  <input
                    value={v.auto_min ?? "10s"}
                    onChange={(e) => set("auto_min", e.target.value)}
                  />
                </Field>
              </>
            )}
          </>
        )}
        {listy && (
          <>
            <label className="check">
              <input
                type="checkbox"
                checked={!!v.multi}
                onChange={(e) => set("multi", e.target.checked)}
              />{" "}
              Allow several values
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={!!v.includeAll}
                onChange={(e) => set("includeAll", e.target.checked)}
              />{" "}
              Offer “All”
            </label>
            {v.includeAll && (
              <Field
                helpDoc="dashboard"
                label="Value for all"
                hint="Empty sends every value; .* is a common choice for regex matchers"
              >
                <input
                  value={v.allValue ?? ""}
                  onChange={(e) => set("allValue", e.target.value || null)}
                />
              </Field>
            )}
          </>
        )}
        {v.type === "adhoc" && (
          <HelpTip doc="dashboard" className="dg-note">
            Filters added in the variables bar are added to every query of this
            data source.
          </HelpTip>
        )}
      </div>
      {v.type !== "adhoc" && (
        <section className="dg-preview" aria-live="polite">
          <Button busyLabel="Previewing…" type="button" onClick={() => run()}>
            <Eye size={15} aria-hidden="true" /> Preview Values
          </Button>
          {preview?.error && (
            <p className="inline-error">Could not load: {preview.error}</p>
          )}
          {preview?.values && (
            <>
              <p className="dg-note">
                {preview.values.length}{" "}
                {preview.values.length === 1 ? "value" : "values"}
              </p>
              <ul className="dg-values">
                {preview.values.slice(0, 100).map((x) => (
                  <li key={x}>{x}</li>
                ))}
              </ul>
            </>
          )}
        </section>
      )}
      {dependencies(v).length > 0 && (
        <p className="dg-note">
          Uses{" "}
          {dependencies(v)
            .map((d) => "$" + d)
            .join(", ")}
          : it reloads when they change.
        </p>
      )}
    </div>
  );
}

// ---- Annotations ----

function Annotations({
  value,
  onChange,
  sources,
}: {
  value: AnnotationQuery[];
  onChange: (v: AnnotationQuery[]) => void;
  sources: Datasource[];
}) {
  const set = (i: number, a: Partial<AnnotationQuery>) =>
    onChange(value.map((x, j) => (j === i ? { ...x, ...a } : x)));
  return (
    <div className="dg-settings-list">
      <HelpTip doc="dashboard" className="dg-note">
        Annotations mark events on time series panels.
      </HelpTip>
      {value.map((a, i) => {
        const uid = a.datasource?.uid ?? "wmi-annotations";
        const builtin =
          !!a.builtIn ||
          uid === "wmi-annotations" ||
          uid === "-- Grafana --" ||
          uid === "grafana";
        return (
          <fieldset key={i} className="dg-group">
            <legend>{a.name || `Annotation ${i + 1}`}</legend>
            <div className="dg-form-grid">
              <Field label="Name">
                <input
                  value={a.name}
                  onChange={(e) => set(i, { name: e.target.value })}
                />
              </Field>
              <Field label="Data source">
                <select
                  value={uid}
                  onChange={(e) =>
                    set(i, {
                      datasource: { uid: e.target.value },
                      builtIn: undefined,
                    })
                  }
                >
                  <option value="wmi-annotations">
                    {currentEdition().product} annotations
                  </option>
                  {sources
                    .filter((s) => s.uid !== "wmi-annotations")
                    .map((s) => (
                      <option key={s.uid} value={s.uid}>
                        {s.name}
                      </option>
                    ))}
                </select>
              </Field>
              {builtin ? (
                <Field
                  label="Only with tags"
                  hint="Comma separated; empty shows this dashboard's annotations"
                >
                  <input
                    value={(a.tags ?? []).join(", ")}
                    onChange={(e) =>
                      set(i, {
                        tags: e.target.value
                          .split(",")
                          .map((s) => s.trim())
                          .filter(Boolean),
                      })
                    }
                  />
                </Field>
              ) : null}
              {builtin && (a.tags ?? []).length > 1 && (
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!a.matchAny}
                    onChange={(e) =>
                      set(i, { matchAny: e.target.checked || undefined })
                    }
                  />{" "}
                  Match any tag (otherwise all)
                </label>
              )}
              <Field
                label="Panels"
                hint="Panel IDs, comma separated; empty shows it on every panel"
              >
                <input
                  value={(a.filter?.ids ?? []).join(", ")}
                  onChange={(e) => {
                    const ids = e.target.value
                      .split(",")
                      .map((s) => s.trim())
                      .filter(Boolean);
                    set(i, {
                      filter: ids.length
                        ? { exclude: !!a.filter?.exclude, ids }
                        : undefined,
                    });
                  }}
                />
              </Field>
              {(a.filter?.ids ?? []).length > 0 && (
                <Field label="Those panels">
                  <select
                    value={a.filter?.exclude ? "exclude" : "include"}
                    onChange={(e) =>
                      set(i, {
                        filter: {
                          ids: a.filter?.ids ?? [],
                          exclude: e.target.value === "exclude",
                        },
                      })
                    }
                  >
                    <option value="include">Show it only on them</option>
                    <option value="exclude">
                      Show it on every other panel
                    </option>
                  </select>
                </Field>
              )}
              {builtin ? null : (
                <Field
                  helpDoc="dashboard"
                  label="Query"
                  hint="Points where the query has a value become annotations; a table with time and text works too"
                >
                  <textarea
                    rows={2}
                    value={String(
                      a.expr ??
                        a.query ??
                        (a.target as { expr?: string })?.expr ??
                        "",
                    )}
                    onChange={(e) => set(i, { expr: e.target.value })}
                  />
                </Field>
              )}
              <Field label="Colour">
                <select
                  value={a.iconColor ?? "blue"}
                  onChange={(e) => set(i, { iconColor: e.target.value })}
                >
                  {paletteNames.map((c) => (
                    <option key={c}>{c}</option>
                  ))}
                  {a.iconColor && !paletteNames.includes(a.iconColor) && (
                    <option value={a.iconColor}>
                      {a.iconColor} (imported)
                    </option>
                  )}
                </select>
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={a.enable !== false}
                  onChange={(e) => set(i, { enable: e.target.checked })}
                />{" "}
                On when the dashboard opens
              </label>
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!a.hide}
                  onChange={(e) =>
                    set(i, { hide: e.target.checked || undefined })
                  }
                />{" "}
                Hide the toggle
              </label>
            </div>
            <div className="dg-row-actions">
              <button
                type="button"
                aria-label={`Move ${a.name} up`}
                disabled={i === 0}
                onClick={() => onChange(move(value, i, -1))}
              >
                <ArrowUp size={15} aria-hidden="true" /> Up
              </button>
              <button
                type="button"
                aria-label={`Move ${a.name} down`}
                disabled={i === value.length - 1}
                onClick={() => onChange(move(value, i, 1))}
              >
                <ArrowDown size={15} aria-hidden="true" /> Down
              </button>
              <button
                type="button"
                className="danger"
                onClick={() => onChange(value.filter((_, j) => j !== i))}
              >
                <Trash2 size={15} aria-hidden="true" /> Remove {a.name}
              </button>
            </div>
          </fieldset>
        );
      })}
      <button
        type="button"
        onClick={() =>
          onChange([
            ...value,
            {
              name: `Annotations ${value.length + 1}`,
              enable: true,
              iconColor: "blue",
              datasource: { uid: "wmi-annotations" },
            },
          ])
        }
      >
        <Plus size={15} aria-hidden="true" /> Add Annotation Query
      </button>
    </div>
  );
}

// ---- Links ----

function Links({
  value,
  onChange,
}: {
  value: DashboardLink[];
  onChange: (v: DashboardLink[]) => void;
}) {
  const set = (i: number, l: Partial<DashboardLink>) =>
    onChange(value.map((x, j) => (j === i ? { ...x, ...l } : x)));
  return (
    <div className="dg-settings-list">
      <HelpTip doc="dashboard" className="dg-note">
        Links show above the panels: to an address, or to the dashboards with
        some tags.
      </HelpTip>
      {value.map((l, i) => (
        <fieldset key={i} className="dg-group">
          <legend>{l.title || `Link ${i + 1}`}</legend>
          <div className="dg-form-grid">
            <Field label="Title">
              <input
                value={l.title}
                onChange={(e) => set(i, { title: e.target.value })}
              />
            </Field>
            <Field label="Kind">
              <select
                value={l.type ?? "link"}
                onChange={(e) =>
                  set(i, { type: e.target.value as DashboardLink["type"] })
                }
              >
                <option value="link">An address</option>
                <option value="dashboards">Dashboards with tags</option>
              </select>
            </Field>
            {(l.type ?? "link") === "link" ? (
              <Field
                label="Address"
                hint="http, https or relative (#dashboard/…)"
              >
                <input
                  value={l.url ?? ""}
                  onChange={(e) => set(i, { url: e.target.value })}
                />
              </Field>
            ) : (
              <>
                <Field label="Tags" hint="Comma separated">
                  <input
                    value={(l.tags ?? []).join(", ")}
                    onChange={(e) =>
                      set(i, {
                        tags: e.target.value
                          .split(",")
                          .map((s) => s.trim())
                          .filter(Boolean),
                      })
                    }
                  />
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!l.asDropdown}
                    onChange={(e) => set(i, { asDropdown: e.target.checked })}
                  />{" "}
                  Show as a menu
                </label>
              </>
            )}
            <Field label="Tooltip">
              <input
                value={l.tooltip ?? ""}
                onChange={(e) =>
                  set(i, { tooltip: e.target.value || undefined })
                }
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={!!l.keepTime}
                onChange={(e) => set(i, { keepTime: e.target.checked })}
              />{" "}
              Keep the time range
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={!!l.includeVars}
                onChange={(e) => set(i, { includeVars: e.target.checked })}
              />{" "}
              Keep the variables' values
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={!!l.targetBlank}
                onChange={(e) => set(i, { targetBlank: e.target.checked })}
              />{" "}
              Open in a new tab
            </label>
          </div>
          <div className="dg-row-actions">
            <button
              type="button"
              disabled={i === 0}
              aria-label={`Move ${l.title} up`}
              onClick={() => onChange(move(value, i, -1))}
            >
              <ArrowUp size={15} aria-hidden="true" /> Up
            </button>
            <button
              type="button"
              disabled={i === value.length - 1}
              aria-label={`Move ${l.title} down`}
              onClick={() => onChange(move(value, i, 1))}
            >
              <ArrowDown size={15} aria-hidden="true" /> Down
            </button>
            <button
              type="button"
              className="danger"
              onClick={() => onChange(value.filter((_, j) => j !== i))}
            >
              <Trash2 size={15} aria-hidden="true" /> Remove Link
            </button>
          </div>
        </fieldset>
      ))}
      <button
        type="button"
        onClick={() =>
          onChange([...value, { title: "New link", type: "link", url: "" }])
        }
      >
        <Plus size={15} aria-hidden="true" /> Add Link
      </button>
    </div>
  );
}

// ---- Versions ----

function Versions({
  board,
  onRestored,
}: {
  board: Dashboard;
  onRestored: (d: Dashboard) => void;
}) {
  const [list, setList] = useState<DashboardVersion[] | null>(null);
  const [error, setError] = useState("");
  const [picked, setPicked] = useState<number[]>([]);
  const [diff, setDiff] = useState<{
    a: DashboardVersion;
    b: DashboardVersion;
  } | null>(null);
  const [restoring, setRestoring] = useState<DashboardVersion | null>(null);
  useEffect(() => {
    loadVersions(board.id)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [board.id, board.version]);
  const compare = async () => {
    const [x, y] = [...picked].sort((p, q) => p - q);
    try {
      const [a, b] = await Promise.all([
        loadVersion(board.id, x),
        loadVersion(board.id, y),
      ]);
      setDiff({ a, b });
    } catch (e) {
      setError(message(e));
    }
  };
  return (
    <div className="dg-settings-list">
      {error && <p className="inline-error">{error}</p>}
      <HelpTip doc="dashboard" className="dg-note">
        The last 50 saved versions are kept. Tick two to compare them.
      </HelpTip>
      {!list ? (
        <LoadingPlaceholder label="Loading versions…" inset />
      ) : (
        <table>
          <caption className="sr-only">Saved versions, newest first</caption>
          <thead>
            <tr>
              <th scope="col">Compare</th>
              <th scope="col">Version</th>
              <th scope="col">Saved</th>
              <th scope="col">By</th>
              <th scope="col">Note</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.map((v) => (
              <tr key={v.version}>
                <td>
                  <input
                    type="checkbox"
                    aria-label={`Compare version ${v.version}`}
                    checked={picked.includes(v.version)}
                    onChange={(e) =>
                      setPicked((p) =>
                        e.target.checked
                          ? [...p, v.version].slice(-2)
                          : p.filter((x) => x !== v.version),
                      )
                    }
                  />
                </td>
                <th scope="row">
                  {v.version}
                  {v.version === board.version && (
                    <small className="row-detail">Current</small>
                  )}
                </th>
                <td>
                  <Ago at={v.createdAt} />
                </td>
                <td>{v.createdByName || "Unknown"}</td>
                <td>{v.message || "—"}</td>
                <td>
                  {v.version !== board.version && board.canEdit && (
                    <button type="button" onClick={() => setRestoring(v)}>
                      <RotateCcw size={15} aria-hidden="true" /> Restore
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <button
        type="button"
        disabled={picked.length !== 2}
        onClick={() => void compare()}
      >
        Compare the Two Ticked Versions
      </button>
      {diff && <VersionDiff a={diff.a} b={diff.b} />}
      {restoring && (
        <Modal
          title={`Restore Version ${restoring.version}?`}
          onClose={() => setRestoring(null)}
        >
          <p>
            The dashboard is saved again as it was in version{" "}
            {restoring.version}. The current version stays in the history, so
            you can go back.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setRestoring(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              onClick={() => {
                const v = restoring;
                setRestoring(null);
                restoreVersion(board.id, v.version)
                  .then(onRestored)
                  .catch((e) => setError(message(e)));
              }}
            >
              Restore Version {restoring.version}
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function VersionDiff({ a, b }: { a: DashboardVersion; b: DashboardVersion }) {
  const lines = useMemo(
    () =>
      hunks(
        lineDiff(
          JSON.stringify(a.data ?? {}, null, 2),
          JSON.stringify(b.data ?? {}, null, 2),
        ),
      ),
    [a, b],
  );
  const added = lines.filter((l) => l.kind === "add").length,
    removed = lines.filter((l) => l.kind === "del").length;
  return (
    <section
      className="dg-diff"
      aria-label={`Changes from version ${a.version} to ${b.version}`}
    >
      <h3>
        Version {a.version} to {b.version}: {added} Lines Added, {removed}{" "}
        Removed
      </h3>
      {added + removed === 0 ? (
        <p className="dg-note">The two versions are the same.</p>
      ) : (
        <pre tabIndex={0}>
          {lines.map((l, i) =>
            l.kind === "gap" ? (
              <span key={i} className="gap">
                … {l.count} unchanged lines …{"\n"}
              </span>
            ) : (
              <span key={i} className={l.kind}>
                <span className="sign" aria-hidden="true">
                  {l.kind === "add" ? "+ " : l.kind === "del" ? "- " : "  "}
                </span>
                <span className="sr-only">
                  {l.kind === "add"
                    ? "Added: "
                    : l.kind === "del"
                      ? "Removed: "
                      : ""}
                </span>
                {l.text}
                {"\n"}
              </span>
            ),
          )}
        </pre>
      )}
    </section>
  );
}

// ---- Permissions ----

type Principal = { id: string; name: string };

function Permissions({
  board,
  folders,
}: {
  board: Dashboard;
  folders: Folder[];
}) {
  const folder = folders.find((f) => f.id === board.folderId);
  const chain: Folder[] = [];
  for (
    let cur = folder;
    cur && chain.length < 10;
    cur = folders.find((f) => f.id === cur!.parentId)
  )
    chain.unshift(cur);
  const [perms, setPerms] = useState<
    Record<string, FolderPermission[] | { error: string }>
  >({});
  const [users, setUsers] = useState<Principal[]>([]);
  const [groups, setGroups] = useState<Principal[]>([]);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  useEffect(() => {
    for (const f of chain)
      if (f.access === "admin")
        loadFolderPermissions(f.id)
          .then((p) => setPerms((x) => ({ ...x, [f.id]: p.permissions })))
          .catch((e) =>
            setPerms((x) => ({ ...x, [f.id]: { error: message(e) } })),
          );
    if (chain.some((f) => f.access === "admin")) {
      api<{ id: string; username: string; displayName?: string }[]>("/users")
        .then((u) =>
          setUsers(
            u.map((x) => ({ id: x.id, name: x.displayName || x.username })),
          ),
        )
        .catch(() => setUsers([]));
      api<{ id: string; name: string }[]>("/iam/groups")
        .then((g) => setGroups(g.map((x) => ({ id: x.id, name: x.name }))))
        .catch(() => setGroups([]));
    }
    // chain is derived from these.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [board.folderId, folders.length]);
  if (!board.folderId)
    return (
      <>
        <p className="dg-note">
          This dashboard is in no folder, so only its owner and admins may open
          it.
        </p>
        <HelpTip doc="dashboard" className="dg-note">
          Move it into a folder (General tab) to share it with the people and
          groups the folder names.
        </HelpTip>
      </>
    );
  if (!folder)
    return (
      <p className="dg-note">
        The folder could not be found, or you may not see it.
      </p>
    );
  return (
    <div className="dg-settings-list">
      <p className="dg-note">
        This dashboard is in {chain.map((f) => f.title).join(" / ")}. Your
        access: {board.access || (board.canEdit ? "edit" : "view")}.
      </p>
      <HelpTip doc="dashboard" className="dg-note">
        It follows the permissions of that folder and the folders above it.
      </HelpTip>
      {error && <p className="inline-error">{error}</p>}
      <p className="sr-only" aria-live="polite">
        {note}
      </p>
      {chain.map((f, depth) => {
        const p = perms[f.id];
        return (
          <section key={f.id} className="dg-group">
            <h3>
              {f.title}
              {depth < chain.length - 1 ? " (Inherited)" : ""}
            </h3>
            {f.access !== "admin" ? (
              <p className="dg-note">
                You need admin access to this folder to see or change who else
                may use it.
              </p>
            ) : !p ? (
              <LoadingPlaceholder label="Loading…" inset />
            ) : "error" in p ? (
              <p className="inline-error">{p.error}</p>
            ) : (
              <PermissionTable
                value={p}
                users={users}
                groups={groups}
                provisioned={!!f.provisionedFrom}
                onSave={(next) =>
                  saveFolderPermissions(f.id, next)
                    .then((r) => {
                      setPerms((x) => ({ ...x, [f.id]: r.permissions }));
                      setNote(`Permissions of ${f.title} saved.`);
                      setError("");
                    })
                    .catch((e) => setError(message(e)))
                }
              />
            )}
          </section>
        );
      })}
    </div>
  );
}

export function PermissionTable({
  value,
  users,
  groups,
  onSave,
  provisioned,
}: {
  value: FolderPermission[];
  users: Principal[];
  groups: Principal[];
  onSave: (p: FolderPermission[]) => void;
  provisioned?: boolean;
}) {
  const [rows, setRows] = useState(value);
  const [add, setAdd] = useState<FolderPermission>({
    principalKind: "user",
    principalId: "",
    level: "view",
  });
  useEffect(() => setRows(value), [value]);
  const changed = JSON.stringify(rows) !== JSON.stringify(value);
  const options = add.principalKind === "user" ? users : groups;
  return (
    <>
      <table>
        <caption className="sr-only">Who may use this folder</caption>
        <thead>
          <tr>
            <th scope="col">Who</th>
            <th scope="col">Kind</th>
            <th scope="col">Access</th>
            <th scope="col">
              <span className="sr-only">Remove</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 && (
            <tr>
              <td colSpan={4}>Nobody else: only the owner and admins.</td>
            </tr>
          )}
          {rows.map((p, i) => (
            <tr key={p.principalKind + p.principalId}>
              <th scope="row">{p.name || p.principalId}</th>
              <td>{p.principalKind === "user" ? "Person" : "Group"}</td>
              <td>
                <select
                  aria-label={`Access for ${p.name || p.principalId}`}
                  value={p.level}
                  onChange={(e) =>
                    setRows(
                      rows.map((x, j) =>
                        j === i
                          ? {
                              ...x,
                              level: e.target
                                .value as FolderPermission["level"],
                            }
                          : x,
                      ),
                    )
                  }
                >
                  <option value="view">View</option>
                  <option value="edit">Edit</option>
                  <option value="admin">Admin</option>
                </select>
              </td>
              <td>
                <button
                  type="button"
                  className="danger"
                  onClick={() => setRows(rows.filter((_, j) => j !== i))}
                >
                  Remove
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <form
        className="dg-add-perm"
        onSubmit={(e) => {
          e.preventDefault();
          if (!add.principalId) return;
          const name = options.find((o) => o.id === add.principalId)?.name;
          setRows([
            ...rows.filter(
              (r) =>
                !(
                  r.principalKind === add.principalKind &&
                  r.principalId === add.principalId
                ),
            ),
            { ...add, name },
          ]);
          setAdd({ ...add, principalId: "" });
        }}
      >
        <label>
          Kind
          <select
            value={add.principalKind}
            onChange={(e) =>
              setAdd({
                ...add,
                principalKind: e.target.value as "user" | "group",
                principalId: "",
              })
            }
          >
            <option value="user">Person</option>
            <option value="group">Group</option>
          </select>
        </label>
        <label>
          {add.principalKind === "user" ? "Person" : "Group"}
          {options.length ? (
            <select
              value={add.principalId}
              onChange={(e) => setAdd({ ...add, principalId: e.target.value })}
            >
              <option value="">Choose…</option>
              {options.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </select>
          ) : (
            <input
              value={add.principalId}
              placeholder="ID"
              onChange={(e) =>
                setAdd({ ...add, principalId: e.target.value.trim() })
              }
            />
          )}
        </label>
        <label>
          Access
          <select
            value={add.level}
            onChange={(e) =>
              setAdd({
                ...add,
                level: e.target.value as FolderPermission["level"],
              })
            }
          >
            <option value="view">View</option>
            <option value="edit">Edit</option>
            <option value="admin">Admin</option>
          </select>
        </label>
        <button type="submit">
          <Plus size={15} aria-hidden="true" /> Add
        </button>
      </form>
      {provisioned && (
        <p className="dg-note">
          This folder is provisioned; changes may be replaced the next time it
          is applied.
        </p>
      )}
      <div className="form-actions">
        <button
          type="button"
          disabled={!changed}
          onClick={() => setRows(value)}
        >
          Undo Changes
        </button>
        <button
          type="button"
          className="primary"
          disabled={!changed}
          onClick={() => onSave(rows)}
        >
          Save Permissions
        </button>
      </div>
    </>
  );
}

// ---- JSON model ----

const editable = [
  "name",
  "description",
  "look",
  "widgets",
  "layouts",
  "locked",
  "compact",
  "uid",
  "folderId",
  "columns",
  "time",
  "variables",
  "annotations",
  "links",
  "tags",
  "keepColours",
] as const;

function JsonModel({
  board,
  onSave,
  canEdit,
}: {
  board: Dashboard;
  onSave: (d: Dashboard) => Promise<void>;
  canEdit: boolean;
}) {
  const model = useMemo(
    () => Object.fromEntries(editable.map((k) => [k, board[k]])),
    [board],
  );
  const [text, setText] = useState(() => JSON.stringify(model, null, 2));
  const [error, setError] = useState("");
  useEffect(() => setText(JSON.stringify(model, null, 2)), [model]);
  return (
    <form
      className="dg-json"
      onSubmit={(e) => {
        e.preventDefault();
        let v: Record<string, unknown>;
        try {
          v = JSON.parse(text);
        } catch (err) {
          setError("This is not valid JSON: " + (err as Error).message);
          return;
        }
        if (!v || typeof v !== "object" || Array.isArray(v)) {
          setError("The model must be a JSON object.");
          return;
        }
        setError("");
        const next = { ...board } as Record<string, unknown>;
        for (const k of editable) if (k in v) next[k] = v[k];
        void onSave(next as Dashboard);
      }}
    >
      <label htmlFor="dg-json-model">The dashboard as JSON</label>
      <textarea
        id="dg-json-model"
        rows={28}
        spellCheck={false}
        value={text}
        readOnly={!canEdit}
        onChange={(e) => setText(e.target.value)}
      />
      <HelpTip as="small" doc="dashboard">
        Saving checks that it is a valid dashboard.
      </HelpTip>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      {canEdit && (
        <div className="form-actions">
          <button
            type="button"
            onClick={() => setText(JSON.stringify(model, null, 2))}
          >
            Reset
          </button>
          <button type="submit" className="primary">
            Save JSON
          </button>
        </div>
      )}
    </form>
  );
}
