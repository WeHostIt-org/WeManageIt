import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type FormEvent,
} from "react";
import { AlertTriangle, Info, Pin, Plus, Search, XCircle } from "lucide-react";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import { fetchPages } from "./StatusPages";
import {
  incidentStateTone,
  incidentStateWord,
  incidentStates,
  incidentStyles,
  pagesShowing,
  styleInfo,
  target,
  type Incident,
  type IncidentInput,
  type IncidentState,
  type IncidentStyle,
  type Monitor,
  type StatusPage,
} from "./model";
import { poll } from "../../lib/poll";

const markdownHint =
  "Markdown: **bold**, *italic*, `code`, links and lists. Visitors of the chosen pages see it.";

// StyleTag names an incident's style in words, with the icon of the status
// tone it maps to, so colour never carries it alone.
function StyleTag({ style }: { style: string }) {
  const s = styleInfo(style);
  const Icon =
    s.tone === "bad" ? XCircle : s.tone === "warn" ? AlertTriangle : Info;
  return (
    <span className={"kind-tag st-style " + s.tone}>
      <Icon size={14} aria-hidden="true" />
      <span className="sr-only">Style: </span>
      {s.label}
    </span>
  );
}

const names = (ids: string[], all: { id: string; name: string }[]) =>
  ids.map((id) => all.find((x) => x.id === id)?.name ?? "Deleted").join(", ");

