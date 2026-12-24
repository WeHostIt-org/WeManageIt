import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { FileDown, Plus, RefreshCw, Workflow } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  SectionTitle,
  Empty,
  Field,
  Modal,
  ErrorBox,
  Badge,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { Status } from "../../components/workspace";
import { modeName, modeTone } from "../deploypolicies/model";
type Sync = {
  id: string;
  name: string;
  repositoryId: string;
  path: string;
  prune: boolean;
  version: number;
  planCommit: string;
  planDigest: string;
  plannedAt: string;
  summary: Record<string, number> | null;
  appliedCommit: string;
  appliedDigest: string;
  appliedAt: string;
};
type Step = {
  kind: string;
  name: string;
  environment?: string;
  action: string;
  deploy: boolean;
  adopt?: boolean;
  after?: string[];
  notes?: string[];
  policy?: { mode: string; message: string }[];
  diff?: string;
};
type Plan = {
  commit: string;
  files: string[];
  sources: { repository: string; commit: string }[];
  steps: Step[];
  summary: Record<string, number>;
  digest: string;
};
type Repo = { id: string; name: string; url: string };
const changing = ["create", "update", "delete", "release"];
function pending(summary: Record<string, number> | null) {
  return changing.reduce((n, a) => n + (summary?.[a] ?? 0), 0);
}
function status(s: Sync): [string, string] {
  if (!s.planDigest) return ["Not planned", "neutral"];
  if (s.appliedDigest === s.planDigest) return ["Applied", "good"];
  return pending(s.summary)
    ? ["Changes to review", "warn"]
    : ["In sync", "good"];
}
function counts(summary: Record<string, number> | null) {
  const order = [
    "create",
    "update",
    "delete",
    "release",
    "retain",
    "unchanged",
  ];
  const parts = order
    .filter((a) => summary?.[a])
    .map((a) => `${summary![a]} ${a}`);
  return parts.join(" · ") || "—";
}
const when = (value: string) => (value ? formatDateTime(value) : "Never");
function SyncForm({
  sync,
  repos,
  onClose,
  onSaved,
}: {
  sync?: Sync;
  repos: Repo[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api(
        "/gitops/syncs" + (sync ? "/" + sync.id : ""),
        sync ? "PUT" : "POST",
        {
          name: f.get("name"),
          repositoryId: f.get("repositoryId"),
          path: f.get("path"),
          prune: f.get("prune") === "on",
          version: sync?.version ?? 0,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={sync ? "Edit Resource Sync" : "Add Resource Sync"}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Sync name">
          <input
            name="name"
            required
            maxLength={80}
            defaultValue={sync?.name}
            placeholder="Production"
          />
        </Field>
        <Field
          helpDoc="gitops"
          label="Git repository"
          hint="The repository holding your TOML resource files. Add it under Git repositories first."
        >
          <select
            name="repositoryId"
            required
            defaultValue={sync?.repositoryId ?? ""}
          >
            <option value="" disabled>
              Choose a repository
            </option>
            {repos.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Resource path"
          keepHint
          hint="A .toml file, or a directory whose .toml files are merged in path order. Use . for the repository root."
        >
          <input
            name="path"
            required
            defaultValue={sync?.path ?? "resources"}
            spellCheck={false}
          />
        </Field>
        <label className="git-check">
          <input name="prune" type="checkbox" defaultChecked={sync?.prune} />
          <span>
            Prune resources removed from Git. Repository configurations and
            saved Stack definitions this sync created are forgotten; running
            services and containers are never torn down.
          </span>
        </label>
        <div className="notice">
          Saving discards the current plan. Refresh to compare Git with your
          configuration again.
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Sync"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
/** PolicyNotes are what the deploy policies say about a step. */
export function PolicyNotes({ notes }: { notes?: Step["policy"] }) {
  if (!notes?.length) return null;
  return (
    <ul className="plan-policy" aria-label="Deploy policies">
      {notes.map((n) => (
        <li key={n.mode + n.message}>
          <Status tone={modeTone(n.mode)}>{modeName(n.mode)}</Status>{" "}
          {n.message}
        </li>
      ))}
    </ul>
  );
}

function Diff({ text }: { text: string }) {
  return (
    <pre className="plan-diff">
      {text.split("\n").map((line, i) => (
        <span
          key={i}
          className={
            line.startsWith("+ ") ? "add" : line.startsWith("- ") ? "del" : ""
          }
        >
          {line + "\n"}
        </span>
      ))}
    </pre>
  );
}
function PlanDialog({
  sync,
  onClose,
  onQueued,
}: {
  sync: Sync;
  onClose: () => void;
  onQueued: (id: string) => void;
}) {
  const [plan, setPlan] = useState<Plan | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [reviewed, setReviewed] = useState(false);
  useEffect(() => {
    api<Plan>("/gitops/syncs/" + sync.id + "/plan")
      .then(setPlan)
      .catch((e) => setError(message(e)));
  }, [sync.id]);
  async function apply() {
    if (!plan) return;
    setBusy(true);
    try {
      const j = await api<Job>("/gitops/syncs/" + sync.id + "/apply", "POST", {
        digest: plan.digest,
      });
      onQueued(j.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const changes = plan ? pending(plan.summary) : 0;
  return (
    <Modal title={sync.name + " · plan"} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!plan && !error && (
        <LoadingPlaceholder label="Loading plan…" kind="detail" />
      )}
      {plan && (
        <>
          <dl className="plan-meta">
            <dt>Commit</dt>
            <dd className="mono">{plan.commit.slice(0, 12)}</dd>
            <dt>Files</dt>
            <dd className="mono">{plan.files.join(", ")}</dd>
            {plan.sources.length > 0 && (
              <>
                <dt>Sources</dt>
                <dd className="mono">
                  {plan.sources
                    .map((s) => s.repository + " @ " + s.commit.slice(0, 12))
                    .join(", ")}
                </dd>
              </>
            )}
            <dt>Changes</dt>
            <dd>{counts(plan.summary)}</dd>
          </dl>
          <ol className="plan-steps">
            {plan.steps.map((s, i) => (
              <li key={i} className={"plan-step " + s.action}>
                <div className="plan-step-heading">
                  <Badge
                    tone={
                      s.action === "unchanged" || s.action === "retain"
                        ? "neutral"
                        : s.action === "delete"
                          ? "bad"
                          : "warn"
                    }
                  >
                    {s.action}
                  </Badge>
                  <strong>
                    {s.kind} · {s.name}
                  </strong>
                  {s.environment && <small>on {s.environment}</small>}
                  {s.deploy && <Badge tone="good">deploys</Badge>}
                </div>
                {s.after && s.after.length > 0 && (
                  <small>After {s.after.join(", ")}</small>
                )}
                {s.notes?.map((n) => (
                  <p key={n}>{n}</p>
                ))}
                <PolicyNotes notes={s.policy} />
                {s.diff && (
                  <details open={s.action !== "create"}>
                    <summary>Changes</summary>
                    <Diff text={s.diff} />
                  </details>
                )}
              </li>
            ))}
          </ol>
          {changes > 0 ? (
            <>
              <label className="git-check">
                <input
                  type="checkbox"
                  checked={reviewed}
                  onChange={(e) => setReviewed(e.target.checked)}
                />
                <span>
                  I reviewed these changes. Apply runs them in order and stops
                  at the first failure. It re-fetches exactly this commit and
                  refuses to run if Git or the current configuration changed
                  since this plan.
                </span>
              </label>
              <div className="form-actions">
                <button onClick={onClose}>Close</button>
                <button
                  className="primary"
                  disabled={!reviewed || busy}
                  onClick={apply}
                >
                  {busy ? "Queuing…" : `Apply ${changes} Change(s)`}
                </button>
              </div>
            </>
          ) : (
            <div className="form-actions">
              <p className="editor-hint">
                Git and the current configuration match. Nothing to apply.
              </p>
              <button onClick={onClose}>Close</button>
            </div>
          )}
        </>
      )}
    </Modal>
  );
}
export default function ResourceSyncs() {
  const [syncs, setSyncs] = useState<Sync[]>([]),
    [repos, setRepos] = useState<Repo[]>([]),
    [error, setError] = useState(""),
    [form, setForm] = useState<Sync | "new" | null>(null),
    [review, setReview] = useState<Sync | null>(null),
    [job, setJob] = useState(""),
    [busy, setBusy] = useState(false),
    [forget, setForget] = useState<Sync | null>(null),
    [exported, setExported] = useState<string | null>(null);
  async function load() {
    try {
      const [s, r] = await Promise.all([
        api<Sync[]>("/gitops/syncs"),
        api<Repo[]>("/git/repositories"),
      ]);
      setSyncs(s);
      setRepos(r);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function refresh(id: string) {
    setBusy(true);
    try {
      const j = await api<Job>("/gitops/syncs/" + id + "/refresh", "POST");
      setJob(j.id);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function exportToml() {
    try {
      setExported((await api<{ toml: string }>("/gitops/export")).toml);
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove() {
    if (!forget) return;
    setBusy(true);
    try {
      await api("/gitops/syncs/" + forget.id, "DELETE");
      setForget(null);
      await load();
    } catch (e) {
      setError(message(e));
      setForget(null);
    } finally {
      setBusy(false);
    }
  }
  const schema = window.location.origin + "/schemas/resource-sync.json";
  return (
    <>
      <SectionTitle
        helpDoc="gitops"
        eyebrow="DELIVERY"
        title="Resource Syncs"
        description="Your infrastructure as code — declared in Git, reviewed here, applied in order."
        action={
          <div className="button-row">
            <button onClick={exportToml}>
              <FileDown size={18} />
              Export TOML
            </button>
            <button className="primary" onClick={() => setForm("new")}>
              <Plus size={18} />
              Add Sync
            </button>
          </div>
        }
      />
      <div className="toolbar">
        <span className="editor-hint">
          Editor schema: <span className="mono">{schema}</span>
        </span>
        <button aria-label="Refresh resource syncs" onClick={load}>
          <RefreshCw size={16} />
        </button>
      </div>
      <ErrorBox error={error} />
      <div className="git-grid">
        {syncs.map((s) => {
          const [label, tone] = status(s);
          return (
            <article className="git-card" key={s.id}>
              <div className="git-card-heading">
                <Workflow size={23} />
                <div>
                  <h2>{s.name}</h2>
                  <small>
                    {repos.find((r) => r.id === s.repositoryId)?.name ??
                      "Unavailable repository"}{" "}
                    · {s.path}
                  </small>
                </div>
                <Badge tone={tone}>{label}</Badge>
              </div>
              <dl>
                <dt>Last plan</dt>
                <dd>
                  {s.planCommit ? (
                    <>
                      <span className="mono">{s.planCommit.slice(0, 12)}</span>{" "}
                      · {when(s.plannedAt)}
                    </>
                  ) : (
                    "Not planned"
                  )}
                </dd>
                <dt>Plan</dt>
                <dd>{counts(s.summary)}</dd>
                <dt>Last applied</dt>
                <dd>
                  {s.appliedCommit ? (
                    <>
                      <span className="mono">
                        {s.appliedCommit.slice(0, 12)}
                      </span>{" "}
                      · {when(s.appliedAt)}
                    </>
                  ) : (
                    "Never"
                  )}
                </dd>
                <dt>Removed in Git</dt>
                <dd>{s.prune ? "Pruned" : "Kept"}</dd>
              </dl>
              <div className="button-row">
                <button disabled={busy} onClick={() => refresh(s.id)}>
                  Refresh Plan
                </button>
                {s.planDigest && (
                  <button className="primary" onClick={() => setReview(s)}>
                    Review Plan
                  </button>
                )}
                <button onClick={() => setForm(s)}>Edit</button>
                <button onClick={() => setForget(s)}>Forget</button>
              </div>
            </article>
          );
        })}
        {syncs.length === 0 && (
          <Empty
            title="Manage Infrastructure From Git"
            action={
              <button type="button" onClick={() => setForm("new")}>
                Add Sync
              </button>
            }
          >
            No resource syncs yet.{" "}
            <HelpTip as="span" doc="gitops">
              Declare resources in TOML files, commit them, then add a resource
              sync. Export TOML to start from your current configuration.
            </HelpTip>
          </Empty>
        )}
      </div>
      {form && (
        <SyncForm
          sync={form === "new" ? undefined : form}
          repos={repos}
          onClose={() => setForm(null)}
          onSaved={() => {
            setForm(null);
            void load();
          }}
        />
      )}
      {review && (
        <PlanDialog
          sync={review}
          onClose={() => setReview(null)}
          onQueued={(id) => {
            setReview(null);
            setJob(id);
          }}
        />
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      {exported !== null && (
        <Modal
          title="Current Configuration as TOML"
          onClose={() => setExported(null)}
          wide
        >
          <p className="editor-hint">
            Compose files may contain secrets, so review before committing.
          </p>
          <HelpTip doc="gitops" className="editor-hint">
            Credentials and webhook secrets are never included. Add{" "}
            <span className="mono">#:schema {schema}</span> as the first line
            for editor autocomplete.
          </HelpTip>
          <pre className="log-output">
            {exported || "# Nothing to export yet"}
          </pre>
          <div className="form-actions">
            <button
              onClick={() => void navigator.clipboard?.writeText(exported)}
            >
              Copy
            </button>
            <button className="primary" onClick={() => setExported(null)}>
              Done
            </button>
          </div>
        </Modal>
      )}
      {forget && (
        <Modal title="Forget Resource Sync?" onClose={() => setForget(null)}>
          <p>
            <strong>{forget.name}</strong>
          </p>
          <p>
            The sync and its ownership records are removed. Every repository,
            Stack and container it applied is left exactly as it is.
          </p>
          <div className="form-actions">
            <button onClick={() => setForget(null)}>Cancel</button>
            <button className="primary" disabled={busy} onClick={remove}>
              {busy ? "Working…" : "Forget"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
