import { Fragment, useEffect, useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, Empty, ErrorBox } from "../../components/ui";
import type { Site } from "./Sites";
import { ChangeList, type Release } from "./Changes";
import type { SiteContent } from "./Content";

const states: Record<Release["state"], [string, string]> = {
  publishing: ["Publishing", "warn"],
  committed: ["Committed", "good"],
  failed: ["Failed", "bad"],
};

// Releases lists what was published to the site, newest first.
export default function Releases({ site }: { site: Site }) {
  const [releases, setReleases] = useState<Release[] | null>(null),
    [content, setContent] = useState<SiteContent | null>(null),
    [open, setOpen] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    Promise.all([
      api<Release[]>(`/websites/sites/${site.id}/releases`),
      api<SiteContent>(`/websites/sites/${site.id}/content`).catch(() => null),
    ])
      .then(([r, c]) => {
        setReleases(r);
        setContent(c);
      })
      .catch((e) => setError(message(e)));
  }, [site.id]);
  return (
    <>
      <div className="section-title">
        <div>
          <h1>Releases</h1>
          <p>
            Every published change is one commit to the site's branch, with who
            made and approved it.
          </p>
        </div>
      </div>
      <ErrorBox error={error} />
      {releases && releases.length === 0 && (
        <Empty title="Nothing published yet">
          Changes published from the Changes page appear here with their commit.
        </Empty>
      )}
      {releases && releases.length > 0 && (
        <div className="panel table-wrap releases-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Change</th>
                <th scope="col">Commit</th>
                <th scope="col">Published by</th>
                <th scope="col">When</th>
                <th scope="col">State</th>
              </tr>
            </thead>
            <tbody>
              {releases.map((r) => {
                const expanded = open === r.id;
                return (
                  <Fragment key={r.id}>
                    <tr>
                      <td>
                        <button
                          className="row-link"
                          aria-expanded={expanded}
                          onClick={() => setOpen(expanded ? "" : r.id)}
                        >
                          {expanded ? (
                            <ChevronDown size={18} />
                          ) : (
                            <ChevronRight size={18} />
                          )}
                          <span>
                            <strong>{r.message}</strong>
                            <small>
                              {r.changes.length} change
                              {r.changes.length === 1 ? "" : "s"}
                            </small>
                          </span>
                        </button>
                      </td>
                      <td className="mono-inline">
                        {r.commit ? r.commit.slice(0, 7) : "—"}
                      </td>
                      <td>
                        {r.author}
                        {r.approvedBy && r.approvedBy !== r.author && (
                          <small className="block muted">
                            approved by {r.approvedBy}
                          </small>
                        )}
                      </td>
                      <td>
                        <time dateTime={r.createdAt}>
                          {new Date(r.createdAt).toLocaleString()}
                        </time>
                      </td>
                      <td>
                        <Badge tone={states[r.state][1]}>
                          {states[r.state][0]}
                        </Badge>
                      </td>
                    </tr>
                    {expanded && (
                      <tr className="release-detail">
                        <td colSpan={5}>
                          {r.error && <p className="error">{r.error}</p>}
                          <ChangeList changes={r.changes} content={content} />
                          {r.log && (
                            <details>
                              <summary>What publishing did</summary>
                              <pre className="release-log">{r.log}</pre>
                            </details>
                          )}
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
