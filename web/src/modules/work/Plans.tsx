// Work plans (WK7): projects and teams planned together, with a roll-up,
// a timeline, scenarios to try dates without touching the issues, team
// capacity and risks. A plan never widens anyone's rights: each person sees
// only the projects of it they may browse.
import { useEffect, useState } from "react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Badge,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Panel } from "../../components/workspace";
import {
  addDays,
  isoDate,
  issueHash,
  minutesText,
  planApi,
  workApi,
  type Plan,
  type PlanInput,
  type PlanView,
  type Project,
  type Risk,
  type Team,
  type TeamCapacity,
  type TimelineItem,
} from "./model";
import "./work.css";
import { RescheduleDialog, TimelineChart } from "./Timeline";

const riskStatusLabels: Record<Risk["status"], string> = {
  open: "Open",
  mitigated: "Mitigated",
  closed: "Closed",
};

/** CapacityTable shows a team's hours against its assigned work. */
export function CapacityTable({ c }: { c: TeamCapacity }) {
  return (
    <div className="work-table-wrap">
      <table className="work-table">
        <caption className="work-small-title">
          {c.name}: {Math.round(c.assignedHours)} of{" "}
          {Math.round(c.capacityHours)} hours, {c.from} to {c.to}
        </caption>
        <thead>
          <tr>
            <th scope="col">Person</th>
            <th scope="col">Capacity</th>
            <th scope="col">Assigned</th>
            <th scope="col">Days Off</th>
            <th scope="col">Unestimated</th>
          </tr>
        </thead>
        <tbody>
          {c.members.map((m) => (
            <tr key={m.userId}>
              <td>
                {m.name} {m.overCapacity && <Badge>Over Capacity</Badge>}
              </td>
              <td>{Math.round(m.capacityHours)} h</td>
              <td>
                {Math.round(m.assignedHours)} h, {m.assignedIssues} issues
              </td>
              <td>{m.absentDays}</td>
              <td>{m.unestimatedOpen}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function PlanEditor({
  plan,
  projects,
  teams,
  onSaved,
  onClose,
}: {
  plan: Plan | null;
  projects: Project[];
  teams: Team[];
  onSaved: (p: Plan) => void;
  onClose: () => void;
}) {
  const [form, setForm] = useState<PlanInput>({
    name: plan?.name ?? "",
    description: plan?.description ?? "",
    projectIds: plan?.projectIds ?? [],
    teamIds: plan?.teamIds ?? [],
    shared: plan?.shared ?? true,
    archived: plan?.archived ?? false,
  });
  const [error, setError] = useState("");
  const toggle = (k: "projectIds" | "teamIds", id: string, on: boolean) =>
    setForm({
      ...form,
      [k]: on ? [...form[k], id] : form[k].filter((x) => x !== id),
    });
  return (
    <Modal title={plan ? "Edit Plan" : "New Plan"} onClose={onClose}>
      <Field label="Name" required>
        <input
          value={form.name}
          maxLength={120}
          onChange={(e) => setForm({ ...form, name: e.target.value })}
        />
      </Field>
      <Field label="Description">
        <textarea
          value={form.description}
          maxLength={4000}
          onChange={(e) => setForm({ ...form, description: e.target.value })}
        />
      </Field>
      <fieldset className="work-checks">
        <legend>Projects</legend>
        {projects.map((p) => (
          <label key={p.id} className="check">
            <input
              type="checkbox"
              checked={form.projectIds.includes(p.id)}
              onChange={(e) => toggle("projectIds", p.id, e.target.checked)}
            />
            {p.name}
          </label>
        ))}
      </fieldset>
      <fieldset className="work-checks">
        <legend>Teams</legend>
        {teams.length === 0 && (
          <p className="work-note">
            No teams yet. Administrators add them on Work Settings, Teams.
          </p>
        )}
        {teams.map((t) => (
          <label key={t.id} className="check">
            <input
              type="checkbox"
              checked={form.teamIds.includes(t.id)}
              onChange={(e) => toggle("teamIds", t.id, e.target.checked)}
            />
            {t.name}
          </label>
        ))}
      </fieldset>
      <label className="check">
        <input
          type="checkbox"
          checked={form.shared}
          onChange={(e) => setForm({ ...form, shared: e.target.checked })}
        />
        Show to People Who May Browse Its Projects
      </label>
      {plan && (
        <label className="check">
          <input
            type="checkbox"
            checked={form.archived}
            onChange={(e) => setForm({ ...form, archived: e.target.checked })}
          />
          Archived
        </label>
      )}
      <ErrorBox error={error} />
      <div className="work-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={!form.name.trim()}
          onClick={async () => {
            setError("");
            try {
              onSaved(await planApi.savePlan(plan?.id ?? "", form));
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Save Plan
        </Button>
      </div>
    </Modal>
  );
}

function RiskEditor({
  plan,
  risk,
  onSaved,
  onClose,
}: {
  plan: string;
  risk: Partial<Risk>;
  onSaved: () => void;
  onClose: () => void;
}) {
  const [r, setR] = useState<Partial<Risk>>({
    likelihood: 3,
    impact: 3,
    status: "open",
    ...risk,
  });
  const [error, setError] = useState("");
  return (
    <Modal title={risk.id ? "Edit Risk" : "Add Risk"} onClose={onClose}>
      <Field label="Title" required>
        <input
          value={r.title ?? ""}
          maxLength={200}
          onChange={(e) => setR({ ...r, title: e.target.value })}
        />
      </Field>
      <Field label="Description">
        <textarea
          value={r.description ?? ""}
          maxLength={4000}
          onChange={(e) => setR({ ...r, description: e.target.value })}
        />
      </Field>
      <div className="work-filters">
        <Field label="Likelihood (1 to 5)">
          <input
            type="number"
            min={1}
            max={5}
            value={r.likelihood}
            onChange={(e) => setR({ ...r, likelihood: Number(e.target.value) })}
          />
        </Field>
        <Field label="Impact (1 to 5)">
          <input
            type="number"
            min={1}
            max={5}
            value={r.impact}
            onChange={(e) => setR({ ...r, impact: Number(e.target.value) })}
          />
        </Field>
        <Field label="Status">
          <select
            value={r.status}
            onChange={(e) =>
              setR({ ...r, status: e.target.value as Risk["status"] })
            }
          >
            {Object.entries(riskStatusLabels).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Issue" hint="The key of an issue that tracks it.">
          <input
            value={r.issueKey ?? ""}
            maxLength={20}
            spellCheck={false}
            onChange={(e) => setR({ ...r, issueKey: e.target.value.trim() })}
          />
        </Field>
      </div>
      <ErrorBox error={error} />
      <div className="work-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={!r.title?.trim()}
          onClick={async () => {
            setError("");
            try {
              await planApi.saveRisk(plan, r);
              onSaved();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Save Risk
        </Button>
      </div>
    </Modal>
  );
}

function PlanPage({
  id,
  projects,
  teams,
  onBack,
}: {
  id: string;
  projects: Project[];
  teams: Team[];
  onBack: () => void;
}) {
  const [scenario, setScenario] = useState("");
  const [view, setView] = useState<PlanView | null>(null);
  const [editing, setEditing] = useState(false);
  const [risk, setRisk] = useState<Partial<Risk> | null>(null);
  const [open, setOpen] = useState<TimelineItem | null>(null);
  const [naming, setNaming] = useState<string | null>(null);
  const [applying, setApplying] = useState(false);
  const [scheduling, setScheduling] = useState<{
    name: string;
    start: string;
  } | null>(null);
  const [scheduleError, setScheduleError] = useState("");
  const [said, setSaid] = useState("");
  const [error, setError] = useState("");
  const load = () =>
    planApi
      .plan(id, scenario)
      .then(setView)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [id, scenario]);
  if (!view)
    return (
      <>
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading the plan" />}
      </>
    );
  const current = view.scenarios.find((s) => s.id === scenario);
  const editable = view.plan.canEdit;
  async function move(i: TimelineItem, start: string, due: string) {
    setError("");
    try {
      if (current) {
        // In a scenario the dates change only in the scenario.
        await planApi.moveInScenario(id, current.id, i.key, start, due);
        setSaid(`Moved ${i.key} in ${current.name}; the issue is unchanged.`);
      } else {
        await workApi.schedule(i.key, start, due);
        setSaid(`Moved ${i.key}.`);
      }
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const r = view.rollup;
  // Undated issues are counted as unscheduled, not drawn.
  const dated = view.timeline.items.filter((i) => i.startDate || i.dueDate);
  const days = dated.flatMap((i) => [i.startDate, i.dueDate]).filter(Boolean);
  const first = days.reduce((a, b) => (b < a ? b : a), days[0] ?? "");
  const last = days.reduce((a, b) => (b > a ? b : a), days[0] ?? "");
  return (
    <>
      <div className="work-actions">
        <button type="button" onClick={onBack}>
          All Plans
        </button>
        {editable && (
          <Button onClick={() => setEditing(true)}>Edit Plan</Button>
        )}
      </div>
      <h2 className="work-plan-title">{view.plan.name}</h2>
      {view.plan.description && <p>{view.plan.description}</p>}
      <ErrorBox error={error} />
      {said && <p role="status">{said}</p>}
      <dl className="work-stats">
        <div>
          <dt>Issues</dt>
          <dd>
            {r.done} of {r.issues} done
          </dd>
        </div>
        <div>
          <dt>Dates</dt>
          <dd>{r.start && r.end ? `${r.start} to ${r.end}` : "None yet"}</dd>
        </div>
        <div>
          <dt>Estimate</dt>
          <dd>
            {minutesText(r.estimateMinutes)}, {r.points} points
          </dd>
        </div>
        <div>
          <dt>Unscheduled</dt>
          <dd>{r.unscheduled}</dd>
        </div>
        <div>
          <dt>Late</dt>
          <dd>{r.late}</dd>
        </div>
      </dl>
      <p className="work-note">
        Projects you may browse:{" "}
        {view.projects.map((p) => p.name).join(", ") || "none"}.
      </p>
      <Panel
        title="Timeline"
        action={
          <div className="work-actions">
            <Field label="Scenario">
              <select
                value={scenario}
                onChange={(e) => setScenario(e.target.value)}
              >
                <option value="">The Issues as They Are</option>
                {view.scenarios.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            {editable && (
              <>
                <Button onClick={() => setNaming("")}>New Scenario</Button>
                <Button
                  onClick={() => {
                    setScheduleError("");
                    setScheduling({ name: "", start: isoDate(new Date()) });
                  }}
                >
                  Schedule Automatically
                </Button>
              </>
            )}
          </div>
        }
      >
        {current && (
          <div className="work-note">
            <p>
              Scenario {current.name}: {current.changes.length} changed dates.
              Moving bars changes the scenario only.
            </p>
            {editable && (
              <div className="work-actions">
                <Button onClick={() => setApplying(true)}>
                  Apply to the Issues
                </Button>
                <Button
                  onClick={async () => {
                    try {
                      await planApi.archiveScenario(id, current.id);
                      setScenario("");
                      setSaid(`Archived ${current.name}.`);
                    } catch (e) {
                      setError(message(e));
                    }
                  }}
                >
                  Archive Scenario
                </Button>
              </div>
            )}
          </div>
        )}
        {dated.length === 0 ? (
          <p className="work-note">
            No issue of this plan you may browse has a start or due date.
          </p>
        ) : (
          <TimelineChart
            items={dated}
            releases={view.timeline.releases}
            from={addDays(first, -7)}
            to={addDays(last, 30)}
            onMove={editable || !current ? move : undefined}
            onOpen={setOpen}
          />
        )}
      </Panel>
      <Panel title="Capacity">
        {view.capacity.length === 0 ? (
          <p className="work-note">Add teams to the plan to see capacity.</p>
        ) : (
          view.capacity.map((c) => <CapacityTable key={c.teamId} c={c} />)
        )}
      </Panel>
      <Panel
        title="Risks"
        meta={String(view.risks.length)}
        action={
          editable && <Button onClick={() => setRisk({})}>Add Risk</Button>
        }
      >
        {view.risks.length === 0 ? (
          <p className="work-note">No risks recorded.</p>
        ) : (
          <>
            <p className="help-text">
              A risk's score is its likelihood times its impact, each from 1 to
              5, as the plan's owner entered them.
            </p>
            <ul className="work-list">
              {view.risks.map((x) => (
                <li key={x.id}>
                  <span>
                    <strong>{x.title}</strong>{" "}
                    <Badge>Score {x.score} of 25</Badge>{" "}
                    <span className="work-muted">
                      Likelihood {x.likelihood}, impact {x.impact} ·{" "}
                      {riskStatusLabels[x.status]}
                      {x.issueKey && (
                        <>
                          {" · "}
                          <a href={issueHash(x.issueKey)}>{x.issueKey}</a>
                        </>
                      )}
                      {" · updated " + formatDateTime(x.updatedAt)}
                    </span>
                  </span>
                  {editable && (
                    <Button
                      aria-label={`Edit ${x.title}`}
                      onClick={() => setRisk(x)}
                    >
                      Edit
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          </>
        )}
      </Panel>
      {editing && (
        <PlanEditor
          plan={view.plan}
          projects={projects}
          teams={teams}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            void load();
          }}
        />
      )}
      {risk && (
        <RiskEditor
          plan={id}
          risk={risk}
          onClose={() => setRisk(null)}
          onSaved={() => {
            setRisk(null);
            void load();
          }}
        />
      )}
      {naming !== null && (
        <Modal title="New Scenario" onClose={() => setNaming(null)}>
          <p className="help-text">
            A scenario keeps the dates you try for this plan apart from the
            issues, until you apply it.
          </p>
          <Field label="Name" required>
            <input
              value={naming}
              maxLength={120}
              onChange={(e) => setNaming(e.target.value)}
            />
          </Field>
          <div className="work-actions">
            <button type="button" onClick={() => setNaming(null)}>
              Cancel
            </button>
            <Button
              className="primary"
              disabled={!naming.trim()}
              onClick={async () => {
                try {
                  const s = await planApi.saveScenario(id, { name: naming });
                  setNaming(null);
                  await load();
                  setScenario(s.id);
                } catch (e) {
                  setError(message(e));
                }
              }}
            >
              Add Scenario
            </Button>
          </div>
        </Modal>
      )}
      {scheduling && (
        <Modal
          title="Schedule Automatically"
          onClose={() => setScheduling(null)}
        >
          <p className="help-text">
            Makes a scenario: open issues start after what blocks them, within
            the hours of the plan&apos;s teams. The issues stay as they are.
          </p>
          <Field label="Start">
            <input
              type="date"
              value={scheduling.start}
              onChange={(e) =>
                setScheduling({ ...scheduling, start: e.target.value })
              }
            />
          </Field>
          <Field label="Scenario Name">
            <input
              value={scheduling.name}
              maxLength={80}
              placeholder={`Schedule From ${scheduling.start}`}
              onChange={(e) =>
                setScheduling({ ...scheduling, name: e.target.value })
              }
            />
          </Field>
          <ErrorBox error={scheduleError} />
          <div className="work-actions">
            <button type="button" onClick={() => setScheduling(null)}>
              Cancel
            </button>
            <Button
              className="primary"
              disabled={!scheduling.start}
              onClick={async () => {
                setScheduleError("");
                try {
                  const out = await planApi.schedule(id, scheduling);
                  setScheduling(null);
                  setScenario(out.scenario.id);
                  setSaid(
                    `Scheduled ${out.placed} issues in ${out.scenario.name}.` +
                      (out.unplaced.length
                        ? ` No room within three years for ${out.unplaced.join(", ")}.`
                        : ""),
                  );
                } catch (e) {
                  setScheduleError(message(e));
                }
              }}
            >
              Make Schedule
            </Button>
          </div>
        </Modal>
      )}
      {applying && current && (
        <Modal
          title={`Apply ${current.name}?`}
          onClose={() => setApplying(false)}
        >
          <p>
            The {current.changes.length} changed dates are written to the
            issues, as you. Issues you may not edit are skipped, and so are
            issues changed since they were moved here.
          </p>
          <div className="work-actions">
            <button type="button" onClick={() => setApplying(false)}>
              Cancel
            </button>
            <Button
              className="primary"
              onClick={async () => {
                try {
                  const out = await planApi.applyScenario(id, current.id);
                  setApplying(false);
                  setSaid(
                    `Applied ${out.applied.length} dates` +
                      (out.skipped.length
                        ? `; skipped ${out.skipped.length} you may not edit`
                        : "") +
                      (out.conflicted.length
                        ? `; left ${out.conflicted.join(", ")}, changed since they were moved.`
                        : "."),
                  );
                  await load();
                } catch (e) {
                  setError(message(e));
                }
              }}
            >
              Apply Dates
            </Button>
          </div>
        </Modal>
      )}
      {open && (
        <RescheduleDialog
          item={{ ...open, canEdit: open.canEdit && (editable || !current) }}
          onClose={() => setOpen(null)}
          onSave={(s, d) => move(open, s, d)}
        />
      )}
    </>
  );
}

export default function WorkPlans() {
  const [plans, setPlans] = useState<Plan[] | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [teams, setTeams] = useState<Team[]>([]);
  const [archived, setArchived] = useState(false);
  const [creating, setCreating] = useState(false);
  const [id, setId] = useState(
    () =>
      new URLSearchParams(location.hash.split("?")[1] || "").get("plan") || "",
  );
  const [error, setError] = useState("");
  const load = () =>
    planApi
      .plans(archived)
      .then(setPlans)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [archived]);
  useEffect(() => {
    workApi
      .projects()
      .then(setProjects)
      .catch(() => {});
    planApi
      .teams()
      .then(setTeams)
      .catch(() => {});
  }, []);
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Plans"
        description="Projects and teams planned together, with scenarios, capacity and risks."
      />
      <ErrorBox error={error} />
      {id ? (
        <PlanPage
          id={id}
          projects={projects}
          teams={teams}
          onBack={() => {
            setId("");
            void load();
          }}
        />
      ) : (
        <Panel
          title="Plans"
          meta={plans ? String(plans.length) : undefined}
          action={<Button onClick={() => setCreating(true)}>New Plan</Button>}
        >
          <label className="check">
            <input
              type="checkbox"
              checked={archived}
              onChange={(e) => setArchived(e.target.checked)}
            />
            Show Archived Plans
          </label>
          {!plans ? (
            <LoadingPlaceholder label="Loading plans" />
          ) : plans.length === 0 ? (
            <p className="work-note">
              No plans yet. A plan groups projects and teams to see their dates,
              capacity and risks together.
            </p>
          ) : (
            <ul className="work-list">
              {plans.map((p) => (
                <li key={p.id}>
                  <button
                    type="button"
                    className="work-link-button"
                    onClick={() => setId(p.id)}
                  >
                    {p.name}
                  </button>
                  <span className="work-muted">
                    {p.ownerName}
                    {p.archived && " · archived"}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </Panel>
      )}
      {creating && (
        <PlanEditor
          plan={null}
          projects={projects}
          teams={teams}
          onClose={() => setCreating(false)}
          onSaved={(p) => {
            setCreating(false);
            setId(p.id);
          }}
        />
      )}
    </div>
  );
}
