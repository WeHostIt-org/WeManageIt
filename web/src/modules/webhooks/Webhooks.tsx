import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { useLive } from "../../lib/live";
import { JobDialog } from "../jobs/Executions";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Trigger = {
  id: string;
  name: string;
  repositoryId: string;
  action: string;
  targetId: string;
  planDigest: string;
  enabled: boolean;
  version: number;
  hasSecret: boolean;
};
type Target = {
  id: string;
  name: string;
  repositoryId?: string;
  planDigest?: string;
  planCommit?: string;
  source?: string;
  // configuration is a saved Stack's, for Git Stacks of a repository.
  configuration?: { source?: string; git?: { repositoryId: string } };
};
type Repo = Target & { provider: string; branch: string; commit: string };
type Delivery = {
  sequence: number;
  delivery: string;
  ref: string;
  commit: string;
  outcome: string;
  detail: string;
  jobId: string;
  jobState: string;
  receivedAt: string;
};
type History = { items: Delivery[]; nextCursor: number };
const actions: Record<string, string> = {
  "git.sync": "Fetch repository",
  "git.deploy": "Deploy repository Compose",
  "stack.deploy": "Deploy Git Stack",
  "stack.refresh": "Refresh saved Stack",
  "gitops.refresh": "Refresh resource sync plan",
  "gitops.apply": "Apply reviewed resource sync plan",
  "procedure.run": "Run Procedure",
  "flow.run": "Run Flow",
  "action.run": "Run Action",
  "build.run": "Build image",
  "checkout.pull": "Pull checkout",
};
function Editor({
  trigger,
  repos,
  stacks,
  syncs,
  procedures,
  flows,
  scripts,
  builds,
  checkouts,
  saved,
  close,
}: {
  trigger: Trigger | null;
  repos: Repo[];
  stacks: Target[];
  syncs: Target[];
  procedures: Target[];
  flows: Target[];
  scripts: Target[];
  builds: Target[];
  checkouts: Target[];
  saved: () => Promise<void>;
  close: () => void;
}) {
  const [name, setName] = useState(trigger?.name || "");
  const [repositoryId, setRepository] = useState(
    trigger?.repositoryId || repos[0]?.id || "",
  );
  const [action, setAction] = useState(trigger?.action || "git.sync");
  const [targetId, setTarget] = useState(trigger?.targetId || "");
  const [enabled, setEnabled] = useState(trigger?.enabled ?? true);
  const [approved, setApproved] = useState(false);
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const targets =
    action === "stack.deploy"
      ? stacks.filter(
          (s) =>
            s.configuration?.source === "git" &&
            s.configuration.git?.repositoryId === repositoryId,
        )
      : action === "stack.refresh"
        ? stacks.filter((s) => s.configuration?.source !== "git")
        : action === "procedure.run"
          ? procedures
          : action === "flow.run"
            ? flows
            : action === "action.run"
              ? scripts
              : action === "build.run"
                ? builds.filter(
                    (b) =>
                      b.source === "git" && b.repositoryId === repositoryId,
                  )
                : action === "checkout.pull"
                  ? checkouts.filter((c) => c.repositoryId === repositoryId)
                  : syncs.filter((s) => s.repositoryId === repositoryId);
  const target = targets.find((t) => t.id === targetId);
  const needsTarget = !action.startsWith("git.");
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(
        "/webhooks" + (trigger ? "/" + trigger.id : ""),
        trigger ? "PUT" : "POST",
        {
          name,
          repositoryId,
          action,
          targetId: needsTarget ? targetId : "",
          planDigest: action === "gitops.apply" ? target?.planDigest || "" : "",
          enabled,
          version: trigger?.version || 0,
        },
      );
      await saved();
      close();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={trigger ? "Edit Git Webhook" : "New Git Webhook"}
      onClose={close}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          helpDoc="webhooks"
          label="Source repository"
          hint="Only pushes to this repository's configured branch are accepted. Pinned repositories cannot receive triggers."
        >
          <select
            required
            value={repositoryId}
            onChange={(e) => {
              setRepository(e.target.value);
              setTarget("");
              setApproved(false);
            }}
          >
            <option value="">Choose a repository</option>
            {repos.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name} · {r.branch}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Action">
          <select
            value={action}
            onChange={(e) => {
              setAction(e.target.value);
              setTarget("");
              setApproved(false);
            }}
          >
            {Object.entries(actions).map(([v, label]) => (
              <option key={v} value={v}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        {needsTarget && (
          <Field label="Target">
            <select
              required
              value={targetId}
              onChange={(e) => {
                setTarget(e.target.value);
                setApproved(false);
              }}
            >
              <option value="">Choose a target</option>
              {targets.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {action === "git.sync" && (
          <HelpTip doc="webhooks">
            Fetches an isolated snapshot of the pushed commit.
          </HelpTip>
        )}
        {action === "stack.deploy" && (
          <HelpTip doc="webhooks">
            Deploys the Git Stack at the pushed commit. Only Git Stacks
            deploying from this repository are listed.
          </HelpTip>
        )}
        {action === "stack.refresh" && (
          <HelpTip doc="webhooks">
            Updates the saved Compose definition without deploying it. Host
            files are not supported.
          </HelpTip>
        )}
        {action === "procedure.run" && (
          <HelpTip doc="webhooks">
            Runs the saved Procedure. Its Git steps keep their own refs.
          </HelpTip>
        )}
        {action === "flow.run" && (
          <HelpTip doc="webhooks">
            Runs the saved Flow with its default inputs.
          </HelpTip>
        )}
        {action === "action.run" && (
          <HelpTip doc="webhooks">
            Runs the Action once for each push. Inputs named commit, branch and
            repository get the push&apos;s; the others keep their defaults.
          </HelpTip>
        )}
        {action === "build.run" && (
          <p>
            A new push cancels an earlier build of this trigger that is still
            queued or running.
          </p>
        )}
        {action === "checkout.pull" && (
          <HelpTip doc="webhooks">
            Pulls the pushed commit into the checkout and runs its scripts.
          </HelpTip>
        )}
        {action === "gitops.refresh" && (
          <HelpTip doc="webhooks">
            Builds a plan for the pushed commit to review in Resource syncs.
          </HelpTip>
        )}
        {action === "gitops.apply" && (
          <>
            <p>
              Review the plan in Resource syncs first. This trigger only accepts
              its exact commit and digest.
            </p>
            <Field label="Reviewed commit">
              <input
                readOnly
                value={target?.planCommit || "No plan available"}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={approved}
                disabled={!target?.planDigest}
                onChange={(e) => setApproved(e.target.checked)}
              />
              I reviewed and approve this exact plan
            </label>
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />
          Enabled
        </label>
        <HelpTip doc="webhooks">
          After saving, generate a secret and configure a push webhook at your
          Git provider.
        </HelpTip>
        <div className="form-actions">
          <button type="button" className="button" onClick={close}>
            Cancel
          </button>
          <button
            className="button primary"
            disabled={busy || (action === "gitops.apply" && !approved)}
          >
            {busy ? "Saving…" : "Save Webhook"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
export default function Webhooks() {
  const [triggers, setTriggers] = useState<Trigger[]>([]),
    [repos, setRepos] = useState<Repo[]>([]),
    [stacks, setStacks] = useState<Target[]>([]),
    [syncs, setSyncs] = useState<Target[]>([]),
    [procedures, setProcedures] = useState<Target[]>([]),
    [flows, setFlows] = useState<Target[]>([]),
    [scripts, setScripts] = useState<Target[]>([]),
    [builds, setBuilds] = useState<Target[]>([]),
    [checkouts, setCheckouts] = useState<Target[]>([]);
  const [loading, setLoading] = useState(true),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState<Trigger | null | undefined>(),
    [removing, setRemoving] = useState<Trigger | null>(null),
    [rotating, setRotating] = useState<Trigger | null>(null);
  const [secret, setSecret] = useState<{ secret: string; path: string } | null>(
    null,
  );
  const [selected, setSelected] = useState<Trigger | null>(null),
    [history, setHistory] = useState<History>({ items: [], nextCursor: 0 }),
    [historyError, setHistoryError] = useState(""),
    [historyBusy, setHistoryBusy] = useState(false),
    [job, setJob] = useState("");
  async function load() {
    const [t, r, s, g, p, b, f, c, a] = await Promise.all([
      api<Trigger[]>("/webhooks"),
      api<Repo[]>("/git/repositories"),
      api<Target[]>("/stacks"),
      api<Target[]>("/gitops/syncs"),
      api<Target[]>("/procedures"),
      api<Target[]>("/builds"),
      api<Target[]>("/flows"),
      api<Target[]>("/checkouts"),
      api<Target[]>("/actions"),
    ]);
    setTriggers(t);
    setRepos(r);
    setStacks(s);
    setSyncs(g);
    setProcedures(p);
    setBuilds(b);
    setFlows(f);
    setScripts(a);
    setCheckouts(c);
  }
  useEffect(() => {
    load()
      .catch((e) => setError(message(e)))
      .finally(() => setLoading(false));
  }, []);
  useLive(["api:/webhooks", ...(job ? [`job:${job}`] : [])], load);
  async function deliveries(t: Trigger, before = 0) {
    setSelected(t);
    setHistoryError("");
    setHistoryBusy(true);
    if (!before) setHistory({ items: [], nextCursor: 0 });
    try {
      const h = await api<History>(
        `/webhooks/${t.id}/deliveries${before ? "?before=" + before : ""}`,
      );
      setHistory((old) => ({
        ...h,
        items: before ? [...old.items, ...h.items] : h.items,
      }));
    } catch (e) {
      setHistoryError(message(e));
    } finally {
      setHistoryBusy(false);
    }
  }
  async function mutate(kind: "remove" | "rotate") {
    const t = kind === "remove" ? removing : rotating;
    if (!t) return;
    setBusy(true);
    setError("");
    try {
      if (kind === "remove") {
        await api(`/webhooks/${t.id}`, "DELETE", { version: t.version });
        setRemoving(null);
      } else {
        const value = await api<{ secret: string; path: string }>(
          `/webhooks/${t.id}/secret`,
          "POST",
          { version: t.version },
        );
        setSecret(value);
        setRotating(null);
      }
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="webhooks-page">
      <SectionTitle
        helpDoc="webhooks"
        eyebrow=""
        title="Git Webhooks"
        description="Turn authenticated pushes into queued deployments and workflows."
        action={
          <button
            className="button primary"
            onClick={() => setEditing(null)}
            disabled={loading}
          >
            <Plus size={16} />
            New Webhook
          </button>
        }
      />
      <ErrorBox error={error} />
      {loading ? (
        <LoadingPlaceholder label="Loading webhooks…" />
      ) : !triggers.length ? (
        <Empty
          title="Connect a Push to an Action"
          action={
            <button type="button" onClick={() => setEditing(null)}>
              New Webhook
            </button>
          }
        >
          No webhooks yet.
        </Empty>
      ) : (
        <div className="webhook-list">
          {triggers.map((t) => {
            const repo = repos.find((r) => r.id === t.repositoryId);
            const target = [
              ...stacks,
              ...syncs,
              ...procedures,
              ...flows,
              ...scripts,
              ...builds,
              ...checkouts,
            ].find((s) => s.id === t.targetId);
            return (
              <article className="webhook-row" key={t.id}>
                <div>
                  <h3>{t.name}</h3>
                  <p>
                    {repo?.name || "Repository unavailable"} · {repo?.branch}
                  </p>
                  <strong>{actions[t.action]}</strong>
                  {target && <p>{target.name}</p>}
                </div>
                <Badge tone={t.enabled && t.hasSecret ? "good" : "neutral"}>
                  {!t.enabled
                    ? "Disabled"
                    : !t.hasSecret
                      ? "Needs secret"
                      : "Enabled"}
                </Badge>
                <div className="form-actions">
                  <button className="button" onClick={() => void deliveries(t)}>
                    Deliveries
                  </button>
                  <button className="button" onClick={() => setEditing(t)}>
                    Edit
                  </button>
                  <button className="button" onClick={() => setRotating(t)}>
                    {t.hasSecret ? "Rotate Secret" : "Set Up"}
                  </button>
                  <button
                    className="button danger"
                    onClick={() => setRemoving(t)}
                  >
                    Delete
                  </button>
                </div>
              </article>
            );
          })}
        </div>
      )}
      {editing !== undefined && (
        <Editor
          trigger={editing}
          repos={repos.filter(
            (r) =>
              !r.commit &&
              ["github", "gitlab", "gitea", "forgejo"].includes(r.provider),
          )}
          stacks={stacks}
          syncs={syncs}
          procedures={procedures}
          flows={flows}
          scripts={scripts}
          builds={builds}
          checkouts={checkouts}
          saved={load}
          close={() => setEditing(undefined)}
        />
      )}
      {rotating && (
        <Modal
          closeOnBackdrop={false}
          title={
            rotating.hasSecret ? "Rotate Webhook Secret?" : "Set Up Webhook"
          }
          onClose={() => setRotating(null)}
        >
          <ErrorBox error={error} />
          <p>
            {rotating.hasSecret
              ? "The current secret will stop working immediately. Update your provider with the new secret."
              : "Generate a secret to authenticate push events. It will be shown only once."}
          </p>
          <div className="form-actions">
            <button className="button" onClick={() => setRotating(null)}>
              Cancel
            </button>
            <Button
              busyLabel="Generating…"
              className="button primary"
              disabled={busy}
              onClick={() => mutate("rotate")}
            >
              Generate Secret
            </Button>
          </div>
        </Modal>
      )}
      {secret && (
        <Modal
          title="Configure Your Git Provider"
          onClose={() => setSecret(null)}
        >
          <p>
            Choose push events only and JSON content. Keep TLS verification
            enabled. Use the provider's Secret or Secret token field.
          </p>
          <Field label="Webhook URL">
            <input
              readOnly
              value={new URL(secret.path, window.location.origin).href}
              onFocus={(e) => e.target.select()}
            />
          </Field>
          <Field
            label="Secret"
            keepHint
            hint="Copy now. Closing this dialog discards the only displayed copy."
          >
            <input
              readOnly
              value={secret.secret}
              onFocus={(e) => e.target.select()}
            />
          </Field>
          <HelpTip doc="webhooks">
            Busy targets return 409; redeliver after the current execution
            finishes.
          </HelpTip>
          <div className="form-actions">
            <button className="button primary" onClick={() => setSecret(null)}>
              Done
            </button>
          </div>
        </Modal>
      )}
      {selected && !job && (
        <Modal
          wide
          title={`${selected.name} · Deliveries`}
          onClose={() => setSelected(null)}
        >
          <ErrorBox error={historyError} />
          <button
            className="button"
            disabled={historyBusy}
            onClick={() => void deliveries(selected)}
          >
            Refresh
          </button>
          {historyBusy && (
            <LoadingPlaceholder label="Loading deliveries…" kind="dialog" />
          )}
          {!historyBusy && !history.items.length && (
            <p>No authenticated deliveries recorded yet.</p>
          )}
          <div className="schedule-history">
            {history.items.map((d) => (
              <article key={d.sequence}>
                <div>
                  <strong>{formatDateTime(d.receivedAt)}</strong>
                  <p>{d.detail}</p>
                  <small>
                    {d.ref} · {d.commit.slice(0, 12)}
                  </small>
                </div>
                <Badge
                  tone={
                    d.outcome === "accepted"
                      ? "good"
                      : d.outcome === "blocked"
                        ? "bad"
                        : "neutral"
                  }
                >
                  {d.outcome}
                  {d.jobState ? " · " + d.jobState : ""}
                </Badge>
                {d.jobId && (
                  <button className="button" onClick={() => setJob(d.jobId)}>
                    View Execution
                  </button>
                )}
              </article>
            ))}
          </div>
          {history.nextCursor > 0 && (
            <button
              className="button"
              disabled={historyBusy}
              onClick={() => void deliveries(selected, history.nextCursor)}
            >
              Load Older Deliveries
            </button>
          )}
        </Modal>
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      {removing && (
        <Modal title="Delete Webhook?" onClose={() => setRemoving(null)}>
          <ErrorBox error={error} />
          <p>
            Delete {removing.name} and its delivery history? Already queued
            executions will continue.
          </p>
          <div className="form-actions">
            <button className="button" onClick={() => setRemoving(null)}>
              Cancel
            </button>
            <Button
              busyLabel="Deleting…"
              className="button danger"
              disabled={busy}
              onClick={() => mutate("remove")}
            >
              Delete Webhook
            </Button>
          </div>
        </Modal>
      )}
    </section>
  );
}
