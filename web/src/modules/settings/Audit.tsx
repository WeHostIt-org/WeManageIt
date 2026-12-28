import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { Download, ScrollText, Send, ShieldCheck } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  SectionTitle,
  ErrorBox,
  Badge,
  Empty,
  Field,
  LiveNotice,
  Modal,
  TableWrap,
} from "../../components/ui";
import { CellStack, Truncated } from "../../components/StackedCell";
import { settingsHash } from "../../lib/settings-catalog";
import { confirmAction } from "../../components/ConfirmDialog";
import { useSettingsCard } from "./shell";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Event = {
  id: number;
  seq: number | null;
  actor: string;
  actorId: string;
  action: string;
  resource: string;
  outcome: string;
  category: string;
  address: string;
  details: unknown;
  at: string;
  digest: string;
};
type Facets = { actors: string[]; actions: string[]; categories: string[] };
type Verification = {
  ok: boolean;
  verified: number;
  headSeq: number;
  head: string;
  unsealed: number;
  anchor: number;
  problems: { seq: number; id: number; reason: string }[];
  at: string;
};
type AuditSettings = {
  retentionDays: number;
  recordReads: boolean;
  version: number;
  anchorSeq: number;
};
type Destination = {
  id: string;
  name: string;
  kind: "syslog" | "http";
  address: string;
  transport: string;
  format: string;
  ca: string;
  headerName: string;
  hasHeader: boolean;
  categories: string[];
  sources: string[];
  enabled: boolean;
  lag: number;
  lastSuccess: string | null;
  lastError: string;
  failures: number;
  version: number;
};
type DestinationInput = Omit<
  Destination,
  "id" | "hasHeader" | "lag" | "lastSuccess" | "lastError" | "failures"
> & { headerValue: string; clearHeader: boolean; backfill: boolean };

const filterNames = [
  "category",
  "actor",
  "action",
  "outcome",
  "resource",
  "q",
  "from",
  "to",
] as const;
type Filters = Record<(typeof filterNames)[number], string>;
const noFilters: Filters = {
  category: "",
  actor: "",
  action: "",
  outcome: "",
  resource: "",
  q: "",
  from: "",
  to: "",
};

function query(f: Filters) {
  const p = new URLSearchParams();
  for (const k of filterNames) if (f[k]) p.set(k, f[k]);
  return p;
}

const tone = (outcome: string) =>
  outcome === "success" || outcome === "accepted"
    ? "good"
    : outcome === "started"
      ? "neutral"
      : outcome.startsWith("denied") || outcome === "interrupted"
        ? "warn"
        : "bad";

