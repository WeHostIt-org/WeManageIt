import { LoadingPlaceholder } from "../../../components/Skeleton";
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useState,
} from "react";
import { Archive, Pencil, Play, Plus, Square, Upload } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Badge, Modal, TableWrap } from "../../../components/ui";
import { CredentialPicker } from "../../connections/Credentials";
import { AGENT, type Graph, type NodeSpec } from "./graph";
import { modelTypes } from "./AIBuild";
import { parseCases, skipsByDefault } from "./evalcases";
import { formatDate, formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

const CodeEditor = lazy(() => import("../../actions/CodeEditor"));

// Evaluations (docs/FLOW-EVALUATIONS.md): datasets of test cases run
// against the Flow, or one AI Agent or LLM Call node, as test runs, and
// scored by checks. Runs are kept per Flow version, to compare.

type CheckKind =
  | "equals"
  | "contains"
  | "regex"
  | "includes"
  | "number"
  | "duration"
  | "code"
  | "judge";
type Check = {
  kind: CheckKind;
  field?: string;
  value?: unknown;
  weight: number;
};
type Evaluation = {
  id: string;
  name: string;
  description: string;
  target: string;
  checks: Check[];
  passMark: number;
  allowed: string[];
  judge?: { credential: string; model: string };
  cases: number;
  lastRun?: EvalRun;
  updatedAt: string;
  updatedBy: string;
};
type EvalCase = {
  id: string;
  name: string;
  input: Record<string, unknown>;
  expected: unknown;
  notes?: string;
};
type CheckResult = {
  kind: string;
  field?: string;
  score: number;
  detail: string;
};
type EvalResult = {
  caseId: string;
  caseName: string;
  jobId?: string;
  state: string;
  output?: unknown;
  expected?: unknown;
  score: number;
  passed: boolean;
  checks: CheckResult[];
  durationMs: number;
  error?: string;
};
type EvalRun = {
  id: string;
  version: number;
  // The editor's changes ran, not the saved version.
  unsaved?: boolean;
  target: string;
  state: string;
  startedBy: string;
  startedAt: string;
  finishedAt?: string;
  total: number;
  done: number;
  passed: number;
  score: number | null;
  costUsd: number | null;
  error?: string;
  results?: EvalResult[];
};
type RunSummary = {
  jobId: string;
  number?: number;
  state: string;
  createdAt: string;
  test: boolean;
};

const KINDS: [CheckKind, string, string][] = [
  ["equals", "Equals", "The field equals the expected output's."],
  [
    "contains",
    "Contains",
    "The field contains the expected text, ignoring case.",
  ],
  ["regex", "Matches Regex", "The field matches a regular expression."],
  [
    "includes",
    "JSON Includes",
    "The field includes the expected fields and values.",
  ],
  [
    "number",
    "Number Within",
    "The field is within a tolerance of the expected number.",
  ],
  ["duration", "Finished Within", "The run took at most this many seconds."],
  [
    "code",
    "Custom Code",
    "Your JavaScript scores the output. It returns true or false, a score from 0 to 1, or {score, reason}.",
  ],
  ["judge", "AI Judge", "A model scores the output against a rubric."],
];
const kindTitle = (k: string) => KINDS.find((x) => x[0] === k)?.[1] ?? k;
const starterCode = `// output, expected and input are the case's; seconds is how long it took.
// state is "done" or "failed", and error says why it failed.
return output.reply.length < 400
  ? { score: 1, reason: "Short enough" }
  : { score: 0.5, reason: output.reply.length + " characters" };`;
// runLabel names what a run ran: a version, or changes made since one.
const runLabel = (r: { version: number; unsaved?: boolean }) =>
  r.unsaved ? `changes to v${r.version}` : `v${r.version}`;
const pct = (s: number | null | undefined) =>
  s === null || s === undefined ? "–" : Math.round(s * 100) + "%";
const short = (v: unknown) => {
  const t = v === undefined ? "" : JSON.stringify(v);
  return t.length > 80 ? t.slice(0, 79) + "…" : t;
};

export function Evaluations({
  flowId,
  version,
  graph,
  specs,
  workspaceId,
  canWrite,
  canRun,
  dirty,
  onOpenRun,
}: {
  flowId: string;
  version: number;
  graph: Graph;
  specs: Record<string, NodeSpec>;
  workspaceId: string;
  canWrite: boolean;
  canRun: boolean;
  // The editor holds changes that are not saved.
  dirty: boolean;
  onOpenRun: (job: string) => void;
}) {
  const [list, setList] = useState<Evaluation[] | null>(null);
  const [chosen, setChosen] = useState("");
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Evaluation | "new" | null>(null);
  const load = useCallback(async () => {
    try {
      const l = await api<Evaluation[]>(`/flows/${flowId}/evaluations`);
      setList(l);
      setChosen((c) => (l.some((e) => e.id === c) ? c : (l[0]?.id ?? "")));
    } catch (e) {
      setError(message(e));
    }
  }, [flowId]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive([`api:/flows/${flowId}/evaluations*`], load);
  const current = list?.find((e) => e.id === chosen);
  if (!list) return <LoadingPlaceholder label="Loading evaluations…" />;
  return (
    <section className="ev-tab" aria-label="Evaluations">
      <HelpTip doc="flows.builder" className="muted small">
        Test cases with expected outputs, run as test runs. Nodes that change
        things are skipped unless an evaluation allows them.
      </HelpTip>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <div className="ev-layout">
        <nav className="ev-list" aria-label="Evaluation list">
          {list.map((e) => (
            <button
              key={e.id}
              type="button"
              className={"ev-list-row" + (e.id === chosen ? " selected" : "")}
              aria-pressed={e.id === chosen}
              onClick={() => setChosen(e.id)}
            >
              <strong>{e.name}</strong>
              <small className="muted">
                {e.cases} {e.cases === 1 ? "case" : "cases"}
                {e.lastRun
                  ? ` · ${pct(e.lastRun.score)} on ${runLabel(e.lastRun)}`
                  : " · not run"}
              </small>
            </button>
          ))}
          {list.length === 0 && (
            <p className="muted small">No evaluations yet.</p>
          )}
          {canWrite && (
            <button type="button" onClick={() => setEditing("new")}>
              <Plus size={15} /> New Evaluation
            </button>
          )}
        </nav>
        {current ? (
          <EvaluationView
            key={current.id}
            flowId={flowId}
            version={version}
            evaluation={current}
            graph={graph}
            canWrite={canWrite}
            canRun={canRun}
            dirty={dirty}
            onEdit={() => setEditing(current)}
            onOpenRun={onOpenRun}
            onError={setError}
          />
        ) : (
          <div className="ev-empty muted">
            {canWrite
              ? "Create an evaluation to start testing this Flow."
              : "Nobody has created an evaluation for this Flow yet."}
          </div>
        )}
      </div>
      {editing && (
        <EvaluationEditor
          flowId={flowId}
          evaluation={editing === "new" ? null : editing}
          graph={graph}
          specs={specs}
          workspaceId={workspaceId}
          onClose={() => setEditing(null)}
          onSaved={(e) => {
            setEditing(null);
            setChosen(e.id);
            void load();
          }}
        />
      )}
    </section>
  );
}

// targets are what an evaluation can run through: the Flow, or one of its
// AI Agent or LLM Call nodes.
function targetsOf(g: Graph): [string, string][] {
  return [
    ["flow", "Whole Flow"],
    ...g.nodes
      .filter((n) => n.type === AGENT || n.type === "ai.llm")
      .map((n) => [n.id, n.name] as [string, string]),
  ];
}

function EvaluationView({
  flowId,
  version,
  evaluation: e,
  graph,
  canWrite,
  canRun,
  dirty,
  onEdit,
  onOpenRun,
  onError,
}: {
  flowId: string;
  version: number;
  evaluation: Evaluation;
  graph: Graph;
  canWrite: boolean;
  canRun: boolean;
  dirty: boolean;
  onEdit: () => void;
  onOpenRun: (job: string) => void;
  onError: (e: string) => void;
}) {
  const base = `/flows/${flowId}/evaluations/${e.id}`;
  const [cases, setCases] = useState<EvalCase[]>([]);
  const [runs, setRuns] = useState<EvalRun[]>([]);
  const [shown, setShown] = useState("");
  const [compare, setCompare] = useState("");
  const [detail, setDetail] = useState<EvalRun | null>(null);
  const [other, setOther] = useState<EvalRun | null>(null);
  // 0 runs the editor's unsaved changes.
  const [chosenVersion, setRunVersion] = useState(version);
  const unsaved = dirty && canWrite;
  const runVersion = chosenVersion || (unsaved ? 0 : version);
  const [caseDialog, setCaseDialog] = useState<
    EvalCase | "new" | "import" | "run" | null
  >(null);
  const [archiving, setArchiving] = useState(false);
  const load = useCallback(async () => {
    try {
      const [c, r] = await Promise.all([
        api<EvalCase[]>(base + "/cases"),
        api<EvalRun[]>(base + "/runs"),
      ]);
      setCases(c);
      setRuns(r);
      setShown((s) => (r.some((x) => x.id === s) ? s : (r[0]?.id ?? "")));
    } catch (err) {
      onError(message(err));
    }
  }, [base]);
  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => setRunVersion(version), [version]);
  // The shown run, and the one it is compared with, with their results.
  const shownRun = runs.find((r) => r.id === shown);
  const loadDetail = useCallback(async () => {
    try {
      setDetail(
        shown
          ? await api<EvalRun>(`/flows/${flowId}/evaluation-runs/${shown}`)
          : null,
      );
      setOther(
        compare
          ? await api<EvalRun>(`/flows/${flowId}/evaluation-runs/${compare}`)
          : null,
      );
    } catch (err) {
      onError(message(err));
    }
  }, [flowId, shown, compare]);
  useEffect(() => {
    void loadDetail();
  }, [loadDetail, shownRun?.done, shownRun?.state]);
  useLive([`api:/flows/${flowId}/evaluations*`], () => {
    void load();
    void loadDetail();
  });
  const running = runs.find((r) => r.state === "running");
  const target =
    targetsOf(graph).find((t) => t[0] === e.target)?.[1] ?? "a removed node";
  // Scores by version: each version's newest finished run.
  const byVersion = useMemo(() => {
    const seen = new Map<number, EvalRun>();
    for (const r of runs)
      if (r.state === "done" && !r.unsaved && !seen.has(r.version))
        seen.set(r.version, r);
    return [...seen.values()].sort((a, b) => a.version - b.version).slice(-12);
  }, [runs]);

  async function start() {
    try {
      const r = await api<EvalRun>(
        base + "/runs",
        "POST",
        runVersion ? { version: runVersion } : { graph },
      );
      setShown(r.id);
      void load();
    } catch (err) {
      onError(message(err));
    }
  }
  const otherScore = new Map((other?.results ?? []).map((r) => [r.caseId, r]));

  return (
    <div className="ev-view">
      <header className="ev-head">
        <div>
          <h3>{e.name}</h3>
          <p className="muted small">
            {e.description ? e.description + " · " : ""}
            Runs through {target} · {e.checks.length}{" "}
            {e.checks.length === 1 ? "check" : "checks"} · passes at{" "}
            {pct(e.passMark)}
          </p>
        </div>
        <div className="form-actions start">
          {canRun && (
            <span className="ev-run">
              <label className="sr-only" htmlFor="ev-version">
                Version
              </label>
              <select
                id="ev-version"
                value={runVersion}
                onChange={(x) => setRunVersion(Number(x.target.value))}
              >
                {unsaved && <option value={0}>Unsaved Changes</option>}
                {Array.from({ length: version }, (_, i) => version - i).map(
                  (v) => (
                    <option key={v} value={v}>
                      v{v}
                      {v === version ? " (current)" : ""}
                    </option>
                  ),
                )}
              </select>
              <button
                type="button"
                className="primary"
                disabled={!!running || cases.length === 0}
                title={cases.length === 0 ? "Add cases first" : undefined}
                onClick={() => void start()}
              >
                <Play size={15} />{" "}
                {runVersion ? `Run On v${runVersion}` : "Run Unsaved Changes"}
              </button>
            </span>
          )}
          {canWrite && (
            <>
              <button type="button" onClick={onEdit}>
                <Pencil size={15} /> Edit
              </button>
              <button type="button" onClick={() => setArchiving(true)}>
                <Archive size={15} /> Archive
              </button>
            </>
          )}
        </div>
      </header>

      {running && (
        <div className="ev-progress" role="status">
          <span>
            Running on {runLabel(running)}: {running.done} of {running.total}{" "}
            cases
            {running.done ? `, ${running.passed} passed` : ""}
          </span>
          <progress max={running.total || 1} value={running.done} />
          {canRun && (
            <button
              type="button"
              onClick={() =>
                void api(
                  `/flows/${flowId}/evaluation-runs/${running.id}/cancel`,
                  "POST",
                )
                  .then(load)
                  .catch((err) => onError(message(err)))
              }
            >
              <Square size={14} /> Cancel
            </button>
          )}
        </div>
      )}

      {byVersion.length > 0 && (
        <section className="ev-versions" aria-label="Score by version">
          <h4>Score by Version</h4>
          <p className="help-text">
            The average score of the cases in each version's latest run. Choose
            a version to see its cases.
          </p>
          <ol>
            {byVersion.map((r) => (
              <li key={r.id}>
                <button
                  type="button"
                  className={r.id === shown ? "selected" : ""}
                  onClick={() => setShown(r.id)}
                  title={`v${r.version}: ${pct(r.score)}, ${r.passed} of ${r.total} passed`}
                >
                  <span className="ev-bar">
                    <span
                      style={{
                        height: `${Math.max(4, (r.score ?? 0) * 100)}%`,
                      }}
                    />
                  </span>
                  <small>v{r.version}</small>
                  <small className="muted">{pct(r.score)}</small>
                </button>
              </li>
            ))}
          </ol>
        </section>
      )}

      <section aria-label="Runs">
        <h4>Runs</h4>
        <TableWrap>
          <table aria-label="Evaluation runs">
            <thead>
              <tr>
                <th>Version</th>
                <th>State</th>
                <th>Score</th>
                <th>Passed</th>
                <th>Started</th>
                <th>By</th>
                <th>AI Cost</th>
              </tr>
            </thead>
            <tbody>
              {runs.map((r) => (
                <tr
                  key={r.id}
                  className={"ev-row" + (r.id === shown ? " selected" : "")}
                  onClick={() => setShown(r.id)}
                >
                  <td>
                    <button
                      type="button"
                      className="link-button"
                      onClick={() => setShown(r.id)}
                    >
                      {runLabel(r)}
                    </button>
                  </td>
                  <td>
                    <Badge
                      tone={
                        r.state === "done"
                          ? "good"
                          : r.state === "running"
                            ? "neutral"
                            : "bad"
                      }
                    >
                      {r.state}
                    </Badge>
                  </td>
                  <td>{pct(r.score)}</td>
                  <td>
                    {r.passed} of {r.total}
                  </td>
                  <td>{formatDateTime(r.startedAt)}</td>
                  <td>{r.startedBy}</td>
                  <td>{r.costUsd ? "$" + r.costUsd.toFixed(4) : "–"}</td>
                </tr>
              ))}
              {runs.length === 0 && (
                <tr>
                  <td colSpan={7} className="muted">
                    Not run yet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
      </section>

      {detail && (
        <section aria-label="Results">
          <div className="ev-results-head">
            <h4>
              Results On {runLabel(detail)} · {pct(detail.score)}
            </h4>
            <span className="field-inline">
              <label htmlFor="ev-compare">Compare With</label>
              <select
                id="ev-compare"
                value={compare}
                onChange={(x) => setCompare(x.target.value)}
              >
                <option value="">Nothing</option>
                {runs
                  .filter((r) => r.id !== detail.id && r.state === "done")
                  .map((r) => (
                    <option key={r.id} value={r.id}>
                      {runLabel(r)} · {pct(r.score)} · {formatDate(r.startedAt)}
                    </option>
                  ))}
              </select>
            </span>
          </div>
          {detail.error && <p className="error">{detail.error}</p>}
          <TableWrap>
            <table aria-label="Case results">
              <thead>
                <tr>
                  <th>Case</th>
                  <th>Score</th>
                  {other && <th>{runLabel(other)}</th>}
                  <th>Checks</th>
                  <th>Output</th>
                  <th>Time</th>
                </tr>
              </thead>
              <tbody>
                {(detail.results ?? []).map((r) => {
                  const o = otherScore.get(r.caseId);
                  return (
                    <tr key={r.caseId}>
                      <td>
                        <strong>{r.caseName}</strong>
                        {r.jobId && (
                          <>
                            {" "}
                            <button
                              type="button"
                              className="link-button"
                              onClick={() => onOpenRun(r.jobId!)}
                            >
                              Open Execution
                            </button>
                          </>
                        )}
                      </td>
                      <td>
                        <Badge tone={r.passed ? "good" : "bad"}>
                          {pct(r.score)}
                        </Badge>
                      </td>
                      {other && (
                        <td>
                          {o ? pct(o.score) : "–"}
                          {o && o.score !== r.score && (
                            <small
                              className={
                                r.score > o.score ? "ev-up" : "ev-down"
                              }
                            >
                              {" "}
                              {r.score > o.score ? "▲" : "▼"}
                            </small>
                          )}
                        </td>
                      )}
                      <td>
                        <ul className="ev-checks">
                          {r.error && <li className="error">{r.error}</li>}
                          {r.checks.map((c, i) => (
                            <li
                              key={i}
                              className={c.score >= 1 ? "" : "ev-miss"}
                            >
                              {kindTitle(c.kind)}: {c.detail}
                            </li>
                          ))}
                        </ul>
                      </td>
                      <td className="mono small">{short(r.output)}</td>
                      <td>{(r.durationMs / 1000).toFixed(1)} s</td>
                    </tr>
                  );
                })}
                {detail.state === "running" &&
                  (detail.results ?? []).length < detail.total && (
                    <tr>
                      <td colSpan={other ? 6 : 5} className="muted">
                        {detail.total - (detail.results ?? []).length} cases to
                        go…
                      </td>
                    </tr>
                  )}
              </tbody>
            </table>
          </TableWrap>
        </section>
      )}

      <section aria-label="Cases">
        <div className="ev-results-head">
          <h4>Cases ({cases.length})</h4>
          {canWrite && (
            <div className="form-actions start">
              <button type="button" onClick={() => setCaseDialog("new")}>
                <Plus size={15} /> Add Case
              </button>
              <button type="button" onClick={() => setCaseDialog("import")}>
                <Upload size={15} /> Import
              </button>
              <button type="button" onClick={() => setCaseDialog("run")}>
                Add From an Execution
              </button>
            </div>
          )}
        </div>
        <TableWrap>
          <table aria-label="Evaluation cases">
            <thead>
              <tr>
                <th>Name</th>
                <th>Input</th>
                <th>Expected</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {cases.map((c) => (
                <tr key={c.id}>
                  <td>
                    {c.name}
                    {c.notes && <small className="muted"> · {c.notes}</small>}
                  </td>
                  <td className="mono small">{short(c.input)}</td>
                  <td className="mono small">{short(c.expected)}</td>
                  <td>
                    {canWrite && (
                      <>
                        <button
                          type="button"
                          className="link-button"
                          onClick={() => setCaseDialog(c)}
                        >
                          Edit
                        </button>{" "}
                        <button
                          type="button"
                          className="link-button"
                          onClick={() =>
                            void api(`${base}/cases/${c.id}/archive`, "POST")
                              .then(load)
                              .catch((err) => onError(message(err)))
                          }
                        >
                          Archive
                        </button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
              {cases.length === 0 && (
                <tr>
                  <td colSpan={4} className="muted">
                    No cases yet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
      </section>

      {caseDialog === "import" && (
        <ImportCases
          base={base}
          onClose={() => setCaseDialog(null)}
          onDone={load}
        />
      )}
      {caseDialog === "run" && (
        <CaseFromRun
          flowId={flowId}
          base={base}
          onClose={() => setCaseDialog(null)}
          onDone={load}
        />
      )}
      {caseDialog && typeof caseDialog === "object" && (
        <CaseEditor
          base={base}
          edit={caseDialog}
          onClose={() => setCaseDialog(null)}
          onDone={load}
        />
      )}
      {caseDialog === "new" && (
        <CaseEditor
          base={base}
          edit={null}
          onClose={() => setCaseDialog(null)}
          onDone={load}
        />
      )}
      {archiving && (
        <Modal title={`Archive ${e.name}`} onClose={() => setArchiving(false)}>
          <p>
            Hides the evaluation with its cases and runs. Nothing is deleted.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setArchiving(false)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              onClick={() =>
                void api(base + "/archive", "POST")
                  .then(() => setArchiving(false))
                  .catch((err) => onError(message(err)))
              }
            >
              <Archive size={15} /> Archive
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

// parseJSON reads a JSON field; empty is undefined.
function parseJSON(text: string, what: string): unknown {
  if (!text.trim()) return undefined;
  try {
    return JSON.parse(text);
  } catch {
    throw new Error(`${what} is not valid JSON`);
  }
}

function CaseEditor({
  base,
  edit,
  onClose,
  onDone,
}: {
  base: string;
  edit: EvalCase | null;
  onClose: () => void;
  onDone: () => void;
}) {
  const [name, setName] = useState(edit?.name ?? "");
  const [input, setInput] = useState(
    JSON.stringify(edit?.input ?? {}, null, 2),
  );
  const [expected, setExpected] = useState(
    edit?.expected === undefined ? "" : JSON.stringify(edit.expected, null, 2),
  );
  const [notes, setNotes] = useState(edit?.notes ?? "");
  const [error, setError] = useState("");
  async function save() {
    try {
      const body = {
        name,
        input: parseJSON(input, "Input") ?? {},
        expected: parseJSON(expected, "Expected output"),
        notes,
      };
      if (edit) await api(`${base}/cases/${edit.id}`, "PUT", body);
      else await api(base + "/cases", "POST", body);
      onDone();
      onClose();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={edit ? "Edit Case" : "Add Case"} onClose={onClose}>
      <div className="field">
        <label htmlFor="ev-case-name">Name</label>
        <input
          id="ev-case-name"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </div>
      <div className="field">
        <label htmlFor="ev-case-input">Input (JSON object)</label>
        <textarea
          id="ev-case-input"
          className="mono"
          rows={6}
          value={input}
          onChange={(e) => setInput(e.target.value)}
        />
      </div>
      <div className="field">
        <label htmlFor="ev-case-expected">Expected output (JSON)</label>
        <textarea
          id="ev-case-expected"
          className="mono"
          rows={5}
          value={expected}
          onChange={(e) => setExpected(e.target.value)}
        />
      </div>
      <div className="field">
        <label htmlFor="ev-case-notes">Notes</label>
        <input
          id="ev-case-notes"
          value={notes}
          onChange={(e) => setNotes(e.target.value)}
        />
      </div>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={!name.trim()}
          onClick={() => void save()}
        >
          {edit ? "Save Case" : "Add Case"}
        </button>
      </div>
    </Modal>
  );
}

function ImportCases({
  base,
  onClose,
  onDone,
}: {
  base: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const parsed = useMemo(() => {
    if (!text.trim()) return null;
    try {
      return parseCases(text);
    } catch (e) {
      return message(e);
    }
  }, [text]);
  return (
    <Modal title="Import Cases" onClose={onClose}>
      <p className="muted small">
        Paste JSON (a list of name, input and expected) or CSV with a header
        row: a name column, expected or expected.field columns, and the input's
        fields. Up to 500 cases.
      </p>
      <div className="field">
        <label htmlFor="ev-import">Cases</label>
        <textarea
          id="ev-import"
          className="mono"
          rows={10}
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
      </div>
      <div className="field">
        <label htmlFor="ev-import-file">Or read a file</label>
        <input
          id="ev-import-file"
          type="file"
          accept=".json,.csv,application/json,text/csv"
          onChange={(e) => void e.target.files?.[0]?.text().then(setText)}
        />
      </div>
      {typeof parsed === "string" && <p className="error">{parsed}</p>}
      {Array.isArray(parsed) && (
        <p className="muted small">
          {parsed.length} {parsed.length === 1 ? "case" : "cases"} to add.
        </p>
      )}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={!Array.isArray(parsed) || !parsed.length}
          onClick={() =>
            void api(base + "/cases/import", "POST", { cases: parsed })
              .then(() => (onDone(), onClose()))
              .catch((e) => setError(message(e)))
          }
        >
          <Upload size={15} /> Import
        </button>
      </div>
    </Modal>
  );
}

function CaseFromRun({
  flowId,
  base,
  onClose,
  onDone,
}: {
  flowId: string;
  base: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [runs, setRuns] = useState<RunSummary[] | null>(null);
  const [job, setJob] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    api<RunSummary[]>(`/flows/${flowId}/runs`)
      .then((r) => {
        const done = r.filter((x) => x.state === "succeeded");
        setRuns(done);
        setJob(done[0]?.jobId ?? "");
      })
      .catch((e) => setError(message(e)));
  }, [flowId]);
  return (
    <Modal title="Add From an Execution" onClose={onClose}>
      <HelpTip doc="flows.builder" className="muted small">
        The execution's input becomes the case's input, and its output the
        expected output, to check later versions against.
      </HelpTip>
      {runs && runs.length === 0 && (
        <p className="muted">This Flow has no finished executions yet.</p>
      )}
      {runs && runs.length > 0 && (
        <>
          <div className="field">
            <label htmlFor="ev-from-run">Execution</label>
            <select
              id="ev-from-run"
              value={job}
              onChange={(e) => setJob(e.target.value)}
            >
              {runs.map((r) => (
                <option key={r.jobId} value={r.jobId}>
                  #{r.number ?? "?"} · {formatDateTime(r.createdAt)}
                  {r.test ? " · test" : ""}
                </option>
              ))}
            </select>
          </div>
          <div className="field">
            <label htmlFor="ev-from-run-name">Case name</label>
            <input
              id="ev-from-run-name"
              value={name}
              placeholder="From the execution's number"
              onChange={(e) => setName(e.target.value)}
            />
          </div>
        </>
      )}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={!job}
          onClick={() =>
            void api(base + "/cases/from-run", "POST", { jobId: job, name })
              .then(() => (onDone(), onClose()))
              .catch((e) => setError(message(e)))
          }
        >
          Add Case
        </button>
      </div>
    </Modal>
  );
}

function EvaluationEditor({
  flowId,
  evaluation,
  graph,
  specs,
  workspaceId,
  onClose,
  onSaved,
}: {
  flowId: string;
  evaluation: Evaluation | null;
  graph: Graph;
  specs: Record<string, NodeSpec>;
  workspaceId: string;
  onClose: () => void;
  onSaved: (e: Evaluation) => void;
}) {
  const [name, setName] = useState(evaluation?.name ?? "");
  const [description, setDescription] = useState(evaluation?.description ?? "");
  const [target, setTarget] = useState(evaluation?.target ?? "flow");
  const [checks, setChecks] = useState<Check[]>(
    evaluation?.checks ?? [{ kind: "equals", field: "", weight: 1 }],
  );
  const [passMark, setPassMark] = useState(
    Math.round((evaluation?.passMark || 0.8) * 100),
  );
  const [allowed, setAllowed] = useState<string[]>(evaluation?.allowed ?? []);
  const [judge, setJudge] = useState(
    evaluation?.judge ?? { credential: "", model: "" },
  );
  const [error, setError] = useState("");
  const set = (i: number, c: Partial<Check>) =>
    setChecks((l) => l.map((x, j) => (j === i ? { ...x, ...c } : x)));
  const usesJudge = checks.some((c) => c.kind === "judge");
  // Nodes an evaluation skips unless allowed: those that change things.
  const skippable = graph.nodes.filter(
    (n) => !specs[n.type]?.trigger && skipsByDefault(n, specs),
  );

  async function save() {
    try {
      const body = {
        name,
        description,
        target,
        checks: checks.map((c) => ({
          ...c,
          value:
            c.kind === "number" || c.kind === "duration"
              ? Number(c.value ?? 0)
              : c.kind === "regex" || c.kind === "judge" || c.kind === "code"
                ? String(c.value ?? "")
                : undefined,
        })),
        passMark: passMark / 100,
        allowed,
        judge: usesJudge ? judge : undefined,
      };
      const e = evaluation
        ? await api<Evaluation>(
            `/flows/${flowId}/evaluations/${evaluation.id}`,
            "PUT",
            body,
          )
        : await api<Evaluation>(`/flows/${flowId}/evaluations`, "POST", body);
      onSaved(e);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      title={evaluation ? "Edit Evaluation" : "New Evaluation"}
      onClose={onClose}
      wide
    >
      <div className="ev-editor">
        <div className="field">
          <label htmlFor="ev-name">Name</label>
          <input
            id="ev-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <div className="field">
          <label htmlFor="ev-description">Description</label>
          <input
            id="ev-description"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>
        <div className="field">
          <label htmlFor="ev-target">Runs through</label>
          <select
            id="ev-target"
            value={target}
            onChange={(e) => setTarget(e.target.value)}
          >
            {targetsOf(graph).map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
          <HelpTip as="small" doc="flows.builder" className="muted">
            A node gets each case's input as its own and runs with its tools,
            without the rest of the Flow.
          </HelpTip>
        </div>
        <fieldset className="ev-checks-edit">
          <legend>Checks</legend>
          {checks.map((c, i) => (
            <div key={i} className="ev-check-row">
              <select
                aria-label="Check"
                value={c.kind}
                onChange={(e) => {
                  const kind = e.target.value as CheckKind;
                  set(i, {
                    kind,
                    value:
                      kind === "code"
                        ? starterCode
                        : c.kind === "code"
                          ? ""
                          : c.value,
                  });
                }}
              >
                {KINDS.map(([k, t]) => (
                  <option key={k} value={k}>
                    {t}
                  </option>
                ))}
              </select>
              {!["duration", "judge", "code"].includes(c.kind) && (
                <input
                  aria-label="Field"
                  placeholder="Field (empty: the whole output)"
                  value={c.field ?? ""}
                  onChange={(e) => set(i, { field: e.target.value })}
                />
              )}
              {(c.kind === "regex" ||
                c.kind === "judge" ||
                c.kind === "number" ||
                c.kind === "duration") && (
                <input
                  aria-label={
                    c.kind === "regex"
                      ? "Pattern"
                      : c.kind === "judge"
                        ? "Rubric"
                        : c.kind === "number"
                          ? "Tolerance"
                          : "Seconds"
                  }
                  placeholder={
                    c.kind === "regex"
                      ? "Pattern"
                      : c.kind === "judge"
                        ? "Is the reply accurate and polite?"
                        : c.kind === "number"
                          ? "Tolerance"
                          : "Seconds"
                  }
                  className={c.kind === "judge" ? "ev-wide" : ""}
                  value={String(c.value ?? "")}
                  onChange={(e) => set(i, { value: e.target.value })}
                />
              )}
              <input
                aria-label="Weight"
                type="number"
                min={0}
                step={0.5}
                className="ev-weight"
                value={c.weight}
                onChange={(e) => set(i, { weight: Number(e.target.value) })}
              />
              <button
                type="button"
                onClick={() => setChecks((l) => l.filter((_, j) => j !== i))}
              >
                Remove
              </button>
              <HelpTip as="small" doc="flows.builder" className="muted ev-hint">
                {KINDS.find((k) => k[0] === c.kind)?.[2]}
              </HelpTip>
              {c.kind === "code" && (
                <div className="ev-code">
                  <Suspense
                    fallback={
                      <div className="code-editor-host loading">
                        Loading editor…
                      </div>
                    }
                  >
                    <CodeEditor
                      label="Scoring script"
                      value={String(c.value ?? "")}
                      declarations=""
                      language="javascript"
                      onChange={(value) => set(i, { value })}
                    />
                  </Suspense>
                </div>
              )}
            </div>
          ))}
          {checks.length < 20 && (
            <button
              type="button"
              onClick={() =>
                setChecks((l) => [
                  ...l,
                  { kind: "contains", field: "", weight: 1 },
                ])
              }
            >
              <Plus size={15} /> Add Check
            </button>
          )}
        </fieldset>
        <div className="field">
          <label htmlFor="ev-pass">Pass mark (%)</label>
          <input
            id="ev-pass"
            type="number"
            min={0}
            max={100}
            value={passMark}
            onChange={(e) => setPassMark(Number(e.target.value))}
          />
          <HelpTip as="small" doc="flows.builder" className="muted">
            A case passes when its weighted score reaches this.
          </HelpTip>
        </div>
        {usesJudge && (
          <fieldset>
            <legend>AI Judge</legend>
            <CredentialPicker
              workspaceId={workspaceId}
              types={modelTypes(specs)}
              value={judge.credential}
              onChange={(credential) => setJudge((j) => ({ ...j, credential }))}
              id="ev-judge-credential"
              label="Model Credential"
            />
            <div className="field">
              <label htmlFor="ev-judge-model">Model</label>
              <input
                id="ev-judge-model"
                value={judge.model}
                placeholder="claude-haiku-5-5"
                onChange={(e) =>
                  setJudge((j) => ({ ...j, model: e.target.value }))
                }
              />
            </div>
          </fieldset>
        )}
        {skippable.length > 0 && (
          <fieldset>
            <legend>Allowed to Run</legend>
            <p className="muted small">
              These nodes change things or wait, so evaluations skip them and
              pass their items on. Allow the ones that are safe to run.
            </p>
            {skippable.map((n) => (
              <label key={n.id} className="bn-check">
                <input
                  type="checkbox"
                  checked={allowed.includes(n.id)}
                  onChange={(e) =>
                    setAllowed((a) =>
                      e.target.checked
                        ? [...a, n.id]
                        : a.filter((x) => x !== n.id),
                    )
                  }
                />
                <span>
                  {n.name}{" "}
                  <small className="muted">
                    · {specs[n.type]?.title ?? n.type}
                  </small>
                </span>
              </label>
            ))}
          </fieldset>
        )}
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={!name.trim()}
          onClick={() => void save()}
        >
          {evaluation ? "Save Evaluation" : "Create Evaluation"}
        </button>
      </div>
    </Modal>
  );
}
