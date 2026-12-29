import { LoadingPlaceholder } from "../../components/Skeleton";
// Share (design §10.3, decision 7): a link with the time range and the
// variables, a snapshot for signed-in people, exports as WeManageIt or
// Grafana JSON, scheduled reports (a link plus CSV, decision 10), and,
// when an administrator allows them, public links (SharePublic.tsx) and
// PNG or PDF files drawn by the Renderer add-on (ShareRender.tsx).
import { useEffect, useState } from "react";
import { Copy, Download, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { currentEdition } from "../../lib/edition";
import { Field, Modal } from "../../components/ui";
import { Ago, Tabs } from "../../components/workspace";
import type { Frame } from "../observe/lib/frames";
import type { Dashboard } from "./model";
import { download } from "./obsapi";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { PublicLinkTab } from "./SharePublic";
import { RenderTab } from "./ShareRender";

type Report = {
  id?: string;
  dashboardId: string;
  name: string;
  schedule: string;
  recipients: string[];
  panelsCsv: string[];
  range: string;
  enabled: boolean;
  lastRun?: string | null;
  lastError?: string;
  version?: number;
};

type Alerter = { id: string; name: string; kind: string; enabled: boolean };

export default function Share({
  board,
  link,
  panelId,
  frames,
  panels,
  onClose,
}: {
  board: Dashboard;
  // link is the dashboard's address with the time range and variables.
  link: string;
  panelId?: string;
  frames: Record<string, Frame[]>;
  panels: { id: string; title: string }[];
  onClose: () => void;
}) {
  const [tab, setTab] = useState("link");
  return (
    <Modal
      closeOnBackdrop={false}
      title={panelId ? `Share Panel` : `Share ${board.name}`}
      onClose={onClose}
      wide
    >
      <Tabs
        label="Share"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "link", label: "Link" },
          { id: "snapshot", label: "Snapshot" },
          { id: "public", label: "Public Link" },
          { id: "export", label: "Export" },
          { id: "render", label: "Image or PDF" },
          { id: "reports", label: "Scheduled Reports" },
        ]}
      >
        {tab === "link" && <LinkTab link={link} panelId={panelId} />}
        {tab === "snapshot" && (
          <SnapshotTab board={board} frames={frames} panels={panels} />
        )}
        {tab === "public" && <PublicLinkTab board={board} />}
        {tab === "export" && <ExportTab board={board} />}
        {tab === "render" && (
          <RenderTab board={board} link={link} panelId={panelId} />
        )}
        {tab === "reports" && <ReportsTab board={board} panels={panels} />}
      </Tabs>
    </Modal>
  );
}

function CopyField({ label, value }: { label: string; value: string }) {
  const [said, setSaid] = useState("");
  return (
    <div className="dg-copy">
      <Field label={label}>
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
        <Copy size={15} aria-hidden="true" /> Copy
      </button>
      <span role="status" className="dg-note">
        {said}
      </span>
    </div>
  );
}

function LinkTab({ link, panelId }: { link: string; panelId?: string }) {
  const [time, setTime] = useState(true);
  const [vars, setVars] = useState(true);
  const u = new URL(link);
  const [base, query = ""] = u.hash.split("?");
  const p = new URLSearchParams(query);
  if (!time) {
    p.delete("from");
    p.delete("to");
  }
  if (!vars)
    for (const k of [...p.keys()]) if (k.startsWith("var-")) p.delete(k);
  if (panelId) p.set("viewPanel", panelId);
  else p.delete("viewPanel");
  p.delete("editPanel");
  u.hash = base + (p.toString() ? "?" + p : "");
  return (
    <div className="dg-share">
      <label className="check">
        <input
          type="checkbox"
          checked={time}
          onChange={(e) => setTime(e.target.checked)}
        />{" "}
        Keep the current time range
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={vars}
          onChange={(e) => setVars(e.target.checked)}
        />{" "}
        Keep the variables' values
      </label>
      <CopyField
        label={panelId ? "Link to this panel" : "Link to this dashboard"}
        value={u.toString()}
      />
      <HelpTip doc="dashboard" className="dg-note">
        The link opens only for signed-in people who may see the dashboard. A
        link that works without signing in is on the Public Link tab.
      </HelpTip>
    </div>
  );
}

const expiries: [number, string][] = [
  [1, "1 hour"],
  [24, "1 day"],
  [24 * 7, "7 days"],
  [24 * 30, "30 days"],
];

