import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import {
  Badge,
  Empty,
  ErrorBox,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { revokeAccess } from "./api";
import {
  confirmAccess,
  loadReviews,
  type AccessReview,
  type Reviews,
} from "./access-api";
import "./remote.css";

type Filter = "due" | "unused" | "all";

/** AccessReviews (administrators): confirm or revoke standing Connect and
 * Watch access, and see break-glass uses that wait for a review. */
export default function AccessReviews({
  onOpenRequests,
}: {
  onOpenRequests: () => void;
}) {
  const [data, setData] = useState<Reviews | null>(null),
    [filter, setFilter] = useState<Filter>("due"),
    [error, setError] = useState("");
  async function load() {
    try {
      setData(await loadReviews());
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function keep(a: AccessReview) {
    try {
      await confirmAccess(a.id);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function revoke(a: AccessReview) {
    if (
      !(await confirmAction({
        title: "Revoke Access",
        body: `Revoke ${a.name || a.principal}'s ${a.right === "watch" ? "Watch" : "Connect"} access to ${a.scopeName}? Open sessions it allowed end.`,
        confirmLabel: "Revoke Access",
        danger: true,
      }))
    )
      return;
    try {
      await revokeAccess(a.id);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  const shown =
    data?.grants.filter((a) =>
      filter === "all" ? true : filter === "due" ? a.due : a.unused,
    ) ?? [];
  return (
    <section className="remote-page">
      <SectionTitle
        helpDoc="remote-access"
        eyebrow="REMOTE ACCESS"
        title="Access Reviews"
        description="Confirm the standing access people still need, and revoke the rest."
        action={
          <button onClick={() => void load()}>
            <RefreshCw size={16} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      {data && data.breakGlass.length > 0 && (
        <p className="remote-warning" role="status">
          {data.breakGlass.length === 1
            ? "1 break-glass use waits for a review."
            : `${data.breakGlass.length} break-glass uses wait for a review.`}{" "}
          <button className="link" onClick={onOpenRequests}>
            Open Access Requests
          </button>
        </p>
      )}
      <div className="remote-filters" role="group" aria-label="Show">
        {(
          [
            ["due", "Due for Review"],
            ["unused", "Unused"],
            ["all", "All Standing Access"],
          ] as [Filter, string][]
        ).map(([id, label]) => (
          <button
            key={id}
            className={filter === id ? "primary" : ""}
            aria-pressed={filter === id}
            onClick={() => setFilter(id)}
          >
            {label}
          </button>
        ))}
      </div>
      {data && (
        <p className="help-text">
          Access is due once nobody has confirmed it for {data.reviewDays} days.
          Unused Connect access has not opened a connection in that time.
        </p>
      )}
      {data === null ? (
        !error && <p className="muted">Loading access…</p>
      ) : shown.length === 0 ? (
        <Empty title="Nothing to Review">
          {filter === "all"
            ? "Nobody has standing Connect or Watch access."
            : "Every standing grant in this view is up to date."}
        </Empty>
      ) : (
        <TableWrap label="Standing access">
          <table className="remote-table">
            <thead>
              <tr>
                <th scope="col">Applies To</th>
                <th scope="col">Connections</th>
                <th scope="col">Last Confirmed</th>
                <th scope="col">Last Used</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shown.map((a) => (
                <tr key={a.id}>
                  <td>
                    <strong className="remote-name">
                      {a.name || a.principal}
                    </strong>
                    <small className="remote-sub">
                      {a.right === "watch" ? "Watch" : "Connect"}
                    </small>
                  </td>
                  <td>
                    {a.scope === "folder" ? "Folder " : ""}
                    {a.scopeName || a.scopeId}
                  </td>
                  <td>
                    {a.reviewedAt ? (
                      <>
                        <time dateTime={a.reviewedAt}>
                          {formatDateTime(a.reviewedAt)}
                        </time>
                        <small className="remote-sub">{a.reviewedBy}</small>
                      </>
                    ) : (
                      "Never"
                    )}
                    {a.due && <Badge tone="warn">Due</Badge>}
                  </td>
                  <td>
                    {a.right === "watch" ? (
                      "Not Tracked"
                    ) : a.lastUsedAt ? (
                      <time dateTime={a.lastUsedAt}>
                        {formatDateTime(a.lastUsedAt)}
                      </time>
                    ) : (
                      "Never"
                    )}
                    {a.unused && <Badge tone="warn">Unused</Badge>}
                  </td>
                  <td className="remote-actions">
                    <div className="remote-actions-row">
                      <button
                        onClick={() => void keep(a)}
                        aria-label={`Keep ${a.name || a.principal}'s access to ${a.scopeName}`}
                      >
                        Keep Access
                      </button>
                      <button
                        className="danger"
                        onClick={() => void revoke(a)}
                        aria-label={`Revoke ${a.name || a.principal}'s access to ${a.scopeName}`}
                      >
                        Revoke
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </section>
  );
}
