import { useEffect, useState } from "react";
import { message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { workHash, wqlHash } from "../../lib/workroute";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox } from "../../components/ui";
import { Ago, MetricStrip, Panel } from "../../components/workspace";
import {
  can,
  priorityLabels,
  resolutionLabels,
  workApi,
  type Priority,
  type Project,
  type ProjectOverview,
  type SummaryPart,
} from "./model";
import { IssueKey, StatusBadge, TabHead } from "./ui";
import { quoteWQL } from "./wql";

/** Summary is a project at a glance: what is open and due, how the work
 * splits, who holds it, and what changed lately. */
export default function Summary({ project }: { project: Project }) {
  const [s, setS] = useState<ProjectOverview | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    workApi
      .overview(project.key)
      .then((r) => {
        setS(r);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [project.key]);
  useLive(["api:/work/issues", "api:/work/boards"], load);
  if (!s)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the summary" />
    );
  const open = `project = ${project.key} AND statusCategory != Done`;
  const lately = `in the last ${s.days} days`;
  return (
    <>
      <TabHead title="Summary">
        <a className="button" href={workHash(project.key, "list")}>
          View Issues
        </a>
      </TabHead>
      <ErrorBox error={error} />
      {s.total === 0 ? (
        <Empty title="No Issues Yet">
          {can(project, "create")
            ? "Create the project's first issue with Create Issue. What is open, due and done shows here."
            : "What is open, due and done shows here once the project has issues."}
        </Empty>
      ) : (
        <>
          <div className="work-summary-counts">
            <MetricStrip
              label="Project Totals"
              items={[
                {
                  label: "Open",
                  value: s.open,
                  detail: `of ${s.total} issues`,
                },
                { label: "Created", value: s.created, detail: lately },
                { label: "Done", value: s.done, detail: lately },
                {
                  label: "Due Soon",
                  value: s.dueSoon,
                  detail: `within ${s.days} days`,
                },
                {
                  label: "Overdue",
                  value: s.overdue,
                  detail: "past their due date",
                  level: s.overdue > 0 ? "warning" : undefined,
                  note: "Needs Attention",
                },
                {
                  label: "Unassigned",
                  value: s.unassigned,
                  detail: "open, with nobody",
                },
              ]}
            />
          </div>
          <div className="work-summary-grid">
            <Panel title="Status" meta={`${s.total} issues`}>
              <Bars
                label="Issues by status"
                parts={s.statuses}
                href={(p) =>
                  wqlHash(
                    `project = ${project.key} AND status = ${quoteWQL(p.name)}`,
                  )
                }
              />
            </Panel>
            <Panel title="Priority" meta={`${s.open} open`}>
              <Bars
                label="Open issues by priority"
                parts={s.priorities}
                name={(p) => priorityLabels[p.id as Priority] ?? p.name}
                href={(p) => wqlHash(`${open} AND priority = ${p.id}`)}
              />
            </Panel>
            <Panel title="Types of Work" meta={`${s.open} open`}>
              <Bars
                label="Open issues by type"
                parts={s.types}
                href={(p) => wqlHash(`${open} AND type = ${quoteWQL(p.name)}`)}
              />
            </Panel>
            <Panel title="Workload" meta={`${s.open} open`}>
              <Bars
                label="Open issues by person"
                parts={s.people}
                name={(p) => p.name || "Unassigned"}
                href={(p) =>
                  workHash(project.key, "list", { assignee: p.id || "none" })
                }
              />
            </Panel>
            <Panel title="Due Next">
              {s.due.length === 0 ? (
                <p className="muted">
                  Nothing open is due within {s.days} days.
                </p>
              ) : (
                <ul className="work-rows">
                  {s.due.map((i) => (
                    <li key={i.id}>
                      <IssueKey issueKey={i.key} />
                      <span className="work-rows-main">{i.summary}</span>
                      <StatusBadge row={i} />
                      <span className="work-muted">Due {i.dueDate}</span>
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
            <Panel title="Recent Activity">
              <ul className="work-rows">
                {s.activity.map((a, n) => (
                  <li key={n}>
                    <IssueKey issueKey={a.key} />
                    <span className="work-rows-main">
                      {a.actorName || "Someone"} {activityText(a)}
                      <small className="work-sub">{a.summary}</small>
                    </span>
                    <Ago at={a.at} />
                  </li>
                ))}
              </ul>
            </Panel>
          </div>
        </>
      )}
    </>
  );
}

/** activityText is a change in words, after the name of who made it. */
export function activityText(a: { field: string; to: string }): string {
  switch (a.field) {
    case "created":
      return "created the issue";
    case "status":
      return `changed the status to ${a.to}`;
    case "priority":
      return `set the priority to ${priorityLabels[a.to as Priority] ?? a.to}`;
    case "assignee":
      return a.to ? `assigned it to ${a.to}` : "unassigned it";
    case "dueDate":
      return a.to ? `set the due date to ${a.to}` : "cleared the due date";
    default:
      return a.to
        ? `resolved it as ${resolutionLabels[a.to] ?? a.to}`
        : "cleared the resolution";
  }
}

/** Bars is a breakdown: each part named and counted in words, its bar only
 * repeating the share. */
function Bars({
  label,
  parts,
  name = (p) => p.name,
  href,
}: {
  label: string;
  parts: SummaryPart[];
  name?: (p: SummaryPart) => string;
  href: (p: SummaryPart) => string;
}) {
  const total = parts.reduce((n, p) => n + p.count, 0);
  if (total === 0) return <p className="muted">No open issues.</p>;
  return (
    <ul className="work-share" aria-label={label}>
      {parts.map((p) => {
        const pct = Math.round((p.count / total) * 100);
        return (
          <li key={p.id || "none"}>
            <span className="work-share-row">
              <a href={href(p)}>{name(p)}</a>
              <span className="work-muted">
                {p.count} ({pct}%)
              </span>
            </span>
            <span className="work-share-track" aria-hidden="true">
              <span className="work-share-fill" style={{ width: `${pct}%` }} />
            </span>
          </li>
        );
      })}
    </ul>
  );
}
