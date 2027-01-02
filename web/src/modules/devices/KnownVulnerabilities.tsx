import { Badge, TableWrap } from "../../components/ui";
import { api } from "../../lib/api";
import { useRead } from "../../lib/liststate";
import type { Detail } from "./model";

type Finding = {
  id: string;
  advisory: string;
  package: string;
  installed: string;
  fixed: string;
  severity: string;
  title: string;
  kev: boolean;
};
type Page = { items: Finding[]; total: number };

const look: Record<string, [string, string]> = {
  CRITICAL: ["bad", "Critical"],
  HIGH: ["bad", "High"],
  MEDIUM: ["warn", "Medium"],
  LOW: ["neutral", "Low"],
};

// KnownVulnerabilities is the worst of what the last scan found on a Windows
// device. Who may not read vulnerabilities, or an edition without them, sees
// nothing of it.
export default function KnownVulnerabilities({ d }: { d: Detail }) {
  const path = `/vulnerabilities/findings?environment=${d.id}&state=open&limit=5`;
  const read = useRead<Page>(path, () => api<Page>(path));
  const page = read.data;
  if (!page) return null;
  return (
    <section className="panel" aria-label="Known vulnerabilities">
      <h2>Known Vulnerabilities</h2>
      {page.total === 0 ? (
        <p className="muted">
          None are open. A full scan looks for them on its schedule.
        </p>
      ) : (
        <>
          <TableWrap>
            <table>
              <thead>
                <tr>
                  <th>Vulnerability</th>
                  <th>Severity</th>
                  <th>In</th>
                  <th>Fixed In</th>
                </tr>
              </thead>
              <tbody>
                {page.items.map((f) => {
                  const [tone, label] = look[f.severity] ?? [
                    "neutral",
                    "Not Rated",
                  ];
                  return (
                    <tr key={f.id}>
                      <td>
                        {f.advisory}
                        <small>{f.title}</small>
                      </td>
                      <td>
                        <Badge tone={tone}>{label}</Badge>
                        {f.kev && <small>Being exploited</small>}
                      </td>
                      <td>{f.package}</td>
                      <td>{f.fixed || "No Fix Yet"}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
          <p>
            <a href="#Vulnerabilities">
              {page.total > page.items.length
                ? `See All ${page.total} in Vulnerabilities`
                : "Open Vulnerabilities"}
            </a>
          </p>
        </>
      )}
    </section>
  );
}
