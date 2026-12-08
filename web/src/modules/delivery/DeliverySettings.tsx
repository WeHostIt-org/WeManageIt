import { useEffect, useState, type FormEvent } from "react";
import { GitBranch, GitFork, ShieldCheck, FlaskConical } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  ErrorBox,
  Field,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { DiffView, kindLabels } from "./Versions";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Rules = {
  promotesTo: string | null;
  promotesFrom: string;
  protected: boolean;
  requireApprovals: number;
  requireCi: boolean;
  restrictForks: boolean;
  restrictPublicApps: boolean;
  restrictPublicLinks: boolean;
  bypassUsers: string[];
  bypassGroups: string[];
  pathPrefix: string;
  git: {
    repositoryId: string | null;
    path: string;
    push: boolean;
    pull: boolean;
    prune: boolean;
    intervalSeconds: number;
    commit?: string;
    status?: string;
    error?: string;
    syncedAt?: string | null;
    webhook?: string;
  };
  version: number;
};
type Workspace = { id: string; name: string };
type Repo = { id: string; name: string; url: string; branch: string };
type Fork = {
  parentId: string;
  parentName: string;
  createdBy: string;
  createdAt: string;
  changes: {
    kind: string;
    name: string;
    fork: string;
    parent: string;
    conflict: boolean;
    diff?: string;
  }[];
};
type Test = {
  workspaceId: string;
  kind: string;
  name: string;
  actionId: string;
  action?: string;
};
type Run = {
  kind: string;
  name: string;
  number: number;
  action: string;
  state: string;
  createdAt: string;
};
type Change = {
  kind: string;
  name: string;
  op: string;
  diff?: string;
  error?: string;
};

const list = (s: string) =>
  s
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

