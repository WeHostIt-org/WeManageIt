import { useContext, useEffect, useState, type FormEvent } from "react";
import { ArrowDown, ArrowUp, Plus, X } from "lucide-react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { api, message } from "../../lib/api";
import { InTenant } from "../../lib/in-tenant";
import { usePeople, type Named } from "./people";
import type { Policy, Schedule, Step, StepMethod, Target } from "./model";

export const targetWord: Record<Target["kind"], string> = {
  schedule: "On Call Now",
  next: "Next On Call",
  user: "Person",
  group: "Everyone in a Group",
  managers: "A Group's Managers",
};

export const methodWord: Record<StepMethod, string> = {
  push: "Push",
  sms: "SMS",
  email: "Email",
  chat: "Chat",
};

export const newStep = (schedule = ""): Step => ({
  delayMinutes: 10,
  targets: [{ kind: "schedule", id: schedule }],
  methods: [],
  alerterIds: [],
});

/** policyProblem says what keeps a policy from being saved, or "". */
export function policyProblem(p: Pick<Policy, "name" | "steps">) {
  if (!p.name.trim()) return "Give the policy a name.";
  if (p.steps.length === 0) return "Add a step.";
  for (const [n, s] of p.steps.entries()) {
    if (s.targets.length + s.alerterIds.length === 0)
      return `Step ${n + 1} pages nobody: add someone or an Alerter.`;
    if (s.targets.some((t) => !t.id)) return `Choose whom step ${n + 1} pages.`;
  }
  return "";
}

/** moveStep swaps a step with its neighbour. */
export function moveStep(steps: Step[], index: number, by: -1 | 1) {
  const out = [...steps];
  const to = index + by;
  if (to < 0 || to >= out.length) return out;
  [out[index], out[to]] = [out[to], out[index]];
  return out;
}

const blank = (schedule = ""): Policy => ({
  id: "",
  name: "",
  description: "",
  repeats: 1,
  ackTimeoutMinutes: 0,
  alerterIds: [],
  fallback: "admins",
  steps: [newStep(schedule)],
  version: 0,
});

