// Recovery reports (docs/RECOVERY.md#quarterly-report): one quarter's
// drills, measured RTO and RPO against the objectives, the gaps and the
// trend, exported as PDF or CSV for auditors and recorded as Compliance
// evidence.
import { useCallback, useEffect, useState } from "react";
import { ClipboardCheck, Download } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { serves, useEdition } from "../../lib/edition";
import { useLive } from "../../lib/live";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
  gapLabels,
  gapTone,
  metText,
  metTone,
  objectiveText,
  percent,
  quarterOf,
  quarterPattern,
  recentQuarters,
  reportFile,
  reportsLink,
  share,
  timeText,
  type QuarterReport,
} from "./reportModel";
import { runStatus, runsLink, type RunState } from "./runModel";
import "./recovery.css";

function quarterFromHash() {
  const q =
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("quarter") ?? "";
  return quarterPattern.test(q) ? q : quarterOf(new Date());
}

export default function RecoveryReportsPage() {
  const [quarter, setQuarter] = useState(quarterFromHash),
    [report, setReport] = useState<QuarterReport | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [evidence, setEvidence] = useState(false);
  const load = useCallback(async () => {
    try {
      setReport(
        await api<QuarterReport>(
          "/recovery/reports/quarter?quarter=" + encodeURIComponent(quarter),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [quarter]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/recovery*"], load, { dirty: () => evidence });
  const choose = (q: string) => {
    setQuarter(q);
    setReport(null);
    history.replaceState(null, "", reportsLink(q));
  };
  // Compliance evidence is offered where the edition has Compliance.
  const compliance = serves(useEdition(), "compliance");
  const quarters = recentQuarters(new Date());
  if (!quarters.includes(quarter)) quarters.push(quarter);
  const s = report?.summary;
  return (
    <>
      <SectionTitle
        helpDoc="recovery"
        eyebrow="RECOVERY"
        title="Recovery Reports"
        description="Each quarter's drills, the recovery times and data loss they measured against the objectives, the gaps and the trend. Export a PDF for auditors."
      />
      <div className="toolbar recovery-report-bar">
        <Field label="Quarter">
          <select value={quarter} onChange={(e) => choose(e.target.value)}>
            {quarters.map((q) => (
              <option key={q} value={q}>
                {q}
              </option>
            ))}
          </select>
        </Field>
        <a className="button" href={reportFile(quarter, "pdf")} download>
          <Download size={16} aria-hidden="true" /> Download PDF
        </a>
        <a className="button" href={reportFile(quarter, "csv")} download>
          <Download size={16} aria-hidden="true" /> Download CSV
        </a>
        {compliance && (
          <button type="button" onClick={() => setEvidence(true)}>
            <ClipboardCheck size={16} aria-hidden="true" /> Record as Evidence
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {!report && !error && (
        <LoadingPlaceholder label="Loading…" kind="table" />
      )}
      {report && s && (
        <>
          {report.truncated && (
            <div className="notice" role="status">
              Truncated: this quarter held more runs or drill results than one
              report reads. The newest are counted and listed.
            </div>
          )}
          {report.drillsOnly && (
            <p className="help-text">
              Drills only: you hold the drill right, so live runs are left out.
            </p>
          )}
          <Panel
            title="Summary"
            meta={`Generated ${formatDateTime(report.generatedAt)}`}
          >
            <dl className="recovery-report-summary">
              <div>
                <dt>Drills</dt>
                <dd>
                  {s.drills} ended, {s.drillsSucceeded} succeeded
                </dd>
              </div>
              {!report.drillsOnly && (
                <div>
                  <dt>Live Runs</dt>
                  <dd>{s.liveRuns}</dd>
                </div>
              )}
              <div>
                <dt>Recovery Within RTO</dt>
                <dd>{share(s.withinRto, s.withinRto + s.overRto)}</dd>
              </div>
              <div>
                <dt>Data Loss Within RPO</dt>
                <dd>{share(s.withinRpo, s.withinRpo + s.overRpo)}</dd>
              </div>
              <div>
                <dt>Services Drilled</dt>
                <dd>
                  {s.servicesDrilled} ({s.servicesWithObjectives} with
                  objectives)
                </dd>
              </div>
              <div>
                <dt>Changed Run Records</dt>
                <dd>
                  {s.recordProblems === 0 ? (
                    <Status tone="good">None</Status>
                  ) : (
                    <Status tone="bad">{String(s.recordProblems)}</Status>
                  )}
                </dd>
              </div>
            </dl>
          </Panel>
          <Panel title="Gaps" meta={`${report.gaps.length}`}>
            {report.gaps.length === 0 ? (
              <Empty title="No Gaps">
                Every service with objectives was drilled within them this
                quarter.
              </Empty>
            ) : (
              <ul className="plain-list recovery-gaps">
                {report.gaps.map((g, i) => (
                  <li key={i} className="recovery-wrap">
                    <Status tone={gapTone(g.kind)}>
                      {gapLabels[g.kind] ?? g.kind}
                    </Status>{" "}
                    <strong>{g.subject}</strong>: {g.text}
                    {g.runId && (
                      <>
                        {" "}
                        <a href={runsLink(g.runId)}>Open Run</a>
                      </>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </Panel>
          <Panel title="Trend" meta="Last four quarters">
            <div className="table-wrap">
              <table aria-label="Trend over four quarters">
                <thead>
                  <tr>
                    <th scope="col">Quarter</th>
                    <th scope="col">Drills</th>
                    <th scope="col">Results</th>
                    <th scope="col">RTO Met</th>
                    <th scope="col">RPO Met</th>
                    <th scope="col">Median Recovery</th>
                    <th scope="col">Median Data Loss</th>
                  </tr>
                </thead>
                <tbody>
                  {report.trend.map((t) => (
                    <tr key={t.quarter}>
                      <th scope="row">{t.quarter}</th>
                      <td>{t.drills}</td>
                      <td>{t.results}</td>
                      <td>{percent(t.withinRto, t.judgedRto)}</td>
                      <td>{percent(t.withinRpo, t.judgedRpo)}</td>
                      <td>{timeText(t.medianRtoSeconds)}</td>
                      <td>{timeText(t.medianRpoSeconds)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
          <Panel title="Services" meta={`${report.services.length} drilled`}>
            {report.services.length === 0 ? (
              <Empty title="No Drill Results">
                No drill measured a service this quarter. Schedule drills on the
                Recovery Drills page.
              </Empty>
            ) : (
              <div className="table-wrap">
                <table aria-label="Measured times by service">
                  <thead>
                    <tr>
                      <th scope="col">Service</th>
                      <th scope="col">RTO</th>
                      <th scope="col">Longest Recovery</th>
                      <th scope="col">RPO</th>
                      <th scope="col">Largest Data Loss</th>
                      <th scope="col">Drills</th>
                    </tr>
                  </thead>
                  <tbody>
                    {report.services.map((x) => (
                      <tr key={x.service}>
                        <th scope="row">{x.name || "Hidden"}</th>
                        <td>{objectiveText(x.rtoMinutes)}</td>
                        <td>
                          {timeText(x.worstRtoSeconds)}{" "}
                          <Status tone={metTone(x.withinRto)}>
                            {metText(x.withinRto)}
                          </Status>
                        </td>
                        <td>{objectiveText(x.rpoMinutes)}</td>
                        <td>
                          {timeText(x.worstRpoSeconds)}{" "}
                          <Status tone={metTone(x.withinRpo)}>
                            {metText(x.withinRpo)}
                          </Status>
                        </td>
                        <td>{x.drills}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
          <Panel title="Runs and Drills" meta={`${report.runs.length} ended`}>
            {report.runs.length === 0 ? (
              <Empty title="No Runs">No run or drill ended this quarter.</Empty>
            ) : (
              <ul className="plain-list">
                {report.runs.map((r) => {
                  const [label, tone] = runStatus(r.state as RunState);
                  return (
                    <li key={r.id} className="recovery-wrap">
                      <a href={runsLink(r.id)}>{r.planName}</a>{" "}
                      <span className="muted">
                        {r.kind === "drill" ? "Drill" : "Live run"}
                        {r.finishedAt
                          ? `, ended ${formatDateTime(r.finishedAt)}`
                          : ""}
                      </span>{" "}
                      <Status tone={tone}>{label}</Status>
                      {r.recordProblem && (
                        <>
                          {" "}
                          <Status tone="bad">Record Changed</Status>{" "}
                          {r.recordProblem}
                        </>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </Panel>
          {report.links.length > 0 && (
            <Panel title="Related Evidence">
              <ul className="plain-list">
                {report.links.map((l) => (
                  <li key={l.kind + l.link + l.title} className="recovery-wrap">
                    <span className="muted">{l.kind}:</span>{" "}
                    <a
                      href={l.link}
                      {...(l.link.startsWith("https://")
                        ? { target: "_blank", rel: "noreferrer" }
                        : {})}
                    >
                      {l.title}
                    </a>
                  </li>
                ))}
              </ul>
            </Panel>
          )}
        </>
      )}
      {evidence && (
        <EvidenceDialog
          quarter={quarter}
          onClose={() => setEvidence(false)}
          onDone={(text) => {
            setEvidence(false);
            setNotice(text);
            void load();
          }}
        />
      )}
    </>
  );
}

type Framework = {
  id: string;
  name: string;
  controls?: { control: string; title: string; manual: boolean }[];
};

// EvidenceDialog records the quarter's report as the evidence of one
// Compliance control for that quarter.
function EvidenceDialog({
  quarter,
  onClose,
  onDone,
}: {
  quarter: string;
  onClose: () => void;
  onDone: (text: string) => void;
}) {
  const [frameworks, setFrameworks] = useState<Framework[] | null>(null),
    [framework, setFramework] = useState(""),
    [controls, setControls] = useState<Framework["controls"]>([]),
    [control, setControl] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    api<Framework[]>("/compliance/frameworks")
      .then(setFrameworks)
      .catch((e) => {
        setFrameworks([]);
        setError(message(e));
      });
  }, []);
  useEffect(() => {
    if (!framework) {
      setControls([]);
      return;
    }
    api<Framework>("/compliance/frameworks/" + encodeURIComponent(framework))
      .then((f) => setControls(f.controls ?? []))
      .catch((e) => setError(message(e)));
  }, [framework]);
  const save = async () => {
    setBusy(true);
    try {
      await api("/recovery/reports/quarter/evidence", "POST", {
        quarter,
        framework,
        control,
      });
      onDone(`Recorded the ${quarter} report as evidence of ${control}.`);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal title="Record as Compliance Evidence" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} stay />
        <p className="help-text">
          Saves a summary of the {quarter} report, with a link to it, as the
          evidence of one control for {quarter}. It replaces evidence already
          recorded for that control and quarter.
        </p>
        <Field label="Framework" required>
          <select
            value={framework}
            onChange={(e) => {
              setFramework(e.target.value);
              setControl("");
            }}
            disabled={!frameworks}
          >
            <option value="">Choose a framework</option>
            {(frameworks ?? []).map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Control" required>
          <select
            value={control}
            onChange={(e) => setControl(e.target.value)}
            disabled={!framework}
          >
            <option value="">Choose a control</option>
            {(controls ?? []).map((c) => (
              <option key={c.control} value={c.control}>
                {c.control} {c.title}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !framework || !control}
          >
            Record Evidence
          </button>
        </div>
      </form>
    </Modal>
  );
}
