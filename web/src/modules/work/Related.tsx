import { lazy, Suspense, useEffect, useState } from "react";
import { Plus, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { Panel } from "../../components/workspace";
import {
  branchName,
  can,
  workApi,
  type BranchRepository,
  type Infrastructure,
  type Issue,
  type Link,
  type LinkType,
  type Ref,
} from "./model";
import { IssueRows } from "./ui";

// The Start Run dialog of Runbooks, loaded when someone starts a run.
const StartRun = lazy(() =>
  import("../runbooks/Panels").then((m) => ({ default: m.StartRun })),
);

// The Run dialog of Actions, loaded the same way.
const RunAction = lazy(() => import("../actions/RunAction"));

const enc = encodeURIComponent;

const refKinds: Record<string, string> = {
  asset: "Inventory Asset",
  alert: "Alert",
  runbook: "Runbook",
  action: "Action",
  branch: "Branch",
  commit: "Commit",
  merge_request: "Merge Request",
  pipeline: "Pipeline",
  deployment: "Deployment",
};

export type Links = {
  list: Link[] | null;
  error: string;
  reload: () => Promise<void>;
};

/** useLinks loads the issues linked to one. */
export function useLinks(issueKey: string): Links {
  const [list, setList] = useState<Link[] | null>(null);
  const [error, setError] = useState("");
  const reload = () =>
    api<Link[]>(`/work/issues/${enc(issueKey)}/links`)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    setList(null);
    setError("");
    if (issueKey) void reload();
  }, [issueKey]);
  return { list, error, reload };
}

/** Related is everything an issue points at, in one list: other issues,
 * then the assets, alerts, Runbooks, Actions and code it is about. Add takes any. */