/** PolicyEditor creates or changes an escalation policy, step by step. */
export function PolicyEditor({
  policy,
  schedules,
  admin,
  onClose,
  onSaved,
}: {
  policy: Policy | null;
  schedules: Schedule[];
  admin: boolean;
  onClose: () => void;
  onSaved: (p: Policy) => void;
}) {
  const [p, setP] = useState<Policy>(policy ?? blank(schedules[0]?.id));
  const users = usePeople();
  const tenant = useContext(InTenant);
  const [groups, setGroups] = useState<Named[]>([]);
  const [alerters, setAlerters] = useState<Named[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    api<Named[]>(tenant ? "/tenant/groups" : "/iam/groups")
      .then(setGroups)
      .catch(() => {});
    if (admin && !tenant)
      api<Named[]>("/alerters")
        .then(setAlerters)
        .catch(() => {});
  }, [admin, tenant]);
  const setStep = (n: number, s: Step) =>
    setP({ ...p, steps: p.steps.map((x, i) => (i === n ? s : x)) });
  async function save(e: FormEvent) {
    e.preventDefault();
    const problem = policyProblem(p);
    if (problem) return setError(problem);
    try {
      onSaved(
        await api<Policy>(
          "/escalation-policies" + (p.id ? "/" + p.id : ""),
          p.id ? "PUT" : "POST",
          { ...p, now: undefined, warnings: undefined },
        ),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  const named = (kind: Target["kind"]): Named[] =>
    kind === "user"
      ? users
      : kind === "group" || kind === "managers"
        ? groups
        : schedules;
  return (
    <Modal
      title={policy ? `Edit ${policy.name}` : "New Escalation Policy"}
      onClose={onClose}
      wide
    >
      <form className="inc-form inc-policy" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={100}
            value={p.name}
            onChange={(e) => setP({ ...p, name: e.target.value })}
          />
        </Field>
        <ol className="inc-policy-steps">
          {p.steps.map((s, n) => (
            <li key={n}>
              <fieldset className="inc-people">
                <legend>Step {n + 1}</legend>
                {s.targets.map((t, i) => (
                  <div className="inc-target" key={i}>
                    <select
                      aria-label={`Step ${n + 1}, target ${i + 1}: who`}
                      value={t.kind}
                      onChange={(e) =>
                        setStep(n, {
                          ...s,
                          targets: s.targets.map((x, j) =>
                            j === i
                              ? {
                                  kind: e.target.value as Target["kind"],
                                  id: "",
                                }
                              : x,
                          ),
                        })
                      }
                    >
                      {(Object.keys(targetWord) as Target["kind"][])
                        .filter((k) => !tenant || k !== "managers")
                        .map((k) => (
                          <option key={k} value={k}>
                            {targetWord[k]}
                          </option>
                        ))}
                    </select>
                    <select
                      required
                      aria-label={`Step ${n + 1}, target ${i + 1}: which`}
                      value={t.id}
                      onChange={(e) =>
                        setStep(n, {
                          ...s,
                          targets: s.targets.map((x, j) =>
                            j === i ? { ...x, id: e.target.value } : x,
                          ),
                        })
                      }
                    >
                      <option value="">Choose…</option>
                      {t.id && !named(t.kind).some((x) => x.id === t.id) && (
                        <option value={t.id}>Not Listed for You</option>
                      )}
                      {named(t.kind).map((x) => (
                        <option key={x.id} value={x.id}>
                          {x.name}
                        </option>
                      ))}
                    </select>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Remove target ${i + 1} of step ${n + 1}`}
                      onClick={() =>
                        setStep(n, {
                          ...s,
                          targets: s.targets.filter((_, j) => j !== i),
                        })
                      }
                    >
                      <X size={14} aria-hidden="true" />
                    </button>
                  </div>
                ))}
                <div>
                  <button
                    type="button"
                    className="small"
                    disabled={s.targets.length >= 10}
                    onClick={() =>
                      setStep(n, {
                        ...s,
                        targets: [...s.targets, { kind: "user", id: "" }],
                      })
                    }
                  >
                    <Plus size={14} aria-hidden="true" /> Add Target
                  </button>
                </div>
                <div
                  className="inc-methods"
                  role="group"
                  aria-label={`How step ${n + 1} pages`}
                >
                  {(Object.keys(methodWord) as StepMethod[]).map((m) => (
                    <label key={m} className="inc-check">
                      <input
                        type="checkbox"
                        checked={s.methods.includes(m)}
                        onChange={(e) =>
                          setStep(n, {
                            ...s,
                            methods: e.target.checked
                              ? [...s.methods, m]
                              : s.methods.filter((x) => x !== m),
                          })
                        }
                      />{" "}
                      {methodWord[m]}
                    </label>
                  ))}
                  <small className="help-text">
                    {s.methods.length
                      ? "People without these are paged by their own rules."
                      : "None ticked: each person's own rules decide."}
                  </small>
                </div>
                {admin && alerters.length > 0 && (
                  <details>
                    <summary>
                      Alerters
                      {s.alerterIds.length > 0 && ` (${s.alerterIds.length})`}
                    </summary>
                    {alerters.map((a) => (
                      <label key={a.id} className="inc-check">
                        <input
                          type="checkbox"
                          checked={s.alerterIds.includes(a.id)}
                          onChange={(e) =>
                            setStep(n, {
                              ...s,
                              alerterIds: e.target.checked
                                ? [...s.alerterIds, a.id]
                                : s.alerterIds.filter((x) => x !== a.id),
                            })
                          }
                        />{" "}
                        {a.name}
                      </label>
                    ))}
                  </details>
                )}
                <label>
                  Wait{" "}
                  <input
                    type="number"
                    className="inc-minutes"
                    min={1}
                    max={1440}
                    required
                    value={s.delayMinutes}
                    onChange={(e) =>
                      setStep(n, { ...s, delayMinutes: Number(e.target.value) })
                    }
                  />{" "}
                  minutes for an acknowledgement
                </label>
                <div className="inc-actions">
                  <button
                    type="button"
                    className="icon-button"
                    disabled={n === 0}
                    aria-label={`Move step ${n + 1} up`}
                    onClick={() =>
                      setP({ ...p, steps: moveStep(p.steps, n, -1) })
                    }
                  >
                    <ArrowUp size={14} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    disabled={n === p.steps.length - 1}
                    aria-label={`Move step ${n + 1} down`}
                    onClick={() =>
                      setP({ ...p, steps: moveStep(p.steps, n, 1) })
                    }
                  >
                    <ArrowDown size={14} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="small"
                    disabled={p.steps.length === 1}
                    onClick={() =>
                      setP({ ...p, steps: p.steps.filter((_, i) => i !== n) })
                    }
                  >
                    Remove Step
                  </button>
                </div>
              </fieldset>
            </li>
          ))}
        </ol>
        <div>
          <button
            type="button"
            disabled={p.steps.length >= 20}
            onClick={() =>
              setP({
                ...p,
                steps: [
                  ...p.steps,
                  {
                    ...newStep(),
                    targets: [{ kind: "next", id: schedules[0]?.id ?? "" }],
                  },
                ],
              })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Step
          </button>
        </div>
        <Field label="Repeat all steps (times)">
          <input
            type="number"
            min={0}
            max={9}
            value={p.repeats}
            onChange={(e) => setP({ ...p, repeats: Number(e.target.value) })}
          />
        </Field>
        <Field
          label="Page again when an acknowledgement is this old (minutes)"
          hint="0 keeps acknowledgements until the incident moves on."
          helpDoc="incidents"
        >
          <input
            type="number"
            min={0}
            max={1440}
            value={p.ackTimeoutMinutes}
            onChange={(e) =>
              setP({ ...p, ackTimeoutMinutes: Number(e.target.value) })
            }
          />
        </Field>
        <Field label="When nobody acknowledges">
          <select
            value={p.fallback}
            onChange={(e) =>
              setP({ ...p, fallback: e.target.value as Policy["fallback"] })
            }
          >
            <option value="admins">
              {tenant ? "Tell Owners and Admins" : "Alert administrators"}
            </option>
            <option value="none">Leave the incident triggered</option>
          </select>
        </Field>
        <HelpTip doc="incidents" className="muted">
          A push page the device does not confirm in time goes out again through
          the person's next method.
        </HelpTip>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            {policy ? "Save" : "Create"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
