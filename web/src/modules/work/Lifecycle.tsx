// What happens to a whole issue besides editing it: cloning it, moving it to
// another project and flagging it.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  can,
  workApi,
  type Field as WorkField,
  type Issue,
  type MovePlan,
  type Project,
} from "./model";
import { CustomInput, usePeople } from "./ui";

const pathOf = (i: Issue) => "/work/issues/" + encodeURIComponent(i.key);

export function CloneIssue({
  issue,
  onClose,
  onDone,
}: {
  issue: Issue;
  onClose: () => void;
  onDone: (i: Issue) => void;
}) {
  const [form, setForm] = useState({
    summary: issue.summary,
    attachments: false,
    links: false,
    children: false,
  });
  const [error, setError] = useState("");
  const check = (k: "attachments" | "links" | "children", label: string) => (
    <label className="check">
      <input
        type="checkbox"
        checked={form[k]}
        onChange={(e) => setForm({ ...form, [k]: e.target.checked })}
      />
      {label}
    </label>
  );
  return (
    <Modal title={`Clone ${issue.key}`} onClose={onClose}>
      <div className="work-form">
        <Field label="Summary" required>
          <input
            value={form.summary}
            maxLength={255}
            onChange={(e) => setForm({ ...form, summary: e.target.value })}
          />
        </Field>
        <fieldset className="work-step">
          <legend>Also Copy</legend>
          {check("attachments", "Files")}
          {check("links", "Links to other issues")}
          {(issue.children?.length ?? 0) > 0 &&
            check("children", `Child issues (${issue.children?.length})`)}
        </fieldset>
        <p className="help-text">
          Comments, votes, work logs and history stay with {issue.key}. The new
          issue links back to it.
        </p>
      </div>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={!form.summary.trim()}
          onClick={async () => {
            setError("");
            try {
              onDone(await api<Issue>(pathOf(issue) + "/clone", "POST", form));
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Clone Issue
        </Button>
      </div>
    </Modal>
  );
}

/** MoveIssue moves an issue to another project: what it would lose and need
 * there shows before anything changes. */
export function MoveIssue({
  issue,
  onClose,
  onDone,
}: {
  issue: Issue;
  onClose: () => void;
  onDone: (i: Issue) => void;
}) {
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [form, setForm] = useState({
    projectId: "",
    typeId: "",
    statusId: "",
    securityId: "",
  });
  const [values, setValues] = useState<Record<string, unknown>>({});
  const [plan, setPlan] = useState<MovePlan | null>(null);
  const [error, setError] = useState("");
  const people = usePeople(form.projectId);
  useEffect(() => {
    workApi
      .projects()
      .then((all) =>
        setProjects(
          all.filter(
            (p) =>
              p.id !== issue.projectId && !p.archivedAt && can(p, "create"),
          ),
        ),
      )
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    if (!form.projectId) return;
    let live = true;
    const q = new URLSearchParams({ project: form.projectId });
    if (form.typeId) q.set("type", form.typeId);
    api<MovePlan>(pathOf(issue) + "/move?" + q.toString())
      .then((p) => {
        if (!live) return;
        setPlan(p);
        setError("");
      })
      .catch((e) => {
        if (!live) return;
        setPlan(null);
        setError(message(e));
      });
    return () => {
      live = false;
    };
  }, [form.projectId, form.typeId]);
  const missing = (plan?.required ?? []).filter(
    (f: WorkField) => values[f.id] == null,
  );
  async function move() {
    if (!plan) return;
    setError("");
    try {
      onDone(
        await api<Issue>(pathOf(issue) + "/move", "POST", {
          projectId: form.projectId,
          typeId: plan.typeId,
          statusId: plan.statuses.some((s) => s.id === form.statusId)
            ? form.statusId
            : plan.statusId,
          securityId: form.securityId,
          fields: Object.fromEntries(
            Object.entries(values).filter(([, v]) => v != null),
          ),
          revision: issue.revision,
        }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Move ${issue.key}`} onClose={onClose} wide>
      {!projects ? (
        !error && <LoadingPlaceholder label="Loading projects" />
      ) : projects.length === 0 ? (
        <p>There is no other project where you may create issues.</p>
      ) : (
        <div className="work-form">
          <Field label="Move to Project" required>
            <select
              value={form.projectId}
              onChange={(e) => {
                setPlan(null);
                setValues({});
                setForm({
                  projectId: e.target.value,
                  typeId: "",
                  statusId: "",
                  securityId: "",
                });
              }}
            >
              <option value="">Choose a project</option>
              {projects.map((p) => (
                <option key={p.id} value={p.key}>
                  {p.key} · {p.name}
                </option>
              ))}
            </select>
          </Field>
          {plan && (
            <>
              <Field label="Type">
                <select
                  value={plan.typeId}
                  onChange={(e) => setForm({ ...form, typeId: e.target.value })}
                >
                  {plan.types.map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Status">
                <select
                  value={
                    plan.statuses.some((s) => s.id === form.statusId)
                      ? form.statusId
                      : plan.statusId
                  }
                  onChange={(e) =>
                    setForm({ ...form, statusId: e.target.value })
                  }
                >
                  {plan.statuses.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </Field>
              {(plan.levels.length > 0 || plan.securityNeeded) && (
                <Field label="Security Level" required={plan.securityNeeded}>
                  <select
                    value={form.securityId}
                    onChange={(e) =>
                      setForm({ ...form, securityId: e.target.value })
                    }
                  >
                    <option value="">
                      {plan.securityNeeded
                        ? "Choose a level"
                        : "The project's default"}
                    </option>
                    <option value="none">
                      None: everyone in the project sees it
                    </option>
                    {plan.levels.map((l) => (
                      <option key={l.id} value={l.id}>
                        {l.name}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              {plan.required.map((f) => (
                <Field key={f.id} label={f.name} required>
                  <CustomInput
                    field={f}
                    value={values[f.id] ?? null}
                    people={people}
                    onChange={(v) => setValues({ ...values, [f.id]: v })}
                  />
                </Field>
              ))}
            </>
          )}
        </div>
      )}
      {plan && plan.lost.length > 0 && (
        <div className="work-move-lost">
          <h3>Left Behind</h3>
          <ul>
            {plan.lost.map((l) => (
              <li key={l}>{l}</li>
            ))}
          </ul>
        </div>
      )}
      {plan && (
        <p className="help-text">
          The issue gets a new key; {issue.key} keeps opening it.
          {plan.subTasks > 0 &&
            ` Its ${plan.subTasks} ${plan.subTasks === 1 ? "sub-task moves" : "sub-tasks move"} with it.`}
        </p>
      )}
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={
            !plan ||
            missing.length > 0 ||
            (plan.securityNeeded && !form.securityId)
          }
          onClick={move}
        >
          Move Issue
        </Button>
      </div>
    </Modal>
  );
}

export function AssignIssue({
  issue,
  onClose,
  onDone,
}: {
  issue: Issue;
  onClose: () => void;
  onDone: () => void;
}) {
  const people = usePeople(issue.projectKey);
  const [who, setWho] = useState(issue.assigneeId);
  const [error, setError] = useState("");
  return (
    <Modal title={`Assign ${issue.key}`} onClose={onClose}>
      <div className="work-form">
        <Field label="Assignee">
          <select value={who} onChange={(e) => setWho(e.target.value)}>
            <option value="">Unassigned</option>
            {issue.assigneeId &&
              !people.some((p) => p.id === issue.assigneeId) && (
                <option value={issue.assigneeId}>{issue.assigneeName}</option>
              )}
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          onClick={async () => {
            setError("");
            try {
              await api(pathOf(issue), "PUT", {
                revision: issue.revision,
                assigneeId: who,
              });
              onDone();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Assign
        </Button>
      </div>
    </Modal>
  );
}

export function FlagIssue({
  issue,
  onClose,
  onDone,
}: {
  issue: Issue;
  onClose: () => void;
  onDone: () => void;
}) {
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  return (
    <Modal title={`Flag ${issue.key}`} onClose={onClose}>
      <div className="work-form">
        <Field label="What Is in the Way" hint="Optional.">
          <input
            value={note}
            maxLength={500}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
      </div>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          onClick={async () => {
            setError("");
            try {
              await api(pathOf(issue) + "/flag", "PUT", {
                flagged: true,
                note,
              });
              onDone();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Add Flag
        </Button>
      </div>
    </Modal>
  );
}
