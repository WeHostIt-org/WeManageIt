// Hunt (docs/HUNTING.md), Security analytics phase SA5: ad hoc queries
// over the security events, traffic, audit trail, file changes and logs
// that Detections read, on the Servers the reader may read, with counts
// over time against the period before, the most common values of chosen
// fields, pivots, exports, saved queries and a draft rule made from a
// hunt. Hunting only reads: nothing here changes a Server.
import { useCallback, useEffect, useState } from "react";
import { Download, Play, Save, Shield } from "lucide-react";
import { api, message, type Environment, type User } from "../../lib/api";
import { formatDateTime, formatTime } from "../../lib/datetime";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { MetricStrip, Panel, Status } from "../../components/workspace";
import BarChart from "../../components/BarChart";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import FlowReplay from "./FlowReplay";
import {
  sourceLabel,
  sources,
  type Source,
  type SourceFields,
} from "../detections/model";
import {
  andWhere,
  columns,
  comparison,
  draftKey,
  emptyHunt,
  hourChoices,
  huntProblems,
  pivotsOf,
  queryInput,
  queryToRule,
  quote,
  type EvidenceRecord,
  type HuntQuery,
  type HuntResult,
  type HuntRun,
} from "./model";
import "./hunt.css";
import { titleCase } from "../../lib/workspaces";

