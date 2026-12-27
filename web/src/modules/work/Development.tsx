// The Development tab (docs/WORK.md, Development): the merge requests,
// builds, deployments, branches and commits that name the project's issues.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { projectSettingsHash, workRoute } from "../../lib/workroute";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import { can, type Project, type IssueRow } from "./model";
import { hashWith } from "./panel";
import { useWorkHash } from "./store";
import { IssueKey, TabHead } from "./ui";

type Item = {
  kind: string;
  ref: string;
  title: string;
  url: string;
  state: string;
  environment: string;
  updatedAt: string;
  issues: {
    key: string;
    summary: string;
    statusName: string;
    category: IssueRow["statusCategory"];
  }[];
};
type Page = {
  connected: boolean;
  counts: Record<string, number>;
  environments: { name: string; succeeded: boolean; at: string }[];
  items: Item[];
  more: boolean;
};

const kinds: { id: string; label: string; states: string[] }[] = [
  {
    id: "merge_request",
    label: "Merge Requests",
    states: ["open", "merged", "closed"],
  },
  {
    id: "pipeline",
    label: "Builds",
    states: ["running", "succeeded", "failed"],
  },
  { id: "deployment", label: "Deployments", states: ["succeeded", "failed"] },
  { id: "branch", label: "Branches", states: [] },
  { id: "commit", label: "Commits", states: [] },
];

const states: Record<string, [string, string]> = {
  open: ["Open", "info"],
  merged: ["Merged", "good"],
  closed: ["Closed", "neutral"],
  running: ["Running", "info"],
  succeeded: ["Succeeded", "good"],
  failed: ["Failed", "bad"],
};

export default function Development({ project }: { project: Project }) {
  const asked = workRoute(useWorkHash())?.params.get("kind") ?? "";
  const kind = kinds.find((k) => k.id === asked) ?? kinds[0];
  const [state, setState] = useState("");
  const [typed, setTyped] = useState("");
  const [text, setText] = useState("");
  const [page, setPage] = useState<Page | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const read = (offset: number) =>
    api<Page>(
      `/work/projects/${encodeURIComponent(project.key)}/development?` +
        new URLSearchParams({
          kind: kind.id,
          state: kind.states.includes(state) ? state : "",
          q: text,
          offset: String(offset),
        }),
    );
  useEffect(() => {
    const wait = setTimeout(() => setText(typed.trim()), 300);
    return () => clearTimeout(wait);
  }, [typed]);
  useEffect(() => {
    let live = true;
    setBusy(true);
    read(0)
      .then((p) => {
        if (!live) return;
        setPage(p);
        setError("");
      })
      .catch((e) => live && setError(message(e)))
      .finally(() => live && setBusy(false));
    return () => {
      live = false;
    };
  }, [project.key, kind.id, state, text]);
  async function more() {
    if (!page) return;
    setBusy(true);
    try {
      const next = await read(page.items.length);
      setPage({ ...next, items: [...page.items, ...next.items] });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const known = page && Object.values(page.counts).some((n) => n > 0);
  const settings = projectSettingsHash(project.key, "integrations");
  if (!page)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading development" />
    );
  if (!known)
    return (
      <>
        <TabHead title="Development" />
        <ErrorBox error={error} />
        <Empty
          title={page.connected ? "Nothing Yet" : "No Git Connection"}
          action={
            !page.connected &&
            can(project, "administer") && (
              <a className="button" href={settings}>
                Connect Git
              </a>
            )
          }
        >
          {page.connected
            ? `Name an issue, such as ${project.key}-1, in a branch, a merge request or a commit message, and it shows here.`
            : "Once Git events reach this project, the branches, merge requests, builds and deployments that name its issues show here."}
        </Empty>
      </>
    );
  return (
    <>
      <TabHead title="Development">
        {can(project, "administer") && (
          <a className="button" href={settings}>
            Integrations
          </a>
        )}
      </TabHead>
      {page.environments.length > 0 && (
        <ul className="work-environments" aria-label="Environments">
          {page.environments.map((e) => (
            <li key={e.name}>
              <strong>{e.name}</strong>
              <Badge tone={e.succeeded ? "good" : "bad"}>
                {e.succeeded ? "Deployed" : "Failed"}
              </Badge>
              <span className="work-muted">{formatDateTime(e.at)}</span>
            </li>
          ))}
        </ul>
      )}
      <div className="work-toolbar">
        <Field label="Show">
          <select
            value={kind.id}
            onChange={(e) => {
              setState("");
              location.hash = hashWith(location.hash, {
                kind: e.target.value === kinds[0].id ? "" : e.target.value,
              });
            }}
          >
            {kinds.map((k) => (
              <option key={k.id} value={k.id}>
                {k.label} ({page.counts[k.id] ?? 0})
              </option>
            ))}
          </select>
        </Field>
        {kind.states.length > 0 && (
          <Field label="State">
            <select value={state} onChange={(e) => setState(e.target.value)}>
              <option value="">All States</option>
              {kind.states.map((s) => (
                <option key={s} value={s}>
                  {states[s][0]}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Search">
          <input
            type="search"
            value={typed}
            maxLength={200}
            placeholder={`Title or ${project.key}-1`}
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
      </div>
      <ErrorBox error={error} />
      {page.items.length === 0 ? (
        !busy && (
          <Empty title={`No ${kind.label}`}>
            {text || state
              ? "Nothing matches what you chose."
              : `None of the project's ${kind.label.toLowerCase()} names an issue yet.`}
          </Empty>
        )
      ) : (
        <TableWrap label={kind.label}>
          <table className="work-table work-development" aria-busy={busy}>
            <thead>
              <tr>
                <th scope="col">Title</th>
                {kind.id === "deployment" && <th scope="col">Environment</th>}
                <th scope="col">State</th>
                <th scope="col">Issues</th>
                <th scope="col">Updated</th>
              </tr>
            </thead>
            <tbody>
              {page.items.map((x) => (
                <tr key={x.ref + " " + x.url}>
                  <td>
                    {x.url ? (
                      <a href={x.url} target="_blank" rel="noreferrer">
                        {x.title || x.ref}
                      </a>
                    ) : (
                      x.title || x.ref
                    )}
                  </td>
                  {kind.id === "deployment" && (
                    <td>{x.environment || "None"}</td>
                  )}
                  <td>
                    {states[x.state] ? (
                      <Badge tone={states[x.state][1]}>
                        {states[x.state][0]}
                      </Badge>
                    ) : (
                      <span className="work-muted">None</span>
                    )}
                  </td>
                  <td>
                    <ul className="work-named">
                      {x.issues.map((i) => (
                        <li key={i.key} title={i.summary}>
                          <IssueKey issueKey={i.key} />{" "}
                          <span className={"badge work-status " + i.category}>
                            {i.statusName}
                          </span>
                        </li>
                      ))}
                    </ul>
                  </td>
                  <td>{formatDateTime(x.updatedAt)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {page.more && (
        <div>
          <Button disabled={busy} onClick={more}>
            Show More
          </Button>
        </div>
      )}
    </>
  );
}
