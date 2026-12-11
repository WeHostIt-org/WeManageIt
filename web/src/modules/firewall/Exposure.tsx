// Firewall › Exposure (FW4, docs/FIREWALL.md#exposure): findings, the map
// of what each Server exposes (declared against observed) with a table
// alternative, verified addresses, DNS records, expected ports and the
// external scan. Changes nothing on any Server; the scan only connects.
import { useCallback, useEffect, useMemo, useState } from "react";
import { Plus, RefreshCw, Trash2 } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import GraphView from "../../components/graph/GraphView";
import { api, message, type User } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import {
  confirmMatches,
  exposureGraph,
  findingKinds,
  findingStatusText,
  holdUntil,
  parsePorts,
  portStatusText,
  portStatusTone,
  proofText,
  scanStateText,
  type ExpectedPort,
  type ExposureServer,
  type ExposureView,
  type Finding,
  type ScanPlan,
  type ScanRun,
} from "./model";

const severityTone = { high: "bad", medium: "warn", low: "neutral" } as const;
const severityText = { high: "High", medium: "Medium", low: "Low" };

function FindingDialog({
  finding,
  mode,
  user,
  onClose,
  onSaved,
}: {
  finding: Finding;
  mode: "acknowledged" | "suppressed" | "open" | "owner";
  user: User;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [days, setDays] = useState(mode === "suppressed" ? 30 : 0),
    [note, setNote] = useState(finding.note),
    [owner, setOwner] = useState(finding.ownerId),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const status = mode === "owner" ? finding.status : mode;
  const title = {
    acknowledged: "Acknowledge Finding",
    suppressed: "Suppress Finding",
    open: "Reopen Finding",
    owner: "Change Owner",
  }[mode];
  async function save() {
    setBusy(true);
    try {
      await api<Finding>(`/firewall/exposure/findings/${finding.id}`, "PUT", {
        status,
        until:
          mode === "owner"
            ? finding.until
            : status === "open" || days === 0
              ? null
              : holdUntil(days),
        ownerId: owner,
        note: note.trim(),
        version: finding.version,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <ErrorBox error={error} />
      <p>
        <strong>{finding.title}</strong> on {finding.server}: {finding.detail}
      </p>
      {(mode === "acknowledged" || mode === "suppressed") && (
        <Field
          label="Until"
          hint={
            mode === "suppressed"
              ? "Suppressed findings open again on this date. At most a year."
              : "Optional. An acknowledged finding with an end date opens again then."
          }
          keepHint
        >
          <select
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          >
            {mode === "acknowledged" && <option value={0}>No End Date</option>}
            <option value={7}>7 Days</option>
            <option value={30}>30 Days</option>
            <option value={90}>90 Days</option>
            <option value={365}>1 Year</option>
          </select>
        </Field>
      )}
      <Field label="Owner">
        <select value={owner} onChange={(e) => setOwner(e.target.value)}>
          <option value="">No Owner</option>
          {finding.ownerId && finding.ownerId !== user.id && (
            <option value={finding.ownerId}>{finding.ownerName}</option>
          )}
          <option value={user.id}>Me ({user.username})</option>
        </select>
      </Field>
      <Field label="Note" hint="Optional. Up to 1,000 characters." keepHint>
        <textarea
          rows={3}
          maxLength={1000}
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || (mode === "suppressed" && days === 0)}
          onClick={() => void save()}
        >
          {busy ? "Saving…" : title}
        </button>
      </div>
    </Modal>
  );
}

function ExpectedDialog({
  server,
  onClose,
  onSaved,
}: {
  server: ExposureServer;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [ports, setPorts] = useState<ExpectedPort[] | null>(null),
    [version, setVersion] = useState(0),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<{ ports: ExpectedPort[]; version: number }>(
      `/environments/${server.environmentId}/firewall/expected`,
    )
      .then((e) => {
        setPorts(e.ports);
        setVersion(e.version);
      })
      .catch((e) => setError(message(e)));
  }, [server.environmentId]);
  const bad = (ports ?? []).some(
    (p) => !Number.isInteger(p.port) || p.port < 1 || p.port > 65535,
  );
  const set = (i: number, p: Partial<ExpectedPort>) =>
    setPorts((cur) =>
      (cur ?? []).map((x, j) => (j === i ? { ...x, ...p } : x)),
    );
  async function save() {
    if (!ports) return;
    const ok = await confirmAction({
      title: `Save Expected Ports on “${server.name}”?`,
      body:
        (ports.length
          ? "Expected: " +
            ports.map((p) => `${p.port}/${p.proto}`).join(", ") +
            "."
          : "No port is expected.") +
        " Findings are checked again at once. Nothing changes on the Server.",
      confirmLabel: "Save Expected Ports",
    });
    if (!ok) return;
    setBusy(true);
    try {
      await api(
        `/environments/${server.environmentId}/firewall/expected`,
        "PUT",
        {
          ports,
          version,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Expected Ports on ${server.name}`} onClose={onClose} medium>
      <ErrorBox error={error} />
      <p className="help-text">
        Ports this Server is meant to expose. A port listening on every address,
        published or open from outside that is not here becomes a finding.
      </p>
      {!ports ? (
        !error && <LoadingPlaceholder label="Loading…" kind="card" />
      ) : (
        <>
          {ports.length === 0 && (
            <p className="panel-note">No port is expected yet.</p>
          )}
          {ports.map((p, i) => (
            <div className="form-grid" key={i}>
              <Field label="Protocol">
                <select
                  value={p.proto}
                  onChange={(e) => set(i, { proto: e.target.value })}
                >
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                </select>
              </Field>
              <Field
                label="Port"
                error={
                  Number.isInteger(p.port) && p.port >= 1 && p.port <= 65535
                    ? ""
                    : "Use 1 to 65535."
                }
              >
                <input
                  type="number"
                  min={1}
                  max={65535}
                  value={p.port || ""}
                  onChange={(e) => set(i, { port: Number(e.target.value) })}
                />
              </Field>
              <Field label="Note">
                <input
                  maxLength={200}
                  value={p.note}
                  onChange={(e) => set(i, { note: e.target.value })}
                />
              </Field>
              <button
                type="button"
                className="icon-button"
                aria-label={`Remove port ${p.port}/${p.proto}`}
                onClick={() => setPorts(ports.filter((_, j) => j !== i))}
              >
                <Trash2 size={16} aria-hidden="true" />
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setPorts([...ports, { proto: "tcp", port: 0, note: "" }])
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Port
          </button>
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || !ports || bad}
          onClick={() => void save()}
        >
          {busy ? "Saving…" : "Review and Save"}
        </button>
      </div>
    </Modal>
  );
}

function ScanDialog({
  view,
  onClose,
  onStarted,
}: {
  view: ExposureView;
  onClose: () => void;
  onStarted: () => void;
}) {
  const candidates = view.servers.filter(
    (s) => s.addresses.length > 0 && s.environmentId !== view.scans.vantage,
  );
  const [chosen, setChosen] = useState<string[]>(
    candidates.length === 1 ? [candidates[0].environmentId] : [],
  );
  const [profile, setProfile] = useState("common"),
    [custom, setCustom] = useState(""),
    [banners, setBanners] = useState(true),
    [tls, setTls] = useState(true),
    [plan, setPlan] = useState<ScanPlan | null>(null),
    [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const parsed = parsePorts(custom);
  const body = () => ({
    environmentIds: chosen,
    profile,
    ports: profile === "custom" ? parsed.ports : [],
    banners,
    tls,
  });
  async function preview() {
    setBusy(true);
    setError("");
    try {
      setPlan(
        await api<ScanPlan>("/firewall/exposure/scans/preview", "POST", body()),
      );
      setTyped("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function start() {
    if (!plan) return;
    setBusy(true);
    setError("");
    try {
      await api<ScanRun>("/firewall/exposure/scans", "POST", {
        ...body(),
        digest: plan.digest,
        confirm: typed.split(/[\s,]+/).filter(Boolean),
      });
      onStarted();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const toggle = (id: string, on: boolean) =>
    setChosen((c) => (on ? [...c, id] : c.filter((x) => x !== id)));
  return (
    <Modal title="Scan From Outside" onClose={onClose} wide>
      <ErrorBox error={error} />
      <p className="help-text">
        {view.scans.vantageName || "The vantage point"} connects to the ports of
        the public addresses WeManageIt verified as these Servers' own. Nothing
        else is sent, and no typed address or name is ever a target.
      </p>
      {!view.scans.vantageScanner && (
        <p className="notice warning" role="note">
          {view.scans.vantageName}'s agent does not run with -exposure-scanner,
          so it will refuse the scan.
        </p>
      )}
      {!plan ? (
        <>
          <fieldset>
            <legend>Servers</legend>
            {candidates.length === 0 && (
              <p className="panel-note">
                No Server has a verified public address yet.
              </p>
            )}
            {candidates.map((s) => (
              <label className="check" key={s.environmentId}>
                <input
                  type="checkbox"
                  checked={chosen.includes(s.environmentId)}
                  onChange={(e) => toggle(s.environmentId, e.target.checked)}
                />{" "}
                {s.name}{" "}
                <small className="help-text">
                  {s.addresses.map((a) => a.address).join(", ")}
                </small>
              </label>
            ))}
          </fieldset>
          <fieldset>
            <legend>Ports</legend>
            {[
              ["common", "Common", "48 well-known ports."],
              [
                "observed",
                "Observed",
                "What each Server listens on, publishes or expects.",
              ],
              ["custom", "Custom", "Up to 1,024 ports."],
            ].map(([id, label, hint]) => (
              <label className="check" key={id}>
                <input
                  type="radio"
                  name="scan-profile"
                  checked={profile === id}
                  onChange={() => setProfile(id)}
                />{" "}
                {label} <small className="help-text">{hint}</small>
              </label>
            ))}
            {profile === "custom" && (
              <Field
                label="Ports"
                hint="Numbers and ranges, such as 22, 443, 8000-8010."
                keepHint
                error={custom && parsed.error}
              >
                <input
                  value={custom}
                  onChange={(e) => setCustom(e.target.value)}
                />
              </Field>
            )}
          </fieldset>
          <label className="check">
            <input
              type="checkbox"
              checked={banners}
              onChange={(e) => setBanners(e.target.checked)}
            />{" "}
            Read Banners
            <small className="help-text">
              Keep the first line a service sends, up to 256 characters.
            </small>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={tls}
              onChange={(e) => setTls(e.target.checked)}
            />{" "}
            Read Certificates
            <small className="help-text">
              Complete a TLS handshake on TLS ports to read the certificate.
            </small>
          </label>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={
                busy ||
                chosen.length === 0 ||
                (profile === "custom" &&
                  (!parsed.ports.length || !!parsed.error))
              }
              onClick={() => void preview()}
            >
              {busy ? "Checking…" : "Preview"}
            </button>
          </div>
        </>
      ) : (
        <>
          <MetricStrip
            label="Scan preview"
            items={[
              { label: "Addresses", value: plan.targets.length },
              { label: "Ports in All", value: plan.portCount },
              { label: "About", value: `${plan.seconds} s` },
              {
                label: "Approval",
                value: plan.needsApproval ? "Needed" : "Not Needed",
              },
            ]}
          />
          {plan.notes.map((n) => (
            <p className="notice warning" role="note" key={n}>
              {n}
            </p>
          ))}
          <div className="table-scroll">
            <table aria-label="Addresses to scan">
              <thead>
                <tr>
                  <th>SERVER</th>
                  <th>ADDRESS</th>
                  <th>PROVEN BY</th>
                  <th>PORTS</th>
                  <th>TLS NAMES</th>
                </tr>
              </thead>
              <tbody>
                {plan.targets.map((t) => (
                  <tr key={t.address}>
                    <td>{t.server}</td>
                    <td className="nowrap">
                      <code>{t.address}</code>
                    </td>
                    <td>{t.proofs.map(proofText).join("; ")}</td>
                    <td>{t.ports.length}</td>
                    <td>{t.names.join(", ") || "-"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {plan.refused.length > 0 && (
            <>
              <h3>Not Scanned</h3>
              <ul className="plain-list">
                {plan.refused.map((r, i) => (
                  <li key={i}>
                    {r.server || r.environmentId}
                    {r.address ? ` ${r.address}` : ""}: {r.reason}
                  </li>
                ))}
              </ul>
            </>
          )}
          {plan.targets.length > 0 && (
            <Field
              label="Type Every Address to Confirm"
              hint={plan.targets.map((t) => t.address).join(", ")}
              keepHint
            >
              <input
                value={typed}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => setTyped(e.target.value)}
              />
            </Field>
          )}
          <p className="help-text">
            Starting asks you to sign in again and checks the change calendar.
            {plan.needsApproval
              ? " The scan then waits for approval."
              : " The scan then starts at once."}{" "}
            At most {plan.rate} connections a second, {plan.concurrency} at
            once.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setPlan(null)}>
              Back
            </button>
            <button
              type="button"
              className="primary"
              disabled={
                busy || !plan.targets.length || !confirmMatches(typed, plan)
              }
              onClick={() => void start()}
            >
              {busy ? "Starting…" : "Start Scan"}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

function ScanResults({ id, onClose }: { id: string; onClose: () => void }) {
  const [run, setRun] = useState<ScanRun | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setRun(await api<ScanRun>(`/firewall/exposure/scans/${id}`));
    } catch (e) {
      setError(message(e));
    }
  }, [id]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/exposure"], load);
  return (
    <Modal title="Scan Results" onClose={onClose} wide>
      <ErrorBox error={error} />
      {!run ? (
        !error && <LoadingPlaceholder label="Loading…" kind="card" />
      ) : (
        <>
          <p>
            {scanStateText(run.state)} from {run.vantageName}
            {run.source ? ` (${run.source})` : ""}.{" "}
            {run.message && <span>{run.message}</span>}
          </p>
          {!run.results?.length ? (
            <p className="panel-note">No results yet.</p>
          ) : (
            <div className="table-scroll">
              <table aria-label="Scan results">
                <thead>
                  <tr>
                    <th>ADDRESS</th>
                    <th>PORT</th>
                    <th>STATE</th>
                    <th>BANNER</th>
                    <th>TLS</th>
                  </tr>
                </thead>
                <tbody>
                  {run.results.map((r) => (
                    <tr key={r.address + ":" + r.port}>
                      <td className="nowrap">
                        <code>{r.address}</code>
                      </td>
                      <td>{r.port}</td>
                      <td>
                        <Status tone={r.state === "open" ? "warn" : "neutral"}>
                          {r.state === "open"
                            ? "Open"
                            : r.state === "closed"
                              ? "Closed"
                              : "Filtered"}
                        </Status>
                      </td>
                      <td>{r.banner ? <code>{r.banner}</code> : "-"}</td>
                      <td>
                        {r.tls
                          ? r.tls.error ||
                            `${r.tls.subject || r.tls.name}, until ${formatDate(r.tls.notAfter)}${r.tls.trusted ? "" : ` (${r.tls.problem || "not trusted"})`}`
                          : "-"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </Modal>
  );
}

export function ExposureTab({ user }: { user: User }) {
  const [view, setView] = useState<ExposureView | null>(null),
    [findings, setFindings] = useState<Finding[]>([]),
    [scans, setScans] = useState<ScanRun[]>([]),
    [status, setStatus] = useState("active"),
    [server, setServer] = useState(""),
    [shape, setShape] = useState<"map" | "table">("table"),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [dialog, setDialog] = useState<
      | {
          kind: "finding";
          finding: Finding;
          mode: "acknowledged" | "suppressed" | "open" | "owner";
        }
      | { kind: "expected"; server: ExposureServer }
      | { kind: "scan" }
      | { kind: "results"; id: string }
      | null
    >(null),
    [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    try {
      const q = new URLSearchParams();
      if (status !== "all") q.set("status", status);
      if (server) q.set("server", server);
      const [v, f, s] = await Promise.all([
        api<ExposureView>("/firewall/exposure"),
        api<Finding[]>("/firewall/exposure/findings?" + q.toString()),
        api<ScanRun[]>("/firewall/exposure/scans"),
      ]);
      setView(v);
      setFindings(f);
      setScans(s);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [status, server]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/exposure"], load);
  const graph = useMemo(
    () => (view ? exposureGraph(view, server) : { nodes: [], edges: [] }),
    [view, server],
  );
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the exposure map…" kind="overview" />
    );
  const servers = view.servers.filter(
    (s) => !server || s.environmentId === server,
  );
  const ports = servers.flatMap((s) => s.ports.map((p) => ({ s, p })));
  const observedOnly = ports.filter(
    ({ p }) => p.status === "observed" && p.exposed,
  ).length;
  const addresses = servers.flatMap((s) => s.addresses.map((a) => ({ s, a })));
  async function refresh(s: ExposureServer) {
    setBusy(true);
    try {
      await api(
        `/environments/${s.environmentId}/firewall/exposure/refresh`,
        "POST",
      );
      await load();
      setNotice(`${s.name} read again.`);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function stop(run: ScanRun) {
    const ok = await confirmAction({
      title: "Stop This Scan?",
      body: `The scan of ${run.targets.map((t) => t.address).join(", ")} stops within about 5 seconds. What it found so far is kept.`,
      confirmLabel: "Stop Scan",
      danger: true,
    });
    if (!ok) return;
    try {
      await api(`/firewall/exposure/scans/${run.id}/stop`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const saved = (text: string) => {
    setDialog(null);
    setNotice(text);
    void load();
  };
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <MetricStrip
        label="Exposure"
        items={[
          { label: "Servers", value: view.servers.length },
          { label: "Open Findings", value: view.open },
          { label: "High", value: view.high },
          { label: "Verified Addresses", value: addresses.length },
          { label: "Exposed, Not Declared", value: observedOnly },
        ]}
      />
      {view.servers.length === 0 ? (
        <Empty title="No Servers to Map Yet">
          Exposure needs agent-managed Servers with host management on. Their
          listening ports and addresses appear here after the next read.
        </Empty>
      ) : (
        <>
          <div className="toolbar">
            <Field label="Server">
              <select
                value={server}
                onChange={(e) => setServer(e.target.value)}
              >
                <option value="">All Servers</option>
                {view.servers.map((s) => (
                  <option key={s.environmentId} value={s.environmentId}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <Panel
            title="Findings"
            action={
              <Field label="Show">
                <select
                  value={status}
                  onChange={(e) => setStatus(e.target.value)}
                >
                  <option value="active">Not Resolved</option>
                  <option value="open">Open</option>
                  <option value="acknowledged">Acknowledged</option>
                  <option value="suppressed">Suppressed</option>
                  <option value="resolved">Resolved</option>
                  <option value="all">All</option>
                </select>
              </Field>
            }
          >
            {findings.length === 0 ? (
              <p className="panel-note">
                No findings. Every exposed port is declared, nothing bypasses
                the proxy, and no DNS record reveals an origin.
              </p>
            ) : (
              <div className="table-scroll">
                <table aria-label="Exposure findings">
                  <thead>
                    <tr>
                      <th>SEVERITY</th>
                      <th>FINDING</th>
                      <th>SERVER</th>
                      <th>STATUS</th>
                      <th>OWNER</th>
                      <th>SEEN</th>
                      <th>
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {findings.map((f) => (
                      <tr key={f.id}>
                        <td>
                          <Status tone={severityTone[f.severity]}>
                            {severityText[f.severity]}
                          </Status>
                        </td>
                        <td>
                          <strong>{f.title}</strong>{" "}
                          <small className="help-text">
                            {findingKinds[f.kind] ?? f.kind}: {f.key}
                          </small>
                          <div>{f.detail}</div>
                          {f.note && <small>Note: {f.note}</small>}
                        </td>
                        <td>{f.server}</td>
                        <td>
                          {findingStatusText(f.status)}
                          {f.until && (
                            <small className="help-text">
                              {" "}
                              until {formatDateTime(f.until)}
                            </small>
                          )}
                        </td>
                        <td>{f.ownerName || "-"}</td>
                        <td>
                          <Ago at={f.lastSeen} />
                        </td>
                        <td className="row-actions">
                          {f.mayChange && f.status !== "resolved" && (
                            <>
                              {f.status === "open" ? (
                                <>
                                  <button
                                    type="button"
                                    onClick={() =>
                                      setDialog({
                                        kind: "finding",
                                        finding: f,
                                        mode: "acknowledged",
                                      })
                                    }
                                  >
                                    Acknowledge
                                  </button>
                                  <button
                                    type="button"
                                    onClick={() =>
                                      setDialog({
                                        kind: "finding",
                                        finding: f,
                                        mode: "suppressed",
                                      })
                                    }
                                  >
                                    Suppress
                                  </button>
                                </>
                              ) : (
                                <button
                                  type="button"
                                  onClick={() =>
                                    setDialog({
                                      kind: "finding",
                                      finding: f,
                                      mode: "open",
                                    })
                                  }
                                >
                                  Reopen
                                </button>
                              )}
                              <button
                                type="button"
                                onClick={() =>
                                  setDialog({
                                    kind: "finding",
                                    finding: f,
                                    mode: "owner",
                                  })
                                }
                              >
                                Owner
                              </button>
                            </>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
          <Panel
            title="Exposure Map"
            meta={<Ago at={view.checkedAt} prefix="updated " />}
            action={
              <div className="segmented" role="group" aria-label="Show as">
                <button
                  type="button"
                  aria-pressed={shape === "table"}
                  onClick={() => setShape("table")}
                >
                  Table
                </button>
                <button
                  type="button"
                  aria-pressed={shape === "map"}
                  onClick={() => setShape("map")}
                >
                  Map
                </button>
              </div>
            }
          >
            <p className="help-text">
              Each port says whether it is Declared and Observed, Observed Only
              or Declared Only. Observed: listening on the Server, published by
              Docker or open from outside. Declared: expected, or the proxy's
              entry.
            </p>
            {shape === "map" ? (
              <GraphView
                nodes={graph.nodes}
                edges={graph.edges}
                label="Exposure map: Internet, DNS names, verified addresses, Servers, ports and containers"
                height={520}
              />
            ) : (
              servers.map((s) => (
                <section key={s.environmentId} aria-label={s.name}>
                  <h3>
                    {s.name}{" "}
                    {s.state !== "ok" && (
                      <Status tone="warn">
                        {s.message || "Cannot be read"}
                      </Status>
                    )}{" "}
                    {s.checkedAt && (
                      <small className="help-text">
                        <Ago at={s.checkedAt} prefix="read " />
                      </small>
                    )}
                  </h3>
                  <div className="form-actions">
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => void refresh(s)}
                    >
                      <RefreshCw size={16} aria-hidden="true" /> Read Now
                    </button>
                    {s.mayReview && (
                      <button
                        type="button"
                        onClick={() =>
                          setDialog({ kind: "expected", server: s })
                        }
                      >
                        Expected Ports
                      </button>
                    )}
                  </div>
                  {s.ports.length === 0 ? (
                    <p className="panel-note">No ports read yet.</p>
                  ) : (
                    <div className="table-scroll">
                      <table aria-label={`Ports on ${s.name}`}>
                        <thead>
                          <tr>
                            <th>PORT</th>
                            <th>BOUND TO</th>
                            <th>PROCESS</th>
                            <th>OBSERVED</th>
                            <th>DECLARED</th>
                            <th>STATUS</th>
                            <th>FROM OUTSIDE</th>
                          </tr>
                        </thead>
                        <tbody>
                          {s.ports.map((p) => (
                            <tr key={p.proto + p.port}>
                              <td>
                                {p.port}/{p.proto}
                              </td>
                              <td>{p.binds.join(", ") || "-"}</td>
                              <td>{p.container || p.process || "-"}</td>
                              <td>{p.observed.join(", ") || "-"}</td>
                              <td>{p.declared.join(", ") || "-"}</td>
                              <td>
                                <Status tone={portStatusTone(p.status)}>
                                  {portStatusText(p.status)}
                                </Status>
                              </td>
                              <td>
                                {p.scan
                                  ? ({
                                      open: "Open",
                                      closed: "Closed",
                                      filtered: "Filtered",
                                    }[p.scan] ?? p.scan)
                                  : "Not Scanned"}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                </section>
              ))
            )}
          </Panel>
          <Panel title="Verified Addresses">
            <p className="help-text">
              Public addresses WeManageIt holds as each Server's own: the agent
              connected to Core from it directly, or reports it on a network
              interface. Only these can be scanned.
            </p>
            {addresses.length === 0 ? (
              <p className="panel-note">
                No public address is verified yet. Private and internal
                addresses are never listed.
              </p>
            ) : (
              <div className="table-scroll">
                <table aria-label="Verified addresses">
                  <thead>
                    <tr>
                      <th>SERVER</th>
                      <th>ADDRESS</th>
                      <th>PROVEN BY</th>
                      <th>SEEN</th>
                    </tr>
                  </thead>
                  <tbody>
                    {addresses.map(({ s, a }) => (
                      <tr key={s.environmentId + a.address}>
                        <td>{s.name}</td>
                        <td className="nowrap">
                          <code>{a.address}</code>
                          {a.conflict && (
                            <Status tone="warn">
                              Also claimed by {a.conflict}
                            </Status>
                          )}
                        </td>
                        <td>
                          {a.proofs.map(proofText).join("; ")}
                          {a.interface ? ` (${a.interface})` : ""}
                        </td>
                        <td>
                          <Ago at={a.seen} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
          <Panel title="DNS Records">
            {view.dnsProblems.map((p) => (
              <p className="notice warning" role="note" key={p}>
                {p}
              </p>
            ))}
            {view.records.length === 0 ? (
              <p className="panel-note">
                No Cloudflare A or AAAA record points at these Servers. Records
                are read with a Cloudflare connection whose token has DNS Read.
              </p>
            ) : (
              <div className="table-scroll">
                <table aria-label="DNS records">
                  <thead>
                    <tr>
                      <th>NAME</th>
                      <th>TYPE</th>
                      <th>POINTS AT</th>
                      <th>CLOUDFLARE</th>
                      <th>SERVER</th>
                    </tr>
                  </thead>
                  <tbody>
                    {view.records
                      .filter((r) => !server || r.environmentId === server)
                      .map((r) => (
                        <tr key={r.name + r.type + r.content}>
                          <td>{r.name}</td>
                          <td>{r.type}</td>
                          <td>
                            <code>{r.content}</code>
                          </td>
                          <td>
                            <Status tone={r.proxied ? "good" : "neutral"}>
                              {r.proxied ? "Proxied" : "DNS Only"}
                            </Status>
                          </td>
                          <td>{r.server || "No Server"}</td>
                        </tr>
                      ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
        </>
      )}
      <Panel
        title="External Scans"
        action={
          view.scans.mayScan && (
            <button
              type="button"
              className="primary"
              disabled={view.scans.busy}
              onClick={() => setDialog({ kind: "scan" })}
            >
              Scan From Outside
            </button>
          )
        }
      >
        <p className="help-text">
          {view.scans.enabled
            ? `On. Scans run from ${view.scans.vantageName || "the vantage point"}, at most ${view.scans.rate} connections a second and ${view.scans.concurrency} at once.`
            : "Off. An administrator turns external scans on and chooses the vantage point in Settings."}
          {view.scans.busy &&
            " A scan is waiting or running; one runs at a time."}
        </p>
        {scans.length === 0 ? (
          <p className="panel-note">No scans yet.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="External scans">
              <thead>
                <tr>
                  <th>STARTED</th>
                  <th>STATE</th>
                  <th>ADDRESSES</th>
                  <th>PORTS</th>
                  <th>OPEN</th>
                  <th>BY</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {scans.map((r) => (
                  <tr key={r.id}>
                    <td>
                      <Ago at={r.createdAt} />
                    </td>
                    <td>
                      {scanStateText(r.state)}
                      {r.message && (
                        <small className="help-text"> {r.message}</small>
                      )}
                    </td>
                    <td>{r.targets.map((t) => t.address).join(", ")}</td>
                    <td>{r.portCount}</td>
                    <td>{r.open}</td>
                    <td>{r.requestedByName}</td>
                    <td className="row-actions">
                      <button
                        type="button"
                        onClick={() => setDialog({ kind: "results", id: r.id })}
                      >
                        Results
                      </button>
                      {r.mayStop && (
                        <button
                          type="button"
                          className="danger"
                          onClick={() => void stop(r)}
                        >
                          Stop
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {dialog?.kind === "finding" && (
        <FindingDialog
          finding={dialog.finding}
          mode={dialog.mode}
          user={user}
          onClose={() => setDialog(null)}
          onSaved={() => saved("Finding saved.")}
        />
      )}
      {dialog?.kind === "expected" && (
        <ExpectedDialog
          server={dialog.server}
          onClose={() => setDialog(null)}
          onSaved={() => saved("Expected ports saved.")}
        />
      )}
      {dialog?.kind === "scan" && (
        <ScanDialog
          view={view}
          onClose={() => setDialog(null)}
          onStarted={() => saved("Scan requested.")}
        />
      )}
      {dialog?.kind === "results" && (
        <ScanResults id={dialog.id} onClose={() => setDialog(null)} />
      )}
    </>
  );
}
