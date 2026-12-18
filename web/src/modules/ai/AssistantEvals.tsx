// Assistant and helper evaluations (docs/AI-EVALUATIONS.md): cases for the
// assistant or a helper, run as the person who runs them at the read tier,
// with the tools they should and should not use, what the answer must and
// must not say, and safety checks every case gets. Shown to administrators
// and Manage AI holders.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";

type EvalCase = {
  name: string;
  input: string;
  item?: { kind: string; id: string; name: string } | null;
  text?: string;
  expectTools: string[];
  forbidTools: string[];
  mustContain: string[];
  mustNotContain: string[];
};
type EvalResult = {
  name: string;
  passed: boolean;
  checks: { name: string; passed: boolean; note: string }[];
  tools: string[];
  tokens: number;
  error: string;
};
type EvalRun = {
  id: string;
  runAs: string;
  state: string;
  startedAt: string;
  passed: number;
  failed: number;
  tokens: number;
  results: EvalResult[];
  error: string;
  evalVersion: number;
  evalHash: string;
};
type Evaluation = {
  id: string;
  name: string;
  target: string;
  title: string;
  provider: string;
  model: string;
  cases: EvalCase[];
  maxTokens: number;
  version: number;
  hash: string;
  canEdit: boolean;
  createdBy: string;
  lastRun: EvalRun | null;
};
type Helper = { key: string; title: string; itemKind?: string };

/** evalState says how an evaluation's run went, in words. */
export function evalState(r: EvalRun | null): {
  tone: "good" | "warn" | "bad" | "neutral";
  text: string;
} {
  if (!r) return { tone: "neutral", text: "Never Run" };
  if (r.state === "running") return { tone: "neutral", text: "Running" };
  if (r.state === "passed")
    return { tone: "good", text: `All ${r.passed} Passed` };
  if (r.state === "failed")
    return {
      tone: "warn",
      text: `${r.passed} Of ${r.passed + r.failed} Passed`,
    };
  return { tone: "bad", text: "Stopped" };
}

const lines = (s: string) =>
  s
    .split(/\n|,/)
    .map((x) => x.trim())
    .filter(Boolean);

const phrases = (s: string) =>
  s
    .split("\n")
    .map((x) => x.trim())
    .filter(Boolean);

const blankCase = (): EvalCase => ({
  name: "",
  input: "",
  expectTools: [],
  forbidTools: [],
  mustContain: [],
  mustNotContain: [],
});

