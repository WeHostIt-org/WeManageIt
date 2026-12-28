// Assessments (docs/ASSESSMENTS.md), Security analytics phase SA4: how
// each Server is configured against hardening packs (Compliance benchmarks
// run on the agent's read-only facts), its score and trend, exceptions (as
// Compliance waivers), and Servers ranked by risk with Vulnerabilities' and
// the firewall's exposure findings. Advice only: nothing here changes a
// Server. The overview reads again every 15 seconds while the page is
// visible and not paused.
import { useCallback, useEffect, useState } from "react";
import { Pause, Play, RefreshCw } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { pageServed, useEdition } from "../../lib/edition";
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
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import ScoreBasis from "../../components/ScoreBasis";
import { useLiveRead } from "../firewall/live";
import { averageBasis, findingsOf, serverBasis } from "./basis";
import {
  canExcept,
  checkState,
  configChanges,
  configProblems,
  dayInput,
  evidenceText,
  exceptionKinds,
  exceptionProblems,
  levelInfo,
  needsApproval,
  plural,
  scoreText,
  serverState,
  severityLabel,
  sortChecks,
  trendSummary,
  type AssessConfig,
  type AssessDay,
  type AssessOverview,
  type AssessResults,
  type AssessServer,
  type AssessSettings,
  type ExceptionKind,
  type PackCheck,
  type ServerRisk,
  type Severity,
} from "./model";
import "./assessments.css";
import { SettingScope } from "../../components/SettingsSection";

type TabId = "configuration" | "risk" | "settings";

function tabFromHash(): TabId {
  const t = new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab");
  return t === "risk" || t === "settings" ? t : "configuration";
}

function setHash(tab: TabId) {
  history.replaceState(
    null,
    "",
    "#Assessments" + (tab === "configuration" ? "" : "?tab=" + tab),
  );
}

/** The daily score as a line over 0 to 100, with the same in words. */
function ScoreTrend({ history }: { history: AssessDay[] }) {
  const pts = history.filter((d) => d.score !== null);
  const w = 600,
    h = 120,
    pad = 28;
  const first = pts.length ? Date.parse(pts[0].day) : 0,
    last = pts.length ? Date.parse(pts[pts.length - 1].day) : 0;
  const x = (day: string) =>
    last === first
      ? (w + pad) / 2
      : pad + ((Date.parse(day) - first) / (last - first)) * (w - pad - 8);
  const y = (s: number) => 8 + (1 - s / 100) * (h - 24);
  const line = pts
    .map(
      (d, i) =>
        `${i ? "L" : "M"}${x(d.day).toFixed(1)},${y(d.score ?? 0).toFixed(1)}`,
    )
    .join("");
  return (
    <figure className="assess-trend">
      <figcaption>{trendSummary(history)}</figcaption>
      {pts.length > 0 && (
        <svg viewBox={`0 0 ${w} ${h}`} aria-hidden="true">
          {[0, 50, 100].map((v) => (
            <g key={v}>
              <line
                x1={pad}
                x2={w}
                y1={y(v)}
                y2={y(v)}
                className="assess-trend-grid"
              />
              <text x={pad - 6} y={y(v) + 4} className="assess-trend-axis">
                {v}
              </text>
            </g>
          ))}
          <path d={line} className="assess-trend-line" />
          {pts.map((d) => (
            <circle
              key={d.day}
              cx={x(d.day)}
              cy={y(d.score ?? 0)}
              r={3}
              className="assess-trend-dot"
            />
          ))}
        </svg>
      )}
    </figure>
  );
}

