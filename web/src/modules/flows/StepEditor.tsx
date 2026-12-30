import { lazy, Suspense, useEffect, useState } from "react";
import SchemaEditor from "../actions/SchemaEditor";
import { Plus, Trash2, X } from "lucide-react";
import { api } from "../../lib/api";
import { Field } from "../../components/ui";
import type { Environment } from "../../lib/api";
import {
  RuntimeFields,
  type RuntimeOption,
  type RuntimeSettings,
} from "../actions/RuntimeFields";
import { names, type InputSchema } from "../actions/SchemaForm";
import type { Contribution } from "../marketplace/types";
import {
  runtimeOf,
  typeLabels,
  withRuntime,
  type Step,
  type Transform,
} from "./model";
import { HelpTip } from "../../components/HelpTip";

const CodeEditor = lazy(() => import("../actions/CodeEditor"));

export type Named = { id: string; name: string };

// valueText shows a static value for editing: strings as they are, other
// values as JSON.
const valueText = (v: unknown) =>
  v === undefined ? "" : typeof v === "string" ? v : JSON.stringify(v);
// parseValue reads it back: JSON when it parses, text otherwise.
function parseValue(text: string): unknown {
  if (text === "") return undefined;
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

function TransformField({
  label,
  value,
  onChange,
  hint,
  expressionOnly,
}: {
  label: string;
  value?: Transform;
  onChange: (t: Transform | undefined) => void;
  hint?: string;
  expressionOnly?: boolean;
}) {
  const t: Transform =
    value ??
    (expressionOnly ? { type: "javascript", expr: "" } : { type: "static" });
  return (
    <div className="flow-transform" role="group" aria-label={label}>
      <span className="field-label">{label}</span>
      <div className="flow-transform-row">
        {!expressionOnly && (
          <select
            aria-label={label + " kind"}
            value={t.type}
            onChange={(e) =>
              onChange(
                e.target.value === "javascript"
                  ? { type: "javascript", expr: "" }
                  : { type: "static", value: undefined },
              )
            }
          >
            <option value="static">Value</option>
            <option value="javascript">Expression</option>
          </select>
        )}
        {t.type === "javascript" ? (
          <input
            className="code-input"
            aria-label={label + " expression"}
            placeholder="flow_input.name or results.a"
            value={t.expr}
            onChange={(e) =>
              onChange({ type: "javascript", expr: e.target.value })
            }
          />
        ) : (
          <input
            aria-label={label + " value"}
            placeholder="text, or JSON such as 42 or [1, 2]"
            value={valueText(t.value)}
            onChange={(e) =>
              onChange({ type: "static", value: parseValue(e.target.value) })
            }
          />
        )}
      </div>
      {hint && (
        <HelpTip
          as="small"
          doc="flows"
          keep={!(hint.trim().split(/\s+/).length >= 8)}
          className="muted"
        >
          {hint}
        </HelpTip>
      )}
    </div>
  );
}

function NumberField({
  label,
  value,
  onChange,
  hint,
  max,
  min = 0,
}: {
  label: string;
  value?: number;
  onChange: (n: number | undefined) => void;
  hint?: string;
  max?: number;
  min?: number;
}) {
  return (
    <Field helpDoc="flows" label={label} hint={hint}>
      <input
        type="number"
        min={min}
        max={max}
        value={value ?? ""}
        onChange={(e) =>
          onChange(e.target.value === "" ? undefined : Number(e.target.value))
        }
      />
    </Field>
  );
}

// StepEditor edits the selected step: what it runs, its inputs and its
// options.
// ApprovalSettings edit an approval step: what approvers read, their
// form, who may respond and how long the run waits. The run holds no
// worker while it waits.
function ApprovalSettings({
  step,
  set,
}: {
  step: Step;
  set: (patch: Partial<Step>) => void;
}) {
  const s = step.suspend!;
  const change = (patch: Partial<NonNullable<Step["suspend"]>>) =>
    set({ suspend: { ...s, ...patch } });
  const groups = s.user_groups_required;
  return (
    <section className="flow-approval" aria-label="Approval">
      <h4>Approval</h4>
      <HelpTip doc="flows" className="muted small">
        The run waits until someone approves or another system calls its resume
        link (resume_urls.{step.id}). Later steps read the response as resume.
      </HelpTip>
      <Field label="Description" hint="Markdown shown to approvers.">
        <textarea
          rows={3}
          value={s.description ?? ""}
          onChange={(e) => change({ description: e.target.value })}
        />
      </Field>
      <Field
        helpDoc="flows"
        label="Wait up to (hours)"
        hint="At most 30 days; then the step fails."
      >
        <input
          type="number"
          min={1}
          max={720}
          value={Math.round((s.timeout || 7 * 24 * 3600) / 3600)}
          onChange={(e) => change({ timeout: Number(e.target.value) * 3600 })}
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={!!s.user_auth_required}
          onChange={(e) =>
            change({ user_auth_required: e.target.checked || undefined })
          }
        />
        Only signed-in workspace members may respond
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={!!s.self_approval_disabled}
          onChange={(e) =>
            change({ self_approval_disabled: e.target.checked || undefined })
          }
        />
        Whoever started the run may not approve it
      </label>
      <Field
        helpDoc="flows"
        label="Groups that may respond"
        hint="Workspace group names, separated by commas; empty for anyone allowed above."
      >
        <input
          value={
            groups?.type === "static" && Array.isArray(groups.value)
              ? (groups.value as string[]).join(", ")
              : ""
          }
          onChange={(e) => {
            const list = e.target.value
              .split(",")
              .map((x) => x.trim())
              .filter(Boolean);
            change({
              user_groups_required: list.length
                ? { type: "static", value: list }
                : undefined,
            });
          }}
        />
      </Field>
      <h5>Form</h5>
      <SchemaEditor
        schema={s.resume_form?.schema ?? null}
        inferred={{ supported: false, main: false }}
        context="flow"
        onChange={(schema) => change({ resume_form: { schema } })}
      />
    </section>
  );
}

export default function StepEditor({
  step,
  runtimes,
  dialects,
  servers,
  secrets,
  actions,
  pluginSteps = [],
  flows,
  declarations,
  earlier,
  workspaceId,
  onChange,
  onRename,
  onClose,
}: {
  // workspaceId is whose Agent Library a script step chooses from.
  workspaceId?: string;
  step: Step;
  runtimes: RuntimeOption[];
  dialects: string[];
  servers: Environment[];
  secrets: string[];
  actions: Named[];
  // pluginSteps are the Flow steps installed plugins add.
  pluginSteps?: Contribution[];
  flows: Named[];
  declarations: string;
  // earlier are step IDs whose results this step can read.
  earlier: string[];
  onChange: (s: Step) => void;
  onRename: (id: string) => string | null;
  onClose: () => void;
}) {
  const v = step.value;
  const [id, setId] = useState(step.id),
    [idError, setIdError] = useState(""),
    [params, setParams] = useState<string[]>([]),
    [extra, setExtra] = useState("");
  useEffect(() => {
    setId(step.id);
    setIdError("");
  }, [step.id]);
  // The inputs a step takes: main's parameters, the Action's or the
  // subflow's schema.
  useEffect(() => {
    let cancelled = false;
    const done = (s?: InputSchema | null) => !cancelled && setParams(names(s));
    const timer = setTimeout(() => {
      if (v.type === "rawscript")
        void api<{ schema: InputSchema }>("/actions/infer", "POST", {
          runtime: runtimeOf(v),
          script: v.content ?? "",
          schema: null,
        })
          .then((r) => done(r.schema))
          .catch(() => done(null));
      else if (v.type === "script") {
        const a = actions.find((x) => x.name === v.path || x.id === v.path);
        if (a)
          void api<{ schema: InputSchema | null }>("/actions/" + a.id)
            .then((r) => done(r.schema))
            .catch(() => done(null));
        else done(null);
      } else if (v.type === "flow") {
        const f = flows.find((x) => x.name === v.path || x.id === v.path);
        if (f)
          void api<{ definition: { schema?: InputSchema | null } }>(
            "/flows/" + f.id,
          )
            .then((r) => done(r.definition.schema))
            .catch(() => done(null));
        else done(null);
      } else if (v.type === "plugin") {
        // A plugin step's inputs are the fields its manifest declares.
        const c = pluginSteps.find((x) => x.id === v.path);
        if (!cancelled) setParams((c?.fields ?? []).map((f) => f.id));
      } else done(null);
    }, 400);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [v.type, v.content, v.language, v["x-wmi-runtime"], v.path, pluginSteps]);
  const set = (patch: Partial<Step>) => onChange({ ...step, ...patch });
  const setValue = (patch: Partial<typeof v>) =>
    onChange({ ...step, value: { ...v, ...patch } });
  const transforms = v.input_transforms ?? {};
  const inputNames = [...new Set([...params, ...Object.keys(transforms)])];
  const runtime = runtimeOf(v);
  const language =
    runtimes.find((r) => r.id === runtime)?.language ?? "typescript";
  const hint = `Expressions are JavaScript over flow_input${earlier.length ? ", results." + earlier.slice(-3).join(", results.") : ""} and previous_result.`;
  const branches = v.branches ?? [];
  return (
    <aside className="flow-step-editor" aria-label={"Step " + step.id}>
      <div className="flow-step-editor-head">
        <h3>
          {typeLabels[v.type]} <code>{step.id}</code>
        </h3>
        <button
          type="button"
          className="icon-button"
          aria-label="Close the step"
          onClick={onClose}
        >
          <X size={16} />
        </button>
      </div>
      <div className="form-grid">
        <Field
          helpDoc="flows"
          label="Step ID"
          hint={
            idError || "Other steps read its result as results." + step.id + "."
          }
        >
          <input
            value={id}
            onChange={(e) => setId(e.target.value)}
            onBlur={() => {
              if (id === step.id) return;
              const problem = onRename(id);
              setIdError(problem ?? "");
              if (problem) setId(step.id);
            }}
          />
        </Field>
        <Field label="Summary">
          <input
            value={step.summary ?? ""}
            maxLength={200}
            onChange={(e) => set({ summary: e.target.value || undefined })}
          />
        </Field>
      </div>
      {v.type === "rawscript" && (
        <>
          <RuntimeFields
            runtime={runtime}
            runtimes={runtimes}
            dialects={dialects}
            settings={v["x-wmi-settings"] ?? {}}
            workspaceId={workspaceId}
            servers={servers}
            secrets={secrets}
            onRuntime={(r) => {
              const template = runtimes.find((x) => x.id === r)?.template;
              onChange({
                ...step,
                value: {
                  ...withRuntime(v, r, v["x-wmi-settings"] ?? {}),
                  content: template || v.content,
                },
              });
            }}
            onSettings={(s: RuntimeSettings) =>
              setValue(withRuntime(v, runtime, s))
            }
          />
          <div className="actions-script-label">
            <span>Script</span>
            <HelpTip as="small" doc="flows">
              <code>main</code>'s parameters are the step's inputs; its return
              value is the step's result.
            </HelpTip>
          </div>
          <Suspense
            fallback={
              <div className="code-editor-host loading">Loading editor…</div>
            }
          >
            <CodeEditor
              key={step.id}
              label={"Script of step " + step.id}
              value={v.content ?? ""}
              declarations={declarations}
              language={language}
              onChange={(content) => setValue({ content })}
            />
          </Suspense>
        </>
      )}
      {v.type === "script" && (
        <Field
          helpDoc="flows"
          label="Action"
          hint="Runs the Action's deployed version, in this workspace."
        >
          <select
            value={v.path ?? ""}
            onChange={(e) => setValue({ path: e.target.value })}
          >
            <option value="">Choose…</option>
            {actions.map((a) => (
              <option key={a.id} value={a.name}>
                {a.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {v.type === "flow" && (
        <Field
          helpDoc="flows"
          label="Flow"
          hint="Runs another Flow of this workspace as one step."
        >
          <select
            value={v.path ?? ""}
            onChange={(e) => setValue({ path: e.target.value })}
          >
            <option value="">Choose…</option>
            {flows.map((f) => (
              <option key={f.id} value={f.name}>
                {f.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {v.type === "plugin" && (
        <PluginStepFields
          value={v}
          steps={pluginSteps}
          onChange={(patch) => setValue(patch)}
        />
      )}
      {(v.type === "rawscript" ||
        v.type === "script" ||
        v.type === "flow" ||
        v.type === "plugin") && (
        <section className="flow-inputs" aria-label="Step inputs">
          <h4>Inputs</h4>
          {inputNames.length === 0 && (
            <p className="muted small">This step takes no inputs.</p>
          )}
          {inputNames.map((name) => (
            <div key={name} className="flow-input-row">
              <TransformField
                label={name}
                value={transforms[name]}
                onChange={(t) => {
                  const next = { ...transforms };
                  if (t) next[name] = t;
                  else delete next[name];
                  setValue({ input_transforms: next });
                }}
              />
              {!params.includes(name) && (
                <button
                  type="button"
                  className="icon-button"
                  aria-label={"Remove input " + name}
                  onClick={() => {
                    const next = { ...transforms };
                    delete next[name];
                    setValue({ input_transforms: next });
                  }}
                >
                  <Trash2 size={14} />
                </button>
              )}
            </div>
          ))}
          <HelpTip as="small" doc="flows" className="muted">
            {hint}
          </HelpTip>
          <div className="flow-add-input">
            <input
              aria-label="New input name"
              placeholder="input name"
              value={extra}
              onChange={(e) => setExtra(e.target.value)}
            />
            <button
              type="button"
              disabled={
                !/^[A-Za-z_$][\w$-]*$/.test(extra) || inputNames.includes(extra)
              }
              onClick={() => {
                setValue({
                  input_transforms: {
                    ...transforms,
                    [extra]: { type: "static", value: undefined },
                  },
                });
                setExtra("");
              }}
            >
              <Plus size={14} /> Add Input
            </button>
          </div>
        </section>
      )}
      {v.type === "forloopflow" && (
        <>
          <TransformField
            label="Iterate over"
            value={v.iterator}
            onChange={(t) => setValue({ iterator: t })}
            hint={
              "A list. Steps inside read the item as flow_input.iter.value and its position as flow_input.iter.index. " +
              hint
            }
          />
          <div className="form-grid">
            <label className="check">
              <input
                type="checkbox"
                checked={!!v.parallel}
                onChange={(e) => setValue({ parallel: e.target.checked })}
              />
              Run iterations in parallel
            </label>
            {v.parallel && (
              <NumberField
                label="At most at once"
                value={v.parallelism}
                max={16}
                onChange={(n) => setValue({ parallelism: n })}
                hint="Up to 16."
              />
            )}
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={!!v.skip_failures}
              onChange={(e) => setValue({ skip_failures: e.target.checked })}
            />
            Keep going when an iteration fails
          </label>
        </>
      )}
      {v.type === "whileloopflow" && (
        <>
          <HelpTip doc="flows" className="muted small">
            Repeats its steps until one meets its stop condition, at most 1000
            times.
          </HelpTip>
          <label className="check">
            <input
              type="checkbox"
              checked={!!v.skip_failures}
              onChange={(e) => setValue({ skip_failures: e.target.checked })}
            />
            Keep going when an iteration fails
          </label>
        </>
      )}
      {(v.type === "branchone" || v.type === "branchall") && (
        <section className="flow-branches" aria-label="Branches">
          <h4>Branches</h4>
          <HelpTip doc="flows" className="muted small">
            {v.type === "branchone"
              ? "The first branch whose condition is true runs; otherwise the default does."
              : "Every branch runs; the result is the list of their results."}
          </HelpTip>
          {branches.map((b, i) => (
            <div
              key={i}
              className="flow-branch"
              role="group"
              aria-label={"Branch " + (i + 1)}
            >
              <div className="form-grid">
                <Field label={`Branch ${i + 1} name`}>
                  <input
                    value={b.summary ?? ""}
                    onChange={(e) =>
                      setValue({
                        branches: branches.map((x, j) =>
                          j === i ? { ...x, summary: e.target.value } : x,
                        ),
                      })
                    }
                  />
                </Field>
                {v.type === "branchone" ? (
                  <Field
                    helpDoc="flows"
                    label={`Branch ${i + 1} condition`}
                    hint={hint}
                  >
                    <input
                      className="code-input"
                      value={b.expr ?? ""}
                      onChange={(e) =>
                        setValue({
                          branches: branches.map((x, j) =>
                            j === i ? { ...x, expr: e.target.value } : x,
                          ),
                        })
                      }
                    />
                  </Field>
                ) : (
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={!!b.skip_failure}
                      onChange={(e) =>
                        setValue({
                          branches: branches.map((x, j) =>
                            j === i
                              ? { ...x, skip_failure: e.target.checked }
                              : x,
                          ),
                        })
                      }
                    />
                    Keep going if it fails
                  </label>
                )}
              </div>
              {branches.length > 1 && (
                <button
                  type="button"
                  onClick={() =>
                    setValue({ branches: branches.filter((_, j) => j !== i) })
                  }
                >
                  <Trash2 size={14} /> Remove Branch {i + 1}
                </button>
              )}
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setValue({
                branches: [
                  ...branches,
                  {
                    summary: "",
                    expr: v.type === "branchone" ? "true" : undefined,
                    modules: [],
                  },
                ],
              })
            }
          >
            <Plus size={14} /> Add a Branch
          </button>
          {v.type === "branchall" && (
            <label className="check">
              <input
                type="checkbox"
                checked={!!v.parallel}
                onChange={(e) => setValue({ parallel: e.target.checked })}
              />
              Run branches in parallel
            </label>
          )}
        </section>
      )}
      {step.suspend ? <ApprovalSettings step={step} set={set} /> : null}
      <details className="flow-options">
        <summary>Options</summary>
        <label className="check">
          <input
            type="checkbox"
            checked={!!step.suspend}
            onChange={(e) =>
              set({
                suspend: e.target.checked
                  ? { timeout: 7 * 24 * 3600, description: "" }
                  : undefined,
              })
            }
          />
          Wait for an approval after this step
        </label>
        <div className="form-grid">
          <Field
            helpDoc="flows"
            label="Retries"
            hint="How many more times to try after a failure."
          >
            <input
              type="number"
              min={0}
              max={20}
              value={
                step.retry?.constant?.attempts ??
                step.retry?.exponential?.attempts ??
                0
              }
              onChange={(e) => {
                const attempts = Number(e.target.value);
                if (!attempts) return set({ retry: undefined });
                const e2 = step.retry?.exponential;
                set({
                  retry: e2
                    ? { exponential: { ...e2, attempts } }
                    : {
                        constant: {
                          attempts,
                          seconds: step.retry?.constant?.seconds ?? 5,
                        },
                      },
                });
              }}
            />
          </Field>
          {step.retry && (
            <>
              <NumberField
                label="Seconds between tries"
                value={
                  step.retry.constant?.seconds ??
                  step.retry.exponential?.seconds
                }
                max={3600}
                onChange={(n) =>
                  set({
                    retry: step.retry!.exponential
                      ? {
                          exponential: {
                            ...step.retry!.exponential,
                            seconds: n ?? 0,
                          },
                        }
                      : {
                          constant: {
                            ...step.retry!.constant!,
                            seconds: n ?? 0,
                          },
                        },
                  })
                }
              />
              <Field label="Back off" hint="Multiply the wait after each try.">
                <input
                  type="number"
                  min={1}
                  max={10}
                  step={0.5}
                  value={step.retry.exponential?.multiplier ?? 1}
                  onChange={(e) => {
                    const multiplier = Number(e.target.value);
                    const attempts =
                      step.retry!.constant?.attempts ??
                      step.retry!.exponential!.attempts;
                    const seconds =
                      step.retry!.constant?.seconds ??
                      step.retry!.exponential!.seconds;
                    set({
                      retry:
                        multiplier > 1
                          ? { exponential: { attempts, seconds, multiplier } }
                          : { constant: { attempts, seconds } },
                    });
                  }}
                />
              </Field>
            </>
          )}
          <NumberField
            label="Timeout (seconds)"
            value={step.timeout}
            max={86400}
            onChange={(n) => set({ timeout: n || undefined })}
            hint="Stops each try after this long."
          />
          <NumberField
            label="Priority"
            value={step.priority}
            min={-100}
            max={100}
            onChange={(n) => set({ priority: n || undefined })}
            hint="Higher runs first among waiting work."
          />
          {["rawscript", "script"].includes(step.value.type) && (
            <Field
              helpDoc="flows"
              label="Worker tag"
              hint="Runs the step on workers with this tag; empty uses the script's own."
            >
              <input
                value={step.value.tag ?? ""}
                onChange={(e) =>
                  set({
                    value: {
                      ...step.value,
                      tag: e.target.value.trim() || undefined,
                    },
                  })
                }
              />
            </Field>
          )}
          <NumberField
            label="Cache results for (seconds)"
            value={step.cache_ttl}
            max={2592000}
            onChange={(n) => set({ cache_ttl: n || undefined })}
            hint="Same inputs reuse the result."
          />
          <NumberField
            label="Sleep afterwards (seconds)"
            value={
              step.sleep?.type === "static"
                ? (step.sleep.value as number)
                : undefined
            }
            max={21600}
            onChange={(n) =>
              set({ sleep: n ? { type: "static", value: n } : undefined })
            }
          />
        </div>
        <TransformField
          label="Skip when"
          expressionOnly
          value={
            step.skip_if
              ? { type: "javascript", expr: step.skip_if.expr }
              : undefined
          }
          onChange={(t) =>
            set({
              skip_if:
                t && t.type === "javascript" && t.expr
                  ? { expr: t.expr }
                  : undefined,
            })
          }
          hint="A condition checked before the step runs."
        />
        <TransformField
          label="Stop when"
          expressionOnly
          value={
            step.stop_after_if
              ? { type: "javascript", expr: step.stop_after_if.expr }
              : undefined
          }
          onChange={(t) =>
            set({
              stop_after_if:
                t && t.type === "javascript" && t.expr
                  ? { ...step.stop_after_if, expr: t.expr }
                  : undefined,
            })
          }
          hint="Checked after the step, with its result as result: ends the Flow, or leaves the loop it is in."
        />
        {step.stop_after_if && (
          <div className="form-grid">
            <label className="check">
              <input
                type="checkbox"
                checked={!!step.stop_after_if.skip_if_stopped}
                onChange={(e) =>
                  set({
                    stop_after_if: {
                      ...step.stop_after_if!,
                      skip_if_stopped: e.target.checked,
                    },
                  })
                }
              />
              Mark the run skipped
            </label>
            <Field label="Fail with this message instead">
              <input
                value={step.stop_after_if.error_message ?? ""}
                onChange={(e) =>
                  set({
                    stop_after_if: {
                      ...step.stop_after_if!,
                      error_message: e.target.value || undefined,
                    },
                  })
                }
              />
            </Field>
          </div>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={!!step.continue_on_error}
            onChange={(e) =>
              set({ continue_on_error: e.target.checked || undefined })
            }
          />
          Continue when it fails; its result is then {"{error: {message}}"}
        </label>
        {["rawscript", "script"].includes(step.value.type) && (
          <label className="check">
            <input
              type="checkbox"
              checked={!!step.delete_after_use}
              onChange={(e) =>
                set({ delete_after_use: e.target.checked || undefined })
              }
            />
            Delete its arguments, output and result once the Flow has used them
            (for secrets; restarting after it then runs it again)
          </label>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={!!step.mock?.enabled}
            onChange={(e) =>
              set({
                mock: e.target.checked
                  ? {
                      enabled: true,
                      return_value: step.mock?.return_value ?? null,
                    }
                  : step.mock
                    ? { ...step.mock, enabled: false }
                    : undefined,
              })
            }
          />
          Mock in test runs with a pinned result
        </label>
        {step.mock?.enabled && (
          <Field label="Pinned result (JSON)">
            <textarea
              className="actions-arguments"
              rows={3}
              defaultValue={JSON.stringify(
                step.mock.return_value ?? null,
                null,
                2,
              )}
              onBlur={(e) => {
                try {
                  set({
                    mock: {
                      enabled: true,
                      return_value: JSON.parse(e.target.value || "null"),
                    },
                  });
                } catch {
                  /* Keep the last valid value. */
                }
              }}
            />
          </Field>
        )}
      </details>
    </aside>
  );
}

// PluginStepFields chooses a plugin's Flow step (plugin API 4), and its
// connection when the plugin has several. Core checks the step's inputs
// against the fields below and its result against the outputs.
function PluginStepFields({
  value: v,
  steps,
  onChange,
}: {
  value: Step["value"];
  steps: Contribution[];
  onChange: (patch: Partial<Step["value"]>) => void;
}) {
  const chosen = steps.find((s) => s.id === v.path);
  const named = (chosen?.connections ?? []).filter((c) => c.id);
  const required = (chosen?.fields ?? []).filter((f) => f.required);
  return (
    <>
      <Field
        helpDoc="flows"
        label="Plugin step"
        hint={
          chosen?.description ||
          "Steps that installed plugins add. Each runs as whoever runs the Flow, and is recorded in Activity."
        }
      >
        <select
          value={v.path ?? ""}
          onChange={(e) =>
            onChange({ path: e.target.value, "x-wmi-connection": undefined })
          }
        >
          <option value="">Choose…</option>
          {steps.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}: {s.label}
            </option>
          ))}
          {v.path && !chosen && (
            <option value={v.path}>{v.path} (not installed)</option>
          )}
        </select>
      </Field>
      {named.length > 0 && (
        <Field
          helpDoc="flows"
          label="Connection"
          hint={`Which of ${chosen?.name}'s connections the step uses.`}
        >
          <select
            value={v["x-wmi-connection"] ?? ""}
            onChange={(e) =>
              onChange({ "x-wmi-connection": e.target.value || undefined })
            }
          >
            <option value="">Choose…</option>
            {named.map((c) => (
              <option key={c.id} value={c.name}>
                {c.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {chosen && (
        <p className="muted small">
          {required.length > 0 &&
            `Needs ${required.map((f) => f.label).join(", ")}. `}
          {(chosen.outputs ?? []).length > 0
            ? `Returns ${(chosen.outputs ?? [])
                .map((o) => `${o.key} (${o.type})`)
                .join(", ")}.`
            : "Returns the handler's result."}
        </p>
      )}
    </>
  );
}