export default function Incidents({ role }: { role: Role }) {
  const [incidents, setIncidents] = useState<Incident[] | null>(null);
  const [pages, setPages] = useState<StatusPage[]>([]);
  const [monitors, setMonitors] = useState<Monitor[]>([]);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [openId, setOpenId] = useState<string | null>(null);
  const operator = allows(role, "operator");

  const load = useCallback(() => {
    api<Incident[]>("/uptime/incidents?days=90")
      .then((list) => {
        setIncidents(list);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    load();
    const stopT = poll(load, 30000);
    api<StatusPage[]>("/uptime/pages")
      .then(setPages)
      .catch(() => {});
    api<Monitor[]>("/uptime/monitors")
      .then(setMonitors)
      .catch(() => {});
    return () => stopT();
  }, [load]);

  const pageNames = pages.map((p) => ({ id: p.id, name: p.title }));
  const open = incidents?.filter((i) => i.state !== "resolved") ?? [];
  const resolved = incidents?.filter((i) => i.state === "resolved") ?? [];
  const current = incidents?.find((i) => i.id === openId) ?? null;
  const newButton = operator && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      <Plus size={16} aria-hidden="true" /> New Incident
    </button>
  );

  const row = (i: Incident) => {
    const latest = i.updates[0];
    return (
      <li key={i.id} className="st-incident">
        <div className="st-incident-title">
          <button
            type="button"
            className="row-link"
            onClick={() => setOpenId(i.id)}
          >
            {i.title}
          </button>
          <StyleTag style={i.style} />
          {i.pinned && i.state !== "resolved" && (
            <span className="kind-tag">
              <Pin size={14} aria-hidden="true" /> Pinned
            </span>
          )}
        </div>
        <div className="st-incident-state">
          <Status tone={incidentStateTone[i.state]}>
            {incidentStateWord[i.state]}
          </Status>
          <small className="st-since">
            <Ago at={i.startedAt} prefix="started " />
            {i.resolvedAt && (
              <>
                {" · "}
                <Ago at={i.resolvedAt} prefix="resolved " />
              </>
            )}
          </small>
        </div>
        <p className="st-incident-scope">
          {i.pageIds.length
            ? "On " + names(i.pageIds, pageNames)
            : "On no status page"}
          {i.monitorIds.length > 0 &&
            " · Affects " + names(i.monitorIds, monitors)}
        </p>
        {latest && (
          <p className="st-incident-latest">
            <span className="sr-only">Latest update: </span>
            {latest.body}
            <small>
              {" "}
              — <Ago at={latest.at} />
              {latest.author && ` by ${latest.author}`}
            </small>
          </p>
        )}
      </li>
    );
  };

  return (
    <div className="workspace-page st-page">
      <ResourceHeader
        title="Incidents"
        meta={
          // While loading, the panel's placeholder says so (role status).
          incidents
            ? `${open.length} open · ${resolved.length} resolved in the last 90 days`
            : undefined
        }
        actions={newButton}
      />
      <ErrorBox error={error} />
      {incidents && incidents.length === 0 ? (
        <Empty title="No Incidents" action={newButton}>
          When something goes wrong, tell the visitors of your status pages what
          is happening and keep them updated until it is resolved.
        </Empty>
      ) : (
        <>
          <Panel
            title="Open"
            meta={incidents ? `${open.length}` : undefined}
            flush
          >
            {!incidents ? (
              <LoadingPlaceholder label="Loading incidents…" inset />
            ) : open.length === 0 ? (
              <p className="st-pad">
                <Status tone="good">No open incidents</Status>
              </p>
            ) : (
              <ul className="st-incidents">{open.map(row)}</ul>
            )}
          </Panel>
          {resolved.length > 0 && (
            <Panel title="Resolved" meta="Last 90 days" flush>
              <ul className="st-incidents">{resolved.map(row)}</ul>
            </Panel>
          )}
        </>
      )}
      {creating && (
        <NewIncident
          pages={pages}
          monitors={monitors}
          onClose={() => setCreating(false)}
          onSaved={(i) => {
            setCreating(false);
            load();
            setOpenId(i.id);
          }}
        />
      )}
      {current && (
        <IncidentDetail
          key={current.id}
          incident={current}
          pages={pages}
          monitors={monitors}
          role={role}
          onClose={() => setOpenId(null)}
          onChanged={(next) => {
            if (next)
              setIncidents(
                (list) =>
                  list?.map((x) => (x.id === next.id ? next : x)) ?? list,
              );
            else setOpenId(null);
            load();
          }}
        />
      )}
    </div>
  );
}

// NewIncident opens an incident. Given a monitor, it starts with that
// monitor and the pages that show it.
export function NewIncident({
  pages: givenPages,
  monitors: givenMonitors,
  monitorId,
  onClose,
  onSaved,
}: {
  pages?: StatusPage[];
  monitors?: Monitor[];
  monitorId?: string;
  onClose: () => void;
  onSaved: (i: Incident) => void;
}) {
  const [pages, setPages] = useState<StatusPage[]>(givenPages ?? []);
  const [monitors, setMonitors] = useState<Monitor[]>(givenMonitors ?? []);
  const [title, setTitle] = useState("");
  const [style, setStyle] = useState<IncidentStyle>(
    monitorId ? "danger" : "warning",
  );
  const [state, setState] = useState<IncidentState>("investigating");
  const [pinned, setPinned] = useState(true);
  const [pageIds, setPageIds] = useState<string[]>([]);
  const [monitorIds, setMonitorIds] = useState<string[]>(
    monitorId ? [monitorId] : [],
  );
  const [body, setBody] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (monitorId)
      fetchPages()
        .then((list) => {
          setPages(list);
          setPageIds(pagesShowing(list, monitorId));
        })
        .catch((e) => setError(message(e)));
    else if (!givenPages)
      api<StatusPage[]>("/uptime/pages")
        .then(setPages)
        .catch((e) => setError(message(e)));
    if (!givenMonitors)
      api<Monitor[]>("/uptime/monitors")
        .then(setMonitors)
        .catch(() => {});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const input: IncidentInput = {
        title,
        style,
        state,
        pinned,
        pageIds,
        monitorIds,
        body,
        version: 0,
      };
      onSaved(await api<Incident>("/uptime/incidents", "POST", input));
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }

  return (
    <Modal title="New Incident" onClose={onClose} wide>
      <form className="st-window-form" onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Title">
            <input
              value={title}
              maxLength={200}
              required
              placeholder="Checkout is failing for some customers"
              onChange={(e) => setTitle(e.target.value)}
            />
          </Field>
          <StyleSelect value={style} onChange={setStyle} />
          <StateSelect value={state} onChange={setState} />
        </div>
        <Field label="What is happening" hint={markdownHint}>
          <textarea
            rows={4}
            maxLength={10000}
            required
            value={body}
            onChange={(e) => setBody(e.target.value)}
            placeholder="We are looking into failed payments."
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={pinned}
            onChange={(e) => setPinned(e.target.checked)}
          />
          Pin to the top of its pages while open
        </label>
        <PagePicker pages={pages} value={pageIds} onChange={setPageIds} />
        <MonitorPicker
          monitors={monitors}
          value={monitorIds}
          onChange={setMonitorIds}
        />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Posting…" : "Post Incident"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function IncidentDetail({
  incident: i,
  pages,
  monitors,
  role,
  onClose,
  onChanged,
}: {
  incident: Incident;
  pages: StatusPage[];
  monitors: Monitor[];
  role: Role;
  onClose: () => void;
  onChanged: (i: Incident | null) => void;
}) {
  const operator = allows(role, "operator");
  const [state, setState] = useState<IncidentState>(i.state);
  const [body, setBody] = useState("");
  const [title, setTitle] = useState(i.title);
  const [style, setStyle] = useState<IncidentStyle>(i.style);
  const [pinned, setPinned] = useState(i.pinned);
  const [pageIds, setPageIds] = useState(i.pageIds);
  const [monitorIds, setMonitorIds] = useState(i.monitorIds);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const pageNames = pages.map((p) => ({ id: p.id, name: p.title }));

  async function put(input: IncidentInput) {
    setBusy(true);
    setError("");
    try {
      const out = await api<Incident>(
        "/uptime/incidents/" + i.id,
        "PUT",
        input,
      );
      onChanged(out);
      return true;
    } catch (err) {
      setError(message(err));
      return false;
    } finally {
      setBusy(false);
    }
  }
  const saved = {
    title: i.title,
    style: i.style,
    state: i.state,
    pinned: i.pinned,
    pageIds: i.pageIds,
    monitorIds: i.monitorIds,
    body: "",
    version: i.version,
  };
  async function post(e: FormEvent) {
    e.preventDefault();
    if (await put({ ...saved, state, body })) setBody("");
  }
  async function saveDetails(e: FormEvent) {
    e.preventDefault();
    await put({ ...saved, title, style, pinned, pageIds, monitorIds });
  }
  async function remove() {
    if (
      !(await confirmAction({
        title: `Delete Incident “${i.title}” and Its Timeline?`,
        confirmLabel: "Delete Incident",
        danger: true,
      }))
    )
      return;
    try {
      await api("/uptime/incidents/" + i.id, "DELETE");
      onChanged(null);
    } catch (err) {
      setError(message(err));
    }
  }

  return (
    <Modal title={i.title} onClose={onClose} wide>
      <div className="st-incident-detail">
        <p className="st-note">
          <Status tone={incidentStateTone[i.state]}>
            {incidentStateWord[i.state]}
          </Status>
          <StyleTag style={i.style} />
          <span>
            <Ago at={i.startedAt} prefix="Started " />
            {i.resolvedAt && (
              <>
                {" · "}
                <Ago at={i.resolvedAt} prefix="resolved " />
              </>
            )}
          </span>
        </p>
        <p className="st-quiet">
          {i.pageIds.length
            ? "On " + names(i.pageIds, pageNames)
            : "On no status page"}
          {i.monitorIds.length > 0 &&
            " · Affects " + names(i.monitorIds, monitors)}
        </p>
        <ErrorBox error={error} />
        {operator && (
          <form className="st-post" onSubmit={post} aria-label="Post an update">
            <h3 className="st-subhead">Post an Update</h3>
            <div className="form-grid">
              <StateSelect value={state} onChange={setState} />
            </div>
            <Field label="Update" hint={markdownHint}>
              <textarea
                rows={3}
                maxLength={10000}
                required={state === i.state}
                value={body}
                onChange={(e) => setBody(e.target.value)}
                placeholder={
                  state === "resolved"
                    ? "Payments work again; we are watching closely."
                    : "What changed since the last update?"
                }
              />
            </Field>
            <div className="form-actions">
              <button type="submit" className="primary" disabled={busy}>
                {busy ? "Posting…" : "Post Update"}
              </button>
            </div>
          </form>
        )}
        <h3 className="st-subhead">Timeline</h3>
        {i.updates.length === 0 ? (
          <p className="st-quiet">No updates.</p>
        ) : (
          <ol className="st-timeline">
            {i.updates.map((u) => (
              <li key={u.id}>
                <div className="st-timeline-head">
                  <Status tone={incidentStateTone[u.state]}>
                    {incidentStateWord[u.state]}
                  </Status>
                  <small>
                    <Ago at={u.at} />
                    {u.author && ` · ${u.author}`}
                  </small>
                </div>
                <p className="st-timeline-body">{u.body}</p>
              </li>
            ))}
          </ol>
        )}
        {operator && (
          <details className="st-details">
            <summary>Edit Details</summary>
            <form className="st-window-form" onSubmit={saveDetails}>
              <div className="form-grid">
                <Field label="Title">
                  <input
                    value={title}
                    maxLength={200}
                    required
                    onChange={(e) => setTitle(e.target.value)}
                  />
                </Field>
                <StyleSelect value={style} onChange={setStyle} />
              </div>
              <label className="check">
                <input
                  type="checkbox"
                  checked={pinned}
                  onChange={(e) => setPinned(e.target.checked)}
                />
                Pin to the top of its pages while open
              </label>
              <PagePicker pages={pages} value={pageIds} onChange={setPageIds} />
              <MonitorPicker
                monitors={monitors}
                value={monitorIds}
                onChange={setMonitorIds}
              />
              <div className="form-actions">
                <button
                  type="button"
                  className="text-button st-danger"
                  onClick={remove}
                >
                  Delete Incident
                </button>
                <button type="submit" disabled={busy}>
                  Save Details
                </button>
              </div>
            </form>
          </details>
        )}
      </div>
    </Modal>
  );
}