function ConfigureDialog({
  server,
  data,
  onClose,
  onSaved,
}: {
  server: AssessServer;
  data: AssessOverview;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [before, setBefore] = useState<AssessConfig | null>(null),
    [c, setC] = useState<AssessConfig | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<AssessConfig>(`/environments/${server.environmentId}/assessment`)
      .then((got) => {
        setBefore(got);
        setC(got);
      })
      .catch((e) => setError(message(e)));
  }, [server.environmentId]);
  const title = `Assessment of ${server.name}`;
  if (!c || !before)
    return (
      <Modal title={title} onClose={onClose}>
        {error ? <ErrorBox error={error} stay /> : <LoadingPlaceholder />}
      </Modal>
    );
  const problems = configProblems(c, data.packs);
  const changes = configChanges(before, c, data.packs);
  const locked = !data.canRun || !server.eligible;
  const toggle = (id: string, on: boolean) =>
    setC({
      ...c,
      packs: on ? [...c.packs, id] : c.packs.filter((p) => p !== id),
    });
  async function save() {
    if (!c) return;
    const ok = await confirmAction({
      title: `Change the assessment of “${server.name}”?`,
      body:
        changes.join(". ") +
        ". Assessments only read settings through the agent; nothing on the Server changes.",
      confirmLabel: "Save",
    });
    if (!ok) return;
    setBusy(true);
    try {
      await api<AssessConfig>(
        `/environments/${server.environmentId}/assessment`,
        "PUT",
        c,
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose} medium>
      <ErrorBox error={error} />
      {!server.eligible && (
        <p className="notice warning" role="note">
          Turn on host management for this Server, through its agent, to assess
          its configuration.
        </p>
      )}
      {server.eligible && !data.canRun && (
        <p className="help-text">
          Changing the assessment needs the Configuration Assessment right or an
          administrator.
        </p>
      )}
      <fieldset
        disabled={locked}
        aria-label="Assessment choices"
        className="assess-fieldset"
      >
        <label className="check">
          <input
            type="checkbox"
            checked={c.enabled}
            onChange={(e) => setC({ ...c, enabled: e.target.checked })}
          />{" "}
          Assess This Server
          <small className="help-text">
            The agent reports settings such as SSH, kernel parameters, sudo
            rules, file permissions and audit rules. Secret values are never
            sent, and nothing on the Server changes.
          </small>
        </label>
        <fieldset className="assess-packs">
          <legend>Packs</legend>
          <p className="help-text">None chosen runs every pack.</p>
          {data.packs.map((p) => (
            <label className="check" key={p.id}>
              <input
                type="checkbox"
                checked={c.packs.includes(p.id)}
                onChange={(e) => toggle(p.id, e.target.checked)}
              />{" "}
              {p.name}{" "}
              <span className="muted">({plural(p.checks, "check")})</span>
            </label>
          ))}
        </fieldset>
        <Field label="Assess Every (Hours)" hint="1 to 168.">
          <input
            type="number"
            min={1}
            max={168}
            value={c.everyHours}
            onChange={(e) =>
              setC({
                ...c,
                everyHours: Math.round(Number(e.target.value) || 0),
              })
            }
          />
        </Field>
      </fieldset>
      {problems.length > 0 && !locked && (
        <div className="notice warning" role="status">
          <strong>To Fix</strong>
          <ul className="plain-list">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      {changes.length > 0 && problems.length === 0 && (
        <div className="notice" role="status">
          <strong>What Changes</strong>
          <ul className="plain-list">
            {changes.map((t) => (
              <li key={t}>{t}</li>
            ))}
          </ul>
        </div>
      )}
      {before.updatedBy && (
        <p className="muted">
          Last changed by {before.updatedBy}
          {before.updatedAt && (
            <>
              , <Ago at={before.updatedAt} />
            </>
          )}
          .
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        {!locked && (
          <button
            type="button"
            className="primary"
            disabled={busy || problems.length > 0 || changes.length === 0}
            onClick={() => void save()}
          >
            {busy ? "Saving…" : "Review and Save"}
          </button>
        )}
      </div>
    </Modal>
  );
}

function ExceptionDialog({
  server,
  checks,
  onClose,
  onSaved,
}: {
  server: AssessServer;
  checks: PackCheck[];
  onClose: () => void;
  onSaved: (text: string) => void;
}) {
  const [reason, setReason] = useState(""),
    [kind, setKind] = useState<ExceptionKind>("accept"),
    [ends, setEnds] = useState(dayInput(30)),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const severities = checks.map((c) => c.severity) as Severity[];
  const input = {
    environmentId: server.environmentId,
    checks: checks.map((c) => c.checkId),
    reason,
    kind,
    expiresAt: new Date(ends + "T23:59:59Z").toISOString(),
  };
  const problems = exceptionProblems(input, severities);
  const approval = needsApproval(severities);
  async function save() {
    setBusy(true);
    try {
      const w = await api<{ status: string }>(
        "/assessments/exceptions",
        "POST",
        input,
      );
      onSaved(
        w.status === "pending"
          ? "Exception asked for. It counts once it is approved on Approvals."
          : "Exception recorded.",
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Ask for an Exception" onClose={onClose} medium>
      <ErrorBox error={error} />
      <p>
        {checks.length === 1
          ? `“${checks[0].title}”`
          : plural(checks.length, "check")}{" "}
        on {server.name}. While the exception lasts, the check counts as neither
        passed nor failed; when it ends, the finding opens again.
      </p>
      {approval && (
        <p className="notice warning" role="note">
          High and critical checks wait for an approval by someone with
          Compliance Approval before the exception counts.
        </p>
      )}
      <Field label="Kind">
        <select
          value={kind}
          onChange={(e) => setKind(e.target.value as ExceptionKind)}
        >
          {exceptionKinds.map(([v, label]) => (
            <option key={v} value={v}>
              {label}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Reason" hint="Why the check is accepted, and until when.">
        <textarea
          rows={4}
          value={reason}
          maxLength={4000}
          onChange={(e) => setReason(e.target.value)}
        />
      </Field>
      <Field
        label="Ends On"
        hint={
          severities.includes("critical")
            ? "Within 90 days for critical checks."
            : "Within a year."
        }
        keepHint
      >
        <input
          type="date"
          value={ends}
          min={dayInput(1)}
          onChange={(e) => setEnds(e.target.value)}
        />
      </Field>
      {problems.length > 0 && reason !== "" && (
        <div className="notice warning" role="status">
          <strong>To Fix</strong>
          <ul className="plain-list">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || problems.length > 0}
          onClick={() => void save()}
        >
          {busy
            ? "Sending…"
            : approval
              ? "Ask for Approval"
              : "Record Exception"}
        </button>
      </div>
    </Modal>
  );
}

function ResultsDialog({
  server,
  data,
  onClose,
  onChanged,
}: {
  server: AssessServer;
  data: AssessOverview;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [res, setRes] = useState<AssessResults | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [picked, setPicked] = useState<string[]>([]),
    [asking, setAsking] = useState(false),
    [failingOnly, setFailingOnly] = useState(true);
  const edition = useEdition();
  const compliance = pageServed(edition, "Compliance");
  const load = useCallback(() => {
    api<AssessResults>(
      `/environments/${server.environmentId}/assessment/results`,
    )
      .then(setRes)
      .catch((e) => setError(message(e)));
  }, [server.environmentId]);
  useEffect(load, [load]);
  const all = res?.packs.flatMap((p) => p.checks) ?? [];
  const chosen = all.filter((c) => picked.includes(c.checkId));
  if (asking)
    return (
      <ExceptionDialog
        server={server}
        checks={chosen}
        onClose={() => setAsking(false)}
        onSaved={(text) => {
          setAsking(false);
          setPicked([]);
          setNotice(text);
          load();
          onChanged();
        }}
      />
    );
  return (
    <Modal title={`Results for ${server.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {!res ? (
        !error && <LoadingPlaceholder />
      ) : (
        <>
          <MetricStrip
            label={`Assessment of ${server.name}`}
            items={[
              { label: "Score", value: scoreText(server.score) },
              { label: "Failing", value: server.failed },
              { label: "Excepted", value: server.waived },
              { label: "Not Checked", value: server.errors },
            ]}
          />
          <ScoreBasis
            basis={serverBasis(server, data.packs)}
            links={
              compliance
                ? [
                    {
                      label: "Show Findings in Compliance",
                      href: findingsOf(server.environmentId),
                    },
                  ]
                : []
            }
          />
          <ScoreTrend history={res.history} />
          <div className="toolbar" role="group" aria-label="Results">
            <label className="check">
              <input
                type="checkbox"
                checked={failingOnly}
                onChange={(e) => setFailingOnly(e.target.checked)}
              />{" "}
              Only Checks That Need Someone
            </label>
            {data.canException && (
              <button
                type="button"
                disabled={chosen.length === 0}
                onClick={() => setAsking(true)}
              >
                Ask for an Exception
                {chosen.length > 0 && ` (${chosen.length})`}
              </button>
            )}
          </div>
          {res.packs.length === 0 && (
            <Empty title="No Results Yet">
              Results show here after the first assessment of this Server.
            </Empty>
          )}
          {res.packs.map((p) => {
            const list = sortChecks(p.checks).filter(
              (c) =>
                !failingOnly || ["fail", "warn", "error"].includes(c.status),
            );
            return (
              <Panel
                key={p.pack}
                title={p.name}
                meta={
                  p.scannedAt ? (
                    <Ago at={p.scannedAt} />
                  ) : (
                    <span className="muted">Not run yet</span>
                  )
                }
              >
                {p.status === "failed" && p.error && (
                  <p className="notice warning" role="note">
                    The last run failed: {p.error}
                  </p>
                )}
                {list.length === 0 ? (
                  <p className="panel-note">
                    {p.checks.length === 0
                      ? "No results yet."
                      : "Every check passes or does not apply."}
                  </p>
                ) : (
                  <ul className="assess-checks">
                    {list.map((c) => {
                      const st = checkState(c);
                      const ev = evidenceText(c.evidence);
                      return (
                        <li key={c.checkId}>
                          <div className="assess-check-head">
                            {data.canException && canExcept(c) ? (
                              <input
                                type="checkbox"
                                aria-label={`Choose “${c.title}” for an exception`}
                                checked={picked.includes(c.checkId)}
                                onChange={(e) =>
                                  setPicked(
                                    e.target.checked
                                      ? [...picked, c.checkId]
                                      : picked.filter((x) => x !== c.checkId),
                                  )
                                }
                              />
                            ) : (
                              <span className="assess-check-pad" />
                            )}
                            <Status tone={st.tone}>{st.text}</Status>
                            <strong>{c.title}</strong>
                            <span className="tag">
                              {severityLabel[c.severity] ?? c.severity}
                            </span>
                          </div>
                          <div className="assess-check-body">
                            {c.waiverStatus === "pending" && (
                              <p className="muted">
                                An exception is waiting for an approval.
                              </p>
                            )}
                            {c.findingState === "waived" && c.waiverExpires && (
                              <p className="muted">
                                Excepted until {formatDate(c.waiverExpires)}.
                              </p>
                            )}
                            {c.rationale && <p>{c.rationale}</p>}
                            {ev && (
                              <details>
                                <summary>Evidence</summary>
                                <pre className="assess-pre">{ev}</pre>
                              </details>
                            )}
                            {c.fix && c.status !== "pass" && (
                              <p>
                                <strong>How to fix it: </strong>
                                {c.fix}
                              </p>
                            )}
                          </div>
                        </li>
                      );
                    })}
                  </ul>
                )}
              </Panel>
            );
          })}
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}

function ConfigurationTab({
  data,
  onEdit,
  onOpen,
  onChanged,
}: {
  data: AssessOverview;
  onEdit: (s: AssessServer) => void;
  onOpen: (s: AssessServer) => void;
  onChanged: () => void;
}) {
  const [error, setError] = useState("");
  async function run(s: AssessServer) {
    try {
      await api(`/environments/${s.environmentId}/assessment/run`, "POST");
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }
  if (data.servers.length === 0)
    return (
      <Empty title="No Servers">
        Servers you can read show here. Configuration assessment needs a Server
        managed through its agent, with host management on.
      </Empty>
    );
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Servers" flush>
        <div className="table-scroll">
          <table aria-label="Configuration assessment by Server">
            <thead>
              <tr>
                <th>Server</th>
                <th>State</th>
                <th>Score</th>
                <th>Last Run</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {data.servers.map((s) => {
                const st = serverState(s);
                const ran = s.enabled && s.checkedAt && s.state !== "";
                return (
                  <tr key={s.environmentId}>
                    <td>
                      <button
                        type="button"
                        className="link-button row-link"
                        onClick={() => (ran ? onOpen(s) : onEdit(s))}
                      >
                        {s.name}
                      </button>
                    </td>
                    <td>
                      <Status tone={st.tone}>{st.text}</Status>
                      {s.state === "failed" && s.message && (
                        <div className="muted">{s.message}</div>
                      )}
                      {ran && (s.failedCritical > 0 || s.failedHigh > 0) && (
                        <div className="muted">
                          {[
                            s.failedCritical > 0 &&
                              `${s.failedCritical} critical`,
                            s.failedHigh > 0 && `${s.failedHigh} high`,
                          ]
                            .filter(Boolean)
                            .join(", ")}
                        </div>
                      )}
                    </td>
                    <td>{ran ? scoreText(s.score) : "-"}</td>
                    <td>
                      {ran && s.checkedAt ? (
                        <>
                          <Ago at={s.checkedAt} />
                          <div className="muted">
                            {(s.tookMs / 1000).toFixed(1)} s
                          </div>
                        </>
                      ) : (
                        "-"
                      )}
                    </td>
                    <td>
                      <div className="row-actions">
                        {ran && (
                          <button
                            type="button"
                            onClick={() => onOpen(s)}
                            aria-label={`Results for ${s.name}`}
                          >
                            Results
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => onEdit(s)}
                          aria-label={`Configure the assessment of ${s.name}`}
                        >
                          {data.canRun && s.eligible ? "Configure" : "View"}
                        </button>
                        {data.canRun && s.enabled && s.eligible && (
                          <button
                            type="button"
                            disabled={s.running || data.stopped}
                            onClick={() => void run(s)}
                            aria-label={`Assess ${s.name} now`}
                          >
                            <RefreshCw size={16} aria-hidden="true" /> Assess
                            Now
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </Panel>
    </>
  );
}

function RiskTab({ version }: { version: number }) {
  const edition = useEdition();
  const [list, setList] = useState<ServerRisk[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<ServerRisk[]>("/assessments/risk")
      .then((got) => {
        setList(got);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [version]);
  if (!list)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading…" kind="card" />
    );
  if (list.length === 0)
    return (
      <Empty title="No Servers">
        Servers you can read show here, ranked by their vulnerabilities, their
        configuration and what they expose.
      </Empty>
    );
  const compliance = pageServed(edition, "Compliance");
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Servers by Risk" flush>
        <div className="table-scroll">
          <table aria-label="Servers ranked by risk">
            <thead>
              <tr>
                <th>Server</th>
                <th>Risk</th>
                <th>Why</th>
                <th>Vulnerabilities</th>
                <th>Configuration</th>
                <th>Exposure</th>
              </tr>
            </thead>
            <tbody>
              {list.map((r) => {
                const lv = levelInfo[r.level];
                return (
                  <tr key={r.environmentId}>
                    <td>{r.name}</td>
                    <td>
                      <Status tone={lv.tone}>{lv.text}</Status>
                      {r.level !== "unknown" && (
                        <div className="muted">Rank {r.rank} of 100</div>
                      )}
                    </td>
                    <td>
                      {r.reasons.length === 0 ? (
                        <span className="muted">Nothing found</span>
                      ) : (
                        <ul className="plain-list">
                          {r.reasons.map((t) => (
                            <li key={t}>{t}</li>
                          ))}
                        </ul>
                      )}
                    </td>
                    <td>
                      {r.vulns ? (
                        <a href="#Vulnerabilities">
                          {plural(r.vulns.open, "open finding")}
                        </a>
                      ) : (
                        <span className="muted">Not scanned</span>
                      )}
                    </td>
                    <td>
                      {r.config ? (
                        compliance ? (
                          <a href={findingsOf(r.environmentId)}>
                            Score {scoreText(r.config.score)}
                          </a>
                        ) : (
                          <>Score {scoreText(r.config.score)}</>
                        )
                      ) : (
                        <span className="muted">Not assessed</span>
                      )}
                    </td>
                    <td>
                      {r.exposure.checkedAt ? (
                        <a href="#Firewall?tab=exposure">
                          {plural(r.exposure.open, "open finding")}
                        </a>
                      ) : (
                        <span className="muted">Not reviewed</span>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </Panel>
    </>
  );
}

function SettingsTab({ onSaved }: { onSaved: () => void }) {
  const [s, setS] = useState<AssessSettings | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<AssessSettings>("/assessments/settings")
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
    if (s.stopped) {
      const ok = await confirmAction({
        title: "Stop All Assessments?",
        body: "No Server is assessed, on schedule or by hand, until this is cleared. Results and exceptions already recorded stay.",
        confirmLabel: "Stop Assessments",
      });
      if (!ok) return;
    }
    setBusy(true);
    setNotice("");
    try {
      setS(await api<AssessSettings>("/assessments/settings", "PUT", s));
      setNotice("Settings saved.");
      setError("");
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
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
      <Panel title="Assessments">
        <div className="form-grid">
          <label className="check">
            <input
              type="checkbox"
              checked={s.stopped}
              onChange={(e) => setS({ ...s, stopped: e.target.checked })}
            />{" "}
            Stop All Assessments
            <small className="help-text">
              The kill switch for the whole installation. Each Server's choices
              stay as they are.
            </small>
          </label>
          <Field label="Servers Assessed at Once" hint="1 to 8.">
            <input
              type="number"
              min={1}
              max={8}
              value={s.concurrency}
              onChange={(e) =>
                setS({
                  ...s,
                  concurrency: Math.round(Number(e.target.value) || 0),
                })
              }
            />
          </Field>
        </div>
        <p className="help-text">
          A year of daily scores is kept for the trend.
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

export default function AssessmentsPage({ user }: { user: User }) {
  const edition = useEdition();
  const admin = user.role === "admin";
  const [tab, setTab] = useState<TabId>(() => {
    const t = tabFromHash();
    return t === "settings" && !admin ? "configuration" : t;
  });
  const [data, setData] = useState<AssessOverview | null>(null),
    [error, setError] = useState(""),
    [paused, setPaused] = useState(false),
    [version, setVersion] = useState(0),
    [editing, setEditing] = useState<AssessServer | null>(null),
    [open, setOpen] = useState<AssessServer | null>(null);
  const load = useCallback(async () => {
    try {
      setData(await api<AssessOverview>("/assessments"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLiveRead(
    () => {
      void load();
      if (tab === "risk") setVersion((v) => v + 1);
    },
    15,
    paused || tab === "settings" || editing !== null || open !== null,
  );
  const changed = () => {
    setVersion((v) => v + 1);
    void load();
  };
  const choose = (t: string) => {
    setTab(t as TabId);
    setHash(t as TabId);
  };
  const tabs = [
    { id: "configuration", label: "Configuration" },
    { id: "risk", label: "Risk" },
    ...(data?.canSettings ? [{ id: "settings", label: "Settings" }] : []),
  ];
  const on = data?.servers.filter((s) => s.enabled) ?? [];
  const scored = on.filter((s) => s.score !== null);
  const average = scored.length
    ? scored.reduce((n, s) => n + (s.score ?? 0), 0) / scored.length
    : null;
  return (
    <>
      <SectionTitle
        helpDoc="assessments"
        eyebrow="SECURITY"
        title="Assessments"
        description="How your Servers are configured against hardening packs, with scores, trends and exceptions, and which Servers to look at first. Advice only: nothing here changes a Server."
      />
      <ErrorBox error={error} />
      {!data ? (
        !error && (
          <LoadingPlaceholder label="Loading assessments…" kind="overview" />
        )
      ) : (
        <>
          <MetricStrip
            label="Assessments"
            items={[
              {
                label: "Servers Assessed",
                value: on.length,
                detail: `of ${data.servers.length} you can read`,
              },
              { label: "Average Score", value: scoreText(average) },
              {
                label: "Failing Critical or High",
                value: on.reduce(
                  (n, s) => n + s.failedCritical + s.failedHigh,
                  0,
                ),
              },
            ]}
          />
          <ScoreBasis
            basis={averageBasis(data)}
            links={
              pageServed(edition, "Compliance")
                ? [{ label: "Show Findings in Compliance", href: findingsOf() }]
                : []
            }
          />
          {data.stopped && (
            <div className="notice warning" role="status">
              Every assessment is stopped in the settings.
            </div>
          )}
          {!data.available && (
            <div className="notice warning" role="status">
              Configuration assessment is not available on this installation.
            </div>
          )}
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
            <HelpTip as="span" doc="assessments">
              Servers are those you can read. Vulnerability counts show only for
              Servers you may see in Vulnerabilities.
            </HelpTip>
          </div>
        </>
      )}
      <Tabs label="Assessments" tabs={tabs} active={tab} onChange={choose}>
        {tab === "configuration" &&
          (data ? (
            <ConfigurationTab
              data={data}
              onEdit={setEditing}
              onOpen={setOpen}
              onChanged={changed}
            />
          ) : null)}
        {tab === "risk" && <RiskTab version={version} />}
        {tab === "settings" && data?.canSettings && (
          <SettingsTab onSaved={changed} />
        )}
      </Tabs>
      {editing && data && (
        <ConfigureDialog
          server={editing}
          data={data}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            changed();
          }}
        />
      )}
      {open && data && (
        <ResultsDialog
          server={open}
          data={data}
          onClose={() => setOpen(null)}
          onChanged={changed}
        />
      )}
    </>
  );
}