function SaveDialog({
  hunt,
  editing,
  canShare,
  onClose,
  onSaved,
}: {
  hunt: HuntRun;
  editing: HuntQuery | null;
  canShare: boolean;
  onClose: () => void;
  onSaved: (q: HuntQuery) => void;
}) {
  const [name, setName] = useState(editing?.name ?? ""),
    [description, setDescription] = useState(editing?.description ?? ""),
    [shared, setShared] = useState(editing?.shared ?? false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    try {
      const input = queryInput(
        hunt,
        name,
        description,
        shared,
        editing?.version,
      );
      const q = editing
        ? await api<HuntQuery>(`/hunt/queries/${editing.id}`, "PUT", input)
        : await api<HuntQuery>("/hunt/queries", "POST", input);
      onSaved(q);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={editing ? "Save Changes to the Query" : "Save Query"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <Field label="Name" required>
          <input
            value={name}
            maxLength={200}
            onChange={(e) => setName(e.target.value)}
            autoFocus
          />
        </Field>
        <Field label="Description" hint="Optional. What the query looks for.">
          <textarea
            rows={3}
            maxLength={2000}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={shared}
            disabled={!canShare && !editing?.shared}
            onChange={(e) => setShared(e.target.checked)}
          />{" "}
          Share with Everyone Who Hunts
          <small className="help-text">
            {canShare || editing?.shared
              ? "It runs over each reader's own Servers."
              : "Sharing needs the Detection Rules right or an administrator."}
          </small>
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !name.trim()}
          >
            {busy ? "Saving…" : "Save Query"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function RecordDialog({
  source,
  record,
  canAudit,
  onClose,
  onFilter,
  onHunt,
}: {
  source: Source;
  record: EvidenceRecord;
  canAudit: boolean;
  onClose: () => void;
  onFilter: (test: string) => void;
  onHunt: (source: Source, where: string) => void;
}) {
  const pivots = pivotsOf(source, record.fields, canAudit);
  const keys = Object.keys(record.fields).sort();
  return (
    <Modal title={record.title || "Record"} onClose={onClose} medium>
      <p className="muted">
        {formatDateTime(record.at)}
        {record.server ? ` · ${record.server}` : ""}
      </p>
      {pivots.length > 0 && (
        <Panel title="Pivot">
          <ul className="plain-list hunt-pivots">
            {pivots.map((p) => (
              <li key={p.field + p.value}>
                <span>
                  <strong>{p.field}</strong> <code>{p.value}</code>
                </span>
                <span className="row-actions">
                  <button
                    type="button"
                    onClick={() => onFilter(`${p.field} = ${quote(p.value)}`)}
                  >
                    Only This
                  </button>
                  <button
                    type="button"
                    onClick={() =>
                      onFilter(`not ${p.field} = ${quote(p.value)}`)
                    }
                  >
                    Leave Out
                  </button>
                  {p.elsewhere.map((o) => (
                    <button
                      type="button"
                      key={o.source}
                      onClick={() => onHunt(o.source, o.where)}
                    >
                      Hunt in {sourceLabel(o.source)}
                    </button>
                  ))}
                </span>
              </li>
            ))}
          </ul>
        </Panel>
      )}
      <div className="table-scroll">
        <table aria-label="Record fields">
          <tbody>
            {keys.map((k) => (
              <tr key={k}>
                <th scope="row">{k}</th>
                <td className="hunt-value">{record.fields[k]}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}

function Results({
  hunt,
  result,
  onOpen,
  onFilter,
}: {
  hunt: HuntRun;
  result: HuntResult;
  onOpen: (r: EvidenceRecord) => void;
  onFilter: (test: string) => void;
}) {
  const cols = columns(result.records);
  const cats = result.buckets.map((b) =>
    formatTime(b.at, { hour: "2-digit", minute: "2-digit" }),
  );
  return (
    <>
      <MetricStrip
        label="Hunt"
        items={[
          { label: "Matches", value: result.matched.toLocaleString() },
          {
            label: "Records Read",
            value: result.scanned.toLocaleString(),
            detail: result.more ? "the most a hunt reads" : undefined,
          },
          { label: "Took", value: `${(result.tookMs / 1000).toFixed(1)} s` },
        ]}
      />
      {result.more && (
        <p className="notice warning" role="status">
          The period has more records than a hunt reads (200,000), so counts are
          of the newest records read. Hunt over fewer hours, one Server or a
          narrower condition.
        </p>
      )}
      {result.note && <p className="muted">{result.note}</p>}
      <Panel
        title="Over Time"
        meta={`${formatDateTime(result.from)} to ${formatDateTime(result.to)}`}
      >
        {result.compared && <p className="panel-text">{comparison(result)}</p>}
        <BarChart
          label={
            result.compared
              ? "Matches over time, against the period before"
              : "Matches over time"
          }
          at={result.to}
          categories={cats}
          series={[
            { label: "Matches", values: result.buckets.map((b) => b.count) },
            ...(result.compared
              ? [
                  {
                    label: "Period before",
                    values: result.buckets.map((b) => b.previous),
                  },
                ]
              : []),
          ]}
        />
      </Panel>
      {result.facets.length > 0 && (
        <div className="hunt-facets">
          {result.facets.map((f) => (
            <Panel key={f.field} title={`Top ${f.field}`}>
              {f.values.length === 0 ? (
                <p className="panel-text">No values.</p>
              ) : (
                <table aria-label={`Most common values of ${f.field}`}>
                  <thead>
                    <tr>
                      <th>Value</th>
                      <th>Matches</th>
                    </tr>
                  </thead>
                  <tbody>
                    {f.values.map((v) => (
                      <tr key={v.value}>
                        <td className="hunt-value">
                          <button
                            type="button"
                            className="link-button"
                            onClick={() =>
                              onFilter(`${f.field} = ${quote(v.value)}`)
                            }
                            aria-label={`Only ${f.field} ${v.value}`}
                          >
                            {v.value}
                          </button>
                        </td>
                        <td>{v.count.toLocaleString()}</td>
                      </tr>
                    ))}
                    {f.others > 0 && (
                      <tr>
                        <td className="muted">Other values</td>
                        <td>{f.others.toLocaleString()}</td>
                      </tr>
                    )}
                  </tbody>
                </table>
              )}
            </Panel>
          ))}
        </div>
      )}
      <Panel
        title="Matches"
        meta={
          result.records.length < result.matched
            ? `Newest ${result.records.length} of ${result.matched.toLocaleString()}`
            : undefined
        }
        flush
      >
        {result.records.length === 0 ? (
          <p className="panel-text">
            Nothing matched in {sourceLabel(hunt.source).toLowerCase()} over
            this period.
          </p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Matching records">
              <thead>
                <tr>
                  <th>Time</th>
                  <th>Server</th>
                  {cols.map((c) => (
                    <th key={c}>{titleCase(c)}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {result.records.map((r) => (
                  <tr key={r.key}>
                    <td>
                      <button
                        type="button"
                        className="link-button row-link"
                        onClick={() => onOpen(r)}
                      >
                        {formatDateTime(r.at)}
                      </button>
                    </td>
                    <td>{r.server || <span className="muted">None</span>}</td>
                    {cols.map((c) => (
                      <td key={c} className="hunt-value">
                        {r.fields[c] ?? ""}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </>
  );
}

async function exportHunt(hunt: HuntRun, format: "csv" | "json") {
  const response = await fetch(`/api/hunt/export?format=${format}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: JSON.stringify(hunt),
  });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || "The export failed");
  }
  const blob = await response.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `hunt-${hunt.source}.${format}`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export default function HuntPage({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [hunt, setHunt] = useState<HuntRun>(() => emptyHunt()),
    [fields, setFields] = useState<SourceFields[] | null>(null),
    [servers, setServers] = useState<Environment[]>([]),
    [queries, setQueries] = useState<HuntQuery[] | null>(null),
    [canShare, setCanShare] = useState(admin),
    [result, setResult] = useState<HuntResult | null>(null),
    [ran, setRan] = useState<HuntRun | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [open, setOpen] = useState<EvidenceRecord | null>(null),
    [saving, setSaving] = useState(false),
    [editing, setEditing] = useState<HuntQuery | null>(null);
  const loadQueries = useCallback(() => {
    api<HuntQuery[]>("/hunt/queries")
      .then(setQueries)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    api<SourceFields[]>("/detections/fields")
      .then(setFields)
      .catch(() => setFields([]));
    api<Environment[]>("/environments")
      .then(setServers)
      .catch(() => setServers([]));
    api<{ canManage: boolean }>("/detections")
      .then((o) => setCanShare(admin || o.canManage))
      .catch(() => {});
    loadQueries();
  }, [admin, loadQueries]);
  const choices = sources.filter((s) => s !== "audit" || admin);
  const srcFields =
    fields?.find((f) => f.source === hunt.source)?.fields.map((f) => f.name) ??
    [];
  const problems = huntProblems(hunt, fields ?? []);
  const run = useCallback(async (h: HuntRun) => {
    setBusy(true);
    try {
      setResult(await api<HuntResult>("/hunt/run", "POST", h));
      setRan(h);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }, []);
  const filter = (test: string) => {
    const h = { ...hunt, where: andWhere(hunt.where, test) };
    setOpen(null);
    setHunt(h);
    void run(h);
  };
  const huntIn = (source: Source, where: string) => {
    const h = {
      ...emptyHunt(source),
      hours: hunt.hours,
      server: hunt.server,
      where,
    };
    setOpen(null);
    setEditing(null);
    setHunt(h);
    void run(h);
  };
  const toRule = () => {
    sessionStorage.setItem(
      draftKey,
      JSON.stringify(queryToRule(ran ?? hunt, editing?.name ?? "")),
    );
    location.hash = "#Detections?tab=rules&draft=hunt";
  };
  async function remove(q: HuntQuery) {
    const ok = await confirmAction({
      title: `Delete “${q.name}”?`,
      body: q.shared
        ? "Everyone it is shared with loses it too. The hunts it ran are not affected."
        : "The query is deleted. The hunts it ran are not affected.",
      confirmLabel: "Delete Query",
      danger: true,
    });
    if (!ok) return;
    try {
      await api(`/hunt/queries/${q.id}`, "DELETE");
      if (editing?.id === q.id) setEditing(null);
      loadQueries();
    } catch (e) {
      setError(message(e));
    }
  }
  const pick = (q: HuntQuery) => {
    const h: HuntRun = {
      source: q.source,
      where: q.where,
      hours: q.hours,
      server: q.server,
      facets: q.facets,
      compare: false,
    };
    setEditing(q.canEdit ? q : null);
    setHunt(h);
    void run(h);
  };
  const setFacet = (i: number, name: string) => {
    const f = [...hunt.facets];
    if (name) f[i] = name;
    else f.splice(i, 1);
    setHunt({ ...hunt, facets: f.filter(Boolean) });
  };
  return (
    <>
      <SectionTitle
        helpDoc="hunting"
        eyebrow="SECURITY"
        title="Hunt"
        description="Search the security events, traffic, audit trail, file changes and logs that Detections read, on the Servers you can read. Count, compare, pivot, export, and turn a hunt into a rule. Hunting only reads."
      />
      <ErrorBox error={error} />
      <div className="hunt-layout">
        <div>
          <Panel title="Query">
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void run(hunt);
              }}
            >
              <div className="form-grid">
                <Field label="Source">
                  <select
                    value={hunt.source}
                    onChange={(e) => {
                      setEditing(null);
                      setHunt({
                        ...hunt,
                        source: e.target.value as Source,
                        facets: [],
                      });
                    }}
                  >
                    {choices.map((s) => (
                      <option key={s} value={s}>
                        {sourceLabel(s)}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label="Period">
                  <select
                    value={hunt.hours}
                    onChange={(e) =>
                      setHunt({ ...hunt, hours: Number(e.target.value) })
                    }
                  >
                    {hourChoices.map((c) => (
                      <option key={c.hours} value={c.hours}>
                        {c.label}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label="Server">
                  <select
                    value={hunt.server}
                    onChange={(e) =>
                      setHunt({ ...hunt, server: e.target.value })
                    }
                  >
                    <option value="">Every Server You Can Read</option>
                    {servers.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                      </option>
                    ))}
                  </select>
                </Field>
              </div>
              <Field
                label="Condition"
                hint={`The rules' language, such as action = "auth_failed" and port < 1024. Empty matches everything.`}
              >
                <textarea
                  rows={3}
                  spellCheck={false}
                  value={hunt.where}
                  onChange={(e) => setHunt({ ...hunt, where: e.target.value })}
                />
              </Field>
              <fieldset className="hunt-facet-pick">
                <legend>Count the Most Common Values Of</legend>
                {[0, 1, 2].map((i) => (
                  <select
                    key={i}
                    aria-label={`Field ${i + 1} to count`}
                    value={hunt.facets[i] ?? ""}
                    disabled={i > hunt.facets.length}
                    onChange={(e) => setFacet(i, e.target.value)}
                  >
                    <option value="">
                      {i === 0 && hunt.facets.length === 0 ? "Default" : "None"}
                    </option>
                    {srcFields.map((f) => (
                      <option key={f} value={f}>
                        {f}
                      </option>
                    ))}
                  </select>
                ))}
              </fieldset>
              <label className="check">
                <input
                  type="checkbox"
                  checked={hunt.compare}
                  onChange={(e) =>
                    setHunt({ ...hunt, compare: e.target.checked })
                  }
                />{" "}
                Compare with the Period Before
              </label>
              {problems.length > 0 && (
                <ul className="notice warning plain-list" role="status">
                  {problems.map((p) => (
                    <li key={p}>{p}</li>
                  ))}
                </ul>
              )}
              <div className="form-actions">
                <button
                  type="submit"
                  className="primary"
                  disabled={busy || problems.length > 0}
                >
                  <Play size={16} aria-hidden="true" />{" "}
                  {busy ? "Hunting…" : "Hunt"}
                </button>
                <button type="button" onClick={() => setSaving(true)}>
                  <Save size={16} aria-hidden="true" />{" "}
                  {editing ? "Save Changes" : "Save Query"}
                </button>
                {editing && (
                  <button
                    type="button"
                    onClick={() => {
                      setEditing(null);
                      setSaving(true);
                    }}
                  >
                    Save as New
                  </button>
                )}
              </div>
            </form>
          </Panel>
          {busy && !result && (
            <LoadingPlaceholder label="Hunting…" kind="overview" />
          )}
          {result && ran && (
            <>
              <div className="toolbar" role="group" aria-label="Hunt results">
                <span aria-live="polite">
                  <Status tone="neutral">
                    {result.matched.toLocaleString()} matches in{" "}
                    {sourceLabel(ran.source).toLowerCase()}
                  </Status>
                </span>
                <button
                  type="button"
                  onClick={() =>
                    exportHunt(ran, "csv").catch((e) => setError(message(e)))
                  }
                >
                  <Download size={16} aria-hidden="true" /> Export CSV
                </button>
                <button
                  type="button"
                  onClick={() =>
                    exportHunt(ran, "json").catch((e) => setError(message(e)))
                  }
                >
                  <Download size={16} aria-hidden="true" /> Export JSON
                </button>
                <button type="button" onClick={toRule}>
                  <Shield size={16} aria-hidden="true" /> Make a Rule
                </button>
                <HelpTip as="span" doc="hunting">
                  Make a Rule opens a draft detection rule with this source and
                  condition. Exports hold up to 10,000 matches and are audited.
                </HelpTip>
              </div>
              <Results
                hunt={ran}
                result={result}
                onOpen={setOpen}
                onFilter={filter}
              />
            </>
          )}
          {!result && !busy && (
            <Empty title="No Hunt Yet">
              Choose a source and a condition, then Hunt. Saved queries are on
              the side.
            </Empty>
          )}
        </div>
        <Panel title="Saved Queries">
          {!queries ? (
            <LoadingPlaceholder label="Loading…" kind="card" />
          ) : queries.length === 0 ? (
            <p className="panel-text">
              Save a hunt to run it again. Shared queries show here for everyone
              who hunts.
            </p>
          ) : (
            <ul className="plain-list hunt-queries">
              {queries.map((q) => (
                <li key={q.id}>
                  <button
                    type="button"
                    className="link-button"
                    onClick={() => pick(q)}
                  >
                    {q.name}
                  </button>
                  <div className="muted">
                    {sourceLabel(q.source)}
                    {q.shared ? " · Shared" : ""}
                    {!q.mine ? ` · by ${q.owner}` : ""}
                  </div>
                  {q.description && (
                    <div className="help-text">{q.description}</div>
                  )}
                  {q.canEdit && (
                    <button
                      type="button"
                      className="link-button"
                      onClick={() => void remove(q)}
                      aria-label={`Delete ${q.name}`}
                    >
                      Delete
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Panel>
      </div>
      <FlowReplay servers={servers} />
      {open && ran && (
        <RecordDialog
          source={ran.source}
          record={open}
          canAudit={admin}
          onClose={() => setOpen(null)}
          onFilter={filter}
          onHunt={huntIn}
        />
      )}
      {saving && (
        <SaveDialog
          hunt={hunt}
          editing={editing}
          canShare={canShare}
          onClose={() => setSaving(false)}
          onSaved={(q) => {
            setSaving(false);
            setEditing(q);
            loadQueries();
          }}
        />
      )}
    </>
  );
}
