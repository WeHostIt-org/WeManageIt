import { Badge, Empty, TableWrap } from "../../components/ui";
import { formatDateTime } from "../../lib/datetime";
import { stateLabel, summaryText, triggerLabel, type Run } from "./api";

/** The link that opens a run on IaC Runs. */
export const runLink = (id: string) =>
  "#IaC%20runs?run=" + encodeURIComponent(id);

/** RunTable lists plan runs; each opens on IaC Runs. */
export function RunTable({
  runs,
  empty,
  onOpen,
}: {
  runs: Run[];
  empty: string;
  onOpen?: (run: Run) => void;
}) {
  if (runs.length === 0) return <Empty title="No Runs">{empty}</Empty>;
  return (
    <TableWrap label="Runs">
      <table className="iac-table">
        <thead>
          <tr>
            <th scope="col">Run</th>
            <th scope="col">State</th>
            <th scope="col">Plan</th>
            <th scope="col">Started</th>
          </tr>
        </thead>
        <tbody>
          {runs.map((r) => {
            const [label, tone] = stateLabel(r.state);
            return (
              <tr key={r.id}>
                <td>
                  <a
                    className="iac-name"
                    href={runLink(r.id)}
                    onClick={(e) => {
                      if (!onOpen) return;
                      e.preventDefault();
                      onOpen(r);
                    }}
                  >
                    {r.project} · {r.environment}
                  </a>
                  <small className="iac-sub">
                    {triggerLabel(r)}
                    {r.commit ? " · " + r.commit.slice(0, 12) : ""}
                  </small>
                </td>
                <td>
                  <span className="iac-tags">
                    <Badge tone={tone}>{label}</Badge>
                    {r.untrusted && (
                      <Badge tone="warn">Untrusted, No Credentials</Badge>
                    )}
                  </span>
                </td>
                <td>
                  {r.state === "planned" || r.state === "no_changes"
                    ? summaryText(r.summary)
                    : r.error || "—"}
                </td>
                <td>
                  <time dateTime={r.createdAt}>
                    {formatDateTime(r.createdAt)}
                  </time>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableWrap>
  );
}
