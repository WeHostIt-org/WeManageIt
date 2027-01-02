import { useState } from "react";
import { ListState } from "../../components/ListState";
import { Badge, Empty, ErrorBox, TableWrap } from "../../components/ui";
import { Facts } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { PackageUpdates } from "../hosts/PackageUpdates";
import { updatesText, type Detail, type Look } from "./model";

type History = {
  title: string;
  at: string;
  state: "installed" | "partly" | "failed" | "cancelled" | "running";
  removed: boolean;
  why: string;
};
type View = {
  policy: {
    decides: "windows" | "core";
    managers: string[] | null;
    server: string;
  };
  history: History[];
  wanted: "windows" | "core";
  problem: string;
};
const results: Record<History["state"], Look> = {
  installed: { label: "Installed", tone: "good" },
  partly: { label: "Installed With Errors", tone: "warn" },
  failed: { label: "Failed", tone: "bad" },
  cancelled: { label: "Cancelled", tone: "neutral" },
  running: { label: "Running", tone: "neutral" },
};

// UpdatesPart is what waits for a device, the reviewed way to install it,
// and, on Windows, who decides when and what was installed before.
export default function UpdatesPart({
  d,
  admin,
}: {
  d: Detail;
  admin: boolean;
}) {
  const host = useList<{ management: { enabled: boolean } }>(
    admin ? `/environments/${d.id}/host` : null,
    { isEmpty: () => false },
  );
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function allow() {
    setBusy(true);
    setError("");
    try {
      await api(`/environments/${d.id}/host/settings`, "PUT", {
        enabled: true,
      });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      void host.retry();
    }
  }
  return (
    <>
      {d.ownership === "personal" ? (
        <Empty title="A Personal Device">
          WeManageIt does not update devices that belong to a person.
        </Empty>
      ) : !admin ? (
        <section className="panel" aria-label="Updates">
          <h2>Updates</h2>
          <p>{updatesText(d)}</p>
          <p className="muted">Administrators check and install updates.</p>
        </section>
      ) : (
        <ListState read={host} loading="Loading updates" empty={null}>
          {host.data?.management.enabled ? (
            <PackageUpdates environment={d.id} />
          ) : (
            <section className="panel" aria-label="Updates">
              <h2>Updates</h2>
              <p>
                Host Management is off for this computer, so its updates cannot
                be checked or installed from here.
              </p>
              <ErrorBox error={error} />
              <button
                className="primary"
                disabled={busy}
                onClick={() => void allow()}
              >
                Turn On Host Management
              </button>
            </section>
          )}
        </ListState>
      )}
      {d.osFamily === "windows" && d.canManage && d.state === "online" && (
        <WindowsUpdateState d={d} />
      )}
    </>
  );
}

function WindowsUpdateState({ d }: { d: Detail }) {
  const read = useList<View>(`/devices/windows/${d.id}/updates`, {
    isEmpty: () => false,
  });
  const v = read.data;
  return (
    <ListState read={read} loading="Asking Windows" empty={null}>
      {v && (
        <>
          <section className="panel" aria-label="Who decides when">
            <h2>Who Decides When</h2>
            <Facts
              items={[
                [
                  "Now",
                  v.policy.decides === "core"
                    ? "WeManageIt, through patch runs"
                    : v.policy.managers?.length
                      ? v.policy.managers.join(", ")
                      : "Windows, by its own schedule",
                ],
                ["Update Server", v.policy.server || "Windows Update"],
                [
                  "Asked by Its Groups",
                  v.wanted === "core" ? "WeManageIt" : "Windows",
                ],
                ["Problem", v.problem || undefined],
              ]}
            />
            <p className="muted">
              Set for a group in Devices, Groups, <b>Set Hours</b>.
            </p>
          </section>
          <section className="panel" aria-label="Update history">
            <h2>History</h2>
            {v.history.length ? (
              <TableWrap>
                <table aria-label="Update history">
                  <thead>
                    <tr>
                      <th>Update</th>
                      <th>Result</th>
                      <th>When</th>
                    </tr>
                  </thead>
                  <tbody>
                    {v.history.map((h, i) => (
                      <tr key={i}>
                        <td>{h.title}</td>
                        <td>
                          <Badge tone={results[h.state].tone}>
                            {h.removed && h.state === "installed"
                              ? "Removed"
                              : results[h.state].label}
                          </Badge>
                          {h.why && <small>{h.why}</small>}
                        </td>
                        <td>{h.at && formatDateTime(h.at)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            ) : (
              <p className="muted">Windows Update has installed nothing yet.</p>
            )}
          </section>
        </>
      )}
    </ListState>
  );
}
