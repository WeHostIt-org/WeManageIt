import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, Empty, ErrorBox, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { SettingScope } from "../../components/SettingsSection";
import "./work.css";

type WorkRule = {
  id: string;
  name: string;
  description: string;
  events: string[];
  scheduled: boolean;
  operations: string[];
  projects: string[];
  disabled: boolean;
  updatedBy: string;
  updatedAt: string;
  audit: { action: string; actor: string; outcome: string; at: string }[];
};

const eventLabels: Record<string, string> = {
  "work.issue.created": "Issue Created",
  "work.issue.updated": "Issue Updated",
  "work.issue.transitioned": "Status Changed",
  "work.issue.resolved": "Issue Resolved",
  "work.issue.commented": "Comment Added",
  "work.issue.sla_breached": "Issue Overdue",
  "work.sprint.started": "Sprint Started",
  "work.sprint.ended": "Sprint Ended",
};

/** WorkRules lists the Flows that automate Work, each opening in the Flow
 * editor, with its own recent audit entries: every rule, or with a project
 * those that name it and those that may act in any. For administrators. */
export function WorkRules({ project }: { project?: string }) {
  const [all, setRules] = useState<WorkRule[] | null>(null);
  const [error, setError] = useState("");
  const [forbidden, setForbidden] = useState(false);
  useEffect(() => {
    api<WorkRule[]>("/flows/work-rules")
      .then(setRules)
      .catch((e) => {
        if ((e as { status?: number })?.status === 403) setForbidden(true);
        else setError(message(e));
      });
  }, []);
  const rules =
    all?.filter(
      (r) =>
        !project || r.projects.length === 0 || r.projects.includes(project),
    ) ?? null;
  if (forbidden)
    return (
      <Panel title="Automation Rules">
        <p className="muted">
          Only administrators see automation rules, which are Flows.
        </p>
      </Panel>
    );
  return (
    <Panel
      title="Automation Rules"
      meta={rules ? String(rules.length) : undefined}
      action={
        <a className="button" href="#Flows">
          New Rule From a Template
        </a>
      }
    >
      <SettingScope
        scope="workspace"
        detail="in the projects each rule names, or in all"
      />
      <p className="help-text">
        Rules are Flows that start on Work events or a schedule and change
        issues as the person who saved them.
        {project &&
          " These name this project, or name none and may act in any."}
      </p>
      <ErrorBox error={error} />
      {!rules ? (
        !error && <LoadingPlaceholder label="Loading automation rules" />
      ) : rules.length === 0 ? (
        <Empty title="No Rules Yet">
          Start one in Flows from a Work template, such as Close Stale Issues or
          Escalate Overdue Issues.
        </Empty>
      ) : (
        <TableWrap label="Automation rules">
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">Rule</th>
                <th scope="col">Projects</th>
                <th scope="col">Starts On</th>
                <th scope="col">Does</th>
                <th scope="col">Recent Audit</th>
              </tr>
            </thead>
            <tbody>
              {rules.map((r) => (
                <tr key={r.id}>
                  <td>
                    <a href={"#Flows?flow=" + encodeURIComponent(r.id)}>
                      {r.name}
                    </a>{" "}
                    {r.disabled && <Badge>Off</Badge>}
                    {r.description && (
                      <p className="work-muted">{r.description}</p>
                    )}
                  </td>
                  <td>{r.projects.join(", ") || "Any"}</td>
                  <td>
                    {[
                      ...r.events.map((e) => eventLabels[e] ?? e),
                      ...(r.scheduled ? ["Schedule"] : []),
                    ].join(", ") || "Other triggers"}
                  </td>
                  <td>{r.operations.join(", ") || "Reads only"}</td>
                  <td>
                    {r.audit.length === 0 ? (
                      "None"
                    ) : (
                      <ul className="work-list">
                        {r.audit.map((a, i) => (
                          <li key={i}>
                            {formatDateTime(a.at)} {a.action} by {a.actor}
                            {a.outcome !== "success" && ` (${a.outcome})`}
                          </li>
                        ))}
                      </ul>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}
