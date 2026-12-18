// Work goals (WK7): outcomes with a target date and a status, and the
// progress of the issues linked to them. Only issues you may browse are
// named or counted.
import { useEffect, useState } from "react";
import { message } from "../../lib/api";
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
  goalStatusLabels,
  issueHash,
  planApi,
  type Goal,
  type GoalStatus,
} from "./model";
import "./work.css";

function GoalEditor({
  goal,
  onSaved,
  onClose,
}: {
  goal: Goal | null;
  onSaved: () => void;
  onClose: () => void;
}) {
  const [form, setForm] = useState({
    name: goal?.name ?? "",
    description: goal?.description ?? "",
    targetDate: goal?.targetDate ?? "",
    status: (goal?.status ?? "on_track") as GoalStatus,
    archived: goal?.archived ?? false,
    issues: goal?.issues.map((i) => i.key).join(" ") ?? "",
  });
  const [error, setError] = useState("");
  return (
    <Modal title={goal ? "Edit Goal" : "New Goal"} onClose={onClose}>
      <Field label="Name" required>
        <input
          value={form.name}
          maxLength={200}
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
      <div className="work-filters">
        <Field label="Target Date">
          <input
            type="date"
            value={form.targetDate}
            onChange={(e) => setForm({ ...form, targetDate: e.target.value })}
          />
        </Field>
        <Field label="Status">
          <select
            value={form.status}
            onChange={(e) =>
              setForm({ ...form, status: e.target.value as GoalStatus })
            }
          >
            {Object.entries(goalStatusLabels).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <Field
        label="Issues"
        hint="Keys of the issues that deliver it, separated by spaces."
      >
        <input
          value={form.issues}
          maxLength={2000}
          spellCheck={false}
          onChange={(e) => setForm({ ...form, issues: e.target.value })}
        />
      </Field>
      {goal && (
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
              await planApi.saveGoal(goal?.id ?? "", {
                name: form.name,
                description: form.description,
                targetDate: form.targetDate,
                status: form.status,
                archived: form.archived,
                issueKeys: form.issues
                  .split(/[\s,]+/)
                  .map((k) => k.trim().toUpperCase())
                  .filter(Boolean),
              });
              onSaved();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Save Goal
        </Button>
      </div>
    </Modal>
  );
}

export default function WorkGoals() {
  const [goals, setGoals] = useState<Goal[] | null>(null);
  const [archived, setArchived] = useState(false);
  const [editing, setEditing] = useState<Goal | null | undefined>(undefined);
  const [error, setError] = useState("");
  const load = () =>
    planApi
      .goals(archived)
      .then(setGoals)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [archived]);
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Goals"
        description="Outcomes and the progress of the work that delivers them."
        action={<Button onClick={() => setEditing(null)}>New Goal</Button>}
      />
      <ErrorBox error={error} />
      <label className="check">
        <input
          type="checkbox"
          checked={archived}
          onChange={(e) => setArchived(e.target.checked)}
        />
        Show Archived Goals
      </label>
      {!goals ? (
        !error && <LoadingPlaceholder label="Loading goals" />
      ) : goals.length === 0 ? (
        <p className="work-note">
          No goals yet. A goal names an outcome and the issues that deliver it.
        </p>
      ) : (
        goals.map((g) => (
          <Panel
            key={g.id}
            title={g.name}
            meta={goalStatusLabels[g.status]}
            action={
              g.canEdit && <Button onClick={() => setEditing(g)}>Edit</Button>
            }
          >
            {g.description && <p>{g.description}</p>}
            <div
              className="work-progress"
              role="progressbar"
              aria-label={`${g.name} progress`}
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={g.progress}
            >
              <span style={{ width: `${g.progress}%` }} />
            </div>
            <p className="work-muted">
              {g.progress}% done
              {g.targetDate && `, target ${g.targetDate}`}
              {g.ownerName && `, owned by ${g.ownerName}`}
              {g.archived && ", archived"}
            </p>
            {g.issues.length > 0 && (
              <ul className="work-list">
                {g.issues.map((i) => (
                  <li key={i.id}>
                    <a href={issueHash(i.key)}>
                      {i.key} {i.summary}
                    </a>
                    <Badge>{i.statusName}</Badge>
                    <span className="work-muted">{i.progress}%</span>
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        ))
      )}
      {editing !== undefined && (
        <GoalEditor
          goal={editing}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            void load();
          }}
        />
      )}
    </div>
  );
}
