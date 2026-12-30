// What a registry's own scanner found in its images
// (docs/REGISTRIES.md#vulnerability-scans).
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Modal, TableWrap } from "../../components/ui";
import { titleCase } from "../../lib/workspaces";

export type Scan = {
  tag: string;
  digest: string;
  state: "waiting" | "scanned";
  severity: string;
  critical: number;
  high: number;
  medium: number;
  low: number;
  unknown: number;
  total: number;
  pushed: string;
  pulled: string | null;
};
export type Scans = { supported: boolean; scans: Scan[] };

type Findings = {
  image: string;
  total: number;
  findings: {
    id: string;
    title: string;
    severity: string;
    url: string;
    packages: {
      name: string;
      installed: string;
      fixed: string;
      path: string;
    }[];
  }[];
};

const tone = (severity: string) =>
  severity === "critical" || severity === "high"
    ? "bad"
    : severity === "medium"
      ? "warn"
      : severity === "none"
        ? "good"
        : "neutral";

/** scanText is a scan in a few words, its worst counts first. */
export function scanText(s: Scan): string {
  if (s.state === "waiting") return "Not Scanned Yet";
  if (!s.total) return "Nothing Found";
  const parts = (["critical", "high", "medium", "low", "unknown"] as const)
    .filter((k) => s[k] > 0)
    .slice(0, 2)
    .map((k) => `${s[k].toLocaleString()} ${titleCase(k)}`);
  return parts.join(", ") || `${s.total.toLocaleString()} Found`;
}

export function ScanBadge({
  scan,
  onOpen,
}: {
  scan: Scan | undefined;
  onOpen: () => void;
}) {
  if (!scan) return <span className="muted">-</span>;
  return (
    <>
      <Badge tone={scan.state === "waiting" ? "neutral" : tone(scan.severity)}>
        {scanText(scan)}
      </Badge>{" "}
      {scan.state === "scanned" && scan.total > 0 && (
        <button className="text-button" onClick={onOpen}>
          Show Findings
        </button>
      )}
    </>
  );
}

/** link lets only web addresses through: the registry names them. */
const link = (url: string) => /^https?:\/\//.test(url);

export function FindingsDialog({
  registryId,
  repository,
  tag,
  onClose,
}: {
  registryId: string;
  repository: string;
  tag: string;
  onClose: () => void;
}) {
  const [data, setData] = useState<Findings | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    const q = new URLSearchParams({ repository, tag });
    api<Findings>(`/registries/${registryId}/findings?${q}`)
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [registryId, repository, tag]);
  return (
    <Modal title={`Findings in ${repository}:${tag}`} onClose={onClose} wide>
      <ErrorBox error={error} stay />
      {!data ? (
        !error && <LoadingPlaceholder label="Loading the findings…" />
      ) : data.findings.length === 0 ? (
        <p className="panel-text">Nothing found.</p>
      ) : (
        <>
          {data.total > data.findings.length && (
            <p className="muted">
              The {data.findings.length} worst of {data.total.toLocaleString()}.
            </p>
          )}
          <TableWrap>
            <table aria-label="Vulnerabilities in the image">
              <thead>
                <tr>
                  <th>Finding</th>
                  <th>Severity</th>
                  <th>Package</th>
                  <th>Installed</th>
                  <th>Fixed In</th>
                </tr>
              </thead>
              <tbody>
                {data.findings.map((f) => (
                  <tr key={f.id}>
                    <td>
                      {link(f.url) ? (
                        <a href={f.url} target="_blank" rel="noreferrer">
                          {f.id}
                        </a>
                      ) : (
                        f.id
                      )}
                      <div className="muted">{f.title}</div>
                    </td>
                    <td>
                      <Badge tone={tone(f.severity)}>
                        {titleCase(f.severity)}
                      </Badge>
                    </td>
                    <td>
                      {f.packages.map((p, i) => (
                        <div key={i}>{p.name}</div>
                      ))}
                    </td>
                    <td>
                      {f.packages.map((p, i) => (
                        <div key={i}>{p.installed}</div>
                      ))}
                    </td>
                    <td>
                      {f.packages.map((p, i) => (
                        <div key={i}>{p.fixed || "Not fixed yet"}</div>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