function StyleSelect({
  value,
  onChange,
}: {
  value: IncidentStyle;
  onChange: (s: IncidentStyle) => void;
}) {
  return (
    <Field label="Style" hint="How the banner looks on the status page.">
      <select
        value={value}
        onChange={(e) => onChange(e.target.value as IncidentStyle)}
      >
        {incidentStyles.map((s) => (
          <option key={s.style} value={s.style}>
            {s.label}
          </option>
        ))}
      </select>
    </Field>
  );
}

function StateSelect({
  value,
  onChange,
}: {
  value: IncidentState;
  onChange: (s: IncidentState) => void;
}) {
  return (
    <Field label="State">
      <select
        value={value}
        onChange={(e) => onChange(e.target.value as IncidentState)}
      >
        {incidentStates.map((s) => (
          <option key={s} value={s}>
            {incidentStateWord[s]}
          </option>
        ))}
      </select>
    </Field>
  );
}

function PagePicker({
  pages,
  value,
  onChange,
}: {
  pages: StatusPage[];
  value: string[];
  onChange: (ids: string[]) => void;
}) {
  return (
    <fieldset className="st-monitor-pick">
      <legend>
        Status pages <span className="st-quiet">({value.length} chosen)</span>
      </legend>
      {pages.length === 0 ? (
        <p className="st-quiet">
          No status pages yet; the incident is kept here until one shows it.
        </p>
      ) : (
        <div className="st-monitor-list">
          {pages.map((p) => (
            <label key={p.id} className="check">
              <input
                type="checkbox"
                checked={value.includes(p.id)}
                onChange={(e) =>
                  onChange(
                    e.target.checked
                      ? [...value, p.id]
                      : value.filter((x) => x !== p.id),
                  )
                }
              />
              {p.title}
              {!p.published && <span className="st-quiet"> (draft)</span>}
            </label>
          ))}
        </div>
      )}
    </fieldset>
  );
}

