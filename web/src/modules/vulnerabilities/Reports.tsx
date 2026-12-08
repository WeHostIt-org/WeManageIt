import { useEffect, useState } from "react";
import { Download, Send, Sparkles } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, TableWrap } from "../../components/ui";
import type { Job } from "../jobs/Executions";
import { serves, useEdition } from "../../lib/edition";
import { date, type Draft, type Overview, type ReportDelivery } from "./shared";
import { HelpTip } from "../../components/HelpTip";

const reports: [string, string, string][] = [
  [
    "summary",
    "Summary",
    "Evidence freshness, unresolved risk, recovery readiness and the most urgent findings.",
  ],
  [
    "vulnerabilities",
    "Vulnerabilities",
    "Every open finding with its priority, workflow, owner and due date.",
  ],
  [
    "sboms",
    "SBOM inventory",
    "Every SBOM with its coverage, last scan and open findings.",
  ],
  [
    "backups",
    "Backup coverage",
    "Each Server's backup policies and last successful backup.",
  ],
  [
    "remediation",
    "Remediation",
    "Plans and runs with their outcomes and verified findings.",
  ],
];
const draftTone: Record<string, string> = {
  draft: "warn",
  reviewed: "good",
  rejected: "neutral",
  failed: "bad",
  pending: "neutral",
};

export function DraftList({
  drafts,
  admin,
  onChanged,
}: {
  drafts: Draft[];
  admin: boolean;
  onChanged: () => void;
}) {
  const [error, setError] = useState("");
  return (
    <>
      <ErrorBox error={error} />
      {drafts.map((d) => (
        <details key={d.id} className="run">
          <summary>
            <Badge tone={draftTone[d.status] ?? "neutral"}>
              {d.status === "draft" ? "not reviewed" : d.status}
            </Badge>{" "}
            {d.title}{" "}
            <small className="muted">
              {d.createdBy}, {date(d.createdAt)}
              {d.model && ` · ${d.model}`}
            </small>
          </summary>
          {d.error && <div className="error">{d.error}</div>}
          {d.content && <pre className="draft">{d.content}</pre>}
          {d.reviewedBy && (
            <small className="muted">
              {d.status} by {d.reviewedBy}
              {d.note && `: ${d.note}`}
            </small>
          )}
          {admin && d.status === "draft" && (
            <div className="button-row">
              {[true, false].map((approve) => (
                <button
                  key={String(approve)}
                  onClick={() =>
                    void api(`/vulnerabilities/drafts/${d.id}/review`, "PUT", {
                      approve,
                      note: "",
                    })
                      .then(onChanged)
                      .catch((e) => setError(message(e)))
                  }
                >
                  {approve ? "Mark Reviewed" : "Reject"}
                </button>
              ))}
            </div>
          )}
        </details>
      ))}
    </>
  );
}

// ReportsTab downloads and sends reports and shows AI drafts.
export function ReportsTab({
  data,
  role,
  onJob,
}: {
  data: Overview;
  role: string;
  onJob: (id: string) => void;
}) {
  const [sent, setSent] = useState<ReportDelivery[]>([]),
    [drafts, setDrafts] = useState<Draft[]>([]),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const admin = role === "admin";
  // Backup coverage needs backup policies, which WeSecureIt leaves out.
  const withBackups = serves(useEdition(), "backuppolicies");
  async function load() {
    try {
      setSent(await api<ReportDelivery[]>("/vulnerabilities/reports"));
      if (role !== "viewer")
        setDrafts(await api<Draft[]>("/vulnerabilities/drafts"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <TableWrap>
        <table aria-label="Reports">
          <thead>
            <tr>
              <th>REPORT</th>
              <th>DOWNLOAD</th>
              <th>SEND</th>
            </tr>
          </thead>
          <tbody>
            {reports
              .filter(
                ([kind]) =>
                  kind !== "backups" || (role !== "viewer" && withBackups),
              )
              .map(([kind, label, hint]) => (
                <tr key={kind}>
                  <td>
                    <strong>{label}</strong>
                    <HelpTip as="small" doc="vulnerabilities" className="muted">
                      {kind === "summary" && !withBackups
                        ? "Evidence freshness, unresolved risk and the most urgent findings."
                        : hint}
                    </HelpTip>
                  </td>
                  <td>
                    <div className="button-row">
                      {["md", "csv", "json"].map((f) => (
                        <a
                          key={f}
                          className="icon-link"
                          href={`/api/vulnerabilities/reports/${kind}?format=${f}`}
                          download
                          aria-label={`Download ${label} as ${f}`}
                        >
                          <Download size={14} />
                          {f.toUpperCase()}
                        </a>
                      ))}
                    </div>
                  </td>
                  <td>
                    {admin && (
                      <button
                        aria-label={"Send " + label + " to the Alerters"}
                        onClick={() =>
                          void api<{ sent: string }>(
                            `/vulnerabilities/reports/${kind}/send`,
                            "POST",
                          )
                            .then((r) => {
                              setNotice(`Sent ${r.sent} to the Alerters.`);
                              void load();
                            })
                            .catch((e) => setError(message(e)))
                        }
                      >
                        <Send size={14} />
                        Alerters
                      </button>
                    )}
                  </td>
                </tr>
              ))}
          </tbody>
        </table>
      </TableWrap>
      <HelpTip doc="vulnerabilities" className="muted">
        Also with the CLI: <code>wmi report summary --format md</code>. Weekly
        delivery is set under Policy
        {data.policy.reports.weekly && " and is on"}.
      </HelpTip>
      {sent.length > 0 && (
        <>
          <h4>Sent</h4>
          <ul className="plain-list" aria-label="Sent reports">
            {sent.slice(0, 10).map((s) => (
              <li key={s.id}>
                <small>
                  {date(s.at)} · {s.actor} · {s.summary}
                </small>
              </li>
            ))}
          </ul>
        </>
      )}
      {role !== "viewer" && (
        <>
          <h4>AI Drafts</h4>
          {data.policy.ai.enabled || drafts.length > 0 ? (
            <>
              <button
                disabled={!data.policy.ai.enabled}
                onClick={() =>
                  void api<Job>("/vulnerabilities/drafts", "POST", {
                    kind: "weekly",
                  })
                    .then((j) => onJob(j.id))
                    .catch((e) => setError(message(e)))
                }
              >
                <Sparkles size={16} />
                Draft This Week's Report
              </button>
              <DraftList
                drafts={drafts}
                admin={admin}
                onChanged={() => void load()}
              />
            </>
          ) : (
            <p className="muted">
              AI drafts are off; an administrator can turn them on under Policy.
            </p>
          )}
        </>
      )}
    </>
  );
}
