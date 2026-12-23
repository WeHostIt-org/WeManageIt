// Errors (#Errors, and a tab of the tenant view): the errors applications
// report, as issues to work through (docs/ERROR-TRACKING.md).
import { useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { api, type User } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import FilterBar, { SelectFilter } from "../../components/FilterBar";
import { ListState } from "../../components/ListState";
import PlatformLimits, {
  type LimitField,
} from "../../components/PlatformLimits";
import { Badge, Empty, SectionTitle, TableWrap } from "../../components/ui";
import { Ago, Tabs } from "../../components/workspace";
import { IssuePage } from "./Issue";
import { ProjectForm, Projects, Releases, Setup } from "./Projects";
import {
  capital,
  cleared,
  count,
  isRoute,
  levels,
  levelTone,
  listQuery,
  newProject,
  periods,
  routeFrom,
  routeHash,
  sorts,
  stateText,
  statuses,
  type IssueList,
  type Project,
  type ProjectList,
  type Route,
} from "./model";
import "./errors.css";

const limitFields: LimitField[] = [
  {
    key: "concurrent",
    label: "Requests At Once",
    hint: "How many requests from applications each WeManageIt server works on at a time. More are asked to come back in a few seconds.",
    min: 2,
    max: 256,
  },
  {
    key: "concurrentProject",
    label: "Of Them From One Project",
    hint: "One project, or one address, gets at most this many of them.",
    min: 1,
    max: 256,
  },
  {
    key: "mapStorage",
    label: "Source Map Storage (GB)",
    hint: "What the platform and each tenant may keep. A tenant's plan or quota for Source Map Storage goes before it.",
    min: 0.001,
    max: 1048576,
    scale: 1024 ** 3,
  },
];

export type Go = (next: Partial<Route>, step?: boolean) => void;

export default function Errors({
  user,
  tenant = false,
  readOnly = false,
}: {
  user: User;
  /** In the tenant view the choice stays in the tab, not in the address. */
  tenant?: boolean;
  readOnly?: boolean;
}) {
  const [route, setRoute] = useState(() =>
    routeFrom(tenant ? "" : location.hash),
  );
  useEffect(() => {
    if (tenant) return;
    const on = () => {
      if (isRoute(location.hash)) setRoute(routeFrom(location.hash));
    };
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, [tenant]);
  // step keeps the page before in the history, so Back returns to the list.
  const go: Go = (next, step = false) => {
    const r = { ...route, ...next };
    if (!tenant)
      history[step ? "pushState" : "replaceState"](null, "", routeHash(r));
    setRoute(r);
  };
  const [adding, setAdding] = useState(false);
  const read = useList<ProjectList>("/errors/projects", {
    isEmpty: (l) => l.projects.length === 0,
  });
  const list = read.data;
  const manage = !!list?.manage && !readOnly,
    triage = !!list?.triage && !readOnly;
  const reload = () => {
    invalidateCached("/errors");
    void read.reload();
  };
  const project = list?.projects.find((p) => p.id === route.project);
  const add = manage && (
    <button type="button" className="primary" onClick={() => setAdding(true)}>
      <Plus size={17} aria-hidden="true" />
      Add Project
    </button>
  );
  const tabs = [
    { id: "issues", label: "Issues" },
    { id: "releases", label: "Releases" },
    { id: "projects", label: "Projects" },
    ...(manage ? [{ id: "setup", label: "Setup" }] : []),
  ];
  const tab = tabs.some((t) => t.id === route.tab) ? route.tab : "issues";
  if (route.issue && list)
    return (
      <IssuePage
        key={route.issue}
        id={route.issue}
        route={route}
        go={go}
        user={user}
        manage={manage}
        triage={triage}
        tenant={list.tenant}
        onChanged={reload}
      />
    );
  return (
    <>
      {tenant ? (
        <h2>Errors</h2>
      ) : (
        <SectionTitle
          helpDoc="error-tracking"
          eyebrow="OBSERVE"
          title="Errors"
          description="Errors your applications report, grouped into issues, with the code, the release and what happened before. Nothing leaves this server."
          action={
            user.role === "admin" && (
              <PlatformLimits
                path="/errors/settings"
                title="Errors Limits"
                fields={limitFields}
              />
            )
          }
        />
      )}
      <ListState
        read={read}
        loading="Loading projects…"
        empty={
          <Empty title="No Projects Yet" action={add}>
            {manage
              ? "Add a project for an application, then give the application the project's address to send its errors to."
              : "Someone who may manage errors can add the first project."}
          </Empty>
        }
      >
        {list && (
          <>
            <div className="er-bar">
              <label>
                <span>Project</span>
                <select
                  value={project?.id ?? ""}
                  onChange={(e) => go({ project: e.target.value })}
                >
                  <option value="">All Projects</option>
                  {list.projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </label>
              {add}
            </div>
            {project && <Notices project={project} />}
            <Tabs
              label="Errors"
              active={tab}
              onChange={(t) => go({ tab: t })}
              tabs={tabs}
            >
              {tab === "issues" && (
                <Issues
                  route={route}
                  go={go}
                  projects={list.projects}
                  manage={manage}
                />
              )}
              {tab === "releases" && (
                <Releases
                  list={list}
                  onChanged={reload}
                  project={project ?? list.projects[0]}
                  manage={manage}
                  go={go}
                />
              )}
              {tab === "projects" && (
                <Projects
                  list={list}
                  manage={manage}
                  go={go}
                  reload={reload}
                />
              )}
              {tab === "setup" && (
                <Setup project={project ?? list.projects[0]} />
              )}
            </Tabs>
          </>
        )}
      </ListState>
      {adding && list && (
        <ProjectForm
          title="Add Project"
          settings={newProject}
          tenant={list.tenant}
          onClose={() => setAdding(false)}
          onSave={async (body) => {
            const p = await api<Project>("/errors/projects", "POST", {
              ...body,
              revision: 0,
            });
            setAdding(false);
            go({ project: p.id, tab: "setup" });
            reload();
          }}
        />
      )}
    </>
  );
}

function Notices({ project }: { project: Project }) {
  return (
    <>
      {!project.enabled && (
        <p className="notice" role="status">
          This project is off: events it is sent are refused.
        </p>
      )}
      {project.refusedAt &&
        Date.now() - Date.parse(project.refusedAt) < 86_400_000 && (
          <p className="notice" role="status">
            Events were refused <Ago at={project.refusedAt} />:{" "}
            {project.refusal}
          </p>
        )}
    </>
  );
}

function Trend({ values }: { values: number[] }) {
  const most = Math.max(1, ...values);
  return (
    <svg
      className="er-trend"
      viewBox={`0 0 ${values.length * 4} 20`}
      preserveAspectRatio="none"
      aria-hidden="true"
    >
      {values.map((v, i) => {
        const h = v ? Math.max(1.5, (v / most) * 20) : 0.5;
        return <rect key={i} x={i * 4} y={20 - h} width={3} height={h} />;
      })}
    </svg>
  );
}

function Issues({
  route,
  go,
  projects,
  manage,
}: {
  route: Route;
  go: Go;
  projects: Project[];
  manage: boolean;
}) {
  const [limit, setLimit] = useState(50),
    [search, setSearch] = useState(route.q);
  useEffect(() => setSearch(route.q), [route.q]);
  useEffect(() => {
    if (search === route.q) return;
    const t = setTimeout(() => go({ q: search }), 300);
    return () => clearTimeout(t);
  });
  const read = useList<IssueList>(
    "/errors/issues?" + listQuery(route, limit),
    { keep: "errors-issues", maxAge: 15_000, isEmpty: (l) => !l.items.length },
  );
  const l = read.data;
  const chips = (
    [
      ["level", "Level"],
      ["environment", "Environment"],
      ["release", "Release"],
      ["assignee", "Assignee"],
    ] as const
  )
    .filter(([k]) => route[k])
    .map(([k, label]) => ({
      key: k,
      label: `${label}: ${
        k === "assignee" && route[k] === "me"
          ? "Me"
          : k === "assignee" && route[k] === "none"
            ? "Nobody"
            : route[k]
      }`,
      remove: () => go({ [k]: "" }),
    }));
  const shown = projects.filter((p) => !route.project || p.id === route.project);
  const silent = shown.every((p) => !p.lastAt);
  return (
    <>
      <div className="er-bar">
        <label>
          <span>Status</span>
          <select
            value={route.status}
            onChange={(e) => go({ status: e.target.value })}
          >
            {statuses.map(([v, label]) => (
              <option key={v} value={v}>
                {label}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span>Seen In</span>
          <select
            value={route.days}
            onChange={(e) => go({ days: e.target.value })}
          >
            {periods.map(([v, label]) => (
              <option key={v} value={v}>
                {label}
              </option>
            ))}
          </select>
        </label>
      </div>
      <FilterBar
        search={search}
        onSearch={setSearch}
        searchLabel="Search issues"
        placeholder="Error or place"
        chips={chips}
        sort={{
          value: route.sort,
          options: sorts,
          onChange: (sort) => go({ sort }),
        }}
        shown={l?.items.length ?? 0}
        total={l?.total ?? 0}
        noun="Issues"
        onClear={() => {
          setSearch("");
          go(cleared);
        }}
      >
        <SelectFilter
          label="Level"
          value={route.level}
          onChange={(level) => go({ level })}
          options={levels.map((v) => ({ value: v, label: capital(v) }))}
        />
        <SelectFilter
          label="Environment"
          value={route.environment}
          onChange={(environment) => go({ environment })}
          options={(l?.environments ?? []).map((v) => ({ value: v, label: v }))}
        />
        <SelectFilter
          label="Assignee"
          value={route.assignee}
          onChange={(assignee) => go({ assignee })}
          options={[
            { value: "me", label: "Me" },
            { value: "none", label: "Nobody" },
          ]}
        />
      </FilterBar>
      <ListState
        read={read}
        loading="Loading issues…"
        empty={
          silent ? (
            <Empty
              title="No Errors Received Yet"
              action={
                manage && (
                  <button
                    type="button"
                    className="primary"
                    onClick={() => go({ tab: "setup" })}
                  >
                    Show Setup Steps
                  </button>
                )
              }
            >
              Issues show here as soon as an application reports its first
              error.
            </Empty>
          ) : (
            <Empty title="No Issues Match">
              Nothing with this status and these filters was seen in this time.
            </Empty>
          )
        }
      >
        {l && (
          <>
            <TableWrap label="Issues">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Issue</th>
                    <th scope="col">Trend</th>
                    <th scope="col">Events</th>
                    <th scope="col">Users</th>
                    <th scope="col">Last Seen</th>
                    <th scope="col">Assignee</th>
                    <th scope="col">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {l.items.map((i) => (
                    <tr key={i.id}>
                      <th scope="row" className="er-issue">
                        <a
                          href={routeHash({ issue: i.id })}
                          onClick={(e) => {
                            if (e.ctrlKey || e.metaKey || e.shiftKey) return;
                            e.preventDefault();
                            go({ issue: i.id, event: "" }, true);
                          }}
                        >
                          {i.title}
                        </a>
                        <span className="small muted">
                          <br />
                          {[i.culprit, `${i.project} #${i.number}`]
                            .filter(Boolean)
                            .join(" · ")}
                        </span>{" "}
                        <Badge tone={levelTone(i.level)}>
                          {capital(i.level)}
                        </Badge>
                      </th>
                      <td>
                        <Trend values={i.trend} />
                        <span className="sr-only">
                          {count(i.trend.reduce((a, b) => a + b, 0))} events in
                          this time
                        </span>
                      </td>
                      <td>{count(i.events)}</td>
                      <td>{count(i.users)}</td>
                      <td>
                        <Ago at={i.lastAt} />
                      </td>
                      <td>{i.assignee || "Nobody"}</td>
                      <td>{stateText(i)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
            {l.total > l.items.length && limit < 200 && (
              <button type="button" onClick={() => setLimit(200)}>
                Show More
              </button>
            )}
          </>
        )}
      </ListState>
    </>
  );
}
