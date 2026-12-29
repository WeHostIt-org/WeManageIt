// The rule builder (docs/WORK.md, Automation Rules): when, if, then. It
// writes and reads the Flow a rule is (rules.ts).
import { useEffect, useState } from "react";
import { ArrowDown, ArrowUp, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { matching } from "../../lib/combobox";
import { shownZone } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { Combobox } from "../../components/Combobox";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { offered, priorities, priorityLabels } from "./choices";
import {
  usable,
  workApi,
  type IssueType,
  type Principals,
  type Project,
  type Status,
} from "./model";
import {
  actionLabels,
  actionsFor,
  changedFields,
  emptyRule,
  newAction,
  placeholders,
  readyRules,
  ruleProblem,
  startFrom,
  toGraph,
  triggerOf,
  triggers,
  type Condition,
  type Rule,
  type RuleAction,
} from "./rules";

type Lists = {
  types: IssueType[];
  statuses: Status[];
  people: Principals["people"];
  projects: Project[];
  components: string[];
};

const conditionFields: Record<Condition["field"], string> = {
  type: "Issue Type",
  priority: "Priority",
  status: "Status",
  labels: "Labels",
  components: "Components",
  assignee: "Assignee",
  reporter: "Reporter",
};

/** RuleBuilder makes a rule, from a ready-made one or from nothing, or
 * changes the one given. */
export function RuleBuilder({
  project,
  saved,
  onClose,
  onSaved,
}: {
  project?: string;
  saved?: { id: string; version: number; rule: Rule };
  onClose: () => void;
  onSaved: (name: string) => void;
}) {
  const [rule, setRule] = useState<Rule | null>(saved?.rule ?? null);
  const [error, setError] = useState("");
  const [lists, setLists] = useState<Lists | null>(null);
  useEffect(() => {
    const parts = project
      ? api<{ name: string; archived: boolean }[]>(
          `/work/projects/${encodeURIComponent(project)}/components`,
        ).then((l) => l.filter((c) => !c.archived).map((c) => c.name))
      : Promise.resolve([]);
    Promise.all([
      workApi.types(),
      workApi.statuses(),
      workApi.principals(),
      workApi.projects(),
      parts,
    ])
      .then(([types, statuses, who, projects, components]) =>
        setLists({
          types: types.filter((t) => !t.archived),
          statuses: usable(
            statuses,
            projects.find((p) => p.key === project)?.id ?? "",
          ).filter((s) => !s.archived),
          people: who.people,
          projects,
          components,
        }),
      )
      .catch((e) => setError(message(e)));
  }, [project]);

  if (!rule)
    return (
      <Library
        onClose={onClose}
        onPick={(x) =>
          setRule(
            x
              ? startFrom(x, project ?? "", shownZone())
              : { ...emptyRule(project), zone: shownZone() },
          )
        }
      />
    );
  const set = (change: Partial<Rule>) => setRule({ ...rule, ...change });
  const trigger = triggerOf(rule.when);
  async function save() {
    if (!rule) return;
    const problem = ruleProblem(rule);
    setError(problem);
    if (problem) return;
    try {
      // A query with a mistake would only show when the rule runs.
      if (rule.wql && (rule.when === "schedule" || trigger.facts))
        await api(
          "/work/search?limit=1&wql=" + encodeURIComponent(`(${rule.wql})`),
        );
      await api(
        "/flows" + (saved ? "/" + saved.id : ""),
        saved ? "PUT" : "POST",
        {
          name: rule.name.trim(),
          description: rule.description.trim(),
          kind: "graph",
          graph: toGraph(rule),
          version: saved?.version ?? 0,
        },
      );
      onSaved(rule.name.trim());
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      key="build"
      wide
      title={saved ? "Edit Rule" : "New Rule"}
      onClose={onClose}
    >
      <form
        className="work-rule"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <div className="work-form">
          <Field label="Name" required>
            <input
              value={rule.name}
              maxLength={80}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Projects">
            <select
              value={rule.project}
              onChange={(e) => set({ project: e.target.value })}
            >
              <option value="">Every Project</option>
              {rule.project &&
                !lists?.projects.some((p) => p.key === rule.project) && (
                  <option value={rule.project}>{rule.project}</option>
                )}
              {lists?.projects.map((p) => (
                <option key={p.id} value={p.key}>
                  {p.name} ({p.key})
                </option>
              ))}
            </select>
          </Field>
        </div>
        <section className="work-rule-step" aria-labelledby="rule-when">
          <h3 id="rule-when">When</h3>
          <div className="work-rule-row">
            <select
              aria-label="What happens"
              value={rule.when}
              onChange={(e) => {
                const may = actionsFor(e.target.value);
                set({
                  when: e.target.value,
                  then: rule.then.filter((a) => may.includes(a.do)),
                });
              }}
            >
              {[...new Set(triggers.map((t) => t.group))].map((g) => (
                <optgroup key={g} label={g}>
                  {triggers
                    .filter((t) => t.group === g)
                    .map((t) => (
                      <option key={t.id} value={t.id}>
                        {t.label}
                      </option>
                    ))}
                </optgroup>
              ))}
            </select>
            {rule.when === "field_changed" && (
              <select
                aria-label="Which field"
                value={rule.changed}
                onChange={(e) => set({ changed: e.target.value })}
              >
                <option value="">Any Field</option>
                {Object.entries(changedFields).map(([id, label]) => (
                  <option key={id} value={id}>
                    {label}
                  </option>
                ))}
              </select>
            )}
            {rule.when === "schedule" && (
              <>
                <select
                  aria-label="How often"
                  value={rule.every}
                  onChange={(e) =>
                    set({ every: e.target.value as Rule["every"] })
                  }
                >
                  <option value="hours">Every Hour</option>
                  <option value="days">Every Day</option>
                  <option value="weeks">Every Monday</option>
                </select>
                {rule.every !== "hours" && (
                  <input
                    type="time"
                    aria-label={"At, in " + rule.zone}
                    title={rule.zone}
                    value={rule.time}
                    onChange={(e) => set({ time: e.target.value })}
                  />
                )}
              </>
            )}
          </div>
          {rule.when === "button" && (
            <p className="work-note">
              The issue’s menu shows the rule’s name to people who may edit the
              issue.
            </p>
          )}
        </section>
        {(trigger.facts || rule.when === "schedule") && (
          <section className="work-rule-step" aria-labelledby="rule-if">
            <h3 id="rule-if">
              {rule.when === "schedule" ? "For Issues Matching" : "If"}
            </h3>
            {trigger.facts &&
              rule.ifs.map((c, i) => (
                <ConditionRow
                  key={i}
                  condition={c}
                  lists={lists}
                  onChange={(next) =>
                    set({ ifs: rule.ifs.map((x, j) => (j === i ? next : x)) })
                  }
                  onRemove={() =>
                    set({ ifs: rule.ifs.filter((_, j) => j !== i) })
                  }
                />
              ))}
            {trigger.facts && (
              <button
                type="button"
                onClick={() =>
                  set({
                    ifs: [
                      ...rule.ifs,
                      { field: "type", not: false, value: "" },
                    ],
                  })
                }
              >
                Add a Condition
              </button>
            )}
            <Field
              label="WQL"
              hint={
                rule.when === "schedule"
                  ? "The issues to act on, up to 200 a run, such as status = Blocked AND updated < -7d."
                  : "Optional. Goes on only when the issue matches this query too, such as due < 0d."
              }
            >
              <input
                value={rule.wql}
                maxLength={2000}
                spellCheck={false}
                onChange={(e) => set({ wql: e.target.value })}
              />
            </Field>
          </section>
        )}
        <section className="work-rule-step" aria-labelledby="rule-then">
          <h3 id="rule-then">Then</h3>
          {rule.then.map((a, i) => (
            <ActionRow
              key={i}
              number={i + 1}
              last={i === rule.then.length - 1}
              action={a}
              lists={lists}
              schedule={rule.when === "schedule"}
              onChange={(next) =>
                set({ then: rule.then.map((x, j) => (j === i ? next : x)) })
              }
              onUp={() => {
                const then = [...rule.then];
                [then[i - 1], then[i]] = [then[i], then[i - 1]];
                set({ then });
              }}
              onDown={() => {
                const then = [...rule.then];
                [then[i + 1], then[i]] = [then[i], then[i + 1]];
                set({ then });
              }}
              onRemove={() =>
                set({ then: rule.then.filter((_, j) => j !== i) })
              }
            />
          ))}
          <select
            aria-label="Add an action"
            value=""
            disabled={rule.then.length >= 10}
            onChange={(e) =>
              set({
                then: [
                  ...rule.then,
                  newAction(e.target.value as RuleAction["do"], rule.project),
                ],
              })
            }
          >
            <option value="">Add an Action…</option>
            {actionsFor(rule.when).map((k) => (
              <option key={k} value={k}>
                {actionLabels[k]}
              </option>
            ))}
          </select>
          <p className="work-note">
            Texts may hold{" "}
            {placeholders(rule.when)
              .map((p) => `{${p}}`)
              .join(", ")}
            .
          </p>
        </section>
        <label className="check">
          <input
            type="checkbox"
            checked={rule.on}
            onChange={(e) => set({ on: e.target.checked })}
          />
          Rule Is On
        </label>
        <p className="work-note">
          The rule acts as you, with your rights. It is kept as a Flow, where
          you see each run.
        </p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button type="submit" className="primary">
            Save Rule
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function Library({
  onClose,
  onPick,
}: {
  onClose: () => void;
  onPick: (x: (typeof readyRules)[number] | null) => void;
}) {
  return (
    <Modal key="pick" wide title="New Rule" onClose={onClose}>
      <p className="work-note">
        Start from a rule that is ready, and change what you like, or from
        nothing.
      </p>
      <Button className="primary" onClick={() => onPick(null)}>
        Start From Nothing
      </Button>
      <div className="work-gallery-main work-rule-library">
        {[...new Set(readyRules.map((x) => x.group))].map((g) => (
          <section key={g} aria-label={g}>
            <h3>{g}</h3>
            <ul>
              {readyRules
                .filter((x) => x.group === g)
                .map((x) => (
                  <li key={x.name}>
                    <button
                      type="button"
                      className="work-template"
                      onClick={() => onPick(x)}
                    >
                      <strong>{x.name}</strong>
                      <span>{x.about}</span>
                    </button>
                  </li>
                ))}
            </ul>
          </section>
        ))}
      </div>
    </Modal>
  );
}

function Remove({ what, onClick }: { what: string; onClick: () => void }) {
  return (
    <button
      type="button"
      className="work-rule-remove"
      aria-label={"Remove " + what}
      title="Remove"
      onClick={onClick}
    >
      <X size={16} aria-hidden="true" />
    </button>
  );
}

function ConditionRow({
  condition: c,
  lists,
  onChange,
  onRemove,
}: {
  condition: Condition;
  lists: Lists | null;
  onChange: (c: Condition) => void;
  onRemove: () => void;
}) {
  const label = conditionFields[c.field];
  const many = c.field === "labels" || c.field === "components";
  return (
    <div className="work-rule-row">
      <select
        aria-label="Condition"
        value={c.field}
        onChange={(e) =>
          onChange({
            ...c,
            field: e.target.value as Condition["field"],
            value: "",
          })
        }
      >
        {Object.entries(conditionFields).map(([id, name]) => (
          <option key={id} value={id}>
            {name}
          </option>
        ))}
      </select>
      <select
        aria-label={label + " is or is not"}
        value={c.not ? "not" : "is"}
        onChange={(e) => onChange({ ...c, not: e.target.value === "not" })}
      >
        <option value="is">{many ? "Has" : "Is"}</option>
        <option value="not">{many ? "Has Not" : "Is Not"}</option>
      </select>
      <ValueInput
        field={c.field}
        value={c.value}
        lists={lists}
        onChange={(value) => onChange({ ...c, value })}
      />
      <Remove what={"condition on " + label} onClick={onRemove} />
    </div>
  );
}

function ValueInput({
  field,
  value,
  lists,
  onChange,
}: {
  field: Condition["field"];
  value: string;
  lists: Lists | null;
  onChange: (v: string) => void;
}) {
  const label = conditionFields[field] + " value";
  let options: [string, string][] | null = null;
  if (field === "type")
    options = lists?.types.map((t) => [t.name, t.name]) ?? [];
  else if (field === "status")
    options = lists?.statuses.map((s) => [s.name, s.name]) ?? [];
  else if (field === "priority")
    options = offered(priorities, value).map((p) => [
      p,
      priorityLabels[p] ?? p,
    ]);
  else if (field === "assignee" || field === "reporter")
    options = [
      ["", "Nobody"],
      ...(lists?.people.map((p): [string, string] => [p.id, p.name]) ?? []),
    ];
  else if (field === "components" && lists?.components.length)
    options = lists.components.map((x) => [x, x]);
  if (!options)
    return (
      <input
        aria-label={label}
        value={value}
        maxLength={80}
        onChange={(e) => onChange(e.target.value)}
      />
    );
  return (
    <select
      aria-label={label}
      value={value}
      onChange={(e) => onChange(e.target.value)}
    >
      {!options.some(([id]) => id === value) && (
        <option value={value}>{value || "Choose…"}</option>
      )}
      {options.map(([id, name]) => (
        <option key={id} value={id}>
          {name}
        </option>
      ))}
    </select>
  );
}

function ActionRow({
  action: a,
  number,
  last,
  lists,
  schedule,
  onChange,
  onUp,
  onDown,
  onRemove,
}: {
  action: RuleAction;
  number: number;
  last: boolean;
  lists: Lists | null;
  schedule: boolean;
  onChange: (a: RuleAction) => void;
  onUp: () => void;
  onDown: () => void;
  onRemove: () => void;
}) {
  const name = `${number}. ${actionLabels[a.do]}`;
  const text = (
    label: string,
    value: string,
    change: (v: string) => RuleAction,
    long = false,
  ) => (
    <Field label={label}>
      {long ? (
        <textarea
          value={value}
          maxLength={4000}
          rows={2}
          onChange={(e) => onChange(change(e.target.value))}
        />
      ) : (
        <input
          value={value}
          maxLength={500}
          onChange={(e) => onChange(change(e.target.value))}
        />
      )}
    </Field>
  );
  return (
    <fieldset className="work-rule-action">
      <legend>{name}</legend>
      <span className="work-rule-tools">
        <button
          type="button"
          aria-label={"Move up " + name}
          title="Move Up"
          disabled={number === 1}
          onClick={onUp}
        >
          <ArrowUp size={16} aria-hidden="true" />
        </button>
        <button
          type="button"
          aria-label={"Move down " + name}
          title="Move Down"
          disabled={last}
          onClick={onDown}
        >
          <ArrowDown size={16} aria-hidden="true" />
        </button>
        <Remove what={name} onClick={onRemove} />
      </span>
      {a.do === "transition" && (
        <>
          <Field
            label="To"
            hint="A transition’s name, which is usually its status’s. The rule stops when the workflow does not offer it."
          >
            <Combobox
              text={a.to}
              onText={(to) => onChange({ ...a, to })}
              options={matching(
                (lists?.statuses ?? []).map((s) => ({
                  value: s.name,
                  label: s.name,
                })),
                lists?.statuses.some((s) => s.name === a.to) ? "" : a.to,
              )}
              onPick={(to) => onChange({ ...a, to })}
              selected={a.to}
              maxLength={80}
              empty=""
            />
          </Field>
          {text(
            "With a Comment",
            a.comment,
            (comment) => ({ ...a, comment }),
            true,
          )}
        </>
      )}
      {a.do === "assign" && (
        <Field label="To">
          <select
            value={a.to}
            onChange={(e) => onChange({ ...a, to: e.target.value })}
          >
            {!a.to && <option value="">Choose…</option>}
            <option value="reporter">The Reporter</option>
            <option value="nobody">Nobody</option>
            {a.to &&
              !["reporter", "nobody"].includes(a.to) &&
              !lists?.people.some((p) => p.id === a.to) && (
                <option value={a.to}>Current Person</option>
              )}
            {lists?.people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {a.do === "priority" && (
        <Field label="To">
          <ValueInput
            field="priority"
            value={a.value}
            lists={lists}
            onChange={(value) => onChange({ ...a, value })}
          />
        </Field>
      )}
      {a.do === "label" && text("Label", a.value, (value) => ({ ...a, value }))}
      {a.do === "comment" &&
        text("Comment", a.text, (t) => ({ ...a, text: t }), true)}
      {a.do === "create" && (
        <Field label="Project">
          <select
            value={a.project}
            onChange={(e) => onChange({ ...a, project: e.target.value })}
          >
            {!lists?.projects.some((p) => p.key === a.project) && (
              <option value={a.project}>{a.project || "Choose…"}</option>
            )}
            {lists?.projects.map((p) => (
              <option key={p.id} value={p.key}>
                {p.name} ({p.key})
              </option>
            ))}
          </select>
        </Field>
      )}
      {(a.do === "create" || a.do === "subtask") && (
        <>
          <Field label="Issue Type">
            <ValueInput
              field="type"
              value={a.type}
              lists={
                lists && {
                  ...lists,
                  types: lists.types.filter(
                    (t) => t.level < 0 === (a.do === "subtask"),
                  ),
                }
              }
              onChange={(type) => onChange({ ...a, type })}
            />
          </Field>
          {text("Summary", a.summary, (summary) => ({ ...a, summary }))}
        </>
      )}
      {a.do === "create" &&
        text(
          "Description",
          a.description,
          (description) => ({ ...a, description }),
          true,
        )}
      {a.do === "alert" && (
        <>
          <Field label="Level">
            <select
              value={a.level}
              onChange={(e) =>
                onChange({ ...a, level: e.target.value as "info" })
              }
            >
              <option value="info">Info</option>
              <option value="warning">Warning</option>
              <option value="critical">Critical</option>
            </select>
          </Field>
          {text("Title", a.title, (title) => ({ ...a, title }))}
          {text("Message", a.message, (m) => ({ ...a, message: m }), true)}
          <p className="work-note">
            Goes where your alert routing rules send it.
          </p>
        </>
      )}
      {a.do === "request" && (
        <>
          {text("URL", a.url, (url) => ({ ...a, url }))}
          <p className="work-note">
            Sends {schedule ? "each issue" : "what happened"} as JSON.
          </p>
        </>
      )}
    </fieldset>
  );
}
