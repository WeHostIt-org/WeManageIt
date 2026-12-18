// DW6: a space's page health, cut by the server to the pages the reader
// may read.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { docsHash, type Space } from "./model";

export type HealthPage = {
  pageId: string;
  title: string;
  path: string;
  ownerName?: string;
  reviewBy?: string;
  updatedAt: string;
  detail?: string;
};

export type HealthReport = {
  pages: number;
  overdue: HealthPage[];
  dueSoon: HealthPage[];
  ownerless: HealthPage[];
  orphaned: HealthPage[];
  decommissioned: HealthPage[];
  deadRunbooks: HealthPage[];
  inventory: boolean;
  unchecked: string[];
};

const sections: {
  key: keyof Omit<HealthReport, "pages" | "inventory" | "unchecked">;
  title: string;
  help: string;
}[] = [
  {
    key: "overdue",
    title: "Review Overdue",
    help: "Their review-by date has passed.",
  },
  {
    key: "dueSoon",
    title: "Review Due Soon",
    help: "Their review-by date is within 14 days.",
  },
  {
    key: "ownerless",
    title: "No Owner",
    help: "Set an owner in the page's properties.",
  },
  {
    key: "orphaned",
    title: "Orphaned",
    help: "Top-level pages with no subpages that no page you can read links to.",
  },
  {
    key: "decommissioned",
    title: "Mention Decommissioned Hosts",
    help: "They name hosts Inventory lists as removed, retired or disposed.",
  },
  {
    key: "deadRunbooks",
    title: "Dead Runbook Links",
    help: "Their Runbook blocks lead to no runbook you can open.",
  },
];

/** HealthDialog lists the pages of a space that need care. */
export function HealthDialog({
  space,
  onClose,
}: {
  space: Space;
  onClose: () => void;
}) {
  const [report, setReport] = useState<HealthReport | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<HealthReport>(`/docs/spaces/${encodeURIComponent(space.key)}/health`)
      .then(setReport)
      .catch((e) => setError(message(e)));
  }, [space.key]);
  const total = report
    ? sections.reduce((n, s) => n + report[s.key].length, 0)
    : 0;
  return (
    <Modal title={`Page Health in ${space.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {report === null ? (
        !error && <p className="docs-muted">Checking pages…</p>
      ) : (
        <>
          <p className="help-text" role="status">
            {report.pages === 1
              ? "1 page you can read was checked"
              : `${report.pages} pages you can read were checked`}
            {total === 0 ? "; none needs care." : "."}
          </p>
          {report.unchecked.length > 0 && (
            <div className="docs-health-unchecked">
              <p>Not everything could be checked:</p>
              <ul>
                {report.unchecked.map((u) => (
                  <li key={u}>{u}</li>
                ))}
              </ul>
            </div>
          )}
          {sections.map((s) => {
            const list = report[s.key];
            if (list.length === 0) return null;
            return (
              <section
                key={s.key}
                aria-labelledby={`docs-health-${s.key}`}
                className="docs-health"
              >
                <h3 id={`docs-health-${s.key}`}>
                  {s.title} <span className="docs-muted">({list.length})</span>
                </h3>
                <p className="docs-muted">{s.help}</p>
                <ul>
                  {list.map((p) => (
                    <li key={p.pageId}>
                      <a href={docsHash(space.key, p.path)} onClick={onClose}>
                        {p.title}
                      </a>
                      {p.detail && (
                        <span className="docs-muted"> · {p.detail}</span>
                      )}
                      {p.ownerName && s.key !== "ownerless" && (
                        <span className="docs-muted">
                          {" "}
                          · Owner {p.ownerName}
                        </span>
                      )}
                    </li>
                  ))}
                </ul>
              </section>
            );
          })}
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
