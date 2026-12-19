import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Badge,
  Empty,
  ErrorBox,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import "./work.css";

type WorkRule = {
  id: string;
  name: string;
  description: string;
  events: string[];
  scheduled: boolean;
  operations: string[];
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

/** WorkAutomation lists the Flows that automate Work, each opening in the
 * Flow editor, with its own recent audit entries. */
export default function WorkAutomation() {
  const [rules, setRules] = useState<WorkRule[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<WorkRule[]>("/flows/work-rules")
      .then(setRules)
      .catch((e) => setError(message(e)));
  }, []);
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Work Automation"
        description="Rules are Flows that start on Work events or a schedule and change issues as the person who saved them."
        action={
          <a className="button primary" href="#Flows">
            New Rule From a Template
          </a>
        }
      />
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
    </div>
  );
}
