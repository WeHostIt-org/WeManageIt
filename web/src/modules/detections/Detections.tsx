// Detections (docs/DETECTIONS.md), Security analytics phase SA1: rules over
// the security events, traffic, audit trail and logs WeManageIt already
// keeps, their hits, suppressions and settings. A hit raises an alert;
// nothing here bans or blocks. The overview reads again every 15 seconds
// while the page is visible and not paused.
import { useCallback, useEffect, useState } from "react";
import { Pause, Play, Plus, Upload } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { useLive } from "../../lib/live";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import BarChart from "../../components/BarChart";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { useLiveRead } from "../firewall/live";
import {
  caseModes,
  cleanDefinition,
  coverageFilter,
  coveragePercent,
  coverageText,
  emptyDefinition,
  emptyRule,
  groupText,
  hourBars,
  kindHelp,
  kindLabel,
  kinds,
  mitreURL,
  retentionKinds,
  retentionProblems,
  ruleProblems,
  severities,
  severityLabel,
  severityTone,
  sourceLabel,
  sources,
  splitList,
  stateText,
  suggestSuppression,
  suppressionHours,
  type CaseMode,
  type Coverage,
  type Detection,
  type Overview,
  type RetentionKey,
  type RetentionView,
  type Rule,
  type RuleInput,
  type RuleVersion,
  type Settings,
  type SigmaResult,
  type SourceFields,
  type Suppression,
  type TestResult,
} from "./model";
import { draftKey } from "../hunt/model";
import BehaviourTab from "./BehaviourTab";
import ScoreBasis from "../../components/ScoreBasis";
import { detectionBasis } from "./basis";
import "./coverage.css";
import { SettingScope } from "../../components/SettingsSection";
import { titleCase } from "../../lib/workspaces";

type TabId =
  | "overview"
  | "hits"
  | "behaviour"
  | "rules"
  | "coverage"
  | "settings"
  | "retention";

function tabFromHash(): TabId {
  const t = new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab");
  return t === "hits" ||
    t === "behaviour" ||
    t === "rules" ||
    t === "coverage" ||
    t === "settings" ||
    t === "retention"
    ? t
    : "overview";
}

/** statusFromHash is the hit state a link asks for. */
function statusFromHash(): string {
  const s =
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("status") ?? "";
  return ["open", "closed", "false_positive"].includes(s) ? s : "";
}

function setHash(tab: TabId) {
  history.replaceState(
    null,
    "",
    "#Detections" + (tab === "overview" ? "" : "?tab=" + tab),
  );
}

function Severity({ s }: { s: Detection["severity"] }) {
  return <Status tone={severityTone(s)}>{severityLabel(s)}</Status>;
}

function Mitre({ list }: { list: string[] }) {
  if (!list.length) return null;
  return (
    <span className="muted">
      {list.map((t, i) => (
        <span key={t}>
          {i > 0 && ", "}
          <a href={mitreURL(t)} target="_blank" rel="noreferrer">
            {t}
          </a>
        </span>
      ))}
    </span>
  );
}

