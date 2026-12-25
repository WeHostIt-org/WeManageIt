import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";

// What uses a Git repository or account, so it can't be deleted yet
// (GET /api/git/{repositories,accounts}/{id}/usages; a blocked DELETE
// answers 409 with the same list in usages).
export type Usage = {
  kind: string;
  id: string;
  name: string;
  detail?: string;
  route: string;
};
export type Usages = { items: Usage[]; hidden: number };

// Each kind's singular and plural name, in the order groups are listed.
export const usageKinds: [string, string, string][] = [
  ["stack", "Stack", "Stacks"],
  ["checkout", "Checkout", "Checkouts"],
  ["build", "Build", "Builds"],
  ["fleet-deployment", "Fleet Deployment", "Fleet Deployments"],
  ["resource-sync", "Resource Sync", "Resource Syncs"],
  ["webhook", "Git Webhook", "Git Webhooks"],
  ["website", "Website", "Websites"],
  ["repository", "Repository", "Repositories"],
];

const count = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

/** usageGroups groups usages by kind, in usageKinds order; unknown kinds
 * come last under their own name. */
export function usageGroups(u: Usages) {
  const known = usageKinds.map(([kind, one, many]) => ({
    kind,
    label: many,
    one,
    items: u.items.filter((i) => i.kind === kind),
  }));
  const other = [...new Set(u.items.map((i) => i.kind))]
    .filter((k) => !usageKinds.some(([kind]) => kind === k))
    .map((kind) => ({
      kind,
      label: kind,
      one: kind,
      items: u.items.filter((i) => i.kind === kind),
    }));
  return [...known, ...other].filter((g) => g.items.length);
}

/** usageSummary is "Used by 42 Stacks, 6 Checkouts and 1 item you can't
 * view", or "" when nothing uses it. */
export function usageSummary(u: Usages) {
  const parts = usageGroups(u).map((g) =>
    count(g.items.length, g.one, g.label),
  );
  if (u.hidden)
    parts.push(count(u.hidden, "item", "items") + " you can't view");
  if (!parts.length) return "";
  const last = parts.pop()!;
  return "Used by " + (parts.length ? parts.join(", ") + " and " : "") + last;
}

export const inUse = (u: Usages | null) =>
  !!u && (u.items.length > 0 || u.hidden > 0);

/** usagesFrom reads the usages a refused DELETE carried, if any. */
export function usagesFrom(e: unknown): Usages | null {
  const body = (e as { body?: { usages?: Usages } } | null)?.body;
  return body?.usages ? body.usages : null;
}

/** useUsages loads what uses a repository or account and keeps it current
 * while anything that could use it changes. */
export function useUsages(
  of: "repositories" | "accounts",
  id: string,
  enabled = true,
  known: Usages | null = null,
) {
  const [usages, setUsages] = useState<Usages | null>(known),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setUsages(await api<Usages>(`/git/${of}/${id}/usages`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [of, id]);
  useEffect(() => {
    if (!enabled) return;
    void load();
  }, [load, enabled]);
  useLive(
    [
      "api:/git",
      "api:/stacks",
      "api:/checkouts",
      "api:/builds",
      "api:/fleets",
      "api:/gitops",
      "api:/webhooks",
      "api:/websites",
    ],
    load,
    { enabled },
  );
  return { usages, error, reload: load, setUsages };
}

/** UsageList shows usages grouped by kind, each item linking to its page.
 * Long groups show the first limit items and a count of the rest. */
export function UsageList({
  usages,
  limit = 8,
}: {
  usages: Usages;
  limit?: number;
}) {
  return (
    <div className="usage-list">
      {usageGroups(usages).map((g) => (
        <section key={g.kind} aria-label={g.label}>
          <h3>
            {g.label} ({g.items.length})
          </h3>
          <ul>
            {g.items.slice(0, limit).map((i) => (
              <li key={i.kind + i.id}>
                <a href={i.route}>{i.name}</a>
                {i.detail && <small> · {i.detail}</small>}
              </li>
            ))}
            {g.items.length > limit && (
              <li className="usage-more">
                {g.items.length - limit} more {g.label}
              </li>
            )}
          </ul>
        </section>
      ))}
      {usages.hidden > 0 && (
        <p className="usage-hidden">
          {count(usages.hidden, "item", "items")} you can't view. Ask an
          administrator to remove {usages.hidden === 1 ? "it" : "them"}.
        </p>
      )}
    </div>
  );
}

/** UsedBy is a repository's "Used By" section. */
export function UsedBy({ id }: { id: string }) {
  const { usages, error } = useUsages("repositories", id);
  return (
    <details className="used-by">
      <summary>
        Used By{" "}
        {usages
          ? usages.items.length + usages.hidden
            ? `(${usages.items.length + usages.hidden})`
            : "(none)"
          : ""}
      </summary>
      {error ? (
        <p className="error-text" role="alert">
          {error}
        </p>
      ) : !usages ? (
        <LoadingPlaceholder label="Loading…" />
      ) : inUse(usages) ? (
        <UsageList usages={usages} />
      ) : (
        <p>Nothing uses this repository.</p>
      )}
    </details>
  );
}

/** DeleteUsages is the delete dialog's body: what deleting would break,
 * and whether it can go ahead. */
export function DeleteUsages({
  what,
  usages,
  error,
}: {
  what: "repository" | "account";
  usages: Usages | null;
  error: string;
}) {
  if (error)
    return (
      <p className="error-text" role="alert">
        {error}
      </p>
    );
  if (!usages) return <p>Checking what uses this {what}…</p>;
  if (!inUse(usages))
    return (
      <p>
        {what === "repository"
          ? "Nothing uses this repository. Existing deployments are preserved. Pending jobs for it will fail; running deployments may still finish."
          : "No repository uses this account."}
      </p>
    );
  const deploys = usages.items.some((i) =>
    ["stack", "checkout", "build", "fleet-deployment", "website"].includes(
      i.kind,
    ),
  );
  return (
    <>
      <p role="alert">
        <strong>{usageSummary(usages)}.</strong>{" "}
        {what === "repository"
          ? deploys
            ? "They deploy or build from this repository, so it can't be deleted while they use it. Point them at another repository or remove them first; deleting it would break their next deploy."
            : "Point them at another repository or remove them first."
          : "Move these repositories to another account or remove them first."}
      </p>
      <UsageList usages={usages} />
    </>
  );
}
