import { Button } from "../../components/Button";
import { PageStar } from "../../components/QuickAccessStar";
import { Fragment, useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronRight, RotateCcw } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, Empty, ErrorBox, Modal, TableWrap } from "../../components/ui";
import type { Site } from "./Sites";
import { ChangeList, type Release } from "./Changes";
import type { SiteContent } from "./Content";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

export const releaseStates: Record<Release["state"], [string, string]> = {
  publishing: ["Publishing", "warn"],
  committed: ["Committed", "neutral"],
  waiting: ["Waiting for image", "warn"],
  deploying: ["Deploying", "warn"],
  live: ["Live", "good"],
  replaced: ["Replaced", "neutral"],
  failed: ["Failed", "bad"],
};
export const inProgress = (r: Release) =>
  r.state === "publishing" || r.state === "waiting" || r.state === "deploying";

// Releases lists what was published to the site, newest first, and lets
// publishers deploy a release again.
export default function Releases({ site }: { site: Site }) {
  const [releases, setReleases] = useState<Release[] | null>(null),
    [content, setContent] = useState<SiteContent | null>(null),
    [open, setOpen] = useState(""),
    [confirm, setConfirm] = useState<Release | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const timer = useRef<number>(undefined);
  const publisher = site.role !== "editor";
  const deployable = Boolean(
    site.environmentId && site.container && site.image,
  );
  async function load() {
    try {
      const r = await api<Release[]>(`/websites/sites/${site.id}/releases`);
      setReleases(r);
      window.clearTimeout(timer.current);
      if (r.some(inProgress)) timer.current = window.setTimeout(load, 2000);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    api<SiteContent>(`/websites/sites/${site.id}/content`)
      .then(setContent)
      .catch(() => setContent(null));
    return () => window.clearTimeout(timer.current);
  }, [site.id]);
  async function deploy(r: Release) {
    setBusy(true);
    try {
      await api(`/websites/sites/${site.id}/releases/${r.id}/deploy`, "POST");
      setConfirm(null);
      setOpen(r.id);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const live = releases?.find((r) => r.state === "live");
  const busyNow = releases?.some(inProgress) ?? false;
  return (
    <>
      <div className="section-title">
        <div>
          <div className="title-with-star">
            <h1>Releases</h1>
            <PageStar />
          </div>
          <HelpTip doc="websites" keep={!!live} section="Releases">
            {live
              ? `${site.container} runs ${live.image.split("/").pop()}, released ${formatDateTime(live.updatedAt)}.`
              : "Every published change is one commit to the site's branch, then the image built from it."}
          </HelpTip>
        </div>
      </div>
      <ErrorBox error={error} />
      {!deployable && (
        <p className="notice">
          Releases are committed only: the site has no server, container and
          image to deploy to.
          {site.role === "admin" && " Set them in the site's connection."}
        </p>
      )}
      {releases && releases.length === 0 && (
        <Empty title="Nothing Published Yet">
          Publish changes from the Changes page.
        </Empty>
      )}
      {releases && releases.length > 0 && (
        <TableWrap className="panel releases-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Change</th>
                <th scope="col">Commit</th>
                <th scope="col">Published By</th>
                <th scope="col">When</th>
                <th scope="col">State</th>
              </tr>
            </thead>
            <tbody>
              {releases.map((r) => {
                const expanded = open === r.id;
                const [label, tone] = releaseStates[r.state];
                return (
                  <Fragment key={r.id}>
                    <tr className={r.state === "live" ? "selected" : undefined}>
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
                          {formatDateTime(r.createdAt)}
                        </time>
                      </td>
                      <td>
                        <Badge tone={tone}>{label}</Badge>
                      </td>
                    </tr>
                    {expanded && (
                      <tr className="release-detail">
                        <td colSpan={5}>
                          {r.error && <p className="error">{r.error}</p>}
                          {r.image && (
                            <dl className="facts release-facts">
                              <dt>Image</dt>
                              <dd className="mono-inline">{r.image}</dd>
                              <dt>Digest</dt>
                              <dd className="mono-inline">{r.digest}</dd>
                              {r.deployedAt && (
                                <>
                                  <dt>Went live</dt>
                                  <dd>{formatDateTime(r.deployedAt)}</dd>
                                </>
                              )}
                            </dl>
                          )}
                          <ChangeList changes={r.changes} content={content} />
                          {r.log && (
                            <details open={inProgress(r)}>
                              <summary>
                                What Publishing and Deploying Did
                              </summary>
                              <pre className="release-log">{r.log}</pre>
                            </details>
                          )}
                          {publisher &&
                            deployable &&
                            r.commit &&
                            !inProgress(r) && (
                              <div className="button-row release-actions">
                                <button
                                  disabled={busy || busyNow}
                                  onClick={() => setConfirm(r)}
                                >
                                  <RotateCcw size={18} />
                                  {r.state === "replaced"
                                    ? "Go Back to This Release"
                                    : "Deploy Again"}
                                </button>
                                {busyNow && (
                                  <span className="muted small">
                                    Another release is in progress.
                                  </span>
                                )}
                              </div>
                            )}
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {confirm && (
        <Modal
          title={
            confirm.state === "replaced"
              ? `Go Back to ${confirm.commit.slice(0, 7)}?`
              : `Deploy ${confirm.commit.slice(0, 7)} Again?`
          }
          onClose={() => setConfirm(null)}
        >
          <p>
            {site.container} is replaced with the image built from{" "}
            <code>{confirm.commit.slice(0, 7)}</code>, keeping its settings and
            volumes. If the new container does not run, the image running now
            comes back.
          </p>
          {confirm.state === "replaced" && (
            <p className="notice">
              The site's content files on the branch stay as they are now; only
              the running image changes.
            </p>
          )}
          <div className="form-actions">
            <button onClick={() => setConfirm(null)}>Cancel</button>
            <Button
              busyLabel="Deploying…"
              className="primary"
              disabled={busy}
              onClick={() => deploy(confirm)}
            >
              Deploy
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}
