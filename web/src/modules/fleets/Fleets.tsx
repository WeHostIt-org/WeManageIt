import { LoadingPlaceholder } from "../../components/Skeleton";
import { PageStar } from "../../components/QuickAccessStar";
import { useEffect, useState } from "react";
import { api, message, type Environment, type User } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { tabKeys, TabStrip } from "../../components/workspace";
import Groups from "./Groups";
import Deployments from "./Deployments";
import EdgeJobs from "./EdgeJobs";
import Policies from "./Policies";
import type { Deployment, EdgeJob, Group, Policy } from "./shared";

type Tab = "groups" | "deployments" | "edge" | "policies";

// Fleets manages many environments at once: groups, fleet deployments,
// Edge jobs and governance policies.
export default function Fleets({
  environments,
  user,
}: {
  environments: Environment[];
  user: User;
}) {
  const admin = user.role === "admin";
  const [tab, setTab] = useState<Tab>(() => {
    try {
      return (localStorage.getItem("wmi.fleets.tab") as Tab) || "groups";
    } catch {
      return "groups";
    }
  });
  const [groups, setGroups] = useState<Group[] | null>(null),
    [deployments, setDeployments] = useState<Deployment[]>([]),
    [jobs, setJobs] = useState<EdgeJob[]>([]),
    [policies, setPolicies] = useState<Policy[]>([]),
    [error, setError] = useState("");
  async function load() {
    try {
      const [g, d, j, p] = await Promise.all([
        api<Group[]>("/fleets/groups"),
        api<Deployment[]>("/fleets/deployments"),
        api<EdgeJob[]>("/fleets/edge-jobs"),
        admin ? api<Policy[]>("/fleets/policies") : Promise.resolve([]),
      ]);
      setGroups(g);
      setDeployments(d);
      setJobs(j);
      setPolicies(p);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  function choose(t: Tab) {
    setTab(t);
    try {
      localStorage.setItem("wmi.fleets.tab", t);
    } catch {
      /* The tab is a convenience. */
    }
  }
  const covered = new Set(
    (groups ?? []).flatMap((g) => g.members.map((m) => m.id)),
  );
  const drifted = policies.reduce(
    (n, p) => n + (p.report?.drift.length ?? 0),
    0,
  );
  const findings = policies.reduce(
    (n, p) => n + (p.report?.findings.length ?? 0),
    0,
  );
  const tabs: [Tab, string, number][] = [
    ["groups", "Groups", groups?.length ?? 0],
    ["deployments", "Deployments", deployments.length],
    ["edge", "Edge Jobs", jobs.length],
    ...(admin
      ? ([["policies", "Policies", policies.length]] as [Tab, string, number][])
      : []),
  ];
  const current = tabs.some(([t]) => t === tab) ? tab : "groups";
  return (
    <section className="workspace-page fleets" aria-labelledby="fleets-title">
      <div className="resource-head-row">
        <div className="resource-identity">
          <div className="resource-title">
            <h1 id="fleets-title">Fleets</h1>
            <PageStar />
          </div>
          <HelpTip doc="fleets">
            A fleet is a group of environments that you deploy to, run jobs on
            and check as one.
          </HelpTip>
        </div>
      </div>
      <ErrorBox error={error} />
      <dl className="metric-strip">
        <div>
          <dt>Groups</dt>
          <dd>
            <strong>{groups?.length ?? "—"}</strong>
            <span>
              {(groups ?? []).filter((g) => g.kind === "edge").length} Edge
            </span>
          </dd>
        </div>
        <div>
          <dt>Environments in groups</dt>
          <dd>
            <strong>{covered.size}</strong>
            <span>of {environments.length} you can see</span>
          </dd>
        </div>
        <div>
          <dt>Fleet deployments</dt>
          <dd>
            <strong>{deployments.length}</strong>
            <span>
              {deployments.reduce((n, d) => n + d.targets.length, 0)} targets
              deployed
            </span>
          </dd>
        </div>
        <div>
          <dt>Edge jobs</dt>
          <dd>
            <strong>{jobs.length}</strong>
            <span>
              {jobs.filter((j) => j.schedule && j.enabled).length} scheduled
            </span>
          </dd>
        </div>
        {admin && (
          <div>
            <dt>Policy attention</dt>
            <dd>
              <strong>{findings + drifted}</strong>
              <span>
                {findings} findings · {drifted} drifted
              </span>
            </dd>
          </div>
        )}
      </dl>
      <TabStrip active={current}>
        <div className="tab-list" role="tablist" aria-label="Fleet sections">
          {tabs.map(([t, label, count]) => (
            <button
              key={t}
              type="button"
              role="tab"
              id={"fleet-tab-" + t}
              aria-selected={current === t}
              tabIndex={current === t ? 0 : -1}
              onKeyDown={tabKeys}
              aria-controls={"fleet-panel-" + t}
              onClick={() => choose(t)}
            >
              {label}
              <span className="tab-badge">{count}</span>
            </button>
          ))}
        </div>
      </TabStrip>
      <div
        role="tabpanel"
        id={"fleet-panel-" + current}
        aria-labelledby={"fleet-tab-" + current}
      >
        {groups === null ? (
          <LoadingPlaceholder label="Loading…" />
        ) : current === "groups" ? (
          <Groups
            groups={groups}
            environments={environments}
            admin={admin}
            onChanged={() => void load()}
          />
        ) : current === "deployments" ? (
          <Deployments
            deployments={deployments}
            groups={groups}
            environments={environments}
            admin={admin}
            onChanged={() => void load()}
          />
        ) : current === "edge" ? (
          <EdgeJobs
            jobs={jobs}
            groups={groups}
            environments={environments}
            admin={admin}
            onChanged={() => void load()}
          />
        ) : (
          <Policies
            policies={policies}
            groups={groups}
            onChanged={() => void load()}
          />
        )}
      </div>
    </section>
  );
}
