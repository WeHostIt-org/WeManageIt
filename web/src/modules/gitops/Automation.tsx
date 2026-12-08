import { useEffect, useState, type FormEvent } from "react";
import { Lock, Play, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { useLive } from "../../lib/live";
import { JobDialog } from "../jobs/Executions";
import { poll } from "../../lib/poll";
import { shownZone } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Kind = "repository" | "sync";
type Window = { days: string[]; start: string; end: string };
type Automation = {
  id: string;
  targetKind: Kind;
  targetId: string;
  targetName: string;
  enabled: boolean;
  pollMinutes: number;
  reconcileMinutes: number;
  autoApply: boolean;
  gitOnly: boolean;
  windows: Window[];
  timezone: string;
  owner: string;
  version: number;
  status: "idle" | "current" | "waiting" | "queued" | "error";
  message: string;
  pending: boolean;
  inWindow: boolean;
  headCommit: string;
  lastCheckedAt: string | null;
  lastRunAt: string | null;
  lastJobId: string;
  lastJobState: string;
};
type Target = { kind: Kind; id: string; name: string; detail: string };
type Draft = Omit<
  Automation,
  | "id"
  | "targetName"
  | "owner"
  | "status"
  | "message"
  | "pending"
  | "inWindow"
  | "headCommit"
  | "lastCheckedAt"
  | "lastRunAt"
  | "lastJobId"
  | "lastJobState"
> & { name: string };

const days = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];
const dayLabel: Record<string, string> = {
  mon: "Mon",
  tue: "Tue",
  wed: "Wed",
  thu: "Thu",
  fri: "Fri",
  sat: "Sat",
  sun: "Sun",
};
const tone = (s: Automation["status"]) =>
  s === "current"
    ? "good"
    : s === "error"
      ? "bad"
      : s === "waiting"
        ? "warn"
        : "neutral";
const label = (a: Automation) =>
  !a.enabled
    ? "Paused"
    : {
        idle: "Not run yet",
        current: "Up to date",
        waiting: "Waiting for window",
        queued: "Run queued",
        error: "Needs attention",
      }[a.status];
const every = (n: number) =>
  n === 0
    ? "off"
    : n % 1440 === 0
      ? `every ${n / 1440} day${n === 1440 ? "" : "s"}`
      : n % 60 === 0
        ? `every ${n / 60} h`
        : `every ${n} min`;