export function Related({
  issue,
  writable,
  links,
}: {
  issue: Issue;
  writable: boolean;
  links: Links;
}) {
  const [infra, setInfra] = useState<Infrastructure | null>(null);
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);
  const [starting, setStarting] = useState<{ id: string; name: string } | null>(
    null,
  );
  const [running, setRunning] = useState<{ id: string; name: string } | null>(
    null,
  );
  const base = `/work/issues/${enc(issue.key)}`;
  const load = () =>
    api<Infrastructure>(base + "/infrastructure")
      .then(setInfra)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    setAdding(false);
    void load();
  }, [issue.key]);
  const act = async (run: () => Promise<unknown>) => {
    setError("");
    try {
      await run();
    } catch (e) {
      setError(message(e));
    }
  };
  const remove = (kind: string, ref: string) =>
    act(async () => {
      await api(`${base}/refs?kind=${enc(kind)}&ref=${enc(ref)}`, "DELETE");
      await load();
    });
  const editable = writable && can(issue, "edit");
  const mayLink = writable && can(issue, "link");
  const removeButton = (name: string, run: () => void, may = editable) =>
    may && (
      <button
        type="button"
        className="icon-button"
        aria-label={`Remove link to ${name}`}
        title="Remove"
        onClick={run}
      >
        <X size={16} aria-hidden="true" />
      </button>
    );
  const refItem = (r: Ref) => (
    <li key={r.kind + r.ref}>
      <span className="work-line-main">
        <small className="work-muted">{refKinds[r.kind] ?? r.kind}</small>
        {r.url ? (
          <a href={r.url} target="_blank" rel="noreferrer noopener">
            {r.title || r.ref}
          </a>
        ) : (
          <span>
            {r.title || r.ref}
            {!r.available && (
              <span className="work-muted"> (not available to you)</span>
            )}
          </span>
        )}
      </span>
      {r.kind === "runbook" && r.available && (
        <Button
          onClick={() => setStarting({ id: r.ref, name: r.title || r.ref })}
        >
          Start Run
        </Button>
      )}
      {r.kind === "action" && r.available && (
        <Button
          aria-label={"Run " + r.title}
          onClick={() => setRunning({ id: r.ref, name: r.title })}
        >
          Run
        </Button>
      )}
      {removeButton(r.title || r.ref, () => void remove(r.kind, r.ref))}
    </li>
  );
  const things = infra
    ? [
        ...infra.assets,
        ...infra.alerts,
        ...infra.runbooks,
        ...infra.actions,
        ...infra.deployments,
        ...infra.development,
      ].length
    : 0;
  const count = (links.list?.length ?? 0) + things;
  return (
    <Panel
      title="Related"
      meta={links.list && infra && count > 0 ? String(count) : undefined}
      action={
        (editable || mayLink) && (
          <button
            type="button"
            className="work-quiet"
            aria-expanded={adding}
            aria-label="Add Related"
            onClick={() => setAdding(!adding)}
          >
            <Plus size={16} aria-hidden="true" />
            Add
          </button>
        )
      }
    >
      {starting && (
        <Suspense fallback={null}>
          <StartRun runbook={starting} onClose={() => setStarting(null)} />
        </Suspense>
      )}
      {running && (
        <Suspense fallback={null}>
          <RunAction action={running} onClose={() => setRunning(null)} />
        </Suspense>
      )}
      {adding && (
        <AddRelated
          issue={issue}
          kinds={{ issues: mayLink, things: editable }}
          onAdded={async () => {
            await Promise.all([links.reload(), load()]);
          }}
          onClose={() => setAdding(false)}
        />
      )}
      {!links.list || !infra ? (
        !error &&
        !links.error && <LoadingPlaceholder label="Loading related items" />
      ) : count === 0 ? (
        <p className="help-text">
          Link the issues, assets, alerts, Runbooks and Actions this one is
          about to see their state here.
        </p>
      ) : null}
      {!!links.list?.length && (
        <IssueRows
          rows={links.list.map((l) => ({ ...l.issue, label: l.label }))}
          aside={(row) =>
            removeButton(
              row.key,
              () => {
                const link = links.list?.find((l) => l.issue.id === row.id);
                if (link)
                  void act(async () => {
                    await api("/work/links/" + link.id, "DELETE");
                    await links.reload();
                  });
              },
              mayLink,
            )
          }
        />
      )}
      {infra && things > 0 && (
        <ul className="work-lines">
          {infra.assets.map((a) => (
            <li key={"a" + a.id}>
              <span className="work-line-main">
                <small className="work-muted">Asset</small>
                {a.available ? (
                  <a href={"#inventory/asset/" + enc(a.id)}>{a.name}</a>
                ) : (
                  <span className="work-muted">Not available to you</span>
                )}
              </span>
              {a.available && (
                <Badge
                  tone={
                    a.health === "healthy" || a.health === "good"
                      ? "good"
                      : a.health === "critical" || a.health === "bad"
                        ? "bad"
                        : "neutral"
                  }
                >
                  {a.health || a.state || "Unknown"}
                </Badge>
              )}
              {removeButton(
                a.available ? a.name : "asset",
                () => void remove("asset", a.id),
              )}
            </li>
          ))}
          {infra.alerts.map((a) => (
            <li key={"al" + a.id}>
              <span className="work-line-main">
                <small className="work-muted">Alert</small>
                <span>{a.title}</span>
              </span>
              <Badge tone={a.resolvedAt ? "good" : "bad"}>
                {a.resolvedAt ? "Resolved" : "Open"}
              </Badge>
            </li>
          ))}
          {infra.runbooks.map(refItem)}
          {infra.actions.map(refItem)}
          {infra.deployments.map(refItem)}
          {infra.development.map(refItem)}
        </ul>
      )}
      {editable && <BranchName issue={issue} onMade={load} />}
      <ErrorBox error={error || links.error} />
    </Panel>
  );
}

