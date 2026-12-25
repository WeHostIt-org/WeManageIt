// What people who manage readiness change: rules for tiers, custom checks
// (over the inventory, or a Flow), and the levels and weights of a score.
import { useState, type FormEvent } from "react";
import { ArrowDown, ArrowUp, Pencil, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { ListState, ReadStatus } from "../../components/ListState";
import { confirmAction } from "../../components/ConfirmDialog";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  blankCheck,
  blankQuery,
  checkInput,
  cleanQuery,
  fieldLabels,
  groups,
  newLevel,
  opLabels,
  ruleWords,
  states,
  takesValue,
  tierLabel,
  type Catalog,
  type CheckInfo,
  type Condition,
  type CustomCheck,
  type Level,
  type Preview,
  type Query,
  type Rule,
  type Settings,
} from "./model";
import { SettingScope } from "../../components/SettingsSection";

/** useSave runs one save at a time and keeps what went wrong. */
function useSave() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const save = (run: () => Promise<unknown>, done: () => void) => {
    setBusy(true);
    setError("");
    run()
      .then(done)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return { busy, error, setError, save };
}

const numberOf = (v: string) => (v === "" ? 0 : Math.trunc(Number(v)));

// --- Rules -----------------------------------------------------------------

const blankRule = (levels: Level[]): Rule => ({
  id: "",
  name: "",
  tiers: [1],
  levelId: levels[levels.length - 1]?.id ?? "",
  alert: false,
  block: false,
  enabled: true,
  version: 0,
  updatedBy: "",
  updatedAt: "",
});

