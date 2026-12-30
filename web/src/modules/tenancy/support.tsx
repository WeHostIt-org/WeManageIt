// The platform's support access as a tenant's Owners and Admins see it:
// requests that wait for their approval, shown on every page, and the visits
// that are open now, which they can end.
import { useEffect, useState } from "react";
import { Check, LifeBuoy, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, TableWrap } from "../../components/ui";
import { Status } from "../../components/workspace";
import type { SupportVisit } from "./types";

const changed = "wmi:tenant-support";

/** minutesText says a visit's length: "30 minutes", "4 hours". */
export const minutesText = (n: number) =>
  n % 60 === 0
    ? `${n / 60} ${n === 60 ? "hour" : "hours"}`
    : `${n.toLocaleString()} minutes`;

/** useVisits reads the open visits, again every minute and after a change
 * made anywhere on the page. */
function useVisits() {
  const [visits, setVisits] = useState<SupportVisit[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    const load = () =>
      api<SupportVisit[]>("/tenant/support")
        .then((v) => {
          if (!live) return;
          setVisits(v);
          setError("");
        })
        .catch((e) => live && setError(message(e)));
    void load();
    const timer = setInterval(() => !document.hidden && void load(), 60_000);
    addEventListener(changed, load);
    return () => {
      live = false;
      clearInterval(timer);
      removeEventListener(changed, load);
    };
  }, []);
  async function answer(v: SupportVisit, how: "approve" | "end") {
    try {
      await api(`/tenant/support/${v.id}/${how}`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    dispatchEvent(new Event(changed));
  }
  return { visits, error, answer };
}

/** SupportRequests is the banner for each request that waits. */
export function SupportRequests({ onOpen }: { onOpen: () => void }) {
  const { visits, answer } = useVisits();
  return (visits ?? [])
    .filter((v) => v.waiting)
    .map((v) => (
      <div
        key={v.id}
        className="tenancy-banner state-surface state-warn"
        role="status"
      >
        <LifeBuoy size={20} aria-hidden="true" />
        <span>
          <strong>{v.person} from the platform asks for support access.</strong>{" "}
          Read-only, for {minutesText(v.minutes)} after you approve. Reason:{" "}
          {v.reason}
        </span>
        <span className="tenancy-row-actions">
          <button type="button" onClick={onOpen}>
            Details
          </button>
          <button type="button" onClick={() => void answer(v, "end")}>
            <X size={16} aria-hidden="true" /> Decline
          </button>
          <button
            type="button"
            className="primary"
            onClick={() => void answer(v, "approve")}
          >
            <Check size={16} aria-hidden="true" /> Approve
          </button>
        </span>
      </div>
    ));
}

/** SupportPanel lists the open visits and requests. */
export function SupportPanel() {
  const { visits, error, answer } = useVisits();
  async function end(v: SupportVisit) {
    if (
      v.waiting ||
      (await confirmAction({
        title: "End Support Access",
        body: `${v.person} leaves this tenant at once.`,
        confirmLabel: "End Access",
      }))
    )
      await answer(v, "end");
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="support-title">
      <h2 id="support-title">Platform Support</h2>
      <p className="help-text">
        Who from the platform may look inside this tenant now. Past visits are
        in Activity.
      </p>
      <ErrorBox error={error} />
      {!visits ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : visits.length === 0 ? (
        <Empty title="No Support Access">
          Nobody from the platform can look inside this tenant.
        </Empty>
      ) : (
        <TableWrap label="Support access">
          <table>
            <thead>
              <tr>
                <th scope="col">Person</th>
                <th scope="col">State</th>
                <th scope="col">Reason</th>
                <th scope="col">Until</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {visits.map((v) => (
                <tr key={v.id}>
                  <td>{v.person}</td>
                  <td>
                    <Status tone={v.waiting ? "warn" : "good"}>
                      {v.waiting ? "Waiting for You" : "Open"}
                    </Status>
                    {v.approvedBy && (
                      <div className="muted small">
                        Approved by {v.approvedBy}
                      </div>
                    )}
                  </td>
                  <td>{v.reason}</td>
                  <td>
                    {v.waiting
                      ? `${minutesText(v.minutes)} after approval`
                      : formatDateTime(v.expiresAt)}
                  </td>
                  <td>
                    <span className="tenancy-row-actions">
                      {v.waiting && (
                        <button
                          type="button"
                          onClick={() => void answer(v, "approve")}
                        >
                          Approve
                        </button>
                      )}
                      <button type="button" onClick={() => void end(v)}>
                        {v.waiting ? "Decline" : "End"}
                      </button>
                    </span>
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