/** A workspace's delivery: pairing and protection, Git sync, forks and CI tests. */
export default function DeliverySettings({
  workspaceId,
  workspaces,
  onForked,
}: {
  workspaceId: string;
  workspaces: Workspace[];
  onForked: (id: string) => void;
}) {
  const [rules, setRules] = useState<Rules | null>(null),
    [repos, setRepos] = useState<Repo[]>([]),
    [fork, setFork] = useState<Fork | null>(null),
    [forkName, setForkName] = useState(""),
    [tests, setTests] = useState<Test[]>([]),
    [runs, setRuns] = useState<Run[]>([]),
    [actions, setActions] = useState<{ id: string; name: string }[]>([]),
    [newTest, setNewTest] = useState({ kind: "flow", name: "", actionId: "" }),
    [plan, setPlan] = useState<Change[] | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      setRules(await api<Rules>(`/workspaces/${workspaceId}/delivery`));
      setTests(await api<Test[]>("/ci-tests?workspace=" + workspaceId));
      setRuns(await api<Run[]>("/ci-results?workspace=" + workspaceId));
      setFork(
        await api<Fork>(`/workspaces/${workspaceId}/fork`).catch(() => null),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setPlan(null);
    setNotice("");
    void load();
    void api<Repo[]>("/git/repositories")
      .then(setRepos)
      .catch(() => {});
    void api<{ id: string; name: string }[]>(
      "/actions?workspace=" + workspaceId,
    )
      .then(setActions)
      .catch(() => {});
  }, [workspaceId]);
  async function act(fn: () => Promise<void>) {
    setBusy(true);
    try {
      await fn();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const save = (e: FormEvent) => {
    e.preventDefault();
    return act(async () => {
      if (!rules) return;
      const { promotesFrom, ...body } = rules;
      void promotesFrom;
      const {
        commit,
        status,
        error: gitError,
        syncedAt,
        webhook,
        ...git
      } = rules.git;
      void [commit, status, gitError, syncedAt, webhook];
      setRules(
        await api<Rules>(`/workspaces/${workspaceId}/delivery`, "PUT", {
          ...body,
          git,
        }),
      );
      setNotice("Delivery settings saved.");
    });
  };
  if (!rules)
    return (
      <>
        <SectionTitle
          helpDoc="delivery"
          eyebrow="DELIVERY"
          title="Delivery Settings"
          description="Loading…"
        />
        <ErrorBox error={error} />
      </>
    );
  const set = (patch: Partial<Rules>) => setRules({ ...rules, ...patch });
  const setGit = (patch: Partial<Rules["git"]>) =>
    setRules({ ...rules, git: { ...rules.git, ...patch } });
  return (
    <>
      <SectionTitle
        helpDoc="delivery"
        eyebrow="DELIVERY"
        title="Delivery Settings"
        description="Where this workspace promotes to, how it is protected, its Git repository, forks and tests."
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <form onSubmit={save}>
        <section className="panel" aria-label="Promotion and protection">
          <h2>
            <ShieldCheck size={18} /> Promotion and Protection
          </h2>
          {rules.promotesFrom && (
            <p className="muted">Promoted to from {rules.promotesFrom}.</p>
          )}
          <div className="form-grid">
            <Field
              helpDoc="delivery"
              label="Promotes to"
              hint="Pairs this development workspace with its production one."
            >
              <select
                value={rules.promotesTo ?? ""}
                onChange={(e) => set({ promotesTo: e.target.value || null })}
              >
                <option value="">Not paired</option>
                {workspaces
                  .filter((w) => w.id !== workspaceId)
                  .map((w) => (
                    <option key={w.id} value={w.id}>
                      {w.name}
                    </option>
                  ))}
              </select>
            </Field>
            <Field
              helpDoc="delivery"
              label="Path prefix"
              hint="Keeps this workspace's route paths, App paths and email addresses apart from other copies (/prefix/…)."
            >
              <input
                value={rules.pathPrefix}
                onChange={(e) => set({ pathPrefix: e.target.value })}
              />
            </Field>
            <Field label="Approvals for promotions here">
              <input
                type="number"
                min={0}
                max={10}
                value={rules.requireApprovals}
                onChange={(e) =>
                  set({ requireApprovals: Number(e.target.value) })
                }
              />
            </Field>
            <Field
              label="Bypass users"
              keepHint
              hint="Usernames, comma-separated. They may change it directly and skip approvals and tests."
            >
              <input
                value={rules.bypassUsers.join(", ")}
                onChange={(e) => set({ bypassUsers: list(e.target.value) })}
              />
            </Field>
            <Field
              label="Bypass groups"
              hint="Workspace groups, comma-separated."
            >
              <input
                value={rules.bypassGroups.join(", ")}
                onChange={(e) => set({ bypassGroups: list(e.target.value) })}
              />
            </Field>
          </div>
          {(
            [
              [
                "protected",
                "Protected (production): items change only by promotion or Git",
              ],
              ["requireCi", "Promotions here need the items' tests to pass"],
              ["restrictForks", "No forks of this workspace"],
              ["restrictPublicApps", "No apps open to anyone"],
              ["restrictPublicLinks", "No public links to runs"],
            ] as const
          ).map(([k, label]) => (
            <label className="check" key={k}>
              <input
                type="checkbox"
                checked={rules[k]}
                onChange={(e) =>
                  set({ [k]: e.target.checked } as Partial<Rules>)
                }
              />
              {label}
            </label>
          ))}
        </section>
        <section className="panel" aria-label="Git sync">
          <h2>
            <GitBranch size={18} /> Git Sync
          </h2>
          <div className="form-grid">
            <Field
              helpDoc="delivery"
              label="Repository"
              hint="From Git repositories; its account needs write access to push."
            >
              <select
                value={rules.git.repositoryId ?? ""}
                onChange={(e) =>
                  setGit({ repositoryId: e.target.value || null })
                }
              >
                <option value="">None</option>
                {repos.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name} ({r.branch})
                  </option>
                ))}
              </select>
            </Field>
            <Field
              helpDoc="delivery"
              label="Directory"
              hint="Where the definitions live in the repository; its root when empty."
            >
              <input
                value={rules.git.path}
                onChange={(e) => setGit({ path: e.target.value })}
              />
            </Field>
            <Field label="Check for commits every (seconds)">
              <input
                type="number"
                min={10}
                max={86400}
                value={rules.git.intervalSeconds}
                onChange={(e) =>
                  setGit({ intervalSeconds: Number(e.target.value) })
                }
              />
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={rules.git.push}
              onChange={(e) => setGit({ push: e.target.checked })}
            />
            Commit each deployment to Git
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={rules.git.pull}
              onChange={(e) => setGit({ pull: e.target.checked })}
            />
            Deploy new commits (polling, or at once from the webhook)
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={rules.git.prune}
              onChange={(e) => setGit({ prune: e.target.checked })}
            />
            Delete items removed from Git
          </label>
          {rules.git.repositoryId && (
            <div className="git-status">
              <p>
                {rules.git.status ? (
                  <Badge
                    tone={
                      rules.git.status === "error"
                        ? "bad"
                        : rules.git.status === "partial"
                          ? "warn"
                          : "good"
                    }
                  >
                    {rules.git.status}
                  </Badge>
                ) : (
                  <Badge>not synced yet</Badge>
                )}{" "}
                {rules.git.commit && (
                  <code>{rules.git.commit.slice(0, 10)}</code>
                )}{" "}
                {rules.git.syncedAt && (
                  <small>{formatDateTime(rules.git.syncedAt)}</small>
                )}
              </p>
              {rules.git.error && <ErrorBox error={rules.git.error} />}
              {rules.git.webhook && (
                <Field
                  helpDoc="delivery"
                  label="Webhook URL"
                  hint="Add it to the repository's push webhooks to deploy commits at once."
                >
                  <input
                    readOnly
                    value={rules.git.webhook}
                    onFocus={(e) => e.target.select()}
                  />
                </Field>
              )}
              <div className="form-actions">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() =>
                    act(async () =>
                      setPlan(
                        (
                          await api<{ changes: Change[] }>(
                            `/workspaces/${workspaceId}/git/plan`,
                          )
                        ).changes ?? [],
                      ),
                    )
                  }
                >
                  Preview a Pull
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() =>
                    act(async () => {
                      await api(`/workspaces/${workspaceId}/git/pull`, "POST");
                      setNotice("Deployed the repository's definitions.");
                      setPlan(null);
                      await load();
                    })
                  }
                >
                  Pull Now
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() =>
                    act(async () => {
                      const r = await api<{ commit: string; changed: boolean }>(
                        `/workspaces/${workspaceId}/git/push`,
                        "POST",
                      );
                      setNotice(
                        r.changed
                          ? "Committed " + r.commit.slice(0, 10)
                          : "Git already has these definitions.",
                      );
                      await load();
                    })
                  }
                >
                  Commit Now
                </button>
              </div>
              {plan && (
                <div aria-label="Pull preview">
                  {plan.filter((c) => c.op !== "unchanged").length === 0 && (
                    <p className="muted">Git has nothing new.</p>
                  )}
                  {plan
                    .filter((c) => c.op !== "unchanged")
                    .map((c) => (
                      <details key={c.kind + c.name} className="panel">
                        <summary>
                          <Badge tone={c.op === "delete" ? "bad" : "warn"}>
                            {c.op}
                          </Badge>{" "}
                          {kindLabels[c.kind]} {c.name}
                        </summary>
                        <DiffView text={c.diff ?? ""} />
                      </details>
                    ))}
                </div>
              )}
            </div>
          )}
        </section>
        <div className="form-actions">
          <button className="primary" disabled={busy}>
            Save Delivery Settings
          </button>
        </div>
      </form>
      <section className="panel" aria-label="Forks">
        <h2>
          <GitFork size={18} /> Forks
        </h2>
        {fork ? (
          <>
            <p>
              Forked from <strong>{fork.parentName}</strong> by {fork.createdBy}{" "}
              on {formatDateTime(fork.createdAt)}. Its changes go back by
              promotion.
            </p>
            {fork.changes.length === 0 ? (
              <p className="muted">Neither has changed since.</p>
            ) : (
              <TableWrap>
                <table>
                  <thead>
                    <tr>
                      <th>ITEM</th>
                      <th>HERE</th>
                      <th>IN {fork.parentName.toUpperCase()}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {fork.changes.map((c) => (
                      <tr key={c.kind + c.name}>
                        <td>
                          {kindLabels[c.kind]} <strong>{c.name}</strong>{" "}
                          {c.conflict && <Badge tone="bad">conflict</Badge>}
                        </td>
                        <td>{c.fork || "—"}</td>
                        <td>{c.parent || "—"}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
            <button
              disabled={busy}
              onClick={() =>
                act(async () => {
                  const r = await api<{ conflicts: string[] | null }>(
                    `/workspaces/${workspaceId}/fork/update`,
                    "POST",
                  );
                  setNotice(
                    r.conflicts?.length
                      ? "Updated; resolve the conflicts: " +
                          r.conflicts.join(", ")
                      : "Updated from " + fork.parentName + ".",
                  );
                  await load();
                })
              }
            >
              Update From {fork.parentName}
            </button>
          </>
        ) : (
          <form
            className="inline-form"
            onSubmit={(e) => {
              e.preventDefault();
              void act(async () => {
                const r = await api<{ id: string }>(
                  `/workspaces/${workspaceId}/fork`,
                  "POST",
                  { name: forkName },
                );
                setForkName("");
                onForked(r.id);
              });
            }}
          >
            <Field
              helpDoc="delivery"
              label="Fork this workspace"
              hint="A copy for isolated work; its routes, Schedules and triggers start disabled."
            >
              <input
                required
                placeholder="Name of the fork"
                value={forkName}
                onChange={(e) => setForkName(e.target.value)}
              />
            </Field>
            <button className="primary" disabled={busy}>
              Create Fork
            </button>
          </form>
        )}
      </section>
      <section className="panel" aria-label="CI tests">
        <h2>
          <FlaskConical size={18} /> Tests
        </h2>
        <HelpTip doc="delivery" className="muted">
          A test Action runs after each deployment of what it tests. Name items
          in it with a comment such as <code>// wmi:test flow/nightly</code>, or
          here.
        </HelpTip>
        <TableWrap>
          <table>
            <thead>
              <tr>
                <th>TESTED ITEM</th>
                <th>TEST ACTION</th>
                <th>LATEST RESULT</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {tests.map((t) => {
                const r = runs.find(
                  (x) =>
                    x.kind === t.kind &&
                    x.name === t.name &&
                    x.action === t.action,
                );
                return (
                  <tr key={t.kind + t.name + t.actionId}>
                    <td>
                      {kindLabels[t.kind]} <strong>{t.name}</strong>
                    </td>
                    <td>{t.action}</td>
                    <td>
                      {r ? (
                        <Badge
                          tone={
                            r.state === "succeeded"
                              ? "good"
                              : r.state === "failed"
                                ? "bad"
                                : "warn"
                          }
                        >
                          {r.state} · v{r.number}
                        </Badge>
                      ) : (
                        <span className="muted">Not run yet</span>
                      )}
                    </td>
                    <td>
                      <button
                        onClick={() =>
                          act(
                            async () => (
                              await api("/ci-tests", "DELETE", t),
                              await load()
                            ),
                          )
                        }
                      >
                        Remove
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
        <form
          className="inline-form"
          aria-label="Add a test"
          onSubmit={(e) => {
            e.preventDefault();
            void act(async () => {
              await api("/ci-tests", "PUT", { ...newTest, workspaceId });
              setNewTest({ ...newTest, name: "" });
              await load();
            });
          }}
        >
          <select
            aria-label="Tested kind"
            value={newTest.kind}
            onChange={(e) => setNewTest({ ...newTest, kind: e.target.value })}
          >
            {Object.entries(kindLabels)
              .filter(([k]) => k !== "variable")
              .map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
          </select>
          <input
            aria-label="Tested item"
            required
            placeholder="Item name"
            value={newTest.name}
            onChange={(e) => setNewTest({ ...newTest, name: e.target.value })}
          />
          <select
            aria-label="Test Action"
            required
            value={newTest.actionId}
            onChange={(e) =>
              setNewTest({ ...newTest, actionId: e.target.value })
            }
          >
            <option value="">Test Action</option>
            {actions.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
          <button disabled={busy}>Add Test</button>
        </form>
      </section>
    </>
  );
}