function HitsTable({
  list,
  label,
  onOpen,
}: {
  list: Detection[];
  label: string;
  onOpen: (d: Detection) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label={label}>
        <thead>
          <tr>
            <th>Detected</th>
            <th>Rule</th>
            <th>Severity</th>
            <th>Server</th>
            <th>Group</th>
            <th>Count</th>
            <th>State</th>
          </tr>
        </thead>
        <tbody>
          {list.map((d) => (
            <tr key={d.id}>
              <td>
                <Ago at={d.detectedAt} />
              </td>
              <td>
                <button
                  type="button"
                  className="link-button row-link"
                  onClick={() => onOpen(d)}
                >
                  {d.ruleName}
                </button>
              </td>
              <td>
                <Severity s={d.severity} />
              </td>
              <td>{d.server || <span className="muted">No Server</span>}</td>
              <td>
                <code>{groupText(d.group) || "-"}</code>
              </td>
              <td>{d.count}</td>
              <td>
                {d.falsePositive ? (
                  <Status tone="neutral">False Positive</Status>
                ) : d.open ? (
                  <Status tone="warn">Open</Status>
                ) : (
                  <Status tone="unknown">Closed</Status>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function OverviewTab({
  data,
  onHit,
  onRules,
}: {
  data: Overview;
  onHit: (d: Detection) => void;
  onRules: () => void;
}) {
  const bars = hourBars(data.hourly);
  const active = data.rules.enabled + data.rules.tuned;
  return (
    <>
      <MetricStrip
        label="Detections"
        items={[
          {
            label: "Rules Running",
            value: active,
            detail: `${data.rules.draft} draft, ${data.rules.disabled} disabled`,
          },
          { label: "Failing Rules", value: data.rules.failing },
          { label: "Hits in 24 Hours", value: data.hits24h },
          { label: "Open Hits", value: data.open },
          { label: "False Positives in 7 Days", value: data.falsePositives7d },
        ]}
      />
      {!data.engine.enabled && (
        <div className="notice" role="status">
          The detection engine is off in the settings: no rule runs.
        </div>
      )}
      <ScoreBasis
        title="What These Counts Cover"
        basis={detectionBasis(data)}
        links={[
          { label: "Show Open Hits", href: "#Detections?tab=hits&status=open" },
          ...(data.falsePositives7d > 0
            ? [
                {
                  label: "Show False Positives",
                  href: "#Detections?tab=hits&status=false_positive",
                },
              ]
            : []),
        ]}
      />
      {active === 0 && (
        <Empty
          title="No Rules Running"
          action={
            <button type="button" onClick={onRules}>
              Open Rules
            </button>
          }
        >
          The starter rules are installed as drafts. Test one against the last
          day and enable it, or write your own.
        </Empty>
      )}
      <div className="workspace-columns">
        <Panel title="Hits per Hour" meta="Last 24 hours">
          {bars.hits.some((v) => v > 0) ? (
            <BarChart
              label="Detection hits per hour, last 24 hours"
              at={data.generatedAt}
              categories={bars.categories}
              series={[{ label: "Hits", values: bars.hits }]}
            />
          ) : (
            <p className="panel-text">No hits in the last 24 hours.</p>
          )}
        </Panel>
        <Panel title="By Severity" meta="Last 24 hours">
          <table aria-label="Hits by severity, last 24 hours">
            <thead>
              <tr>
                <th>Severity</th>
                <th>Hits</th>
              </tr>
            </thead>
            <tbody>
              {data.bySeverity.map((s) => (
                <tr key={s.severity}>
                  <td>
                    <Severity s={s.severity} />
                  </td>
                  <td>{s.hits}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Panel>
      </div>
      <div className="workspace-columns">
        <Panel title="Rules with Most Hits" meta="Last 24 hours">
          {data.topRules.length ? (
            <table aria-label="Rules with most hits, last 24 hours">
              <thead>
                <tr>
                  <th>Rule</th>
                  <th>Severity</th>
                  <th>Hits</th>
                </tr>
              </thead>
              <tbody>
                {data.topRules.map((r) => (
                  <tr key={r.id}>
                    <td>{r.name}</td>
                    <td>
                      <Severity s={r.severity} />
                    </td>
                    <td>{r.hits}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          ) : (
            <p className="panel-text">No rule matched in the last 24 hours.</p>
          )}
        </Panel>
        <Panel
          title="Engine"
          meta={
            data.engine.lastRunAt ? (
              <Ago at={data.engine.lastRunAt} prefix="Ran " />
            ) : (
              "Not run yet"
            )
          }
        >
          <p className="help-text">
            Runs enabled rules every {data.engine.intervalSeconds} seconds
            {data.engine.lastRunAt &&
              `; the last run took ${data.engine.tookMs} ms`}
            .
          </p>
          <dl className="facts">
            {data.engine.sources.map((s) => (
              <div key={s.name}>
                <dt>{sourceLabel(s.name)}</dt>
                <dd>
                  {s.available ? (
                    <Status tone="good">Available</Status>
                  ) : (
                    <Status tone="warn">Not Available</Status>
                  )}
                  {s.note && <div className="muted">{s.note}</div>}
                </dd>
              </div>
            ))}
          </dl>
        </Panel>
      </div>
      <Panel title="Latest Hits" flush={data.recent.length > 0}>
        {data.recent.length ? (
          <HitsTable list={data.recent} label="Latest hits" onOpen={onHit} />
        ) : (
          <p className="panel-text">No hits yet.</p>
        )}
      </Panel>
    </>
  );
}

function HitsTab({
  rules,
  onOpen,
  version,
}: {
  rules: Rule[];
  onOpen: (d: Detection) => void;
  version: number;
}) {
  const [list, setList] = useState<Detection[] | null>(null),
    [error, setError] = useState(""),
    [status, setStatus] = useState(statusFromHash),
    [severity, setSeverity] = useState(""),
    [rule, setRule] = useState(""),
    [more, setMore] = useState(false);
  useEffect(() => {
    const follow = () => setStatus(statusFromHash());
    addEventListener("hashchange", follow);
    return () => removeEventListener("hashchange", follow);
  }, []);
  const query = useCallback(
    (before = 0) => {
      const q = new URLSearchParams({ limit: "100" });
      if (status) q.set("status", status);
      if (severity) q.set("severity", severity);
      if (rule) q.set("rule", rule);
      if (before) q.set("before", String(before));
      return "/detections/hits?" + q.toString();
    },
    [status, severity, rule],
  );
  const load = useCallback(async () => {
    try {
      const got = await api<Detection[]>(query());
      setList(got);
      setMore(got.length === 100);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [query]);
  useEffect(() => {
    void load();
  }, [load, version]);
  async function loadMore() {
    if (!list?.length) return;
    try {
      const got = await api<Detection[]>(query(list[list.length - 1].id));
      setList([...list, ...got]);
      setMore(got.length === 100);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <div className="toolbar" role="group" aria-label="Filter hits">
        <label className="inline-field">
          State{" "}
          <select value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="">All</option>
            <option value="open">Open</option>
            <option value="closed">Closed</option>
            <option value="false_positive">False Positives</option>
          </select>
        </label>
        <label className="inline-field">
          Severity{" "}
          <select
            value={severity}
            onChange={(e) => setSeverity(e.target.value)}
          >
            <option value="">All</option>
            {severities.map((s) => (
              <option key={s} value={s}>
                {severityLabel(s)}
              </option>
            ))}
          </select>
        </label>
        <label className="inline-field">
          Rule{" "}
          <select value={rule} onChange={(e) => setRule(e.target.value)}>
            <option value="">All</option>
            {rules.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </label>
      </div>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading hits…" />
      ) : list.length === 0 ? (
        <Empty title="No Hits">
          {status || severity || rule
            ? "No hit matches these filters."
            : "Enabled rules record their hits here, on the Servers you can read."}
        </Empty>
      ) : (
        <Panel title="Hits" flush>
          <HitsTable list={list} label="Detection hits" onOpen={onOpen} />
          {more && (
            <div className="toolbar">
              <button type="button" onClick={() => void loadMore()}>
                Load More
              </button>
            </div>
          )}
        </Panel>
      )}
    </>
  );
}

function SampleTable({ samples }: { samples: Record<string, string>[] }) {
  if (!samples.length) return <p className="panel-note">No samples kept.</p>;
  const cols = Array.from(new Set(samples.flatMap((s) => Object.keys(s))))
    .filter((c) => c !== "at")
    .sort();
  return (
    <div className="table-scroll">
      <table aria-label="Sample records">
        <thead>
          <tr>
            <th>At</th>
            {cols.map((c) => (
              <th key={c}>{titleCase(c)}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {samples.map((s, i) => (
            <tr key={i}>
              <td>{s.at ? <Ago at={s.at} /> : "-"}</td>
              {cols.map((c) => (
                <td key={c}>
                  <code>{s[c] ?? ""}</code>
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function HitDialog({
  hit,
  canManage,
  onClose,
  onChanged,
  onSuppress,
}: {
  hit: Detection;
  canManage: boolean;
  onClose: () => void;
  onChanged: () => void;
  onSuppress: (ruleId: string, condition: string) => void;
}) {
  const [d, setD] = useState<Detection>(hit),
    [note, setNote] = useState(hit.falsePositiveNote ?? ""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Detection>(`/detections/hits/${hit.id}`)
      .then((full) => {
        setD(full);
        setNote(full.falsePositiveNote ?? "");
      })
      .catch((e) => setError(message(e)));
  }, [hit.id]);
  async function mark(falsePositive: boolean) {
    setBusy(true);
    try {
      setD(
        await api<Detection>(
          `/detections/hits/${d.id}/false-positive`,
          "POST",
          { falsePositive, note },
        ),
      );
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={d.ruleName} onClose={onClose} wide>
      <ErrorBox error={error} stay />
      <dl className="facts">
        <div>
          <dt>Severity</dt>
          <dd>
            <Severity s={d.severity} />
          </dd>
        </div>
        <div>
          <dt>Server</dt>
          <dd>{d.server || "No Server (administrators only)"}</dd>
        </div>
        <div>
          <dt>Group</dt>
          <dd>
            <code>{groupText(d.group) || "-"}</code>
          </dd>
        </div>
        <div>
          <dt>Matches</dt>
          <dd>
            {d.count}, from <Ago at={d.firstAt} /> to <Ago at={d.lastAt} />
          </dd>
        </div>
        <div>
          <dt>State</dt>
          <dd>
            {d.open ? (
              <Status tone="warn">Open</Status>
            ) : (
              <Status tone="unknown">Closed</Status>
            )}
            {d.falsePositive && (
              <>
                {" "}
                <Status tone="neutral">False Positive</Status>
                {d.falsePositiveBy && (
                  <span className="muted"> marked by {d.falsePositiveBy}</span>
                )}
              </>
            )}
          </dd>
        </div>
        {d.mitre.length > 0 && (
          <div>
            <dt>MITRE ATT&amp;CK</dt>
            <dd>
              <Mitre list={d.mitre} />
            </dd>
          </div>
        )}
      </dl>
      {d.truncated && (
        <p className="help-text">
          Addresses are shown as their /24 or /48 network: they are older than
          the firewall's full-address period.
        </p>
      )}
      <h3>Samples</h3>
      <SampleTable samples={d.samples ?? []} />
      <div className="form-actions">
        <a className="button" href={`#Cases?from=detection&id=${d.id}`}>
          Open Case
        </a>
        <a className="button" href={`#Cases?from=detection&id=${d.id}&add=1`}>
          Add to Case
        </a>
      </div>
      {canManage && (
        <>
          <h3>Tuning</h3>
          <Field
            label="Note"
            hint="Why this is, or is not, a false positive. At most 500 characters."
          >
            <textarea
              rows={2}
              maxLength={500}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            {d.falsePositive ? (
              <button
                type="button"
                disabled={busy}
                onClick={() => void mark(false)}
              >
                Not a False Positive
              </button>
            ) : (
              <button
                type="button"
                disabled={busy}
                onClick={() => void mark(true)}
              >
                Mark False Positive
              </button>
            )}
            <button
              type="button"
              onClick={() => onSuppress(d.ruleId, suggestSuppression(d.group))}
            >
              Suppress Similar
            </button>
            <button type="button" onClick={onClose}>
              Close
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

function SuppressionDialog({
  ruleId,
  condition,
  onClose,
  onSaved,
}: {
  ruleId: string;
  condition: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [cond, setCond] = useState(condition),
    [reason, setReason] = useState(""),
    [hours, setHours] = useState(168),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    try {
      await api<Suppression>(
        `/detections/rules/${ruleId}/suppressions`,
        "POST",
        { condition: cond, reason, hours },
      );
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Suppress Matches" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <p className="help-text">
          Records meeting the condition are kept out of this rule until the
          suppression ends. Each one kept out is counted.
        </p>
        <ErrorBox error={error} />
        <Field
          label="Condition"
          required
          hint="In the detection language, such as srcIp in (203.0.113.0/24) and port = 22."
          helpDoc="detections"
        >
          <textarea
            rows={3}
            value={cond}
            onChange={(e) => setCond(e.target.value)}
            spellCheck={false}
            required
          />
        </Field>
        <Field label="Reason" required hint="At most 500 characters.">
          <input
            value={reason}
            maxLength={500}
            onChange={(e) => setReason(e.target.value)}
            required
          />
        </Field>
        <Field label="Lasts">
          <select
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            {suppressionHours.map((h) => (
              <option key={h.hours} value={h.hours}>
                {h.label}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="submit" className="primary" disabled={busy}>
            Add Suppression
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function TestPanel({ input, ruleId }: { input: RuleInput; ruleId?: string }) {
  const [hours, setHours] = useState(24),
    [res, setRes] = useState<TestResult | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run() {
    setBusy(true);
    setError("");
    try {
      setRes(
        await api<TestResult>("/detections/test", "POST", {
          definition: cleanDefinition(input.definition),
          hours,
          ruleId,
        }),
      );
    } catch (e) {
      setRes(null);
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section aria-label="Test the rule">
      <h3>Test</h3>
      <div className="toolbar">
        <label className="inline-field">
          Over the last{" "}
          <select
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            {[1, 6, 24, 72, 168].map((h) => (
              <option key={h} value={h}>
                {h === 1 ? "1 hour" : `${h} hours`}
              </option>
            ))}
          </select>
        </label>
        <button type="button" disabled={busy} onClick={() => void run()}>
          {busy ? "Testing…" : "Test Rule"}
        </button>
      </div>
      <ErrorBox error={error} stay />
      {res && (
        <div aria-live="polite">
          <p>
            Read {res.scanned.toLocaleString()} records,{" "}
            {res.matched.toLocaleString()} matched the condition,{" "}
            {res.totalHits.toLocaleString()} hit
            {res.totalHits === 1 ? "" : "s"} in {res.tookMs} ms.
            {res.suppressed > 0 && ` ${res.suppressed} were suppressed.`}
          </p>
          {res.truncated && (
            <p className="muted">
              The period held more than 200,000 records; the latest were left
              out. Test fewer hours or narrow the condition.
            </p>
          )}
          {res.note && <p className="muted">{res.note}</p>}
          {res.hits.length > 0 && (
            <div className="table-scroll">
              <table aria-label="Hits the rule would have recorded">
                <thead>
                  <tr>
                    <th>From</th>
                    <th>To</th>
                    <th>Server</th>
                    <th>Group</th>
                    <th>Count</th>
                  </tr>
                </thead>
                <tbody>
                  {res.hits.map((h, i) => (
                    <tr key={i}>
                      <td>
                        <Ago at={h.first} />
                      </td>
                      <td>
                        <Ago at={h.last} />
                      </td>
                      <td>{h.server || "No Server"}</td>
                      <td>
                        <code>{groupText(h.group) || "-"}</code>
                      </td>
                      <td>{h.count}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </section>
  );
}

function FieldList({ fields }: { fields: SourceFields | undefined }) {
  if (!fields) return null;
  return (
    <details className="help-text">
      <summary>Fields of {sourceLabel(fields.source)}</summary>
      <ul className="plain-list">
        {fields.fields.map((f) => (
          <li key={f.name}>
            <code>{f.name}</code> ({f.type}): {f.label}
          </li>
        ))}
        {fields.source === "logs" && (
          <li>
            <code>label.&lt;name&gt;</code> (text): a log label
          </li>
        )}
      </ul>
    </details>
  );
}

function RuleEditor({
  rule,
  start,
  canAudit,
  fields,
  onClose,
  onSaved,
  onSuppress,
}: {
  rule?: Rule;
  start?: RuleInput;
  canAudit: boolean;
  fields: SourceFields[];
  onClose: () => void;
  onSaved: () => void;
  onSuppress: (ruleId: string, condition: string) => void;
}) {
  const [r, setR] = useState<RuleInput>(() =>
    rule ? { ...rule } : (start ?? emptyRule()),
  );
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [sups, setSups] = useState<Suppression[]>([]),
    [versions, setVersions] = useState<RuleVersion[]>([]);
  const d = r.definition;
  const setD = (p: Partial<RuleInput["definition"]>) =>
    setR({ ...r, definition: { ...d, ...p } });
  const loadSide = useCallback(async () => {
    if (!rule) return;
    try {
      const [s, v] = await Promise.all([
        api<Suppression[]>(`/detections/rules/${rule.id}/suppressions`),
        api<RuleVersion[]>(`/detections/rules/${rule.id}/versions`),
      ]);
      setSups(s);
      setVersions(v);
    } catch (e) {
      setError(message(e));
    }
  }, [rule]);
  useEffect(() => {
    void loadSide();
  }, [loadSide]);
  const problems = ruleProblems(r);
  async function save() {
    if (problems.length) {
      setError(problems.join(" "));
      return;
    }
    setBusy(true);
    try {
      const body = { ...r, definition: cleanDefinition(d) };
      if (rule) await api<Rule>(`/detections/rules/${rule.id}`, "PUT", body);
      else await api<Rule>("/detections/rules", "POST", body);
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function end(s: Suppression) {
    const ok = await confirmAction({
      title: "End Suppression",
      body: `Matches of "${s.condition}" count for this rule again.`,
      confirmLabel: "End Suppression",
    });
    if (!ok) return;
    try {
      await api(`/detections/suppressions/${s.id}/end`, "POST");
      await loadSide();
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  const fieldsOf = fields.find((f) => f.source === d.source);
  const auditLocked = d.source === "audit" && !canAudit;
  return (
    <Modal
      title={rule ? rule.name : "New Detection Rule"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        {rule?.origin === "sigma" && (
          <p className="help-text">
            Imported from Sigma
            {rule.author && `, by ${rule.author}`}
            {rule.license && ` (${rule.license})`}
            {rule.sigmaId && `, rule ${rule.sigmaId}`}.
          </p>
        )}
        {auditLocked && (
          <p className="help-text">
            Rules over the audit trail are changed by administrators.
          </p>
        )}
        <div className="form-grid">
          <Field label="Name" required>
            <input
              value={r.name}
              maxLength={200}
              onChange={(e) => setR({ ...r, name: e.target.value })}
              required
            />
          </Field>
          <Field label="Severity">
            <select
              value={r.severity}
              onChange={(e) =>
                setR({
                  ...r,
                  severity: e.target.value as RuleInput["severity"],
                })
              }
            >
              {severities.map((s) => (
                <option key={s} value={s}>
                  {severityLabel(s)}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Source"
            hint="What the rule reads. Nothing new is collected."
          >
            <select
              value={d.source}
              onChange={(e) =>
                setD({
                  source: e.target.value as RuleInput["definition"]["source"],
                })
              }
            >
              {sources
                .filter(
                  (s) => s !== "audit" || canAudit || d.source === "audit",
                )
                .map((s) => (
                  <option key={s} value={s}>
                    {sourceLabel(s)}
                    {fields.find((f) => f.source === s)?.available === false
                      ? " (not available here)"
                      : ""}
                  </option>
                ))}
            </select>
          </Field>
          <Field label="Kind" hint={kindHelp(d.kind)} keepHint>
            <select
              value={d.kind}
              onChange={(e) =>
                setD({
                  kind: e.target.value as RuleInput["definition"]["kind"],
                })
              }
            >
              {kinds.map((k) => (
                <option key={k} value={k}>
                  {kindLabel(k)}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field
          label="Condition"
          hint='Such as source = "pangolin" and action = "auth_failed". Empty matches every record.'
          helpDoc="detections"
        >
          <textarea
            rows={4}
            value={d.where}
            spellCheck={false}
            onChange={(e) => setD({ where: e.target.value })}
          />
        </Field>
        <FieldList fields={fieldsOf} />
        <div className="form-grid">
          <Field
            label="Group By"
            hint="Up to 4 fields, comma separated. Hits are always kept per Server."
          >
            <input
              value={d.groupBy.join(", ")}
              onChange={(e) => setD({ groupBy: splitList(e.target.value) })}
            />
          </Field>
          <Field
            label="Window (Minutes)"
            hint="1 to 1,440. Thresholds count within it; a hit stays open while it keeps matching."
          >
            <input
              type="number"
              min={1}
              max={1440}
              value={d.windowMinutes}
              onChange={(e) =>
                setD({ windowMinutes: Math.round(Number(e.target.value) || 0) })
              }
            />
          </Field>
        </div>
        {d.kind === "threshold" && (
          <fieldset>
            <legend>Counts (All Must Be Reached)</legend>
            {d.thresholds.map((t, i) => (
              <div className="form-grid" key={i}>
                <Field
                  label={`Count ${i + 1} Condition`}
                  hint="On top of the rule's condition; empty counts every match."
                >
                  <input
                    value={t.where}
                    spellCheck={false}
                    onChange={(e) => {
                      const next = [...d.thresholds];
                      next[i] = { ...t, where: e.target.value };
                      setD({ thresholds: next });
                    }}
                  />
                </Field>
                <Field label="At Least">
                  <input
                    type="number"
                    min={1}
                    value={t.min}
                    onChange={(e) => {
                      const next = [...d.thresholds];
                      next[i] = {
                        ...t,
                        min: Math.round(Number(e.target.value) || 0),
                      };
                      setD({ thresholds: next });
                    }}
                  />
                </Field>
                <Field
                  label="Distinct Values Of"
                  hint="Optional: count different values of this field instead."
                >
                  <input
                    value={t.distinct ?? ""}
                    onChange={(e) => {
                      const next = [...d.thresholds];
                      next[i] = { ...t, distinct: e.target.value.trim() };
                      setD({ thresholds: next });
                    }}
                  />
                </Field>
                {d.thresholds.length > 1 && (
                  <button
                    type="button"

                    onClick={() =>
                      setD({
                        thresholds: d.thresholds.filter((_, j) => j !== i),
                      })
                    }
                  >
                    Remove Count {i + 1}
                  </button>
                )}
              </div>
            ))}
            {d.thresholds.length < 4 && (
              <button
                type="button"

                onClick={() =>
                  setD({ thresholds: [...d.thresholds, { where: "", min: 1 }] })
                }
              >
                Add Count
              </button>
            )}
          </fieldset>
        )}
        {d.kind === "new_value" && (
          <div className="form-grid">
            <Field
              label="New Values Of"
              required
              hint="1 to 3 fields, comma separated."
            >
              <input
                value={d.newFields.join(", ")}
                onChange={(e) => setD({ newFields: splitList(e.target.value) })}
              />
            </Field>
            <Field
              label="Baseline (Days)"
              hint="1 to 90. Values seen within it are not new."
            >
              <input
                type="number"
                min={1}
                max={90}
                value={d.baselineDays}
                onChange={(e) =>
                  setD({
                    baselineDays: Math.round(Number(e.target.value) || 0),
                  })
                }
              />
            </Field>
          </div>
        )}
        <div className="form-grid">
          <Field
            label="Tags"
            hint="Comma separated. attack.t1110 links MITRE ATT&CK technique T1110."
          >
            <input
              value={r.tags.join(", ")}
              onChange={(e) => setR({ ...r, tags: splitList(e.target.value) })}
            />
          </Field>
          <Field label="References" hint="Links, comma separated.">
            <input
              value={r.references.join(", ")}
              onChange={(e) =>
                setR({ ...r, references: splitList(e.target.value) })
              }
            />
          </Field>
        </div>
        <Field label="Description">
          <textarea
            rows={2}
            value={r.description}
            onChange={(e) => setR({ ...r, description: e.target.value })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={r.alert}
            onChange={(e) => setR({ ...r, alert: e.target.checked })}
          />{" "}
          Raise an Alert for Each New Hit
        </label>
        <Field label="Case" hint="Turn hits into security Cases.">
          <select
            value={r.case ?? "none"}
            onChange={(e) => setR({ ...r, case: e.target.value as CaseMode })}
          >
            {caseModes.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        {!rule && (
          <label className="check">
            <input
              type="checkbox"
              checked={r.status === "enabled"}
              onChange={(e) =>
                setR({ ...r, status: e.target.checked ? "enabled" : "draft" })
              }
            />{" "}
            Enable When Saved
          </label>
        )}
        <TestPanel input={r} ruleId={rule?.id} />
        <div className="form-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || auditLocked}
          >
            {rule ? "Save Rule" : "Create Rule"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
      {rule && (
        <>
          <h3>Suppressions</h3>
          {sups.length ? (
            <div className="table-scroll">
              <table aria-label="Suppressions of this rule">
                <thead>
                  <tr>
                    <th>Condition</th>
                    <th>Reason</th>
                    <th>Kept Out</th>
                    <th>Ends</th>
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {sups.map((s) => (
                    <tr key={s.id}>
                      <td>
                        <code>{s.condition}</code>
                      </td>
                      <td>
                        {s.reason}
                        <div className="muted">by {s.createdBy}</div>
                      </td>
                      <td>{s.hits}</td>
                      <td>
                        {s.active ? (
                          <Ago at={s.expiresAt} />
                        ) : (
                          <Status tone="unknown">Ended</Status>
                        )}
                      </td>
                      <td>
                        {s.active && !auditLocked && (
                          <button
                            type="button"

                            onClick={() => void end(s)}
                          >
                            End
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="panel-note">No suppressions.</p>
          )}
          {!auditLocked && (
            <button
              type="button"

              onClick={() => onSuppress(rule.id, "")}
            >
              Add Suppression
            </button>
          )}
          <h3>Versions</h3>
          <ul className="plain-list">
            {versions.map((v) => (
              <li key={v.version}>
                Version {v.version}, <Ago at={v.savedAt} /> by {v.savedBy}:{" "}
                {severityLabel(v.rule.severity)}, {v.rule.status}
                {v.rule.definition.where && (
                  <>
                    {" "}
                    <code>{v.rule.definition.where}</code>
                  </>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
    </Modal>
  );
}

function SigmaDialog({
  onClose,
  onConverted,
}: {
  onClose: () => void;
  onConverted: (r: RuleInput) => void;
}) {
  const [yaml, setYaml] = useState(""),
    [res, setRes] = useState<SigmaResult | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function convert() {
    setBusy(true);
    try {
      setRes(await api<SigmaResult>("/detections/sigma", "POST", { yaml }));
      setError("");
    } catch (e) {
      setRes(null);
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Import a Sigma Rule" onClose={onClose} wide>
      <p className="help-text">
        Paste a Sigma rule. Firewall, web server, Linux and WeManageIt audit
        rules convert; process creation, Windows and correlation rules are
        refused with the reason. The rule opens as a draft to test first, and
        keeps its author and license.
      </p>
      <ErrorBox error={error} stay />
      <Field label="Sigma YAML" hint="At most 64 KiB.">
        <textarea
          rows={14}
          value={yaml}
          spellCheck={false}
          onChange={(e) => setYaml(e.target.value)}
        />
      </Field>
      {res && (
        <div aria-live="polite">
          <p>
            <strong>{res.rule.name}</strong>:{" "}
            {sourceLabel(res.rule.definition.source)},{" "}
            {kindLabel(res.rule.definition.kind)},{" "}
            {severityLabel(res.rule.severity)}.
          </p>
          <p>
            <code>{res.rule.definition.where}</code>
          </p>
          {res.warnings.length > 0 && (
            <ul className="plain-list">
              {res.warnings.map((w) => (
                <li key={w}>
                  <Status tone="warn">Note</Status> {w}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      <div className="form-actions">
        <button
          type="button"
          disabled={busy || !yaml.trim()}
          onClick={() => void convert()}
        >
          Convert
        </button>
        {res && (
          <button type="button" onClick={() => onConverted(res.rule)}>
            Open in Editor
          </button>
        )}
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
    </Modal>
  );
}

function RulesTab({
  rules,
  canManage,
  canAudit,
  onEdit,
  onNew,
  onSigma,
  onChanged,
}: {
  rules: Rule[] | null;
  canManage: boolean;
  canAudit: boolean;
  onEdit: (r: Rule) => void;
  onNew: () => void;
  onSigma: () => void;
  onChanged: () => void;
}) {
  const [error, setError] = useState("");
  async function setStatus(r: Rule, status: Rule["status"]) {
    if (status === "disabled") {
      const ok = await confirmAction({
        title: "Disable Rule",
        body: `${r.name} stops running. Its open hits close and their alerts resolve.`,
        confirmLabel: "Disable Rule",
      });
      if (!ok) return;
    }
    try {
      await api<Rule>(`/detections/rules/${r.id}/status`, "POST", {
        status,
        version: r.version,
      });
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!rules) return <LoadingPlaceholder label="Loading rules…" />;
  return (
    <>
      {canManage && (
        <div className="toolbar">
          <button type="button" onClick={onNew}>
            <Plus size={16} aria-hidden="true" /> New Rule
          </button>
          <button type="button" onClick={onSigma}>
            <Upload size={16} aria-hidden="true" /> Import Sigma
          </button>
        </div>
      )}
      <ErrorBox error={error} />
      {rules.length === 0 ? (
        <Empty title="No Rules">
          Write a rule over security events, traffic, the audit trail, file
          changes or logs, or import one from Sigma.
        </Empty>
      ) : (
        <Panel title="Rules" flush>
          <div className="table-scroll">
            <table aria-label="Detection rules">
              <thead>
                <tr>
                  <th>Rule</th>
                  <th>State</th>
                  <th>Severity</th>
                  <th>Reads</th>
                  <th>Hits 24h</th>
                  <th>Last Run</th>
                  {canManage && (
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {rules.map((r) => {
                  const st = stateText(r);
                  const locked = r.definition.source === "audit" && !canAudit;
                  return (
                    <tr key={r.id}>
                      <td>
                        <button
                          type="button"
                          className="link-button row-link"
                          onClick={() => onEdit(r)}
                        >
                          {r.name}
                        </button>
                        <div>
                          <Mitre list={r.mitre} />
                        </div>
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {r.lastError && r.status === "enabled" && (
                          <div className="muted">{r.lastError}</div>
                        )}
                        {r.suppressions > 0 && (
                          <div className="muted">
                            {r.suppressions === 1
                              ? "1 suppression"
                              : `${r.suppressions} suppressions`}
                          </div>
                        )}
                      </td>
                      <td>
                        <Status tone={severityTone(r.severity)}>
                          {severityLabel(r.severity)}
                        </Status>
                      </td>
                      <td>
                        {sourceLabel(r.definition.source)}
                        <div className="muted">
                          {kindLabel(r.definition.kind)}
                        </div>
                      </td>
                      <td>{r.hits24h}</td>
                      <td>
                        {r.lastRunAt ? (
                          <>
                            <Ago at={r.lastRunAt} />
                            <div className="muted">{r.lastTookMs} ms</div>
                          </>
                        ) : (
                          "-"
                        )}
                      </td>
                      {canManage && (
                        <td>
                          {!locked &&
                            (r.status === "enabled" ? (
                              <button
                                type="button"

                                onClick={() => void setStatus(r, "disabled")}
                              >
                                Disable
                              </button>
                            ) : (
                              <button
                                type="button"

                                onClick={() => void setStatus(r, "enabled")}
                              >
                                Enable
                              </button>
                            ))}
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </>
  );
}

function SettingsTab() {
  const [s, setS] = useState<Settings | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Settings>("/detections/settings")
      .then(setS)
      .catch((e) => setError(message(e)));
  }, []);
  if (!s)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading…" kind="card" />
    );
  async function save() {
    if (!s) return;
    setBusy(true);
    setNotice("");
    try {
      setS(await api<Settings>("/detections/settings", "PUT", s));
      setNotice("Settings saved.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const num = (v: string) => Math.round(Number(v) || 0);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <SettingScope scope="instance" value={s} />
      <Panel title="Engine">
        <div className="form-grid">
          <label className="check">
            <input
              type="checkbox"
              checked={s.enabled}
              onChange={(e) => setS({ ...s, enabled: e.target.checked })}
            />{" "}
            Run Detection Rules
            <small className="help-text">
              Off stops every rule at once. Hits already recorded stay.
            </small>
          </label>
          <Field label="Run Every (Seconds)" hint="30 to 600.">
            <input
              type="number"
              min={30}
              max={600}
              value={s.intervalSeconds}
              onChange={(e) =>
                setS({ ...s, intervalSeconds: num(e.target.value) })
              }
            />
          </Field>
          <Field
            label="Hits per Rule per Run"
            hint="1 to 1,000. A noisy rule records this many and notes the rest."
          >
            <input
              type="number"
              min={1}
              max={1000}
              value={s.maxHitsPerRun}
              onChange={(e) =>
                setS({ ...s, maxHitsPerRun: num(e.target.value) })
              }
            />
          </Field>
        </div>
        <p className="help-text">
          Addresses in hits are truncated like the firewall's events. How long
          hits are kept is under Retention.
        </p>
      </Panel>
      <div className="form-actions">
        <button type="submit" className="primary" disabled={busy}>
          Save Settings
        </button>
      </div>
    </form>
  );
}

// RetentionTab sets how long each kind of security analytics data is kept
// (docs/DETECTIONS.md#retention), for administrators.
function RetentionTab() {
  const [r, setR] = useState<RetentionView | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<RetentionView>("/detections/retention")
      .then(setR)
      .catch((e) => setError(message(e)));
  }, []);
  if (!r)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading retention…" kind="card" />
    );
  const problems = retentionProblems(r);
  async function save() {
    if (!r || problems.length) return;
    setBusy(true);
    setNotice("");
    try {
      const {
        eventDays: _e,
        fullAddressDays: _f,
        caseKeepClosedDays: _c,
        ...body
      } = r;
      setR(await api<RetentionView>("/detections/retention", "PUT", body));
      setNotice("Retention saved. The hourly upkeep applies it.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const set = (key: RetentionKey, v: number) => setR({ ...r, [key]: v });
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <Panel title="How Long Data Is Kept">
        <p className="help-text">
          Open hits and open secret findings are never removed. Security events
          are kept {r.eventDays.toLocaleString("en")} days and addresses are
          kept whole {r.fullAddressDays.toLocaleString("en")} days (firewall
          settings). Closed Cases:{" "}
          {r.caseKeepClosedDays
            ? `${r.caseKeepClosedDays.toLocaleString("en")} days`
            : "kept"}{" "}
          (Case settings).
        </p>
        <div className="form-grid">
          {retentionKinds.map((k) => {
            const follows = k.follows && r[k.key] === 0;
            return (
              <fieldset key={k.key} className="retention-kind">
                <legend>{k.label}</legend>
                {k.follows && (
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={follows}
                      onChange={(e) =>
                        set(
                          k.key,
                          e.target.checked ? 0 : Math.max(k.min, r.eventDays),
                        )
                      }
                    />{" "}
                    As Long as Security Events (
                    {r.eventDays.toLocaleString("en")} Days)
                  </label>
                )}
                {!follows && (
                  <Field
                    label="Days"
                    hint={`${k.min.toLocaleString("en")} to ${k.max.toLocaleString("en")}.`}
                  >
                    <input
                      type="number"
                      min={k.min}
                      max={k.max}
                      step={1}
                      value={r[k.key]}
                      onChange={(e) => set(k.key, Number(e.target.value))}
                    />
                  </Field>
                )}
              </fieldset>
            );
          })}
        </div>
        {problems.length > 0 && (
          <ul className="form-problems" role="alert">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        )}
      </Panel>
      <div className="form-actions">
        <button
          type="submit"
          className="primary"
          disabled={busy || problems.length > 0}
        >
          Save Retention
        </button>
      </div>
    </form>
  );
}

function CoverageTab({ version }: { version: number }) {
  const [data, setData] = useState<Coverage | null>(null),
    [error, setError] = useState(""),
    [show, setShow] = useState<"all" | "gaps" | "covered" | "hits">("all");
  useEffect(() => {
    api<Coverage>("/detections/coverage")
      .then((c) => {
        setData(c);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [version]);
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading coverage…" kind="card" />
    );
  const tactics = coverageFilter(data, show);
  return (
    <>
      <MetricStrip
        label="ATT&CK coverage"
        items={[
          {
            label: "Techniques Covered",
            value: `${data.totals.covered} of ${data.totals.techniques}`,
            detail: `${coveragePercent(data)}%, by enabled rules`,
          },
          { label: "Rules Not Enabled", value: data.totals.drafted },
          { label: "Gaps", value: data.totals.gaps },
          {
            label: "With Hits",
            value: data.totals.withHits,
            detail: "last 30 days",
          },
        ]}
      />
      <div className="toolbar" role="group" aria-label="Coverage view">
        <Field label="Show">
          <select
            value={show}
            onChange={(e) => setShow(e.target.value as typeof show)}
          >
            <option value="all">Every Technique</option>
            <option value="gaps">Gaps and Rules Not Enabled</option>
            <option value="covered">Covered</option>
            <option value="hits">With Hits in 30 Days</option>
          </select>
        </Field>
        <HelpTip as="span" doc="detections">
          Rules count toward the techniques their attack.tNNNN tags name;
          sub-techniques count toward their technique. Hits are of the Servers
          you can read.
        </HelpTip>
      </div>
      {tactics.length === 0 ? (
        <Empty title="Nothing to Show">
          No technique matches this view. Choose Every Technique to see the
          whole matrix.
        </Empty>
      ) : (
        <div className="coverage-matrix">
          {tactics.map((ta) => (
            <section
              key={ta.id}
              className="coverage-tactic"
              aria-labelledby={`tactic-${ta.id}`}
            >
              <h3 id={`tactic-${ta.id}`}>
                {ta.name}{" "}
                <span className="muted">
                  {ta.covered} of{" "}
                  {data.tactics.find((t) => t.id === ta.id)?.techniques
                    .length ?? 0}
                </span>
              </h3>
              <ul className="plain-list">
                {ta.techniques.map((t) => {
                  const st = coverageText(t);
                  return (
                    <li key={t.id} className={`coverage-cell ${t.status}`}>
                      <a
                        href={mitreURL(t.id)}
                        target="_blank"
                        rel="noreferrer"
                        className="coverage-name"
                      >
                        {t.id} {t.name}
                      </a>
                      <Status tone={st.tone}>{st.text}</Status>
                      {t.hits30d > 0 && (
                        <span className="muted">
                          {t.hits30d.toLocaleString()} hits
                        </span>
                      )}
                      {t.rules.length > 0 && (
                        <ul className="plain-list coverage-rules">
                          {t.rules.map((r) => (
                            <li key={r.id + r.tag}>
                              {r.name}
                              {r.tag !== t.id && (
                                <span className="muted"> ({r.tag})</span>
                              )}
                            </li>
                          ))}
                        </ul>
                      )}
                    </li>
                  );
                })}
              </ul>
            </section>
          ))}
        </div>
      )}
      {data.other.length > 0 && show === "all" && (
        <Panel title="Other Techniques Rules Name">
          <ul className="plain-list">
            {data.other.map((t) => (
              <li key={t.id}>
                <a href={mitreURL(t.id)} target="_blank" rel="noreferrer">
                  {t.id}
                </a>{" "}
                {t.rules.map((r) => r.name).join(", ")}
              </li>
            ))}
          </ul>
        </Panel>
      )}
      <p className="help-text">
        The matrix is the part of MITRE ATT&CK for Enterprise that can happen on
        Linux Servers, containers and WeManageIt itself. ATT&CK is a registered
        trademark of The MITRE Corporation.
      </p>
    </>
  );
}

export default function DetectionsPage({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [tab, setTab] = useState<TabId>(() => {
    const t = tabFromHash();
    return t === "settings" && !admin ? "overview" : t;
  });
  const [overview, setOverview] = useState<Overview | null>(null),
    [rules, setRules] = useState<Rule[] | null>(null),
    [fields, setFields] = useState<SourceFields[]>([]),
    [error, setError] = useState(""),
    [paused, setPaused] = useState(false),
    [version, setVersion] = useState(0),
    [hit, setHit] = useState<Detection | null>(null),
    [editing, setEditing] = useState<{ rule?: Rule; start?: RuleInput } | null>(
      null,
    ),
    [sigma, setSigma] = useState(false),
    [suppress, setSuppress] = useState<{
      ruleId: string;
      condition: string;
    } | null>(null);
  const load = useCallback(async () => {
    try {
      const [o, r] = await Promise.all([
        api<Overview>("/detections"),
        api<Rule[]>("/detections/rules"),
      ]);
      setOverview(o);
      setRules(r);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
    api<SourceFields[]>("/detections/fields")
      .then(setFields)
      .catch(() => setFields([]));
  }, [load]);
  useLive(["api:/detections"], load);
  useLiveRead(load, 15, paused || tab !== "overview");
  // A hunt's Make a Rule leaves a draft here (docs/HUNTING.md).
  useEffect(() => {
    const raw = sessionStorage.getItem(draftKey);
    if (!raw) return;
    sessionStorage.removeItem(draftKey);
    try {
      const start = JSON.parse(raw) as RuleInput;
      setEditing({ start: { ...emptyRule(), ...start, status: "draft" } });
    } catch {
      /* a draft that does not read is dropped */
    }
  }, []);
  const changed = () => {
    setVersion((v) => v + 1);
    void load();
  };
  // Links on the page, such as Show Open Hits, change the address.
  useEffect(() => {
    const follow = () => {
      if (location.hash.split("?")[0] === "#Detections") setTab(tabFromHash());
    };
    addEventListener("hashchange", follow);
    return () => removeEventListener("hashchange", follow);
  }, []);
  const choose = (t: string) => {
    setTab(t as TabId);
    setHash(t as TabId);
  };
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "hits", label: "Hits" },
    { id: "behaviour", label: "Behaviour" },
    { id: "rules", label: "Rules" },
    { id: "coverage", label: "Coverage" },
    ...(admin
      ? [
          { id: "settings", label: "Settings" },
          { id: "retention", label: "Retention" },
        ]
      : []),
  ];
  const canManage = overview?.canManage ?? false;
  const canAudit = overview?.canAudit ?? admin;
  return (
    <>
      <SectionTitle
        helpDoc="detections"
        eyebrow="SECURITY"
        title="Detections"
        description="Detection rules over the security events, traffic, audit trail, file changes and logs WeManageIt keeps. Hits raise alerts; nothing here bans or blocks."
      />
      <ErrorBox error={error} />
      <Tabs label="Detections" tabs={tabs} active={tab} onChange={choose}>
        {tab === "overview" &&
          (!overview ? (
            !error && (
              <LoadingPlaceholder label="Loading detections…" kind="overview" />
            )
          ) : (
            <>
              <div className="toolbar" role="group" aria-label="Live updates">
                <span aria-live="polite">
                  <Status tone={paused ? "neutral" : "good"}>
                    {paused ? "Paused" : "Updates every 15 seconds"}
                  </Status>
                </span>
                <button
                  type="button"
                  onClick={() => setPaused((p) => !p)}
                  aria-pressed={paused}
                >
                  {paused ? (
                    <>
                      <Play size={16} aria-hidden="true" /> Resume
                    </>
                  ) : (
                    <>
                      <Pause size={16} aria-hidden="true" /> Pause
                    </>
                  )}
                </button>
                <HelpTip as="span" doc="detections">
                  Counts and hits are of the Servers you can read.
                </HelpTip>
              </div>
              <OverviewTab
                data={overview}
                onHit={setHit}
                onRules={() => choose("rules")}
              />
            </>
          ))}
        {tab === "hits" && (
          <HitsTab rules={rules ?? []} onOpen={setHit} version={version} />
        )}
        {tab === "behaviour" && <BehaviourTab />}
        {tab === "rules" && (
          <RulesTab
            rules={rules}
            canManage={canManage}
            canAudit={canAudit}
            onEdit={(r) => setEditing({ rule: r })}
            onNew={() =>
              setEditing({
                start: { ...emptyRule(), definition: emptyDefinition() },
              })
            }
            onSigma={() => setSigma(true)}
            onChanged={changed}
          />
        )}
        {tab === "coverage" && <CoverageTab version={version} />}
        {tab === "settings" && admin && <SettingsTab />}
        {tab === "retention" && admin && <RetentionTab />}
      </Tabs>
      {hit && (
        <HitDialog
          hit={hit}
          canManage={canManage}
          onClose={() => setHit(null)}
          onChanged={changed}
          onSuppress={(ruleId, condition) => {
            setHit(null);
            setSuppress({ ruleId, condition });
          }}
        />
      )}
      {editing && (
        <RuleEditor
          rule={editing.rule}
          start={editing.start}
          canAudit={canAudit}
          fields={fields}
          onClose={() => setEditing(null)}
          onSaved={changed}
          onSuppress={(ruleId, condition) => {
            setEditing(null);
            setSuppress({ ruleId, condition });
          }}
        />
      )}
      {sigma && (
        <SigmaDialog
          onClose={() => setSigma(false)}
          onConverted={(r) => {
            setSigma(false);
            setEditing({ start: { ...r, status: "draft" } });
          }}
        />
      )}
      {suppress && (
        <SuppressionDialog
          ruleId={suppress.ruleId}
          condition={suppress.condition}
          onClose={() => setSuppress(null)}
          onSaved={changed}
        />
      )}
    </>
  );
}