function SnapshotTab({
  board,
  frames,
  panels,
}: {
  board: Dashboard;
  frames: Record<string, Frame[]>;
  panels: { id: string; title: string }[];
}) {
  const [name, setName] = useState(
    `${board.name} ${formatDateTime(new Date())}`,
  );
  const [hours, setHours] = useState(24);
  const [ack, setAck] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [made, setMade] = useState<{ id: string; url: string } | null>(null);
  const [list, setList] = useState<
    { id: string; name: string; createdAt: string; expiresAt: string }[] | null
  >(null);
  const load = () =>
    api<{ id: string; name: string; createdAt: string; expiresAt: string }[]>(
      "/observe/snapshots",
    )
      .then(setList)
      .catch(() => setList([]));
  useEffect(() => {
    void load();
  }, []);
  const withData = panels.filter((p) => frames[p.id]?.length);
  return (
    <div className="dg-share">
      <p>
        {withData.length} of {panels.length} panels have data.{" "}
        <HelpTip as="span" doc="dashboard">
          A snapshot keeps the data the panels show now, not the queries.
        </HelpTip>
      </p>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (!ack) return;
          setBusy(true);
          setError("");
          const model = {
            name: board.name,
            uid: board.uid,
            columns: board.columns,
            widgets: board.widgets,
            layouts: board.layouts,
            time: board.time,
            keepColours: board.keepColours,
          };
          api<{ id: string; key: string; url: string }>(
            "/observe/snapshots",
            "POST",
            {
              name: name.trim(),
              dashboard: model,
              panels: Object.fromEntries(
                withData.map((p) => [p.id, frames[p.id]]),
              ),
              expiresHours: hours,
              acknowledgeDataSharing: true,
            },
          )
            .then((r) => {
              setMade({
                id: r.id,
                url:
                  location.origin +
                  location.pathname +
                  (r.url.startsWith("#")
                    ? r.url
                    : "#observe/snapshot/" + r.key),
              });
              void load();
            })
            .catch((err) => setError(message(err)))
            .finally(() => setBusy(false));
        }}
      >
        <Field label="Snapshot name">
          <input
            value={name}
            maxLength={120}
            required
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Expires after" hint="At most 30 days">
          <select
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            {expiries.map(([h, w]) => (
              <option key={h} value={h}>
                {w}
              </option>
            ))}
          </select>
        </Field>
        <label className="check dg-ack">
          <input
            type="checkbox"
            checked={ack}
            onChange={(e) => setAck(e.target.checked)}
            required
          />
          Anyone signed in with the link can see this data until it expires.
        </label>
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions">
          <button
            type="submit"
            className="primary"
            disabled={!ack || busy || !withData.length}
          >
            {busy ? "Creating…" : "Create Snapshot"}
          </button>
        </div>
        {!withData.length && (
          <p className="dg-note">No panel has data to keep yet.</p>
        )}
      </form>
      {made && (
        <CopyField
          label="Snapshot link (shown once; keep it)"
          value={made.url}
        />
      )}
      {list && list.length > 0 && (
        <>
          <h3>Your Snapshots</h3>
          <table>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Made</th>
                <th scope="col">Expires</th>
                <th scope="col">
                  <span className="sr-only">Delete</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.id}>
                  <th scope="row">{s.name}</th>
                  <td>
                    <Ago at={s.createdAt} />
                  </td>
                  <td>{formatDateTime(s.expiresAt)}</td>
                  <td>
                    <button
                      type="button"
                      className="danger"
                      onClick={() =>
                        api("/observe/snapshots/" + s.id, "DELETE")
                          .then(load)
                          .catch((e) => setError(message(e)))
                      }
                    >
                      <Trash2 size={15} aria-hidden="true" /> Delete
                    </button>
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

function ExportTab({ board }: { board: Dashboard }) {
  const [error, setError] = useState("");
  const own = () => {
    const model = {
      name: board.name,
      description: board.description,
      uid: board.uid,
      columns: board.columns,
      look: board.look,
      widgets: board.widgets,
      layouts: board.layouts,
      locked: board.locked,
      compact: board.compact,
      time: board.time,
      variables: board.variables,
      annotations: board.annotations,
      links: board.links,
      tags: board.tags,
      keepColours: board.keepColours,
    };
    download(`${board.slug}.wemanageit.json`, JSON.stringify(model, null, 2));
  };
  const grafana = async () => {
    setError("");
    try {
      const res = await fetch(
        `/api/dashboards/${board.id}/export?format=grafana`,
        { credentials: "same-origin", headers: { "X-WMI-Request": "1" } },
      );
      if (!res.ok) {
        const d = await res
          .json()
          .catch(() => ({ error: "Could not export the dashboard" }));
        throw new Error(d.error || "Could not export the dashboard");
      }
      download(`${board.slug}.grafana.json`, await res.text());
    } catch (e) {
      setError(message(e));
    }
  };
  return (
    <div className="dg-share">
      <div className="form-actions">
        <button type="button" onClick={own}>
          <Download size={15} aria-hidden="true" /> {currentEdition().product}{" "}
          JSON
        </button>
        <button type="button" onClick={() => void grafana()}>
          <Download size={15} aria-hidden="true" /> Grafana JSON
        </button>
      </div>
      <HelpTip doc="dashboard" className="dg-note">
        In Grafana JSON, widgets that are not panels (notes, bookmarks and the
        like) export as text panels.
      </HelpTip>
      {error && <p className="inline-error">{error}</p>}
    </div>
  );
}

const ranges: [string, string][] = [
  ["1h", "Last hour"],
  ["24h", "Last 24 hours"],
  ["7d", "Last 7 days"],
  ["30d", "Last 30 days"],
];

function ReportsTab({
  board,
  panels,
}: {
  board: Dashboard;
  panels: { id: string; title: string }[];
}) {
  const [list, setList] = useState<Report[] | null>(null);
  const [alerters, setAlerters] = useState<Alerter[] | null>(null);
  const [alertersError, setAlertersError] = useState("");
  const [error, setError] = useState("");
  const [form, setForm] = useState<Report | null>(null);
  const load = () =>
    api<Report[]>("/observe/reports?dashboard=" + encodeURIComponent(board.id))
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    api<Alerter[]>("/alerters")
      .then(setAlerters)
      .catch((e) => {
        setAlerters([]);
        setAlertersError(message(e));
      });
  }, [board.id]);
  const blank: Report = {
    dashboardId: board.id,
    name: `${board.name} report`,
    schedule: "daily 08:00",
    recipients: [],
    panelsCsv: [],
    range: "24h",
    enabled: true,
  };
  return (
    <div className="dg-share">
      <HelpTip doc="dashboard">
        A scheduled report sends a snapshot link and CSV files of the panels you
        choose through Alerters.
      </HelpTip>
      {error && <p className="inline-error">{error}</p>}
      {list && list.length > 0 && (
        <table>
          <thead>
            <tr>
              <th scope="col">Report</th>
              <th scope="col">When</th>
              <th scope="col">Last Sent</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.map((r) => (
              <tr key={r.id}>
                <th scope="row">
                  {r.name}
                  {!r.enabled && <small className="row-detail">Paused</small>}
                </th>
                <td>{r.schedule} UTC</td>
                <td>
                  {r.lastRun ? <Ago at={r.lastRun} /> : "Not yet"}
                  {r.lastError && (
                    <small className="row-detail">Failed: {r.lastError}</small>
                  )}
                </td>
                <td className="dg-row-actions">
                  <button type="button" onClick={() => setForm(r)}>
                    Edit
                  </button>
                  <button
                    type="button"
                    onClick={() =>
                      api(`/observe/reports/${r.id}/run`, "POST")
                        .then(load)
                        .catch((e) => setError(message(e)))
                    }
                  >
                    Send Now
                  </button>
                  <button
                    type="button"
                    className="danger"
                    onClick={() =>
                      api(`/observe/reports/${r.id}`, "DELETE")
                        .then(load)
                        .catch((e) => setError(message(e)))
                    }
                  >
                    Delete
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {list && !list.length && !form && (
        <p className="dg-note">No reports for this dashboard yet.</p>
      )}
      {!form && (
        <button type="button" onClick={() => setForm(blank)}>
          New Scheduled Report
        </button>
      )}
      {form && (
        <ReportForm
          value={form}
          panels={panels}
          alerters={alerters}
          alertersError={alertersError}
          onCancel={() => setForm(null)}
          onSave={async (r) => {
            await api(
              r.id ? `/observe/reports/${r.id}` : "/observe/reports",
              r.id ? "PUT" : "POST",
              r,
            );
            setForm(null);
            void load();
          }}
        />
      )}
    </div>
  );
}

function ReportForm({
  value,
  panels,
  alerters,
  alertersError,
  onCancel,
  onSave,
}: {
  value: Report;
  panels: { id: string; title: string }[];
  alerters: Alerter[] | null;
  alertersError: string;
  onCancel: () => void;
  onSave: (r: Report) => Promise<void>;
}) {
  const [r, setR] = useState(value);
  const [error, setError] = useState("");
  const parts = r.schedule.split(/\s+/);
  const kind =
    parts[0] === "weekly"
      ? "weekly"
      : parts[0] === "hourly"
        ? "hourly"
        : "daily";
  const day = kind === "weekly" ? parts[1] : "mon";
  const clock =
    kind === "weekly" ? parts[2] : kind === "daily" ? parts[1] : "08:00";
  const schedule = (k: string, d: string, c: string) =>
    k === "hourly"
      ? "hourly"
      : k === "weekly"
        ? `weekly ${d} ${c}`
        : `daily ${c}`;
  return (
    <form
      className="dg-form-grid"
      onSubmit={(e) => {
        e.preventDefault();
        if (!r.recipients.length) {
          setError("Choose at least one Alerter to send the report.");
          return;
        }
        onSave(r).catch((err) => setError(message(err)));
      }}
    >
      <Field label="Name">
        <input
          value={r.name}
          maxLength={120}
          required
          onChange={(e) => setR({ ...r, name: e.target.value })}
        />
      </Field>
      <Field label="How often">
        <select
          value={kind}
          onChange={(e) =>
            setR({
              ...r,
              schedule: schedule(e.target.value, day, clock || "08:00"),
            })
          }
        >
          <option value="hourly">Every hour</option>
          <option value="daily">Every day</option>
          <option value="weekly">Every week</option>
        </select>
      </Field>
      {kind === "weekly" && (
        <Field label="Day">
          <select
            value={day}
            onChange={(e) =>
              setR({ ...r, schedule: schedule(kind, e.target.value, clock) })
            }
          >
            {["mon", "tue", "wed", "thu", "fri", "sat", "sun"].map((d) => (
              <option key={d} value={d}>
                {
                  {
                    mon: "Monday",
                    tue: "Tuesday",
                    wed: "Wednesday",
                    thu: "Thursday",
                    fri: "Friday",
                    sat: "Saturday",
                    sun: "Sunday",
                  }[d]
                }
              </option>
            ))}
          </select>
        </Field>
      )}
      {kind !== "hourly" && (
        <Field label="Time (UTC)">
          <input
            type="time"
            value={clock}
            required
            onChange={(e) =>
              setR({ ...r, schedule: schedule(kind, day, e.target.value) })
            }
          />
        </Field>
      )}
      <Field label="Time range in the report">
        <select
          value={r.range}
          onChange={(e) => setR({ ...r, range: e.target.value })}
        >
          {ranges.map(([v, w]) => (
            <option key={v} value={v}>
              {w}
            </option>
          ))}
        </select>
      </Field>
      <fieldset className="dg-choices">
        <legend>Send through</legend>
        {alerters === null && (
          <LoadingPlaceholder label="Loading Alerters…" inset />
        )}
        {alertersError && (
          <p className="dg-note">
            The Alerters could not be listed: {alertersError}. Only admins may
            choose them.
          </p>
        )}
        {alerters?.map((a) => (
          <label key={a.id}>
            <input
              type="checkbox"
              checked={r.recipients.includes(a.id)}
              onChange={(e) =>
                setR({
                  ...r,
                  recipients: e.target.checked
                    ? [...r.recipients, a.id]
                    : r.recipients.filter((x) => x !== a.id),
                })
              }
            />
            {a.name} ({a.kind}){!a.enabled && " · turned off"}
          </label>
        ))}
      </fieldset>
      <fieldset className="dg-choices">
        <legend>Attach CSV of</legend>
        {panels.map((p) => (
          <label key={p.id}>
            <input
              type="checkbox"
              checked={r.panelsCsv.includes(p.id)}
              onChange={(e) =>
                setR({
                  ...r,
                  panelsCsv: e.target.checked
                    ? [...r.panelsCsv, p.id]
                    : r.panelsCsv.filter((x) => x !== p.id),
                })
              }
            />
            {p.title}
          </label>
        ))}
        {!panels.length && (
          <p className="dg-note">This dashboard has no panels with data.</p>
        )}
      </fieldset>
      <label className="check">
        <input
          type="checkbox"
          checked={r.enabled}
          onChange={(e) => setR({ ...r, enabled: e.target.checked })}
        />{" "}
        Send on schedule
      </label>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
        <button type="submit" className="primary">
          Save Report
        </button>
      </div>
    </form>
  );
}
