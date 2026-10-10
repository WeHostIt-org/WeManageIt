import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  Download,
  FileUp,
  RefreshCw,
  ScanSearch,
  ShieldAlert,
  Trash2,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";

type DB = {
  version: string;
  updatedAt: string | null;
  nextUpdate: string | null;
  downloadedAt: string | null;
  source: string;
};
type Resource = {
  environmentId: string;
  environment: string;
  kind: "container" | "image" | "host";
  name: string;
  reference: string;
};
type Scan = {
  id: string;
  jobId: string;
  scannerVersion: string;
  db: DB | null;
  status: string;
  error: string;
  findings: number;
  new: number;
  resolved: number;
  at: string;
};
type Artifact = {
  id: string;
  kind: "image" | "host" | "sbom";
  identity: string;
  platform: string;
  name: string;
  digests: string[];
  format: string;
  generator: string;
  components: number;
  os: string;
  coverage: string;
  notes: string[];
  ecosystems: string[];
  lastScan: Scan | null;
  open: Record<string, number>;
  resources: Resource[];
};
type Settings = {
  autoScan: boolean;
  scope: "containers" | "images";
  maxAgeHours: number;
  autoRefresh: boolean;
  dbRepository: string;
  version: number;
};
type Overview = {
  settings: Settings;
  database: {
    scanner: string;
    adapter: string;
    installed: boolean;
    version: string;
    error?: string;
    db: DB | null;
    stale: boolean;
    origin: string;
    refreshedAt: string | null;
    refreshError?: string;
  };
  open: Record<string, number>;
  uncertain: number;
  disputed: number;
  artifacts: Artifact[];
};
type Finding = {
  id: string;
  advisory: string;
  aliases: string[];
  package: string;
  ecosystem: string;
  purl: string;
  installed: string;
  fixed: string;
  status: string;
  severity: string;
  score: number;
  title: string;
  url: string;
  source: string;
  sourceUrl: string;
  scanners: string[];
  uncertain: string;
  disputed: boolean;
  disputeNote: string;
  firstSeen: string;
  lastSeen: string;
  resolvedAt: string | null;
  artifact: {
    id: string;
    kind: string;
    name: string;
    platform: string;
    os: string;
  };
  resources: Resource[];
};
type FindingDetail = Finding & {
  evidence: Record<
    string,
    {
      version: string;
      adapter: string;
      db: DB | null;
      status: string;
      fixed: string;
      severity: string;
      source: string;
      seenAt: string;
    }
  >;
  events: { at: string; kind: string; detail: string; actor: string }[];
};

const severities = ["CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"];
const severityTone: Record<string, string> = {
  CRITICAL: "bad",
  HIGH: "bad",
  MEDIUM: "warn",
  LOW: "neutral",
  UNKNOWN: "neutral",
};
const coverage: Record<string, [string, string]> = {
  supported: ["Checked", "good"],
  eosl: ["End of support", "warn"],
  unsupported: ["Not checked", "warn"],
  pending: ["Not scanned yet", "neutral"],
};
const scanStatus: Record<string, [string, string]> = {
  supported: ["Scanned", "good"],
  eosl: ["Scanned · end of support", "warn"],
  unsupported: ["Unsupported", "warn"],
  stale: ["Stale advisory data", "warn"],
  error: ["Error", "bad"],
};
const kinds = { image: "Image", host: "Server", sbom: "Imported" };
const date = (s: string | null | undefined) =>
  s ? new Date(s).toLocaleString() : "—";
const short = (id: string) => id.replace(/^sha256:/, "").slice(0, 12);

function Resources({ items }: { items: Resource[] }) {
  if (!items.length) return <small className="muted">Not in use</small>;
  return (
    <>
      {items.slice(0, 3).map((r) => (
        <small key={r.environmentId + r.kind + r.name}>
          {r.environment} · {r.kind === "host" ? "server packages" : r.name}
        </small>
      ))}
      {items.length > 3 && (
        <small className="muted">and {items.length - 3} more</small>
      )}
    </>
  );
}