// Audit is the activity history: every change, API operation, sensitive
// read, sign-in failure and refused request, filterable, exportable,
// checked against its hash chain and forwarded to syslog or a SIEM.
export default function Audit() {
  const [events, setEvents] = useState<Event[]>([]),
    [facets, setFacets] = useState<Facets | null>(null),
    [filters, setFilters] = useState<Filters>(noFilters),
    [applied, setApplied] = useState<Filters>(noFilters),
    [more, setMore] = useState(false),
    [open, setOpen] = useState<number | null>(null),
    [check, setCheck] = useState<Verification | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  // Pages of 200, newest first; older pages continue from the last entry.
  async function load(older = false, f = applied) {
    try {
      const p = query(f);
      const last = events[events.length - 1];
      if (older && last) p.set("before", String(last.id));
      const page = await api<Event[]>("/audit?" + p.toString());
      setEvents(older ? [...events, ...page] : page);
      setMore(page.length === 200);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Facets>("/audit/facets")
      .then(setFacets)
      .catch(() => undefined);
  }, []);
  function apply(e: FormEvent) {
    e.preventDefault();
    setApplied(filters);
    void load(false, filters);
  }
  function clear() {
    setFilters(noFilters);
    setApplied(noFilters);
    void load(false, noFilters);
  }
  async function verify() {
    setBusy(true);
    try {
      setCheck(await api<Verification>("/audit/verify"));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const set = (k: keyof Filters, v: string) =>
    setFilters({ ...filters, [k]: v });
  const exportURL = (format: string) => {
    const p = query(applied);
    p.set("format", format);
    return "/api/audit/export?" + p.toString();
  };
  return (
    <>
      <SectionTitle
        helpDoc="settings.audit"
        eyebrow="ACCOUNTABILITY"
        title="Activity"
        description="Every change, operation, sensitive read, failed sign-in and refused request, newest first. Entries are chained so changes to recorded history show up."
        action={
          <div className="button-row">
            <button onClick={() => void load()}>Refresh Activity</button>
            <Button
              busyLabel="Verifying…"
              disabled={busy}
              onClick={() => verify()}
            >
              <ShieldCheck size={16} /> Verify Chain
            </Button>
          </div>
        }
      />
      <ErrorBox error={error} />
      {check && <ChainStatus check={check} />}
      <form
        className="panel audit-filters"
        onSubmit={apply}
        aria-label="Filter activity"
      >
        <div className="form-grid">
          <Field label="Category">
            <select
              value={filters.category}
              onChange={(e) => set("category", e.target.value)}
            >
              <option value="">All</option>
              {(facets?.categories ?? []).map((c) => (
                <option key={c} value={c}>
                  {c}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Person">
            <input
              list="audit-actors"
              value={filters.actor}
              onChange={(e) => set("actor", e.target.value)}
            />
          </Field>
          <Field
            helpDoc="settings.audit"
            label="Event"
            hint="Exact, or a prefix ending in . (auth.)"
          >
            <input
              list="audit-actions"
              value={filters.action}
              onChange={(e) => set("action", e.target.value)}
            />
          </Field>
          <Field label="Result">
            <select
              value={filters.outcome}
              onChange={(e) => set("outcome", e.target.value)}
            >
              <option value="">Any</option>
              <option value="success">Success</option>
              <option value="failure">Anything but success</option>
              <option value="denied">Denied</option>
              <option value="failed">Failed</option>
              <option value="interrupted">Interrupted</option>
            </select>
          </Field>
          <Field label="Resource Contains">
            <input
              value={filters.resource}
              onChange={(e) => set("resource", e.target.value)}
            />
          </Field>
          <Field label="Text Anywhere">
            <input
              value={filters.q}
              onChange={(e) => set("q", e.target.value)}
            />
          </Field>
          <Field label="From">
            <input
              type="date"
              value={filters.from}
              onChange={(e) => set("from", e.target.value)}
            />
          </Field>
          <Field label="To">
            <input
              type="date"
              value={filters.to}
              onChange={(e) => set("to", e.target.value)}
            />
          </Field>
        </div>
        <datalist id="audit-actors">
          {(facets?.actors ?? []).map((a) => (
            <option key={a} value={a} />
          ))}
        </datalist>
        <datalist id="audit-actions">
          {(facets?.actions ?? []).map((a) => (
            <option key={a} value={a} />
          ))}
        </datalist>
        <div className="button-row">
          <button className="primary" type="submit">
            Apply Filters
          </button>
          <button type="button" onClick={clear}>
            Clear
          </button>
          <a className="button" href={exportURL("jsonl")} download>
            <Download size={16} /> Export JSON lines
          </a>
          <a className="button" href={exportURL("csv")} download>
            <Download size={16} /> Export CSV
          </a>
        </div>
      </form>
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>Action</th>
              <th>Person</th>
              <th>Resource</th>
              <th>Result</th>
              <th>
                <span className="sr-only">Details</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {events.map((e) => (
              <Row
                key={e.id}
                e={e}
                open={open === e.id}
                toggle={() => setOpen(open === e.id ? null : e.id)}
              />
            ))}
          </tbody>
        </table>
        {events.length === 0 && (
          <Empty
            title="Nothing Matches"
            action={
              query(applied).toString() ? (
                <button type="button" onClick={clear}>
                  Clear Filters
                </button>
              ) : undefined
            }
          >
            {query(applied).toString()
              ? "No entries match these filters."
              : "Nothing has been recorded yet."}
          </Empty>
        )}
      </TableWrap>
      {more && (
        <div className="table-footer">
          {events.length} events shown
          <button onClick={() => void load(true)}>Load Older Activity</button>
        </div>
      )}
      <div className="notice">
        How long activity is kept, and forwarding it to syslog or a SIEM, are
        under{" "}
        <a href={settingsHash("security", "audit-retention")}>
          Settings › Security
        </a>
        .
      </div>
    </>
  );
}

function Row({
  e,
  open,
  toggle,
}: {
  e: Event;
  open: boolean;
  toggle: () => void;
}) {
  return (
    <>
      <tr>
        <td>
          <CellStack
            primary={<strong>{e.action}</strong>}
            lines={[
              { label: "Category", value: e.category },
              { label: "When", value: formatDateTime(e.at) },
            ]}
          />
        </td>
        <td>
          <CellStack
            primary={e.actor}
            lines={[{ label: "Address", value: e.address, mono: true }]}
          />
        </td>
        <td className="mono">
          <Truncated text={e.resource} />
        </td>
        <td>
          <Badge tone={tone(e.outcome)}>{e.outcome}</Badge>
        </td>
        <td>
          <button className="text-button" aria-expanded={open} onClick={toggle}>
            {open ? "Hide" : "Details"}
          </button>
        </td>
      </tr>
      {open && (
        <tr>
          <td colSpan={5}>
            <dl className="audit-detail">
              <dt>Entry</dt>
              <dd>
                #{e.id}
                {e.seq ? ` · sealed as ${e.seq}` : " · not sealed yet"}
              </dd>
              {e.digest && (
                <>
                  <dt>Digest</dt>
                  <dd className="mono">{e.digest}</dd>
                </>
              )}
              <dt>Resource</dt>
              <dd className="mono">{e.resource}</dd>
            </dl>
            {e.details !== null && (
              <pre className="audit-json">
                {JSON.stringify(e.details, null, 2)}
              </pre>
            )}
          </td>
        </tr>
      )}
    </>
  );
}

export function ChainStatus({ check }: { check: Verification }) {
  return (
    <section
      className={"panel " + (check.ok ? "" : "attention")}
      role="status"
      aria-label="Chain verification"
    >
      <h3>
        <ShieldCheck size={20} />
        {check.ok ? "The chain is intact" : "The chain is broken"}
      </h3>
      <dl className="facts">
        <div>
          <dt>Checked</dt>
          <dd>
            {check.headSeq > check.anchor
              ? `Every sealed entry from ${check.anchor + 1} to ${check.headSeq}`
              : "No sealed entries to check"}
          </dd>
        </div>
        <div>
          <dt>When</dt>
          <dd>{formatDateTime(check.at)}</dd>
        </div>
        <div>
          <dt>Result</dt>
          <dd>
            {check.verified.toLocaleString()} unchanged,{" "}
            {check.problems.length === 0
              ? "no problems"
              : `${check.problems.length}${check.problems.length >= 50 ? " or more" : ""} ${check.problems.length === 1 ? "problem" : "problems"}`}
          </dd>
        </div>
        <div>
          <dt>Not Checked</dt>
          <dd>
            {check.unsealed.toLocaleString()} waiting to be sealed
            {check.anchor > 0 &&
              `; entries up to ${check.anchor} were removed by retention`}
          </dd>
        </div>
        <div>
          <dt>Newest Sealed Entry</dt>
          <dd>
            {check.headSeq}: <code>{check.head.slice(0, 16)}</code>{" "}
            <HelpTip as="span" doc="settings.audit">
              Compare this with an exported copy or your SIEM to detect removed
              recent entries.
            </HelpTip>
          </dd>
        </div>
      </dl>
      {check.problems.length > 0 && (
        <ul>
          {check.problems.map((p) => (
            <li key={p.seq + "-" + p.id}>
              Sequence {p.seq} (entry #{p.id}): {p.reason}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

// AuditRetention is how long activity is kept and whether reads are
// recorded, under Settings › Security.
export function AuditRetention() {
  const [s, setS] = useState<AuditSettings | null>(null),
    [saved, setSaved] = useState<AuditSettings | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  function show(v: AuditSettings) {
    setS(v);
    setSaved(v);
  }
  const load = () => api<AuditSettings>("/audit/settings").then(show);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  const live = useSettingsCard(
    "audit-retention",
    ["api:/audit/settings"],
    load,
    !!s &&
      !!saved &&
      (s.retentionDays !== saved.retentionDays ||
        s.recordReads !== saved.recordReads),
  );
  if (!s) return <ErrorBox error={error} />;
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      show(await api<AuditSettings>("/audit/settings", "PUT", s));
      setNotice("Audit settings saved.");
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel" aria-label="Audit settings">
      <h3>
        <ScrollText size={20} />
        Recording and Retention
      </h3>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      <form onSubmit={save}>
        <div className="form-grid">
          <Field
            helpDoc="settings.audit"
            label="Keep Entries for (Days)"
            hint="0 keeps everything. Entries leave only after every destination forwarded them."
          >
            <input
              type="number"
              min={0}
              max={3650}
              value={s.retentionDays}
              onChange={(e) =>
                setS({ ...s, retentionDays: Number(e.target.value) })
              }
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={s.recordReads}
              onChange={(e) => setS({ ...s, recordReads: e.target.checked })}
            />
            Record reads of logs, inspections, sources, files, exports and
            terminals
          </label>
        </div>
        <button className="primary" type="submit">
          Save
        </button>
      </form>
    </section>
  );
}

const blank: DestinationInput = {
  name: "",
  kind: "syslog",
  address: "",
  transport: "tls",
  format: "rfc5424",
  ca: "",
  headerName: "",
  headerValue: "",
  clearHeader: false,
  categories: [],
  sources: ["audit"],
  enabled: true,
  backfill: false,
  version: 0,
};

// AuditForwarding sends activity to syslog servers and SIEM collectors,
// under Settings › Security.
export function AuditForwarding() {
  const [list, setList] = useState<Destination[]>([]),
    [categories, setCategories] = useState<string[]>([]),
    [editing, setEditing] = useState<{
      id: string;
      input: DestinationInput;
    } | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Destination[]>("/audit/destinations"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Facets>("/audit/facets")
      .then((f) => setCategories(f.categories))
      .catch(() => undefined);
  }, []);
  // Reloading the list leaves an open destination form alone.
  useSettingsCard(
    "audit-forwarding",
    ["api:/audit/destinations"],
    load,
    editing !== null,
    true,
  );
  async function act(fn: () => Promise<unknown>, done: string) {
    try {
      await fn();
      setNotice(done);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel" aria-label="Forwarding">
      <h3>
        <Send size={20} />
        Forwarding to Syslog and SIEM
      </h3>
      <HelpTip doc="settings.audit" className="muted">
        New entries go to each destination within seconds, in order, at least
        once: a destination that is down catches up when it returns.
      </HelpTip>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {list.length > 0 && (
        <TableWrap>
          <table>
            <thead>
              <tr>
                <th>Name</th>
                <th>Where</th>
                <th>State</th>
                <th>Behind</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((d) => (
                <tr key={d.id}>
                  <td>
                    <strong>{d.name}</strong>
                    <br />
                    <small className="muted">
                      {d.kind} · {d.format}
                      {d.transport && " · " + d.transport}
                    </small>
                  </td>
                  <td className="mono">{d.address}</td>
                  <td>
                    {!d.enabled ? (
                      <Badge>Paused</Badge>
                    ) : d.lastError ? (
                      <Badge tone="bad">{d.lastError}</Badge>
                    ) : (
                      <Badge tone="good">
                        {d.lastSuccess
                          ? "Sent " + formatDateTime(d.lastSuccess)
                          : "Waiting for entries"}
                      </Badge>
                    )}
                  </td>
                  <td>{d.lag} entries</td>
                  <td className="button-row">
                    <button
                      onClick={() =>
                        void act(
                          () => api(`/audit/destinations/${d.id}/test`, "POST"),
                          "Test entry accepted by " + d.name + ".",
                        )
                      }
                    >
                      Send Test
                    </button>
                    <button
                      onClick={() =>
                        setEditing({
                          id: d.id,
                          input: {
                            ...d,
                            headerValue: "",
                            clearHeader: false,
                            backfill: false,
                          },
                        })
                      }
                    >
                      Edit
                    </button>
                    <button
                      className="danger"
                      onClick={async () => {
                        if (
                          await confirmAction({
                            title: `Stop Forwarding to “${d.name}”?`,
                            confirmLabel: "Stop Forwarding",
                            danger: true,
                          })
                        )
                          void act(
                            () => api(`/audit/destinations/${d.id}`, "DELETE"),
                            d.name + " removed.",
                          );
                      }}
                    >
                      Remove
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <button onClick={() => setEditing({ id: "", input: { ...blank } })}>
        Add Destination
      </button>
      {editing && (
        <DestinationForm
          id={editing.id}
          initial={editing.input}
          categories={categories}
          onClose={() => setEditing(null)}
          onSaved={(name) => {
            setEditing(null);
            setNotice(name + " saved.");
            void load();
          }}
        />
      )}
    </section>
  );
}

function DestinationForm({
  id,
  initial,
  categories,
  onClose,
  onSaved,
}: {
  id: string;
  initial: DestinationInput;
  categories: string[];
  onClose: () => void;
  onSaved: (name: string) => void;
}) {
  const [d, setD] = useState(initial),
    [error, setError] = useState("");
  const set = (change: Partial<DestinationInput>) => setD({ ...d, ...change });
  const toggle = (list: string[], v: string, on: boolean) =>
    on ? [...list, v] : list.filter((x) => x !== v);
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(
        id ? `/audit/destinations/${id}` : "/audit/destinations",
        id ? "PUT" : "POST",
        d,
      );
      onSaved(d.name);
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={id ? "Edit Destination" : "Add Destination"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={d.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Kind">
            <select
              value={d.kind}
              onChange={(e) =>
                set(
                  e.target.value === "http"
                    ? { kind: "http", format: "json", transport: "" }
                    : { kind: "syslog", format: "rfc5424", transport: "tls" },
                )
              }
            >
              <option value="syslog">Syslog server</option>
              <option value="http">HTTP collector (SIEM)</option>
            </select>
          </Field>
          <Field
            helpDoc="settings.audit"
            label={d.kind === "syslog" ? "Server (host:port)" : "URL"}
            hint={
              d.kind === "syslog"
                ? "Such as logs.example.com:6514"
                : "Such as https://splunk.example.com:8088/services/collector/raw"
            }
          >
            <input
              value={d.address}
              onChange={(e) => set({ address: e.target.value })}
            />
          </Field>
          {d.kind === "syslog" ? (
            <>
              <Field label="Transport">
                <select
                  value={d.transport}
                  onChange={(e) => set({ transport: e.target.value })}
                >
                  <option value="tls">TLS</option>
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                </select>
              </Field>
              <Field label="Format">
                <select
                  value={d.format}
                  onChange={(e) => set({ format: e.target.value })}
                >
                  <option value="rfc5424">RFC 5424 with JSON</option>
                  <option value="cef">CEF (ArcSight)</option>
                  <option value="json">JSON</option>
                </select>
              </Field>
            </>
          ) : (
            <>
              <Field label="Format">
                <select
                  value={d.format}
                  onChange={(e) => set({ format: e.target.value })}
                >
                  <option value="json">JSON lines</option>
                  <option value="splunk">Splunk HTTP Event Collector</option>
                </select>
              </Field>
              <Field label="Header Name" hint="Such as Authorization">
                <input
                  value={d.headerName}
                  onChange={(e) => set({ headerName: e.target.value })}
                />
              </Field>
              <Field
                helpDoc="settings.audit"
                label="Header Value"
                hint={id ? "Leave empty to keep the saved value" : "Write-only"}
              >
                <input
                  type="password"
                  autoComplete="off"
                  value={d.headerValue}
                  onChange={(e) => set({ headerValue: e.target.value })}
                />
              </Field>
            </>
          )}
          <Field
            label="Certificate Authority (PEM)"
            hint="Empty uses the system's trusted authorities"
          >
            <textarea
              rows={3}
              value={d.ca}
              onChange={(e) => set({ ca: e.target.value })}
            />
          </Field>
        </div>
        <fieldset>
          <legend>Send</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={d.sources.includes("audit")}
              onChange={(e) =>
                set({ sources: toggle(d.sources, "audit", e.target.checked) })
              }
            />
            The audit trail
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={d.sources.includes("service")}
              onChange={(e) =>
                set({ sources: toggle(d.sources, "service", e.target.checked) })
              }
            />
            Core and worker logs
          </label>
        </fieldset>
        <fieldset>
          <legend>Categories (none selected sends all)</legend>
          {categories.map((c) => (
            <label className="check" key={c}>
              <input
                type="checkbox"
                checked={d.categories.includes(c)}
                onChange={(e) =>
                  set({ categories: toggle(d.categories, c, e.target.checked) })
                }
              />
              {c}
            </label>
          ))}
        </fieldset>
        <label className="check">
          <input
            type="checkbox"
            checked={d.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          Enabled
        </label>
        {!id && (
          <label className="check">
            <input
              type="checkbox"
              checked={d.backfill}
              onChange={(e) => set({ backfill: e.target.checked })}
            />
            Also send the existing history
          </label>
        )}
        {id && d.kind === "http" && (
          <label className="check">
            <input
              type="checkbox"
              checked={d.clearHeader}
              onChange={(e) => set({ clearHeader: e.target.checked })}
            />
            Remove the saved header value
          </label>
        )}
        <div className="button-row">
          <button className="primary" type="submit">
            Save Destination
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
