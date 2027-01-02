import { useRef, useState, type FormEvent } from "react";
import { Download, FileUp, RefreshCw, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import type { Job } from "../jobs/Executions";
import {
  Counts,
  Resources,
  coverage,
  date,
  kinds,
  scanStatus,
  short,
  type Artifact,
  type Overview,
  type Settings,
} from "./shared";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

const weekDays = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];

export function Artifacts({
  data,
  admin,
  onJob,
  onChanged,
}: {
  data: Overview;
  admin: boolean;
  onJob: (id: string) => void;
  onChanged: () => void;
}) {
  const [importing, setImporting] = useState(false),
    [name, setName] = useState(""),
    [content, setContent] = useState(""),
    [remove, setRemove] = useState<Artifact | null>(null),
    [error, setError] = useState("");
  async function upload(e: FormEvent) {
    e.preventDefault();
    try {
      const job = await api<Job>("/vulnerabilities/sboms", "POST", {
        name,
        content,
      });
      setImporting(false);
      setName("");
      setContent("");
      onJob(job.id);
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <>
      <div className="toolbar">
        <HelpTip as="span" doc="vulnerabilities" className="muted">
          SBOMs are kept, so new advisories are matched without exporting images
          again.
        </HelpTip>
        {admin && (
          <button onClick={() => setImporting(true)}>
            <FileUp size={17} />
            Import SBOM
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {data.artifacts.length === 0 ? (
        <Empty
          title="No SBOMs Yet"
          action={
            admin ? (
              <button type="button" onClick={() => setImporting(true)}>
                Import SBOM
              </button>
            ) : undefined
          }
        >
          Scan a Server to make SBOMs of its images and packages, or import one.
        </Empty>
      ) : (
        <TableWrap>
          <table aria-label="SBOMs">
            <thead>
              <tr>
                <th>SBOM</th>
                <th>Coverage</th>
                <th>Open</th>
                <th>Last Scan</th>
                <th>Used By</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {data.artifacts.map((a) => {
                const [label, tone] = coverage[a.coverage] ?? [
                  a.coverage,
                  "neutral",
                ];
                const [scanLabel, scanTone] = a.lastScan
                  ? (scanStatus[a.lastScan.status] ?? [
                      a.lastScan.status,
                      "neutral",
                    ])
                  : ["Not scanned", "neutral"];
                return (
                  <tr key={a.id}>
                    <td>
                      <Badge>{kinds[a.kind]}</Badge> <strong>{a.name}</strong>
                      <small className="mono">
                        {a.kind === "image"
                          ? `${short(a.identity)} · ${a.platform}`
                          : a.kind === "sbom"
                            ? short(a.identity)
                            : "operating system packages"}
                      </small>
                      <small>
                        {a.components} components · {a.format}
                      </small>
                    </td>
                    <td>
                      <Badge tone={tone}>{label}</Badge>
                      {a.os && <small>{a.os}</small>}
                      {a.notes.map((n) => (
                        <small key={n} className="muted">
                          {n}
                        </small>
                      ))}
                    </td>
                    <td>
                      <Counts open={a.open} />
                    </td>
                    <td>
                      <Badge tone={scanTone}>{scanLabel}</Badge>
                      {a.lastScan && (
                        <>
                          <small>{date(a.lastScan.at)}</small>
                          {a.lastScan.error && (
                            <small className="muted">{a.lastScan.error}</small>
                          )}
                        </>
                      )}
                    </td>
                    <td>
                      <Resources items={a.resources} />
                    </td>
                    <td>
                      <div className="button-row">
                        <a
                          className="icon-link"
                          href={`/api/vulnerabilities/artifacts/${a.id}/sbom`}
                          title={"Download " + a.format}
                          aria-label={`Download the SBOM of ${a.name}`}
                        >
                          <Download size={16} />
                        </a>
                        {a.format === "cyclonedx" && (
                          <a
                            href={`/api/vulnerabilities/artifacts/${a.id}/sbom?format=spdx`}
                            aria-label={`Download the SBOM of ${a.name} as SPDX`}
                          >
                            SPDX
                          </a>
                        )}
                        {admin && (
                          <button
                            className="icon-button destructive"
                            aria-label={"Delete the SBOM of " + a.name}
                            title="Delete"
                            onClick={() => setRemove(a)}
                          >
                            <Trash2 size={16} />
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {importing && (
        <Modal title="Import SBOM" onClose={() => setImporting(false)} wide>
          <form onSubmit={upload}>
            <Field
              helpDoc="vulnerabilities"
              label="Name"
              hint="Such as the product or appliance it describes."
            >
              <input
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
              />
            </Field>
            <Field
              helpDoc="vulnerabilities"
              label="SBOM file"
              hint="CycloneDX or SPDX JSON, up to 32 MiB."
            >
              <input
                type="file"
                accept=".json,application/json"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  if (!file) return;
                  if (!name) setName(file.name.replace(/\.json$/, ""));
                  void file.text().then(setContent);
                }}
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setImporting(false)}>
                Cancel
              </button>
              <button className="primary" disabled={!content || !name}>
                Import and Scan
              </button>
            </div>
          </form>
        </Modal>
      )}
      {remove && (
        <Modal title="Delete SBOM?" onClose={() => setRemove(null)}>
          <p>
            The SBOM of <strong>{remove.name}</strong> is deleted with its
            findings and their history. An image or Server still in use gets a
            new SBOM at its next scan.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(`/vulnerabilities/artifacts/${remove.id}`, "DELETE")
                  .then(() => {
                    setRemove(null);
                    onChanged();
                  })
                  .catch((e) => setError(message(e)))
              }
            >
              Delete SBOM
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

export function AdvisoryData({
  data,
  admin,
  onJob,
  onChanged,
}: {
  data: Overview;
  admin: boolean;
  onJob: (id: string) => void;
  onChanged: () => void;
}) {
  const file = useRef<HTMLInputElement>(null);
  const [settings, setSettings] = useState(data.settings),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const d = data.database;
  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setNotice("");
    try {
      await fn();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function upload(file: File) {
    const response = await fetch("/api/vulnerabilities/database", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/gzip", "X-WMI-Request": "1" },
      body: file,
    });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.error || "Upload failed");
    onJob(body.id);
  }
  return (
    <div className="settings-grid">
      <section className="panel" aria-label="Advisory database">
        <h3>Advisory Database</h3>
        <ErrorBox error={error} />
        {notice && (
          <div className="success" role="status">
            {notice}
          </div>
        )}
        <dl className="finding-facts">
          <dt>Scanner</dt>
          <dd>
            {d.installed ? `Trivy ${d.version}` : "Not installed"}{" "}
            <small className="muted">adapter {d.adapter}</small>
          </dd>
          <dt>Database</dt>
          <dd>
            {d.db ? (
              <>
                Updated {date(d.db.updatedAt)}{" "}
                {d.stale ? (
                  <Badge tone="warn">Stale</Badge>
                ) : (
                  <Badge tone="good">Current</Badge>
                )}
                <small>
                  Next update {date(d.db.nextUpdate)} · on Core since{" "}
                  {date(d.db.downloadedAt)}
                </small>
              </>
            ) : (
              <Badge tone="bad">Not downloaded</Badge>
            )}
          </dd>
          <dt>Source</dt>
          <dd>
            {d.origin || "—"}
            {d.db && <small className="muted">{d.db.source}</small>}
          </dd>
        </dl>
        {d.refreshError && (
          <div className="error" role="alert">
            The last refresh failed: {d.refreshError}
          </div>
        )}
        {admin && (
          <div className="button-row">
            <button
              disabled={busy}
              onClick={() =>
                void run(async () =>
                  onJob(
                    (await api<Job>("/vulnerabilities/refresh", "POST")).id,
                  ),
                )
              }
            >
              <RefreshCw size={16} />
              Refresh Now
            </button>
            <button disabled={busy} onClick={() => file.current?.click()}>
              <FileUp size={16} />
              Upload Database
            </button>
            <input
              ref={file}
              type="file"
              hidden
              accept=".gz,.tgz,application/gzip"
              aria-label="Database archive"
              onChange={(e) => {
                const chosen = e.target.files?.[0];
                if (chosen) void run(() => upload(chosen));
                e.target.value = "";
              }}
            />
          </div>
        )}
        <HelpTip doc="vulnerabilities" className="muted">
          Offline: download <code>db.tar.gz</code> of{" "}
          <code>ghcr.io/aquasecurity/trivy-db:2</code> elsewhere (with{" "}
          <code>oras pull</code>) and upload it here.
        </HelpTip>
      </section>
      {admin && (
        <section className="panel">
          <h3>Settings</h3>
          <SettingScope scope="instance" value={settings} />
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                setSettings(
                  await api<Settings>(
                    "/vulnerabilities/settings",
                    "PUT",
                    settings,
                  ),
                );
                setNotice("Settings saved.");
                onChanged();
              });
            }}
          >
            <label className="check">
              <input
                type="checkbox"
                checked={settings.autoScan}
                onChange={(e) =>
                  setSettings({ ...settings, autoScan: e.target.checked })
                }
              />
              Scan Servers when their images change (pulls, deployments, builds)
            </label>
            <Field label="Scan">
              <select
                value={settings.scope}
                onChange={(e) =>
                  setSettings({
                    ...settings,
                    scope: e.target.value as Settings["scope"],
                  })
                }
              >
                <option value="containers">Images used by containers</option>
                <option value="images">Every image on the Server</option>
              </select>
            </Field>
            <Field
              helpDoc="vulnerabilities"
              label="Full Scan"
              hint="Scans every reachable Server and its own packages. Servers take turns, and one scanned in the last six hours is skipped."
            >
              <select
                value={settings.fullScan ?? "daily"}
                onChange={(e) =>
                  setSettings({
                    ...settings,
                    fullScan: e.target.value as Settings["fullScan"],
                  })
                }
              >
                <option value="off">Off</option>
                <option value="daily">Daily</option>
                <option value="weekly">Weekly</option>
              </select>
            </Field>
            {settings.fullScan === "weekly" && (
              <Field label="Full Scan Day">
                <select
                  value={settings.fullScanDay ?? 0}
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      fullScanDay: Number(e.target.value),
                    })
                  }
                >
                  {weekDays.map((d, n) => (
                    <option key={d} value={n}>
                      {d}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {settings.fullScan !== "off" && (
              <Field
                label="Full Scan Time"
                hint={`In the instance time zone, ${data.fullScan?.timeZone || "UTC"}.`}
              >
                <input
                  type="time"
                  value={settings.fullScanTime ?? "03:00"}
                  onChange={(e) =>
                    setSettings({ ...settings, fullScanTime: e.target.value })
                  }
                />
              </Field>
            )}
            <dl className="finding-facts">
              <dt>Last Full Scan</dt>
              <dd>
                {data.fullScan?.last ? date(data.fullScan.last) : "Never"}
              </dd>
              <dt>Next Full Scan</dt>
              <dd>{data.fullScan?.next ? date(data.fullScan.next) : "Off"}</dd>
            </dl>
            <Field
              helpDoc="vulnerabilities"
              label="Stale after (hours)"
              hint="Results from an older advisory database are marked stale."
            >
              <input
                type="number"
                min={1}
                max={8760}
                value={settings.maxAgeHours}
                onChange={(e) =>
                  setSettings({
                    ...settings,
                    maxAgeHours: Number(e.target.value),
                  })
                }
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={settings.autoRefresh}
                onChange={(e) =>
                  setSettings({ ...settings, autoRefresh: e.target.checked })
                }
              />
              Download the advisory database when it is due (off for offline
              installations)
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={!settings.skipPrograms}
                onChange={(e) =>
                  setSettings({ ...settings, skipPrograms: !e.target.checked })
                }
              />
              Look up common programs on Windows computers in the National
              Vulnerability Database (sends their names and versions, nothing
              else)
            </label>
            <Field
              label="Database mirror"
              hint="Optional registry repository, such as registry.example.org/mirror/trivy-db:2."
            >
              <input
                className="mono"
                value={settings.dbRepository}
                onChange={(e) =>
                  setSettings({ ...settings, dbRepository: e.target.value })
                }
              />
            </Field>
            <div className="form-actions">
              <button className="primary" disabled={busy}>
                Save Settings
              </button>
            </div>
          </form>
        </section>
      )}
    </div>
  );
}
