// Share → Public Link (docs/DASHBOARDS.md#public-dashboards): a read-only
// link to this dashboard that works without signing in, when an
// administrator has turned public dashboards on. The key is shown once.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Field } from "../../components/ui";
import { Ago } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { confirmAction } from "../../components/ConfirmDialog";
import { formatDateTime } from "../../lib/datetime";
import { rangeLabel } from "../../public-dashboard/PublicDashboard";
import type { Dashboard } from "./model";

export type PublicLink = {
  id: string;
  dashboardId: string;
  createdBy: string;
  createdAt: string;
  expiresAt: string | null;
  revokedAt: string | null;
  revokedBy?: string;
  variables: Record<string, string[]>;
  maxRangeSeconds: number;
  defaultRangeSeconds: number;
  refreshSeconds: number;
  views: number;
  lastViewAt: string | null;
  active: boolean;
};

const ranges = [
  300, 900, 3600, 10800, 21600, 43200, 86400, 172800, 604800, 2592000,
];
const expiries: [number, string][] = [
  [0, "Never"],
  [24, "1 day"],
  [24 * 7, "7 days"],
  [24 * 30, "30 days"],
  [24 * 90, "90 days"],
  [24 * 365, "1 year"],
];
const refreshes: [number, string][] = [
  [0, "Off"],
  [30, "Every 30 seconds"],
  [60, "Every minute"],
  [300, "Every 5 minutes"],
  [900, "Every 15 minutes"],
];

// choosable are a dashboard's variables with fixed values the owner can
// open to visitors (text boxes and ad hoc filters cannot be limited).
function choosable(board: Dashboard) {
  return (board.variables ?? [])
    .filter((v) => ["custom", "query", "constant", "interval"].includes(v.type))
    .map((v) => ({
      name: v.name,
      label: v.label || v.name,
      values: (v.options ?? [])
        .map((o) => String(o.value))
        .filter((x) => x !== "$__all"),
    }))
    .filter((v) => v.values.length > 0);
}

