// Recent Changes: one list of what changed, from every part of Core that
// records changes (docs/CHANGE-TIMELINE.md). Core leaves out what the person
// may not read and says how many that were.
import { useEffect, useState, type FormEvent } from "react";
import { Settings2 } from "lucide-react";
import { HelpTip } from "../../components/HelpTip";
import { ListState, ReadStatus } from "../../components/ListState";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Status } from "../../components/workspace";
import {
  api,
  apiRead,
  message,
  type Environment,
  type Role,
} from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useRead } from "../../lib/liststate";
import { routeEvent } from "../../lib/workroute";
import {
  areaIds,
  areaOfHash,
  areaTitle,
  type WorkspaceArea,
} from "../../lib/workspaces";
import { WorkspaceCell, WorkspaceScope } from "../../components/WorkspaceScope";
import {
  areaLabel,
  areasIn,
  changesHref,
  filtersFrom,
  joinPages,
  narrowed,
  noFilters,
  objectHref,
  spans,
  states,
  timelinePath,
  workspaceOf,
  type Change,
  type ChangePage,
  type Filters,
  type TimelineSettings,
} from "./timeline";
import "./changes.css";
import { SettingScope } from "../../components/SettingsSection";

export default function RecentChanges({
  role,
  servers,
  area,
}: {
  role: Role;
  servers: Pick<Environment, "id" | "name">[];
  /** The workspace whose own tab this is. */
  area?: WorkspaceArea;
}) {
  const [filters, setFilters] = useState(() => filtersFrom(location.hash));
  // The workspace an address named, if not the one it is read in.
  const [named, setNamed] = useState(() => areaOfHash(location.hash));
  const [editing, setEditing] = useState(false);
  const key = changesHref(filters);
  useEffect(() => {
    // A link to other filters while the page is open.
    const follow = () => {
      if (!location.hash.startsWith("#Recent%20changes")) return;
      setFilters(filtersFrom(location.hash));
      setNamed(areaOfHash(location.hash));
    };
    addEventListener("hashchange", follow);
    addEventListener("popstate", follow);
    addEventListener(routeEvent, follow);
    return () => {
      removeEventListener("hashchange", follow);
      removeEventListener("popstate", follow);
      removeEventListener(routeEvent, follow);
    };
  }, []);
  function apply(next: Filters) {
    setFilters(next);
    history.replaceState(null, "", changesHref(next));
  }
  const read = useRead<ChangePage>(
    key,
    async (signal) =>
      (await apiRead<ChangePage>(timelinePath(filters, Date.now()), signal))
        .data,
    { delay: 250, isEmpty: (p) => p.changes.length === 0 && !p.next },
  );
  const page = read.data;
  const own = named ?? area,
    everywhere = !!own && !filters.workspace;
  const scope = (all: boolean) =>
    apply({
      ...filters,
      workspace: all ? "" : areaIds[own!],
      areas: all
        ? filters.areas
        : filters.areas.filter((a) => workspaceOf(a) === areaIds[own!]),
    });
  const earlier = () =>
    read.more(async (signal, previous) => {
      const { data } = await apiRead<ChangePage>(
        timelinePath(filters, Date.now(), previous?.next),
        signal,
      );
      return previous ? joinPages(previous, data) : data;
    });
  return (
    <>
      <SectionTitle
        helpDoc="recent-changes"
        eyebrow={areaTitle(area ?? "Automation")}
        title="Recent Changes"
        description="What changed across everything you may see: who, when and to what, never the values."
        action={
          role === "admin" && (
            <button type="button" onClick={() => setEditing(true)}>
              <Settings2 size={16} aria-hidden="true" /> Settings
            </button>
          )
        }
      />
      {own && <WorkspaceScope area={own} all={everywhere} onChange={scope} />}
      <ChangeFilters filters={filters} servers={servers} onChange={apply} />
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading recent changes…"
        empty={
          <Empty
            title={
              own && filters.workspace && !narrowed(filters)
                ? `No Changes in ${areaTitle(own)}`
                : "No Changes Found"
            }
            action={
              narrowed(filters) ? (
                <button
                  type="button"
                  onClick={() =>
                    apply({
                      ...noFilters,
                      hours: filters.hours,
                      workspace: filters.workspace,
                    })
                  }
                >
                  Clear Filters
                </button>
              ) : (
                filters.workspace && (
                  <button type="button" onClick={() => scope(true)}>
                    Show All Workspaces
                  </button>
                )
              )
            }
          >
            {narrowed(filters)
              ? "Nothing in this time matches the filters."
              : filters.workspace
                ? "Nothing you may see changed here in this time. Other workspaces may have changes."
                : "Nothing you may see changed in this time."}
          </Empty>
        }
      >
        {page && page.changes.length > 0 && (
          <ChangeTable changes={page.changes} everywhere={everywhere} />
        )}
        {page && page.changes.length === 0 && (
          <p className="muted">
            Nothing yet in the part that was read. Load earlier changes to look
            further back.
          </p>
        )}
      </ListState>
      {page && <HiddenNote hidden={page.hidden} />}
      {page?.next && (
        <p>
          <button
            type="button"
            disabled={read.refreshing}
            onClick={() => void earlier()}
          >
            Load Earlier Changes
          </button>
        </p>
      )}
      {editing && <TimelineSettingsDialog onClose={() => setEditing(false)} />}
    </>
  );
}