function MonitorPicker({
  monitors,
  value,
  onChange,
}: {
  monitors: Monitor[];
  value: string[];
  onChange: (ids: string[]) => void;
}) {
  const [q, setQ] = useState("");
  const shown = useMemo(() => {
    const text = q.trim().toLowerCase();
    return monitors.filter(
      (m) =>
        !text ||
        m.name.toLowerCase().includes(text) ||
        target(m).toLowerCase().includes(text),
    );
  }, [monitors, q]);
  return (
    <fieldset className="st-monitor-pick">
      <legend>
        Affected monitors{" "}
        <span className="st-quiet">({value.length} chosen)</span>
      </legend>
      <label className="st-search">
        <Search size={16} aria-hidden="true" />
        <span className="sr-only">Filter monitors</span>
        <input
          type="search"
          placeholder="Filter monitors"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      </label>
      <div className="st-monitor-list">
        {shown.map((m) => (
          <label key={m.id} className="check">
            <input
              type="checkbox"
              checked={value.includes(m.id)}
              onChange={(e) =>
                onChange(
                  e.target.checked
                    ? [...value, m.id]
                    : value.filter((x) => x !== m.id),
                )
              }
            />
            {m.name}
          </label>
        ))}
        {shown.length === 0 && <p className="st-quiet">No monitor matches.</p>}
      </div>
    </fieldset>
  );
}