function Counts({ open }: { open: Record<string, number> }) {
  const shown = severities.filter((s) => open[s]);
  if (!shown.length) return <Badge tone="good">None open</Badge>;
  return (
    <span className="severity-counts">
      {shown.map((s) => (
        <Badge key={s} tone={severityTone[s]}>
          {open[s]} {s.toLowerCase()}
        </Badge>
      ))}
    </span>
  );
}

function FindingDialog({
  id,
  admin,
  onClose,
  onChanged,
}: {
  id: string;
  admin: boolean;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [f, setF] = useState<FindingDetail | null>(null),
    [note, setNote] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      setF(await api<FindingDetail>(`/vulnerabilities/findings/${id}`));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [id]);
  async function dispute(disputed: boolean) {
    setBusy(true);
    try {
      await api(`/vulnerabilities/findings/${id}/dispute`, "PUT", {
        disputed,
        note,
      });
      setNote("");
      await load();
      onChanged();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={f ? f.advisory : "Finding"} onClose={onClose} wide>
      <ErrorBox error={error} />
      {f && (
        <div className="finding-detail">
          <p>
            <Badge tone={severityTone[f.severity]}>{f.severity}</Badge>{" "}
            {f.score > 0 && <span className="muted">CVSS {f.score}</span>}{" "}
            {f.resolvedAt && <Badge tone="good">Resolved</Badge>}{" "}
            {f.disputed && <Badge>Disputed</Badge>}
          </p>
          {f.title && <p>{f.title}</p>}
          {f.aliases.length > 0 && (
            <p className="muted">
              Also known as <span className="mono">{f.aliases.join(", ")}</span>
            </p>
          )}
          {f.uncertain && (
            <div className="notice" role="note">
              <strong>Uncertain:</strong> {f.uncertain}.
            </div>
          )}
          {f.disputed && (
            <div className="notice" role="note">
              <strong>Disputed:</strong> {f.disputeNote}
            </div>
          )}
          <dl className="finding-facts">
            <dt>Package</dt>
            <dd>
              <span className="mono">
                {f.package} {f.installed}
              </span>
              {f.purl && <small className="mono muted">{f.purl}</small>}
            </dd>
            <dt>Fixed in</dt>
            <dd>
              {f.fixed ? (
                <span className="mono">{f.fixed}</span>
              ) : (
                <span className="muted">
                  No fixed version ({f.status.replaceAll("_", " ")})
                </span>
              )}
            </dd>
            <dt>Advisory source</dt>
            <dd>
              {f.sourceUrl ? (
                <a href={f.sourceUrl} target="_blank" rel="noreferrer">
                  {f.source}
                </a>
              ) : (
                f.source || "—"
              )}
              {f.url && (
                <>
                  {" · "}
                  <a href={f.url} target="_blank" rel="noreferrer">
                    Advisory
                  </a>
                </>
              )}
            </dd>
            <dt>In</dt>
            <dd>
              {kinds[f.artifact.kind as keyof typeof kinds]} {f.artifact.name}
              {f.artifact.platform &&
                f.artifact.platform !== "host" &&
                ` (${f.artifact.platform})`}
              {f.artifact.os && ` · ${f.artifact.os}`}
              <Resources items={f.resources} />
            </dd>
            <dt>Seen</dt>
            <dd>
              First {date(f.firstSeen)} · last {date(f.lastSeen)}
            </dd>
          </dl>
          <h4>Evidence</h4>
          <ul className="plain-list" aria-label="Evidence">
            {Object.entries(f.evidence).map(([scanner, e]) => (
              <li key={scanner}>
                <strong>
                  {scanner} {e.version}
                </strong>{" "}
                <small className="muted">
                  {e.adapter} · advisory database of {date(e.db?.updatedAt)} ·
                  reported {e.status.replaceAll("_", " ")}
                  {e.fixed && `, fixed in ${e.fixed}`} · {e.source} ·{" "}
                  {date(e.seenAt)}
                </small>
              </li>
            ))}
          </ul>
          <h4>History</h4>
          <ol className="plain-list" aria-label="History">
            {f.events.map((e, i) => (
              <li key={i}>
                <Badge>{e.kind}</Badge> <small>{date(e.at)}</small>{" "}
                <small className="muted">
                  {e.detail}
                  {e.actor && ` · ${e.actor}`}
                </small>
              </li>
            ))}
          </ol>
          {admin && (
            <div className="form-actions dispute">
              {f.disputed ? (
                <button disabled={busy} onClick={() => void dispute(false)}>
                  Withdraw dispute
                </button>
              ) : (
                <>
                  <input
                    aria-label="Dispute note"
                    placeholder="Why this does not apply"
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                  />
                  <button
                    disabled={busy || !note.trim()}
                    onClick={() => void dispute(true)}
                  >
                    Dispute
                  </button>
                </>
              )}
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}

function Findings({
  admin,
  environments,
  version,
}: {
  admin: boolean;
  environments: Environment[];
  version: number;
}) {
  const [state, setState] = useState("open"),
    [severity, setSeverity] = useState(""),
    [environment, setEnvironment] = useState(""),
    [fixable, setFixable] = useState(false),
    [query, setQuery] = useState(""),
    [items, setItems] = useState<Finding[] | null>(null),
    [total, setTotal] = useState(0),
    [open, setOpen] = useState(""),
    [error, setError] = useState("");
  async function load(offset = 0) {
    const params = new URLSearchParams({ state, offset: String(offset) });
    if (severity) params.set("severity", severity);
    if (environment) params.set("environment", environment);
    if (fixable) params.set("fixable", "true");
    if (query.trim()) params.set("q", query.trim());
    try {
      const page = await api<{ items: Finding[]; total: number }>(
        "/vulnerabilities/findings?" + params,
      );
      setItems(offset ? [...(items ?? []), ...page.items] : page.items);
      setTotal(page.total);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    const t = setTimeout(() => void load(), 200);
    return () => clearTimeout(t);
  }, [state, severity, environment, fixable, query, version]);
  return (
    <>
      <div className="toolbar findings-toolbar">
        <select
          aria-label="Findings to show"
          value={state}
          onChange={(e) => setState(e.target.value)}
        >
          <option value="open">Open</option>
          <option value="uncertain">Uncertain</option>
          <option value="disputed">Disputed</option>
          <option value="resolved">Resolved</option>
          <option value="all">All</option>
        </select>
        <select
          aria-label="Severity"
          value={severity}
          onChange={(e) => setSeverity(e.target.value)}
        >
          <option value="">Any severity</option>
          {severities.map((s) => (
            <option key={s} value={s}>
              {s[0] + s.slice(1).toLowerCase()}
            </option>
          ))}
        </select>
        <select
          aria-label="Server"
          value={environment}
          onChange={(e) => setEnvironment(e.target.value)}
        >
          <option value="">Every server</option>
          {environments
            .filter((e) => e.kind === "docker")
            .map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
        </select>
        <input
          aria-label="Search findings"
          placeholder="CVE, package or image"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <label className="check">
          <input
            type="checkbox"
            checked={fixable}
            onChange={(e) => setFixable(e.target.checked)}
          />
          Fix available
        </label>
      </div>
      <ErrorBox error={error} />
      {items?.length === 0 && (
        <Empty title="No findings">
          {state === "open"
            ? "Nothing open matches. A finding shows here once a scan matches an advisory."
            : "Nothing matches these filters."}
        </Empty>
      )}
      {items && items.length > 0 && (
        <>
          <div className="table-wrap">
            <table aria-label="Findings">
              <thead>
                <tr>
                  <th>ADVISORY</th>
                  <th>PACKAGE</th>
                  <th>SEVERITY</th>
                  <th>AFFECTED</th>
                  <th>STATE</th>
                </tr>
              </thead>
              <tbody>
                {items.map((f) => (
                  <tr key={f.id}>
                    <td>
                      <button
                        className="link-button mono"
                        aria-label={`Details of ${f.advisory} in ${f.package} on ${f.artifact.name}`}
                        onClick={() => setOpen(f.id)}
                      >
                        {f.advisory}
                      </button>
                      {f.aliases.length > 0 && (
                        <small className="mono">{f.aliases.join(", ")}</small>
                      )}
                      {f.title && <small>{f.title}</small>}
                    </td>
                    <td>
                      <span className="mono">{f.package}</span>
                      <small className="mono">
                        {f.installed} →{" "}
                        {f.fixed || (
                          <span className="muted">
                            no fix ({f.status.replaceAll("_", " ")})
                          </span>
                        )}
                      </small>
                    </td>
                    <td>
                      <Badge tone={severityTone[f.severity]}>
                        {f.severity}
                      </Badge>
                      {f.score > 0 && <small>{f.score}</small>}
                    </td>
                    <td>
                      <strong>{f.artifact.name}</strong>
                      <Resources items={f.resources} />
                    </td>
                    <td>
                      {f.resolvedAt ? (
                        <Badge tone="good">Resolved</Badge>
                      ) : f.disputed ? (
                        <Badge>Disputed</Badge>
                      ) : (
                        <Badge tone="warn">Open</Badge>
                      )}
                      {f.uncertain && (
                        <span title={f.uncertain}>
                          <Badge tone="warn">Uncertain</Badge>
                        </span>
                      )}
                      <small>
                        Since {new Date(f.firstSeen).toLocaleDateString()}
                      </small>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="toolbar">
            <span className="muted">
              Showing {items.length} of {total}
            </span>
            {items.length < total && (
              <button onClick={() => void load(items.length)}>Show more</button>
            )}
          </div>
        </>
      )}
      {open && (
        <FindingDialog
          id={open}
          admin={admin}
          onClose={() => setOpen("")}
          onChanged={() => void load()}
        />
      )}
    </>
  );
}

function Artifacts({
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
        <span className="muted">
          SBOMs are kept once per image ID and platform, and per server, so new
          advisories are matched without exporting images again.
        </span>
        {admin && (
          <button onClick={() => setImporting(true)}>
            <FileUp size={17} />
            Import SBOM
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {data.artifacts.length === 0 ? (
        <Empty title="No SBOMs yet">
          Scan a server to make SBOMs of its images and packages, or import one.
        </Empty>
      ) : (
        <div className="table-wrap">
          <table aria-label="SBOMs">
            <thead>
              <tr>
                <th>SBOM</th>
                <th>COVERAGE</th>
                <th>OPEN</th>
                <th>LAST SCAN</th>
                <th>USED BY</th>
                <th>ACTIONS</th>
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
        </div>
      )}
      {importing && (
        <Modal title="Import SBOM" onClose={() => setImporting(false)} wide>
          <form onSubmit={upload}>
            <Field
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
                Import and scan
              </button>
            </div>
          </form>
        </Modal>
      )}
      {remove && (
        <Modal title="Delete SBOM?" onClose={() => setRemove(null)}>
          <p>
            The SBOM of <strong>{remove.name}</strong> is deleted with its
            findings and their history. An image or server still in use gets a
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

function AdvisoryData({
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
        <h3>Advisory database</h3>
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
              Refresh now
            </button>
            <button disabled={busy} onClick={() => file.current?.click()}>
              <FileUp size={16} />
              Upload database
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
        <p className="muted">
          Offline: download <code>db.tar.gz</code> of{" "}
          <code>ghcr.io/aquasecurity/trivy-db:2</code> elsewhere (with{" "}
          <code>oras pull</code>) and upload it here.
        </p>
      </section>
      {admin && (
        <section className="panel">
          <h3>Settings</h3>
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
              Scan servers when their images change (pulls, deployments, builds)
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
                <option value="images">Every image on the server</option>
              </select>
            </Field>
            <Field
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
                Save settings
              </button>
            </div>
          </form>
        </section>
      )}
    </div>
  );
}

type Tab = "findings" | "sboms" | "database";

// Vulnerabilities shows known vulnerabilities in the images servers run and
// in their packages, with the evidence behind each finding.
export default function Vulnerabilities({
  admin,
  environments,
}: {
  admin: boolean;
  environments: Environment[];
}) {
  const [data, setData] = useState<Overview | null>(null),
    [tab, setTab] = useState<Tab>("findings"),
    [job, setJob] = useState(""),
    [scanning, setScanning] = useState(false),
    [target, setTarget] = useState(""),
    [host, setHost] = useState(false),
    [version, setVersion] = useState(0),
    [error, setError] = useState("");
  const servers = environments.filter((e) => e.kind === "docker");
  async function load() {
    try {
      setData(await api<Overview>("/vulnerabilities"));
      setVersion((v) => v + 1);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function scan(e: FormEvent) {
    e.preventDefault();
    try {
      const j = await api<Job>("/vulnerabilities/scan", "POST", {
        environmentId: target || servers[0]?.id,
        host,
      });
      setScanning(false);
      setJob(j.id);
    } catch (err) {
      setError(message(err));
    }
  }
  const d = data?.database;
  const unsupported =
    data?.artifacts.filter((a) => a.coverage === "unsupported").length ?? 0;
  return (
    <>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      <SectionTitle
        eyebrow="KNOW YOUR EXPOSURE"
        title="Vulnerabilities"
        description="Known vulnerabilities in the images your servers run and in their packages, from SBOMs matched against advisory data."
        action={
          admin && (
            <button
              className="primary"
              disabled={!servers.length}
              onClick={() => setScanning(true)}
            >
              <ScanSearch size={17} />
              Scan a server
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {d && !d.installed && (
        <div className="error" role="alert">
          No scanner: {d.error}
        </div>
      )}
      {d?.installed && !d.db && (
        <div className="error" role="alert">
          No advisory data yet: scans cannot match SBOMs until the database is
          downloaded or uploaded. Results are not "no findings".
        </div>
      )}
      {d?.db && d.stale && (
        <div className="notice" role="note">
          The advisory database is from {date(d.db.updatedAt)}, older than{" "}
          {data?.settings.maxAgeHours} hours: recent advisories are missing.
        </div>
      )}
      {unsupported > 0 && (
        <div className="notice" role="note">
          {unsupported} SBOM{unsupported === 1 ? " was" : "s were"} not checked:
          the scanner does not support what they contain. See SBOMs.
        </div>
      )}
      {data && (
        <>
          <section className="update-summary" aria-label="Open findings">
            {severities.slice(0, 4).map((s) => (
              <div key={s}>
                <span>{s[0] + s.slice(1).toLowerCase()}</span>
                <strong>{data.open[s] ?? 0}</strong>
                <small>open</small>
              </div>
            ))}
            <div>
              <span>Needs review</span>
              <strong>{data.uncertain}</strong>
              <small>uncertain · {data.disputed} disputed</small>
            </div>
          </section>
          <div className="host-tabs" role="tablist">
            {(
              [
                ["findings", "Findings"],
                ["sboms", `SBOMs (${data.artifacts.length})`],
                ["database", "Advisory data"],
              ] as [Tab, string][]
            ).map(([id, label]) => (
              <button
                key={id}
                role="tab"
                aria-selected={tab === id}
                className={tab === id ? "active" : ""}
                onClick={() => setTab(id)}
              >
                {label}
              </button>
            ))}
          </div>
          {tab === "findings" && (
            <Findings
              admin={admin}
              environments={environments}
              version={version}
            />
          )}
          {tab === "sboms" && (
            <Artifacts
              data={data}
              admin={admin}
              onJob={setJob}
              onChanged={() => void load()}
            />
          )}
          {tab === "database" && (
            <AdvisoryData
              data={data}
              admin={admin}
              onJob={setJob}
              onChanged={() => void load()}
            />
          )}
        </>
      )}
      {scanning && (
        <Modal title="Scan a server" onClose={() => setScanning(false)}>
          <form onSubmit={scan}>
            <Field
              label="Server"
              hint="Images are exported once per image ID to make their SBOM; later scans reuse it."
            >
              <select
                value={target || servers[0]?.id}
                onChange={(e) => setTarget(e.target.value)}
              >
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={host}
                onChange={(e) => setHost(e.target.checked)}
              />
              Require the server's own packages (needs its agent with
              -host-root; agent servers include them when they can)
            </label>
            <div className="form-actions">
              <button type="button" onClick={() => setScanning(false)}>
                Cancel
              </button>
              <button className="primary">
                <ShieldAlert size={16} />
                Scan
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
