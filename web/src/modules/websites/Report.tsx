import { Button } from "../../components/Button";
import { PageStar } from "../../components/QuickAccessStar";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { AlertTriangle, Info, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import type { Site } from "./Sites";
import type { SiteContent } from "./Content";
import { describe } from "./Changes";
import { ExtractionPanel } from "./Extraction";
import { formatDateTime } from "../../lib/datetime";

type Finding = {
  severity: "warn" | "info";
  title: string;
  detail: string;
  file?: string;
  pointer?: string;
  path?: string;
};
type SiteReport = {
  commit: string;
  generatedAt: string;
  framework: string;
  build: string;
  packageManager: string;
  dockerfile: boolean;
  baseImages: string[];
  ci: string;
  commitTags: boolean;
  contentFiles: number;
  schema: boolean;
  images: number;
  deployment: string;
  findings: Finding[];
};

// Report describes how the site is built and released and what needs
// attention, for the head of its branch.
export default function Report({
  site,
  onContent,
  onChanges,
}: {
  site: Site;
  onContent: (file: string) => void;
  onChanges: () => void;
}) {
  const [report, setReport] = useState<SiteReport | null>(null),
    [content, setContent] = useState<SiteContent | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load(refresh = false) {
    setBusy(true);
    try {
      setReport(
        await api<SiteReport>(
          `/websites/sites/${site.id}/report${refresh ? "?refresh=1" : ""}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void load();
    api<SiteContent>(`/websites/sites/${site.id}/content`)
      .then(setContent)
      .catch(() => setContent(null));
  }, [site.id]);
  const warnings = report?.findings.filter((f) => f.severity === "warn") ?? [];
  const notes = report?.findings.filter((f) => f.severity === "info") ?? [];
  // Findings with the same title are listed together.
  const groups: [string, Finding[]][] = [];
  for (const f of [...warnings, ...notes]) {
    const g = groups.find(([t]) => t === f.title);
    if (g) g[1].push(f);
    else groups.push([f.title, [f]]);
  }
  return (
    <>
      <div className="section-title">
        <div>
          <div className="title-with-star">
            <h1>Onboarding Report</h1>
            <PageStar />
          </div>
          <p>
            How {site.name} is built and released, and what needs attention
            {report &&
              `, for ${report.commit.slice(0, 7)} on ${site.branch || "its branch"}`}
            .
          </p>
        </div>
        <Button
          busyLabel="Checking…"
          disabled={busy}
          onClick={() => load(true)}
        >
          <RefreshCw size={18} />
          Check Again
        </Button>
      </div>
      <ErrorBox error={error} />
      {!report && !error && (
        <LoadingPlaceholder
          label="Reading the site's repository…"
          kind="detail"
        />
      )}
      {report && (
        <div className="report-layout">
          <section className="panel" aria-labelledby="report-findings">
            <div className="panel-heading">
              <h2 id="report-findings">
                {warnings.length
                  ? `${warnings.length} Warning${warnings.length === 1 ? "" : "s"}`
                  : "Nothing to fix"}
              </h2>
              <span className="muted small">
                Checked {formatDateTime(report.generatedAt)}
              </span>
            </div>
            {report.findings.length === 0 ? (
              <p className="muted">
                The build, release and content checks found nothing to act on.
              </p>
            ) : (
              <ul className="findings">
                {groups.map(([title, list]) => {
                  const f = list[0];
                  const where = (x: Finding) => {
                    const file = x.file
                      ? content?.files.find((c) => c.path === x.file)
                      : undefined;
                    return file
                      ? describe(file.schema, file.value, x.pointer ?? "")
                      : (x.file ?? "") + (x.pointer ?? "");
                  };
                  return (
                    <li key={title}>
                      <span className={"finding-icon " + f.severity}>
                        {f.severity === "warn" ? (
                          <AlertTriangle size={18} />
                        ) : (
                          <Info size={18} />
                        )}
                      </span>
                      <div>
                        <strong>
                          {title}
                          {list.length > 1 && (
                            <span className="muted"> · {list.length}</span>
                          )}
                        </strong>
                        {list.length === 1 ? (
                          <>
                            {f.file && (
                              <small className="block muted">{where(f)}</small>
                            )}
                            <p>{f.detail}</p>
                          </>
                        ) : (
                          <details className="finding-list">
                            <summary>Show All {list.length}</summary>
                            <ul>
                              {list.map((x, i) => (
                                <li key={i}>
                                  {x.file && <strong>{where(x)}</strong>}
                                  <span className="muted"> {x.detail}</span>
                                </li>
                              ))}
                            </ul>
                          </details>
                        )}
                      </div>
                      {f.file && (
                        <button onClick={() => onContent(f.file!)}>
                          Open in Content
                        </button>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
          <aside className="panel" aria-labelledby="report-build">
            <h2 id="report-build" className="report-aside-title">
              Build and Release
            </h2>
            <dl className="facts">
              <dt>Framework</dt>
              <dd>{report.framework}</dd>
              {report.build && (
                <>
                  <dt>Build</dt>
                  <dd className="mono-inline">
                    {report.packageManager} · {report.build}
                  </dd>
                </>
              )}
              <dt>Image</dt>
              <dd>
                {report.dockerfile
                  ? `Dockerfile from ${report.baseImages.join(", ") || "an unknown base"}`
                  : "No Dockerfile"}
              </dd>
              <dt>CI</dt>
              <dd>
                {report.ci
                  ? `${report.ci} · ${report.commitTags ? "tags images by commit" : "no commit tags"}`
                  : "None found"}
              </dd>
              <dt>Content</dt>
              <dd>
                {report.contentFiles} file{report.contentFiles === 1 ? "" : "s"}
                {report.schema ? " with a schema" : ""}
              </dd>
              <dt>Images</dt>
              <dd>{report.images}</dd>
              <dt>Deploys to</dt>
              <dd className="mono-inline">{report.deployment}</dd>
            </dl>
          </aside>
        </div>
      )}
      {site.role === "admin" && (
        <ExtractionPanel site={site} onChanges={onChanges} />
      )}
    </>
  );
}