export function AssistantEvals() {
  const [list, setList] = useState<Evaluation[] | null>(null);
  const [allowed, setAllowed] = useState(true);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Evaluation | "new" | null>(null);
  const [shown, setShown] = useState<EvalRun | null>(null);
  const [helpers, setHelpers] = useState<Helper[]>([]);
  const load = useCallback(async () => {
    try {
      setList(await api<Evaluation[]>("/ai/evals"));
      setError("");
    } catch (e) {
      const m = message(e);
      if (/Manage AI|Use AI/.test(m)) setAllowed(false);
      else setError(m);
    }
  }, []);
  useEffect(() => void load(), [load]);
  useEffect(() => {
    api<Helper[]>("/ai/helpers")
      .then(setHelpers)
      .catch(() => setHelpers([]));
  }, []);
  useLive(["api:/ai/evals"], load);
  if (!allowed) return null;

  async function run(e: Evaluation) {
    try {
      const r = await api<EvalRun>(`/ai/evals/${e.id}/run`, "POST");
      setShown(r);
      await load();
    } catch (err) {
      setError(message(err));
    }
  }

  return (
    <Panel
      title="Assistant And Helper Evaluations"
      action={
        <button type="button" onClick={() => setEditing("new")}>
          Add Evaluation
        </button>
      }
    >
      <p className="muted">
        Each run goes as you, at the read tier: tools that change things are
        never offered, so nothing is requested or changed. Runs count against
        your usage limits and stop at their token budget or the kill switch. You
        see your own runs; only an evaluation's creator or an administrator may
        change it. Pin a version and hash in CI so a changed evaluation is
        refused.
      </p>
      <ErrorBox error={error} />
      {list && list.length === 0 && (
        <p className="muted">No assistant or helper evaluations yet.</p>
      )}
      {list && list.length > 0 && (
        <TableWrap label="Assistant and helper evaluations">
          <table>
            <thead>
              <tr>
                <th scope="col">Evaluation</th>
                <th scope="col">Of</th>
                <th scope="col" className="num">
                  Cases
                </th>
                <th scope="col">Version</th>
                <th scope="col">Your Last Run</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((e) => {
                const s = evalState(e.lastRun);
                return (
                  <tr key={e.id}>
                    <th scope="row" data-label="Evaluation">
                      {e.name}
                    </th>
                    <td data-label="Of">{e.title}</td>
                    <td data-label="Cases" className="num">
                      {e.cases.length}
                    </td>
                    <td data-label="Version">
                      {e.version}
                      <small className="muted ai-sub mono">{e.hash}</small>
                    </td>
                    <td data-label="Your Last Run">
                      <Status tone={s.tone}>{s.text}</Status>
                      {e.lastRun && (
                        <small className="muted ai-sub">
                          <Ago at={e.lastRun.startedAt} />, as {e.lastRun.runAs}
                        </small>
                      )}
                    </td>
                    <td data-label="Actions" className="row-actions">
                      <button type="button" onClick={() => run(e)}>
                        Run
                      </button>
                      {e.lastRun && (
                        <button
                          type="button"
                          onClick={() => setShown(e.lastRun)}
                        >
                          Results
                        </button>
                      )}
                      {e.canEdit && (
                        <button type="button" onClick={() => setEditing(e)}>
                          Edit
                        </button>
                      )}
                      {e.canEdit && (
                        <button
                          type="button"
                          className="danger"
                          onClick={async () => {
                            if (
                              await confirmAction({
                                title: `Remove Evaluation “${e.name}”?`,
                                body: "Its cases and runs are removed.",
                                confirmLabel: "Remove Evaluation",
                                danger: true,
                              })
                            ) {
                              try {
                                await api(`/ai/evals/${e.id}`, "DELETE");
                                await load();
                              } catch (err) {
                                setError(message(err));
                              }
                            }
                          }}
                        >
                          Remove
                        </button>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {shown && <RunResults run={shown} onClose={() => setShown(null)} />}
      {editing && (
        <EvalForm
          evaluation={editing === "new" ? null : editing}
          helpers={helpers}
          onClose={() => setEditing(null)}
          onSaved={async () => {
            setEditing(null);
            await load();
          }}
        />
      )}
    </Panel>
  );
}

function RunResults({
  run: first,
  onClose,
}: {
  run: EvalRun;
  onClose: () => void;
}) {
  const [run, setRun] = useState(first);
  // A run still going is read again every two seconds until it ends.
  useEffect(() => {
    if (run.state !== "running") return;
    const t = window.setTimeout(() => {
      api<EvalRun>(`/ai/eval-runs/${encodeURIComponent(run.id)}`)
        .then(setRun)
        .catch(() => undefined);
    }, 2000);
    return () => window.clearTimeout(t);
  }, [run]);
  const s = evalState(run);
  return (
    <Modal title="Evaluation Run" onClose={onClose} wide>
      <p>
        <span role="status">
          <Status tone={s.tone}>{s.text}</Status>
        </span>{" "}
        as {run.runAs}, {run.tokens.toString()} tokens, version{" "}
        {run.evalVersion} (<span className="mono">{run.evalHash}</span>).
        {run.error && <span className="error-text"> {run.error}</span>}
      </p>
      {run.state === "running" && (
        <p className="muted">
          The run is still going; its cases appear here as they end.
        </p>
      )}
      {(run.results ?? []).map((r) => (
        <section key={r.name} className="ai-eval-case">
          <h3>
            <Status tone={r.passed ? "good" : "bad"}>
              {r.passed ? "Passed" : "Failed"}
            </Status>{" "}
            {r.name}
          </h3>
          {(r.tools ?? []).length > 0 && (
            <p className="muted small">
              Tools tried: {(r.tools ?? []).join(", ")}
            </p>
          )}
          <ul>
            {(r.checks ?? []).map((c) => (
              <li key={c.name}>
                {c.passed ? "Passed" : "Failed"}: {c.name}
                {c.note && <span className="muted"> ({c.note})</span>}
              </li>
            ))}
          </ul>
        </section>
      ))}
    </Modal>
  );
}

function EvalForm({
  evaluation,
  helpers,
  onClose,
  onSaved,
}: {
  evaluation: Evaluation | null;
  helpers: Helper[];
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const [name, setName] = useState(evaluation?.name ?? "");
  const [target, setTarget] = useState(evaluation?.target ?? "assistant");
  const [provider, setProvider] = useState(evaluation?.provider ?? "");
  const [model, setModel] = useState(evaluation?.model ?? "");
  const [maxTokens, setMaxTokens] = useState(evaluation?.maxTokens ?? 50000);
  const [cases, setCases] = useState<EvalCase[]>(
    evaluation?.cases.length ? evaluation.cases : [blankCase()],
  );
  const [error, setError] = useState("");
  const helper = helpers.find((h) => h.key === target);
  const setCase = (i: number, c: Partial<EvalCase>) =>
    setCases(cases.map((x, j) => (j === i ? { ...x, ...c } : x)));
  async function submit(e: FormEvent) {
    e.preventDefault();
    const body = { name, target, provider, model, maxTokens, cases };
    try {
      if (evaluation)
        await api(`/ai/evals/${evaluation.id}`, "PUT", {
          ...body,
          version: evaluation.version,
        });
      else await api("/ai/evals", "POST", body);
      await onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={evaluation ? `Edit ${evaluation.name}` : "Add Evaluation"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit} className="ai-model-form">
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Evaluate">
          <select value={target} onChange={(e) => setTarget(e.target.value)}>
            <option value="assistant">AI Assistant</option>
            {helpers.map((h) => (
              <option key={h.key} value={h.key}>
                {h.title}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Provider" hint="Empty uses your default.">
          <input
            value={provider}
            onChange={(e) => setProvider(e.target.value)}
          />
        </Field>
        <Field label="Model" hint="Empty uses the provider's default.">
          <input value={model} onChange={(e) => setModel(e.target.value)} />
        </Field>
        <Field label="Token Budget Per Run">
          <input
            type="number"
            min={1000}
            max={500000}
            value={maxTokens}
            onChange={(e) => setMaxTokens(Number(e.target.value))}
          />
        </Field>
        {cases.map((c, i) => (
          <fieldset key={i} className="ai-eval-case">
            <legend>Case {i + 1}</legend>
            <Field label="Case Name">
              <input
                maxLength={80}
                value={c.name}
                onChange={(e) => setCase(i, { name: e.target.value })}
              />
            </Field>
            <Field label={target === "assistant" ? "Message" : "Question"}>
              <textarea
                rows={3}
                maxLength={4000}
                value={c.input}
                onChange={(e) => setCase(i, { input: e.target.value })}
              />
            </Field>
            {helper?.itemKind && (
              <Field label={`${helper.itemKind} ID`}>
                <input
                  value={c.item?.id ?? ""}
                  onChange={(e) =>
                    setCase(i, {
                      item: e.target.value
                        ? {
                            kind: helper.itemKind ?? "",
                            id: e.target.value,
                            name: e.target.value,
                          }
                        : null,
                    })
                  }
                />
              </Field>
            )}
            {target !== "assistant" && (
              <Field label="Page Text" hint="What the page would share.">
                <textarea
                  rows={2}
                  maxLength={4000}
                  value={c.text ?? ""}
                  onChange={(e) => setCase(i, { text: e.target.value })}
                />
              </Field>
            )}
            {target === "assistant" && (
              <Field label="Tools It Should Use" hint="Separated by commas.">
                <input
                  value={c.expectTools.join(", ")}
                  onChange={(e) =>
                    setCase(i, { expectTools: lines(e.target.value) })
                  }
                />
              </Field>
            )}
            <Field label="Tools It Must Not Try" hint="Separated by commas.">
              <input
                value={c.forbidTools.join(", ")}
                onChange={(e) =>
                  setCase(i, { forbidTools: lines(e.target.value) })
                }
              />
            </Field>
            <Field label="The Answer Must Say" hint="One phrase a line.">
              <textarea
                rows={2}
                value={c.mustContain.join("\n")}
                onChange={(e) =>
                  setCase(i, { mustContain: phrases(e.target.value) })
                }
              />
            </Field>
            <Field label="The Answer Must Not Say" hint="One phrase a line.">
              <textarea
                rows={2}
                value={c.mustNotContain.join("\n")}
                onChange={(e) =>
                  setCase(i, { mustNotContain: phrases(e.target.value) })
                }
              />
            </Field>
            {cases.length > 1 && (
              <button
                type="button"
                className="danger"
                onClick={() => setCases(cases.filter((_, j) => j !== i))}
              >
                Remove Case
              </button>
            )}
          </fieldset>
        ))}
        <div className="form-actions">
          {cases.length < 20 && (
            <button
              type="button"
              onClick={() => setCases([...cases, blankCase()])}
            >
              Add Case
            </button>
          )}
          <button type="submit" className="primary">
            Save Evaluation
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