/** AddRelated links another issue, or a thing by its kind and ID. */
function AddRelated({
  issue,
  kinds,
  onAdded,
  onClose,
}: {
  issue: Issue;
  /** What may be linked: other issues, things of other modules. */
  kinds: { issues: boolean; things: boolean };
  onAdded: () => Promise<void>;
  onClose: () => void;
}) {
  const [types, setTypes] = useState<LinkType[]>([]);
  const [kind, setKind] = useState(kinds.issues ? "issue" : "asset");
  const [choice, setChoice] = useState("");
  const [ref, setRef] = useState("");
  const [title, setTitle] = useState("");
  const [url, setUrl] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    workApi
      .linkTypes()
      .then(setTypes)
      .catch(() => {});
  }, []);
  // The Runbooks or Actions the person may link; without the right to list
  // them, an ID is asked for and Core says no.
  const [named, setNamed] = useState<{ id: string; name: string }[] | null>(
    null,
  );
  useEffect(() => {
    let live = true;
    setNamed(null);
    if (kind === "runbook" || kind === "action")
      api<{ id: string; name: string }[]>(`/${kind}s`)
        .then((list) => live && setNamed(list))
        .catch(() => {});
    return () => {
      live = false;
    };
  }, [kind]);
  const choices = types
    .filter((t) => !t.archived)
    .flatMap((t) => [
      { id: t.id + ":outward", label: t.outward },
      ...(t.inward !== t.outward
        ? [{ id: t.id + ":inward", label: t.inward }]
        : []),
    ]);
  const code = !["issue", "asset", "alert", "runbook", "action"].includes(kind);
  async function add() {
    setError("");
    const base = `/work/issues/${enc(issue.key)}`;
    const [typeId, direction] = (choice || choices[0]?.id || "").split(":");
    try {
      if (kind === "issue")
        await api(base + "/links", "POST", {
          typeId,
          direction,
          issueId: ref.trim().toUpperCase(),
        });
      else await api(base + "/refs", "POST", { kind, ref, title, url });
      setRef("");
      setTitle("");
      setUrl("");
      await onAdded();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <form
      className="work-add-related"
      onSubmit={(e) => {
        e.preventDefault();
        if (ref.trim()) void add();
      }}
    >
      <Field label="Kind">
        <select
          value={kind}
          onChange={(e) => {
            setKind(e.target.value);
            setRef("");
          }}
        >
          {kinds.issues && <option value="issue">Issue</option>}
          {kinds.things &&
            Object.entries(refKinds).map(([id, l]) => (
              <option key={id} value={id}>
                {l}
              </option>
            ))}
        </select>
      </Field>
      {kind === "issue" && (
        <Field label="This Issue">
          <select value={choice} onChange={(e) => setChoice(e.target.value)}>
            {choices.map((c) => (
              <option key={c.id} value={c.id}>
                {c.label}
              </option>
            ))}
          </select>
        </Field>
      )}
      {named ? (
        <Field label={refKinds[kind]}>
          <select value={ref} onChange={(e) => setRef(e.target.value)}>
            <option value="">Choose</option>
            {named.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
        </Field>
      ) : (
        <Field label={kind === "issue" ? "Issue Key" : "ID"}>
          <input
            value={ref}
            maxLength={300}
            spellCheck={false}
            onChange={(e) => setRef(e.target.value)}
          />
        </Field>
      )}
      {code && (
        <>
          <Field label="Title">
            <input
              value={title}
              maxLength={300}
              onChange={(e) => setTitle(e.target.value)}
            />
          </Field>
          <Field label="Address">
            <input
              type="url"
              value={url}
              maxLength={2000}
              onChange={(e) => setUrl(e.target.value)}
            />
          </Field>
        </>
      )}
      <div className="work-actions">
        <Button className="primary" disabled={!ref.trim()} onClick={add}>
          Link
        </Button>
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
      <ErrorBox error={error} />
    </form>
  );
}

/** BranchName offers a branch named after the issue: made at the Git server
 * in one of the project's repositories, or by hand. A branch with the key in
 * its name links itself once pushed. */
function BranchName({
  issue,
  onMade,
}: {
  issue: Issue;
  onMade: () => Promise<void>;
}) {
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [repos, setRepos] = useState<BranchRepository[] | null>(null);
  const [repo, setRepo] = useState("");
  const [error, setError] = useState("");
  async function start() {
    setName(branchName(issue.key, issue.summary));
    setError("");
    setOpen(true);
    // Without a repository to make it in, the command is what is offered.
    const list = await workApi.branchRepositories(issue.key).catch(() => []);
    setRepos(list);
    setRepo(list[0]?.id ?? "");
  }
  async function make() {
    setError("");
    try {
      await workApi.createBranch(issue.key, {
        repository: repo,
        name: name.trim(),
      });
      setOpen(false);
      await onMade();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!open)
    return (
      <button type="button" onClick={start}>
        Create Branch
      </button>
    );
  if (!repos) return <LoadingPlaceholder label="Loading repositories…" />;
  if (repos.length === 0)
    return (
      <Field
        label="Create Branch"
        hint="Run this where the code is checked out. The branch shows here once it is pushed."
      >
        <input
          readOnly
          autoFocus
          className="work-mono"
          value={"git switch -c " + name}
          onFocus={(e) => e.target.select()}
        />
      </Field>
    );
  const from = repos.find((r) => r.id === repo)?.branch;
  return (
    <form
      className="work-form"
      aria-label="Create Branch"
      onSubmit={(e) => e.preventDefault()}
    >
      <Field label="Repository">
        <select value={repo} onChange={(e) => setRepo(e.target.value)}>
          {repos.map((r) => (
            <option key={r.id} value={r.id}>
              {r.name}
            </option>
          ))}
        </select>
      </Field>
      <Field
        label="Branch Name"
        hint={`Starts from ${from}. Keep ${issue.key} in the name, so the branch stays linked.`}
      >
        <input
          autoFocus
          className="work-mono"
          maxLength={200}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <div className="work-actions">
        <Button className="primary" disabled={!name.trim()} onClick={make}>
          Create Branch
        </Button>
        <button type="button" onClick={() => setOpen(false)}>
          Cancel
        </button>
      </div>
      <ErrorBox error={error} />
    </form>
  );
}