/** HiddenNote says that changes were left out, never which. */
export function HiddenNote({ hidden }: { hidden: number }) {
  if (!hidden) return null;
  return (
    <p className="small muted change-hidden" role="note">
      {hidden === 1
        ? "1 more change you do not have permission to see."
        : `${hidden.toLocaleString()} more changes you do not have permission to see.`}
    </p>
  );
}

export function ChangeFilters({
  filters: f,
  servers,
  onChange,
}: {
  filters: Filters;
  servers: Pick<Environment, "id" | "name">[];
  onChange: (f: Filters) => void;
}) {
  return (
    <div className="change-filters" role="search" aria-label="Filter changes">
      <div className="change-filter-row">
        <Field label="Search">
          <input
            type="search"
            value={f.q}
            maxLength={200}
            onChange={(e) => onChange({ ...f, q: e.target.value })}
          />
        </Field>
        <Field label="Time">
          <select
            value={f.hours}
            onChange={(e) => onChange({ ...f, hours: e.target.value })}
          >
            {spans.map(([h, label]) => (
              <option key={h} value={h}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Server">
          <select
            value={f.server}
            onChange={(e) => onChange({ ...f, server: e.target.value })}
          >
            <option value="">All Servers</option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
            {f.server && !servers.some((s) => s.id === f.server) && (
              <option value={f.server}>{f.server}</option>
            )}
          </select>
        </Field>
        <Field label="Who">
          <input
            value={f.actor}
            maxLength={120}
            onChange={(e) => onChange({ ...f, actor: e.target.value })}
          />
        </Field>
      </div>
      <fieldset className="change-filter">
        <legend>Areas</legend>
        {areasIn(f.workspace).map(([id, label]) => (
          <label key={id} className="check">
            <input
              type="checkbox"
              checked={f.areas.includes(id)}
              onChange={(e) =>
                onChange({
                  ...f,
                  areas: e.target.checked
                    ? [...f.areas, id]
                    : f.areas.filter((x) => x !== id),
                })
              }
            />
            {label}
          </label>
        ))}
      </fieldset>
    </div>
  );
}

/** everywhere: a column names each change's workspace. */
export function ChangeTable({
  changes,
  everywhere = false,
}: {
  changes: Change[];
  everywhere?: boolean;
}) {
  return (
    <TableWrap label="Recent changes">
      <table>
        <thead>
          <tr>
            <th scope="col">When</th>
            <th scope="col">Change</th>
            <th scope="col">Area</th>
            {everywhere && <th scope="col">Workspace</th>}
            <th scope="col">Touched</th>
            <th scope="col">Who</th>
            <th scope="col">Result</th>
          </tr>
        </thead>
        <tbody>
          {changes.map((c) => {
            const state = states[c.state];
            return (
              <tr key={c.id}>
                <td>
                  <time dateTime={c.at}>{formatDateTime(c.at)}</time>
                </td>
                <td>
                  <strong>{c.summary}</strong>
                </td>
                <td>{areaLabel(c.area)}</td>
                {everywhere && <WorkspaceCell id={workspaceOf(c.area)} />}
                <td>
                  {(c.objects ?? []).map((o, i) => {
                    const href = objectHref(o);
                    return (
                      <span key={o.kind + o.id}>
                        {i > 0 && ", "}
                        {href ? <a href={href}>{o.name}</a> : o.name}
                      </span>
                    );
                  })}
                  {!c.objects?.length && <span className="muted">—</span>}
                </td>
                <td>{c.actor || <span className="muted">System</span>}</td>
                <td className="change-result">
                  {state && <Status tone={state[0]}>{state[1]}</Status>}{" "}
                  {c.jobId && (
                    <a
                      href={"#Executions?job=" + encodeURIComponent(c.jobId)}
                      aria-label={`Open the execution of ${c.summary}`}
                    >
                      Execution
                    </a>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** TimelineSettingsDialog reads the settings before it shows the form, so
 * defaults are never saved over them. */
function TimelineSettingsDialog({ onClose }: { onClose: () => void }) {
  const path = "/changes/timeline/settings";
  const read = useRead<TimelineSettings>(
    path,
    async (signal) => (await apiRead<TimelineSettings>(path, signal)).data,
  );
  return (
    <Modal title="Recent Changes Settings" onClose={onClose}>
      <ListState read={read} loading="Loading settings…" empty={null}>
        {read.data && <SettingsForm saved={read.data} onClose={onClose} />}
      </ListState>
    </Modal>
  );
}

export function SettingsForm({
  saved,
  onClose,
}: {
  saved: TimelineSettings;
  onClose: () => void;
}) {
  const [s, setS] = useState(saved);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/changes/timeline/settings", "PUT", s);
      onClose();
    } catch (x) {
      setError(message(x));
      setBusy(false);
    }
  }
  return (
    <form onSubmit={save}>
      <SettingScope scope="instance" value={s} saved={saved} />
      <ErrorBox error={error} />
      <Field
        label="Minutes Before a Problem"
        hint="How far back What Changed looks, from 5 to 1440 minutes."
        required
      >
        <input
          type="number"
          min={5}
          max={1440}
          required
          value={s.lookbackMinutes}
          onChange={(e) =>
            setS({ ...s, lookbackMinutes: Number(e.target.value) })
          }
        />
      </Field>
      <Field
        label="Steps on the Service Map"
        hint="How far from the object a change may be to count as near."
      >
        <select
          value={s.depth}
          onChange={(e) => setS({ ...s, depth: Number(e.target.value) })}
        >
          {[1, 2, 3, 4].map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
      </Field>
      <label className="check change-notify">
        <input
          type="checkbox"
          checked={s.notify}
          onChange={(e) => setS({ ...s, notify: e.target.checked })}
        />
        Add the Top Changes to Notifications
      </label>
      <HelpTip as="p" doc="recent-changes" className="muted small">
        New alerts and incident pages list them as likely related. A person sees
        only what they may read. A Channel's members may read names of things
        they cannot open here, so leave this off if that matters.
      </HelpTip>
      {s.notify && (
        <Field label="How Many">
          <select
            value={s.notifyCount}
            onChange={(e) =>
              setS({ ...s, notifyCount: Number(e.target.value) })
            }
          >
            {[1, 2, 3, 4, 5].map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </Field>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button className="primary" disabled={busy}>
          Save Settings
        </button>
      </div>
    </form>
  );
}