export function PublicLinkTab({ board }: { board: Dashboard }) {
  const [state, setState] = useState<{
    enabled: boolean;
    links: PublicLink[];
  } | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    api<{ enabled: boolean; links: PublicLink[] }>(
      "/observe/public-dashboards?dashboard=" + encodeURIComponent(board.id),
    )
      .then((s) => {
        setState(s);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [board.id]);
  useLive(["api:/observe/public-dashboards"], load);
  const vars = choosable(board);
  const [maxRange, setMaxRange] = useState(86400);
  const [defRange, setDefRange] = useState(21600);
  const [expires, setExpires] = useState(24 * 30);
  const [refresh, setRefresh] = useState(0);
  const [allowed, setAllowed] = useState<Record<string, string[]>>({});
  const [ack, setAck] = useState(false);
  const [busy, setBusy] = useState(false);
  const [made, setMade] = useState("");
  const admin = board.access === "admin";

  if (!state && !error) return <p className="dg-note">Loading…</p>;
  return (
    <div className="dg-share">
      <HelpTip doc="dashboard" className="help-text">
        A public link shows this dashboard, read-only, to anyone who has the
        link, without signing in. Its data is read with your access when you
        make it, and stops when you lose the dashboard or your account is turned
        off.
      </HelpTip>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      {state && !state.enabled && (
        <p className="dg-note" role="note">
          Public dashboards are turned off on this instance. An administrator
          can turn them on in Settings, Observability, Dashboard Sharing.
        </p>
      )}
      {state?.enabled && !admin && (
        <p className="dg-note" role="note">
          Only the dashboard's owner, its folder's administrators and
          administrators make public links.
        </p>
      )}
      {state?.enabled && admin && (
        <form
          className="dg-form-grid"
          onSubmit={(e) => {
            e.preventDefault();
            if (!ack) return;
            setBusy(true);
            setError("");
            api<{ id: string; key: string; url: string }>(
              "/observe/public-dashboards",
              "POST",
              {
                dashboardId: board.id,
                expiresHours: expires,
                maxRangeSeconds: maxRange,
                defaultRangeSeconds: Math.min(defRange, maxRange),
                refreshSeconds: refresh,
                variables: Object.fromEntries(
                  Object.entries(allowed).filter(([, v]) => v.length),
                ),
                acknowledgePublic: true,
              },
            )
              .then((r) => {
                setMade(location.origin + r.url);
                setAck(false);
                void load();
              })
              .catch((err) => setError(message(err)))
              .finally(() => setBusy(false));
          }}
        >
          <Field label="Longest Time Range" hint="Visitors choose up to this">
            <select
              value={maxRange}
              onChange={(e) => setMaxRange(Number(e.target.value))}
            >
              {ranges.map((r) => (
                <option key={r} value={r}>
                  {rangeLabel(r)}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Opens With">
            <select
              value={Math.min(defRange, maxRange)}
              onChange={(e) => setDefRange(Number(e.target.value))}
            >
              {ranges
                .filter((r) => r <= maxRange)
                .map((r) => (
                  <option key={r} value={r}>
                    {rangeLabel(r)}
                  </option>
                ))}
            </select>
          </Field>
          <Field label="Updates" hint="The page reads data at most this often">
            <select
              value={refresh}
              onChange={(e) => setRefresh(Number(e.target.value))}
            >
              {refreshes.map(([v, w]) => (
                <option key={v} value={v}>
                  {w}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Expires After">
            <select
              value={expires}
              onChange={(e) => setExpires(Number(e.target.value))}
            >
              {expiries.map(([h, w]) => (
                <option key={h} value={h}>
                  {w}
                </option>
              ))}
            </select>
          </Field>
          {vars.length > 0 && (
            <fieldset className="dg-choices">
              <legend>Values Visitors May Choose</legend>
              <p className="help-text">
                Variables left empty keep their saved value. Visitors cannot
                type their own.
              </p>
              {vars.map((v) => (
                <fieldset key={v.name} className="dg-choices">
                  <legend>{v.label}</legend>
                  {v.values.slice(0, 100).map((x) => (
                    <label key={x}>
                      <input
                        type="checkbox"
                        checked={(allowed[v.name] ?? []).includes(x)}
                        onChange={(e) =>
                          setAllowed((cur) => {
                            const list = cur[v.name] ?? [];
                            return {
                              ...cur,
                              [v.name]: e.target.checked
                                ? [...list, x]
                                : list.filter((y) => y !== x),
                            };
                          })
                        }
                      />
                      {x}
                    </label>
                  ))}
                </fieldset>
              ))}
            </fieldset>
          )}
          <label className="check dg-ack">
            <input
              type="checkbox"
              checked={ack}
              onChange={(e) => setAck(e.target.checked)}
              required
            />
            Anyone with the link can see this dashboard's data, without signing
            in, until I revoke the link or it expires.
          </label>
          <p className="help-text">
            Panels with custom code, Action buttons, links and lists of other
            pages are not shown on public pages.
          </p>
          <div className="form-actions">
            <button type="submit" className="primary" disabled={!ack || busy}>
              {busy ? "Creating…" : "Create Public Link"}
            </button>
          </div>
        </form>
      )}
      {made && <PublicCopy value={made} />}
      {state && state.links.length === 0 && (
        <p className="dg-note">This dashboard has no public links.</p>
      )}
      {state && state.links.length > 0 && (
        <>
          <h3>Public Links</h3>
          <table>
            <thead>
              <tr>
                <th scope="col">Made</th>
                <th scope="col">State</th>
                <th scope="col">Views</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {state.links.map((l) => (
                <tr key={l.id}>
                  <th scope="row">
                    <Ago at={l.createdAt} />
                    <small className="row-detail">by {l.createdBy}</small>
                  </th>
                  <td>
                    {l.revokedAt
                      ? `Revoked ${formatDateTime(l.revokedAt)}`
                      : !l.active
                        ? "Expired"
                        : l.expiresAt
                          ? `Active, expires ${formatDateTime(l.expiresAt)}`
                          : "Active, does not expire"}
                  </td>
                  <td>
                    {l.views}
                    {l.lastViewAt && (
                      <small className="row-detail">
                        last <Ago at={l.lastViewAt} />
                      </small>
                    )}
                  </td>
                  <td>
                    {l.active && (
                      <button
                        type="button"
                        className="danger"
                        onClick={async () => {
                          if (
                            await confirmAction({
                              title: "Revoke Public Link?",
                              body: "The link stops working at once for everyone who has it.",
                              confirmLabel: "Revoke Link",
                              danger: true,
                            })
                          )
                            api(
                              `/observe/public-dashboards/${l.id}/revoke`,
                              "POST",
                            )
                              .then(load)
                              .catch((e) => setError(message(e)));
                        }}
                      >
                        Revoke
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </div>
  );
}

function PublicCopy({ value }: { value: string }) {
  const [said, setSaid] = useState("");
  return (
    <div className="dg-copy">
      <Field label="Public Link (shown once; keep it)">
        <input readOnly value={value} onFocus={(e) => e.target.select()} />
      </Field>
      <button
        type="button"
        onClick={() =>
          navigator.clipboard
            .writeText(value)
            .then(() => setSaid("Copied"))
            .catch(() => setSaid("Select the address and copy it"))
        }
      >
        Copy
      </button>
      <span role="status" className="dg-note">
        {said}
      </span>
    </div>
  );
}