export default function Automation() {
  const [targets, setTargets] = useState<Target[]>([]),
    [automations, setAutomations] = useState<Automation[]>([]),
    [error, setError] = useState(""),
    [draft, setDraft] = useState<Draft | null>(null),
    [job, setJob] = useState("");
  async function load() {
    try {
      const [repos, syncs, list] = await Promise.all([
        api<
          {
            id: string;
            name: string;
            branch: string;
            commit: string;
            composePath: string;
            environmentId: string;
          }[]
        >("/git/repositories"),
        api<{ id: string; name: string; path: string }[]>("/gitops/syncs"),
        api<Automation[]>("/gitops/automations"),
      ]);
      setTargets([
        ...repos.map((r) => ({
          kind: "repository" as Kind,
          id: r.id,
          name: r.name,
          detail:
            (r.commit ? "pinned " + r.commit.slice(0, 12) : r.branch) +
            (r.composePath && r.environmentId ? " · deploys" : " · fetch only"),
        })),
        ...syncs.map((s) => ({
          kind: "sync" as Kind,
          id: s.id,
          name: s.name,
          detail: "Resource sync · " + s.path,
        })),
      ]);
      setAutomations(list);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 15000);
  }, []);
  useLive(["api:/gitops", ...(job ? [`job:${job}`] : [])], load);
  const find = (t: Target) =>
    automations.find((a) => a.targetKind === t.kind && a.targetId === t.id);
  function edit(t: Target) {
    const a = find(t);
    setDraft({
      targetKind: t.kind,
      targetId: t.id,
      name: t.name,
      enabled: a?.enabled ?? true,
      pollMinutes: a?.pollMinutes ?? 5,
      reconcileMinutes: a?.reconcileMinutes ?? 0,
      autoApply: a?.autoApply ?? false,
      gitOnly: a?.gitOnly ?? false,
      windows: a?.windows ?? [],
      timezone: a?.timezone ?? shownZone(),
      version: a?.version ?? 0,
    });
  }
  async function run(a: Automation) {
    try {
      const j = await api<{ id: string }>(
        `/gitops/automations/${a.targetKind}/${a.targetId}/run`,
        "POST",
      );
      setJob(j.id);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      <SectionTitle
        helpDoc="gitops"
        eyebrow="GITOPS"
        title="GitOps Automation"
        description="Deploy from Git without clicking: poll for new commits, reconcile drift on a schedule, apply only inside change windows, and make managed resources Git-only."
      />
      <ErrorBox error={error} />
      <TableWrap>
        <table aria-label="GitOps automation">
          <thead>
            <tr>
              <th>SOURCE</th>
              <th>AUTOMATION</th>
              <th>STATUS</th>
              <th>ACTIONS</th>
            </tr>
          </thead>
          <tbody>
            {targets.length === 0 && (
              <tr>
                <td colSpan={4} className="muted">
                  Add a Git repository or resource sync first.
                </td>
              </tr>
            )}
            {targets.map((t) => {
              const a = find(t);
              return (
                <tr key={t.kind + t.id}>
                  <td>
                    <strong>{t.name}</strong>
                    <small>{t.detail}</small>
                  </td>
                  <td>
                    {a ? (
                      <div className="automation-summary">
                        <span>Poll {every(a.pollMinutes)}</span>
                        <span>Reconcile {every(a.reconcileMinutes)}</span>
                        {a.autoApply && <span>Applies automatically</span>}
                        {a.windows.length > 0 && (
                          <span>
                            {a.windows.length} change window
                            {a.windows.length > 1 ? "s" : ""} ({a.timezone})
                          </span>
                        )}
                        {a.gitOnly && (
                          <span>
                            <Lock size={12} /> Git-only
                          </span>
                        )}
                      </div>
                    ) : (
                      <span className="muted">Manual and webhooks only</span>
                    )}
                  </td>
                  <td>
                    {a && (
                      <>
                        <Badge tone={a.enabled ? tone(a.status) : "neutral"}>
                          {label(a)}
                        </Badge>
                        <small>
                          {a.message}
                          {a.lastJobState && ` · last run ${a.lastJobState}`}
                        </small>
                      </>
                    )}
                  </td>
                  <td>
                    <div className="button-row">
                      <button onClick={() => edit(t)}>
                        {a ? (
                          "Edit"
                        ) : (
                          <>
                            <Plus size={16} /> Automate
                          </>
                        )}
                      </button>
                      {a && (
                        <button
                          className="icon-button"
                          title="Run now"
                          aria-label={"Run " + t.name + " now"}
                          onClick={() => void run(a)}
                        >
                          <Play size={16} />
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
      {draft && (
        <Editor
          draft={draft}
          existing={automations.find(
            (a) =>
              a.targetKind === draft.targetKind &&
              a.targetId === draft.targetId,
          )}
          onClose={() => setDraft(null)}
          onSaved={() => {
            setDraft(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

function Editor({
  draft: initial,
  existing,
  onClose,
  onSaved,
}: {
  draft: Draft;
  existing?: Automation;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [draft, setDraft] = useState(initial),
    [error, setError] = useState(""),
    [confirmDelete, setConfirmDelete] = useState(false);
  const path = `/gitops/automations/${draft.targetKind}/${draft.targetId}`;
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const { name: _name, targetKind: _k, targetId: _i, ...body } = draft;
      await api(path, "PUT", body);
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  async function remove() {
    try {
      await api(path, "DELETE", { version: draft.version });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  const setWindow = (i: number, w: Window) =>
    setDraft({
      ...draft,
      windows: draft.windows.map((x, n) => (n === i ? w : x)),
    });
  return (
    <Modal title={"Automate " + draft.name} onClose={onClose} wide>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <label className="check">
          <input
            type="checkbox"
            checked={draft.enabled}
            onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })}
          />
          Enabled
        </label>
        <div className="form-grid">
          <Field
            label="Poll for new commits (minutes)"
            hint="0 turns polling off; webhooks still work."
          >
            <input
              type="number"
              min={0}
              max={1440}
              value={draft.pollMinutes}
              onChange={(e) =>
                setDraft({ ...draft, pollMinutes: Number(e.target.value) })
              }
            />
          </Field>
          <Field
            label="Reconcile (minutes)"
            keepHint
            hint={
              draft.targetKind === "sync"
                ? "Re-plans on a schedule to correct drift. 0 turns it off."
                : "Redeploys on a schedule to restore services. 0 turns it off."
            }
          >
            <input
              type="number"
              min={0}
              max={10080}
              value={draft.reconcileMinutes}
              onChange={(e) =>
                setDraft({ ...draft, reconcileMinutes: Number(e.target.value) })
              }
            />
          </Field>
        </div>
        {draft.targetKind === "sync" && (
          <label className="check">
            <input
              type="checkbox"
              checked={draft.autoApply}
              onChange={(e) =>
                setDraft({ ...draft, autoApply: e.target.checked })
              }
            />
            Apply changes automatically, without review. Otherwise automatic
            runs only refresh the plan for you to review.
          </label>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={draft.gitOnly}
            onChange={(e) => setDraft({ ...draft, gitOnly: e.target.checked })}
          />
          Git-only: refuse manual edits, redeploys and removals of the resources
          this source manages
        </label>
        <fieldset className="registry-scope">
          <legend>Change windows</legend>
          <HelpTip doc="gitops" className="muted">
            Automatic runs and webhook deployments wait for a window. Leave
            empty to allow changes at any time. Manual runs are not limited.
          </HelpTip>
          <Field label="Time zone">
            <input
              value={draft.timezone}
              onChange={(e) => setDraft({ ...draft, timezone: e.target.value })}
            />
          </Field>
          {draft.windows.map((w, i) => (
            <div className="automation-window" key={i}>
              <div
                className="automation-days"
                role="group"
                aria-label={`Window ${i + 1} days`}
              >
                {days.map((d) => (
                  <label key={d} className="check">
                    <input
                      type="checkbox"
                      checked={w.days.includes(d)}
                      onChange={(e) =>
                        setWindow(i, {
                          ...w,
                          days: e.target.checked
                            ? [...w.days, d]
                            : w.days.filter((x) => x !== d),
                        })
                      }
                    />
                    {dayLabel[d]}
                  </label>
                ))}
              </div>
              <input
                type="time"
                aria-label={`Window ${i + 1} start`}
                value={w.start}
                onChange={(e) => setWindow(i, { ...w, start: e.target.value })}
              />
              <span>to</span>
              <input
                type="time"
                aria-label={`Window ${i + 1} end`}
                value={w.end}
                onChange={(e) => setWindow(i, { ...w, end: e.target.value })}
              />
              <button
                type="button"
                className="icon-button destructive"
                aria-label={`Remove window ${i + 1}`}
                onClick={() =>
                  setDraft({
                    ...draft,
                    windows: draft.windows.filter((_, n) => n !== i),
                  })
                }
              >
                <Trash2 size={16} />
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setDraft({
                ...draft,
                windows: [
                  ...draft.windows,
                  {
                    days: ["mon", "tue", "wed", "thu"],
                    start: "20:00",
                    end: "23:00",
                  },
                ],
              })
            }
          >
            <Plus size={16} /> Add Change Window
          </button>
        </fieldset>
        {existing && (
          <p className="muted">
            Automatic runs act as {existing.owner}; saving makes you their
            actor.
          </p>
        )}
        <div className="form-actions">
          {draft.version > 0 &&
            (confirmDelete ? (
              <button
                type="button"
                className="danger"
                onClick={() => void remove()}
              >
                Confirm Removal
              </button>
            ) : (
              <button
                type="button"
                className="danger"
                onClick={() => setConfirmDelete(true)}
              >
                <Trash2 size={16} /> Remove Automation
              </button>
            ))}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Save Automation</button>
        </div>
      </form>
    </Modal>
  );
}