export function RulesView({ levels }: { levels: Level[] }) {
  const read = useList<Rule[]>("/readiness/rules");
  const [editing, setEditing] = useState<Rule | null>(null);
  const [error, setError] = useState("");
  async function remove(r: Rule) {
    if (
      !(await confirmAction({
        title: `Delete Rule “${r.name}”?`,
        body: "Its alerts resolve at the next evaluation, and it blocks nothing any more.",
        confirmLabel: "Delete Rule",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/readiness/rules/${r.id}`, "DELETE");
      setError("");
      void read.retry();
    } catch (e) {
      setError(message(e));
    }
  }
  const list = read.data ?? [];
  const add = (
    <button type="button" onClick={() => setEditing(blankRule(levels))}>
      <Plus size={16} aria-hidden="true" /> New Rule
    </button>
  );
  return (
    <>
      <ErrorBox error={error} />
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading rules…"
        empty={
          <Empty title="No Rules" action={add}>
            A rule says which level the services of a tier must reach. It can
            raise alerts and block deployments.
          </Empty>
        }
      >
        <Panel title="Rules" meta={String(list.length)} action={add} flush>
          <RuleTable
            rules={list}
            levels={levels}
            actions={(r) => [
              { label: "Edit", icon: Pencil, onSelect: () => setEditing(r) },
              {
                label: "Delete",
                icon: Trash2,
                danger: true,
                onSelect: () => void remove(r),
              },
            ]}
          />
        </Panel>
      </ListState>
      {editing && (
        <RuleDialog
          rule={editing}
          levels={levels}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void read.retry();
          }}
        />
      )}
    </>
  );
}

export function RuleTable({
  rules,
  levels,
  actions,
}: {
  rules: Rule[];
  levels: Level[];
  actions: (r: Rule) => RowAction[];
}) {
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Readiness rules"
    >
      <table className="rd-table">
        <thead>
          <tr>
            <th scope="col">Rule</th>
            <th scope="col">What It Does</th>
            <th scope="col">State</th>
            <th scope="col">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {rules.map((r) => (
            <tr key={r.id}>
              <th scope="row">{r.name}</th>
              <td>{ruleWords(r, levels)}</td>
              <td>
                <Status tone={r.enabled ? "good" : "neutral"}>
                  {r.enabled ? "On" : "Off"}
                </Status>
              </td>
              <td>
                <RowMenu label={r.name} actions={actions(r)} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function RuleDialog({
  rule,
  levels,
  onClose,
  onSaved,
}: {
  rule: Rule;
  levels: Level[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [r, setR] = useState(rule);
  const { busy, error, save } = useSave();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const { name, tiers, levelId, alert, block, enabled, version } = r;
    save(
      () =>
        api(
          "/readiness/rules" + (r.id ? "/" + r.id : ""),
          r.id ? "PUT" : "POST",
          { name, tiers, levelId, alert, block, enabled, version },
        ),
      onSaved,
    );
  };
  return (
    <Modal title={r.id ? `Edit ${rule.name}` : "New Rule"} onClose={onClose}>
      <form onSubmit={submit}>
        <Field label="Name" required>
          <input
            required
            maxLength={120}
            value={r.name}
            onChange={(e) => setR({ ...r, name: e.target.value })}
          />
        </Field>
        <fieldset>
          <legend>Tiers</legend>
          {[1, 2, 3, 4].map((t) => (
            <label key={t} className="check">
              <input
                type="checkbox"
                checked={r.tiers.includes(t)}
                onChange={(e) =>
                  setR({
                    ...r,
                    tiers: e.target.checked
                      ? [...r.tiers, t].sort()
                      : r.tiers.filter((x) => x !== t),
                  })
                }
              />
              {tierLabel(t)}
            </label>
          ))}
        </fieldset>
        <Field label="Level to Reach" required>
          <select
            required
            value={r.levelId}
            onChange={(e) => setR({ ...r, levelId: e.target.value })}
          >
            {levels.map((l) => (
              <option key={l.id} value={l.id}>
                {l.name}
              </option>
            ))}
          </select>
        </Field>
        <fieldset>
          <legend>When a Service Is Below It</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={r.alert}
              onChange={(e) => setR({ ...r, alert: e.target.checked })}
            />
            Raise an alert, which a Work project can turn into an issue
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={r.block}
              onChange={(e) => setR({ ...r, block: e.target.checked })}
            />
            Block deployments of its stacks, containers, services and workloads
          </label>
          {r.block && (
            <p role="note">
              Updates that would fix the service are blocked too. Exempt it from
              a check, or turn this off, to deploy one.
            </p>
          )}
        </fieldset>
        <label className="check">
          <input
            type="checkbox"
            checked={r.enabled}
            onChange={(e) => setR({ ...r, enabled: e.target.checked })}
          />
          Rule is on
        </label>
        <ErrorBox error={error} />
        <Buttons
          busy={busy}
          label={r.id ? "Save Rule" : "Create Rule"}
          onClose={onClose}
        />
      </form>
    </Modal>
  );
}

const Buttons = ({
  busy,
  label,
  onClose,
}: {
  busy: boolean;
  label: string;
  onClose: () => void;
}) => (
  <div className="button-row">
    <button type="submit" className="primary" disabled={busy}>
      {busy ? "Saving…" : label}
    </button>
    <button type="button" onClick={onClose}>
      Cancel
    </button>
  </div>
);

// --- Custom checks ---------------------------------------------------------

export function ChecksView({
  catalog,
  admin,
  onChanged,
}: {
  catalog: Catalog;
  admin: boolean;
  onChanged: () => void;
}) {
  const [editing, setEditing] = useState<CustomCheck | null>(null);
  const [error, setError] = useState("");
  async function remove(c: CustomCheck) {
    if (
      !(await confirmAction({
        title: `Delete Check “${c.name}”?`,
        body: "It leaves every scorecard. This cannot be undone.",
        confirmLabel: "Delete Check",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/readiness/checks/${c.id}`, "DELETE");
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }
  const add = (
    <button type="button" onClick={() => setEditing(blankCheck())}>
      <Plus size={16} aria-hidden="true" /> New Check
    </button>
  );
  const list = catalog.custom;
  return (
    <>
      <ErrorBox error={error} />
      <Panel
        title="Custom Checks"
        meta={String(list.length)}
        action={add}
        flush
      >
        {list.length ? (
          <CustomTable
            checks={list}
            actions={(c) => [
              {
                label: "Edit",
                icon: Pencil,
                disabled: c.kind === "flow" && !admin,
                reason: "Only administrators change checks that run a Flow",
                onSelect: () => setEditing(c),
              },
              {
                label: "Delete",
                icon: Trash2,
                danger: true,
                onSelect: () => void remove(c),
              },
            ]}
          />
        ) : (
          <Empty title="No Custom Checks" action={add}>
            Ask your own question of the inventory, or let a Flow answer for
            each service.
          </Empty>
        )}
      </Panel>
      {editing && (
        <CheckDialog
          check={editing}
          catalog={catalog}
          admin={admin}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            onChanged();
          }}
        />
      )}
    </>
  );
}

export function CustomTable({
  checks,
  actions,
}: {
  checks: CustomCheck[];
  actions: (c: CustomCheck) => RowAction[];
}) {
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Custom checks"
    >
      <table className="rd-table">
        <thead>
          <tr>
            <th scope="col">Check</th>
            <th scope="col">Asks</th>
            <th scope="col" className="num">
              Weight
            </th>
            <th scope="col">State</th>
            <th scope="col">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {checks.map((c) => (
            <tr key={c.id}>
              <th scope="row">
                {c.name}
                {c.description && (
                  <span className="rd-detail">{c.description}</span>
                )}
              </th>
              <td>
                {c.kind === "flow"
                  ? `The Flow ${c.flowName || "(deleted)"}, every ${c.everyHours} h`
                  : c.query?.of === "parts"
                    ? "The parts of the service"
                    : "The service"}
              </td>
              <td className="num">{c.weight}</td>
              <td>
                {!c.enabled ? (
                  <Status tone="neutral">Off</Status>
                ) : c.error ? (
                  <Status tone="bad">{c.error}</Status>
                ) : c.answeredAt ? (
                  <Status tone="good">
                    Answered <Ago at={c.answeredAt} />
                  </Status>
                ) : (
                  <Status tone="unknown">Not Answered Yet</Status>
                )}
              </td>
              <td>
                <RowMenu label={c.name} actions={actions(c)} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function CheckDialog({
  check,
  catalog,
  admin,
  onClose,
  onSaved,
}: {
  check: CustomCheck;
  catalog: Catalog;
  admin: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [c, setC] = useState(check);
  const [preview, setPreview] = useState<Preview[] | null>(null);
  const { busy, error, save } = useSave();
  const set = (change: Partial<CustomCheck>) => setC({ ...c, ...change });
  const query = c.query ?? blankQuery();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save(
      () =>
        api(
          "/readiness/checks" + (c.id ? "/" + c.id : ""),
          c.id ? "PUT" : "POST",
          checkInput(c),
        ),
      onSaved,
    );
  };
  const tryIt = () =>
    save(
      async () => {
        const res = await api<{ services: Preview[] }>(
          "/readiness/checks/preview",
          "POST",
          { query: cleanQuery(query) },
        );
        setPreview(res.services);
      },
      () => {},
    );
  return (
    <Modal
      title={c.id ? `Edit ${check.name}` : "New Check"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit}>
        <Field label="Name" required>
          <input
            required
            maxLength={80}
            value={c.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            maxLength={500}
            value={c.description}
            onChange={(e) => set({ description: e.target.value })}
          />
        </Field>
        {admin && catalog.flows && (
          <Field label="Answered By">
            <select
              value={c.kind}
              onChange={(e) =>
                set({ kind: e.target.value as CustomCheck["kind"] })
              }
            >
              <option value="inventory">The Inventory</option>
              <option value="flow">A Flow</option>
            </select>
          </Field>
        )}
        {c.kind === "inventory" ? (
          <>
            <QueryEditor
              query={query}
              fields={catalog.fields}
              comparisons={catalog.comparisons}
              onChange={(q) => {
                set({ query: q });
                setPreview(null);
              }}
            />
            <div className="button-row rd-try">
              <button type="button" disabled={busy} onClick={tryIt}>
                Try It
              </button>
            </div>
            {preview && <PreviewList list={preview} />}
          </>
        ) : (
          <FlowFields check={c} set={set} />
        )}
        <Field label="How to Fix It" hint="Shown to people whose service fails">
          <input
            maxLength={300}
            value={c.fix}
            onChange={(e) => set({ fix: e.target.value })}
          />
        </Field>
        <Field
          label="Link"
          hint="Starts with https:// or #. {id} becomes the service’s ID."
          keepHint
        >
          <input
            maxLength={500}
            value={c.link}
            onChange={(e) => set({ link: e.target.value })}
          />
        </Field>
        <Weight
          label="Weight"
          value={c.weight}
          onChange={(weight) => set({ weight })}
        />
        <label className="check">
          <input
            type="checkbox"
            checked={c.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          Check is on
        </label>
        <ErrorBox error={error} />
        <Buttons
          busy={busy}
          label={c.id ? "Save Check" : "Create Check"}
          onClose={onClose}
        />
      </form>
    </Modal>
  );
}

function FlowFields({
  check: c,
  set,
}: {
  check: CustomCheck;
  set: (change: Partial<CustomCheck>) => void;
}) {
  const flows = useList<{ id: string; name: string }[]>("/flows");
  return (
    <>
      <Field label="Flow" required>
        <select
          required
          value={c.flowId ?? ""}
          onChange={(e) => set({ flowId: e.target.value })}
        >
          <option value="">Choose a Flow</option>
          {(flows.data ?? []).map((f) => (
            <option key={f.id} value={f.id}>
              {f.name}
            </option>
          ))}
        </select>
      </Field>
      <ErrorBox error={flows.error ? message(flows.error) : ""} />
      <Field label="Run Every (Hours)" required>
        <input
          type="number"
          min={1}
          max={720}
          required
          value={c.everyHours ?? 24}
          onChange={(e) => set({ everyHours: numberOf(e.target.value) })}
        />
      </Field>
      <p role="note">
        The Flow runs with your rights and gets every service. Its result names
        each service’s ID with true or false.
      </p>
    </>
  );
}

export function QueryEditor({
  query: q,
  fields,
  comparisons,
  onChange,
}: {
  query: Query;
  fields: string[];
  comparisons: string[];
  onChange: (q: Query) => void;
}) {
  const change = (i: number, next: Partial<Condition>) =>
    onChange({
      ...q,
      conditions: q.conditions.map((c, j) => (j === i ? { ...c, ...next } : c)),
    });
  return (
    <>
      <Field label="Asks">
        <select
          value={q.of}
          onChange={(e) =>
            onChange({ ...q, of: e.target.value as Query["of"] })
          }
        >
          <option value="service">The Service Itself</option>
          <option value="parts">What It Is Made Of</option>
        </select>
      </Field>
      {q.of === "parts" && (
        <div className="rd-pair">
          <Field label="Passes When">
            <select
              value={q.need || "every"}
              onChange={(e) =>
                onChange({ ...q, need: e.target.value as Query["need"] })
              }
            >
              <option value="every">Every Part Matches</option>
              <option value="any">Any Part Matches</option>
              <option value="none">No Part Matches</option>
            </select>
          </Field>
          <Field
            label="Kind of Part"
            hint="Such as container or stack. Empty asks all."
            keepHint
          >
            <input
              maxLength={60}
              value={q.partKind}
              onChange={(e) => onChange({ ...q, partKind: e.target.value })}
            />
          </Field>
        </div>
      )}
      <fieldset>
        <legend>All of These Hold</legend>
        {q.conditions.map((c, i) => (
          <ConditionRow
            key={i}
            n={i + 1}
            condition={c}
            fields={fields}
            comparisons={comparisons}
            onChange={(next) => change(i, next)}
            onRemove={
              q.conditions.length > 1
                ? () =>
                    onChange({
                      ...q,
                      conditions: q.conditions.filter((_, j) => j !== i),
                    })
                : undefined
            }
          />
        ))}
        {q.conditions.length < 10 && (
          <button
            type="button"
            onClick={() =>
              onChange({
                ...q,
                conditions: [
                  ...q.conditions,
                  { field: "name", op: "is", value: "" },
                ],
              })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Condition
          </button>
        )}
      </fieldset>
    </>
  );
}

function ConditionRow({
  n,
  condition: c,
  fields,
  comparisons,
  onChange,
  onRemove,
}: {
  n: number;
  condition: Condition;
  fields: string[];
  comparisons: string[];
  onChange: (c: Partial<Condition>) => void;
  onRemove?: () => void;
}) {
  const fact = c.field.startsWith("facts.");
  return (
    <div className="rd-condition" role="group" aria-label={`Condition ${n}`}>
      <Field label="Field">
        <select
          value={fact ? "facts." : c.field}
          onChange={(e) => onChange({ field: e.target.value })}
        >
          {fields.map((f) => (
            <option key={f} value={f}>
              {fieldLabels[f] ?? f}
            </option>
          ))}
          <option value="facts.">Fact</option>
        </select>
      </Field>
      {fact && (
        <Field label="Fact" required>
          <input
            required
            maxLength={60}
            value={c.field.slice("facts.".length)}
            onChange={(e) => onChange({ field: "facts." + e.target.value })}
          />
        </Field>
      )}
      <Field label="Comparison">
        <select value={c.op} onChange={(e) => onChange({ op: e.target.value })}>
          {comparisons.map((o) => (
            <option key={o} value={o}>
              {opLabels[o] ?? o}
            </option>
          ))}
        </select>
      </Field>
      {takesValue(c.op) && (
        <Field label="Value" required>
          <input
            required
            maxLength={200}
            value={c.value}
            onChange={(e) => onChange({ value: e.target.value })}
          />
        </Field>
      )}
      {onRemove && (
        <button type="button" onClick={onRemove}>
          Remove
          <span className="sr-only"> condition {n}</span>
        </button>
      )}
    </div>
  );
}

export function PreviewList({ list }: { list: Preview[] }) {
  if (!list.length)
    return <p role="status">There is no service to ask about yet.</p>;
  const met = list.filter((p) => p.state === "pass").length;
  return (
    <div role="status">
      <p>
        {met} of {list.length} services meet it.
      </p>
      <ul className="rd-preview">
        {list.map((p) => (
          <li key={p.id}>
            <span>{p.name}</span>
            <Status tone={states[p.state][0]}>{states[p.state][1]}</Status>
            <span className="rd-detail">{p.detail}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

const Weight = ({
  label,
  value,
  onChange,
  hint = "0 to 100. A weight of 0 leaves it out.",
}: {
  label: string;
  value: number;
  onChange: (n: number) => void;
  hint?: string;
}) => (
  <Field label={label} hint={hint || undefined}>
    <input
      type="number"
      min={0}
      max={100}
      value={value}
      onChange={(e) => onChange(numberOf(e.target.value))}
    />
  </Field>
);

// --- Levels, weights and times ---------------------------------------------

export function SettingsView({
  checks,
  onSaved,
}: {
  checks: CheckInfo[];
  onSaved: () => void;
}) {
  const read = useList<Settings>("/readiness/settings", {
    isEmpty: () => false,
  });
  return (
    <>
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading settings…"
        empty={null}
      >
        {read.data && (
          <SettingsForm
            // A saved or newer version starts the form again.
            key={read.data.version}
            settings={read.data}
            checks={checks}
            onSaved={() => {
              void read.retry();
              onSaved();
            }}
          />
        )}
      </ListState>
    </>
  );
}

export function SettingsForm({
  settings,
  checks,
  onSaved,
}: {
  settings: Settings;
  checks: CheckInfo[];
  onSaved: () => void;
}) {
  const [s, setS] = useState(settings);
  const { busy, error, save } = useSave();
  const [saved, setSaved] = useState(false);
  const set = (change: Partial<Settings>) => {
    setSaved(false);
    setS({ ...s, ...change });
  };
  const levels = (list: Level[]) => set({ levels: list });
  const swap = (i: number, j: number) => {
    // The names and checks change places; scores stay in order.
    const list = [...s.levels];
    [list[i], list[j]] = [
      { ...list[j], score: list[i].score },
      { ...list[i], score: list[j].score },
    ];
    levels(list);
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save(
      () => api("/readiness/settings", "PUT", s),
      () => {
        setSaved(true);
        onSaved();
      },
    );
  };
  const time = (
    label: string,
    key:
      | "backupHours"
      | "restoreTestDays"
      | "tlsDays"
      | "intervalMinutes"
      | "historyDays",
    min: number,
    max: number,
  ) => (
    <Field label={label}>
      <input
        type="number"
        min={min}
        max={max}
        required
        value={s[key]}
        onChange={(e) => set({ [key]: numberOf(e.target.value) })}
      />
    </Field>
  );
  return (
    <form onSubmit={submit}>
      <SettingScope scope="instance" value={s} saved={settings} />

      <Panel title="Levels">
        <p className="help-text">
          From the lowest to the highest. A service reaches a level with its
          score and all the checks it requires, and every level below it.
        </p>
        <ol className="rd-levels">
          {s.levels.map((l, i) => (
            <LevelRow
              key={l.id}
              level={l}
              checks={checks}
              onChange={(next) =>
                levels(s.levels.map((x, j) => (j === i ? next : x)))
              }
              onUp={i > 0 ? () => swap(i, i - 1) : undefined}
              onDown={
                i < s.levels.length - 1 ? () => swap(i, i + 1) : undefined
              }
              onRemove={
                s.levels.length > 1
                  ? () => levels(s.levels.filter((_, j) => j !== i))
                  : undefined
              }
            />
          ))}
        </ol>
        {s.levels.length < 10 && (
          <button
            type="button"
            onClick={() => levels([...s.levels, newLevel(s.levels)])}
          >
            <Plus size={16} aria-hidden="true" /> Add Level
          </button>
        )}
      </Panel>
      <Panel title="Weights">
        <p className="help-text">
          How much each check counts, 0 to 100. A weight of 0 turns a check off.
        </p>
        {groups(checks.filter((c) => !c.custom)).map(([group, list]) => (
          <fieldset key={group} className="rd-weights">
            <legend>{group}</legend>
            {list.map((c) => (
              <Weight
                key={c.key}
                label={c.name}
                hint=""
                value={s.weights[c.key] ?? c.defaultWeight}
                onChange={(n) => set({ weights: { ...s.weights, [c.key]: n } })}
              />
            ))}
          </fieldset>
        ))}
      </Panel>
      <Panel title="Times and Alerts">
        <div className="rd-weights">
          {time("Backup Is Recent For (Hours)", "backupHours", 1, 8760)}
          {time(
            "Restore Test Is Recent For (Days)",
            "restoreTestDays",
            1,
            3650,
          )}
          {time("Certificate Must Last (Days)", "tlsDays", 0, 365)}
          {time("Evaluate Every (Minutes)", "intervalMinutes", 15, 1440)}
          {time("Keep Daily Scores (Days)", "historyDays", 30, 3650)}
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={s.alertSlipped}
            onChange={(e) => set({ alertSlipped: e.target.checked })}
          />
          Raise an alert when a service loses a level within a week
        </label>
      </Panel>
      <ErrorBox error={error} />
      <div className="button-row rd-save">
        <button type="submit" className="primary" disabled={busy}>
          {busy ? "Saving…" : "Save Changes"}
        </button>
        {saved && <span role="status">Saved.</span>}
      </div>
    </form>
  );
}

function LevelRow({
  level: l,
  checks,
  onChange,
  onUp,
  onDown,
  onRemove,
}: {
  level: Level;
  checks: CheckInfo[];
  onChange: (l: Level) => void;
  onUp?: () => void;
  onDown?: () => void;
  onRemove?: () => void;
}) {
  const name = l.name || "this level";
  return (
    <li>
      <div className="rd-pair">
        <Field label="Name" required>
          <input
            required
            maxLength={40}
            value={l.name}
            onChange={(e) => onChange({ ...l, name: e.target.value })}
          />
        </Field>
        <Field label="Score Needed" required>
          <input
            type="number"
            min={0}
            max={100}
            required
            value={l.score}
            onChange={(e) =>
              onChange({ ...l, score: numberOf(e.target.value) })
            }
          />
        </Field>
        <button
          type="button"
          aria-label={`Move ${name} down a level`}
          disabled={!onUp}
          onClick={onUp}
        >
          <ArrowUp size={16} aria-hidden="true" />
        </button>
        <button
          type="button"
          aria-label={`Move ${name} up a level`}
          disabled={!onDown}
          onClick={onDown}
        >
          <ArrowDown size={16} aria-hidden="true" />
        </button>
        <button type="button" disabled={!onRemove} onClick={onRemove}>
          Remove
          <span className="sr-only"> {name}</span>
        </button>
      </div>
      <details>
        <summary>
          {l.required.length === 1
            ? "1 check required"
            : `${l.required.length} checks required`}
          <span className="sr-only"> for {name}</span>
        </summary>
        <div className="rd-required">
          {checks.map((c) => (
            <label key={c.key} className="check">
              <input
                type="checkbox"
                checked={l.required.includes(c.key)}
                onChange={(e) =>
                  onChange({
                    ...l,
                    required: e.target.checked
                      ? [...l.required, c.key]
                      : l.required.filter((k) => k !== c.key),
                  })
                }
              />
              {c.name}
            </label>
          ))}
        </div>
      </details>
    </li>
  );
}
