// Intrusion Detection tab (FW7, docs/FIREWALL.md#intrusion-detection): what
// the Suricata and Zeek add-ons see on each Server. They watch and block
// nothing. Rule sets change WeManageIt's own Suricata rule files through
// the guarded path: preview, names typed back, a recent sign-in, the change
// calendar, approval, and the agent's own rollback.
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Download, Pause, Play, Plus, RefreshCw, Trash2 } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime, formatFields, formatTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { MetricStrip, Panel, Status } from "../../components/workspace";
import BarChart from "../../components/BarChart";
import { CARDS_QUERY } from "../../lib/tableCards";
import { CollectDialog } from "./Proxy";
import { useLiveRead, useNow } from "./live";
import type { FirewallSettings } from "./model";
import { changeStateText, driftText, secondsLeft } from "./rulesets";
import {
  addressText,
  anomalyText,
  cappedText,
  emptyCustom,
  emptyIDSRuleset,
  engineText,
  firstRows,
  groupLabel,
  hostText,
  idsConfirmReady,
  idsGroups,
  idsProtocols,
  nextCustomSID,
  parseSIDs,
  severityText,
  type IDSAlert,
  type IDSAlertDetail,
  type IDSChange,
  type IDSChangePreview,
  type IDSHost,
  type IDSRuleSet,
  type IDSRuleset,
  type IDSView,
} from "./idsmodel";

const hourChoices = [
  [1, "Last Hour"],
  [24, "Last 24 Hours"],
  [168, "Last 7 Days"],
] as const;

// useNarrow follows whether tables show as cards (phones).
export function useNarrow() {
  const [narrow, setNarrow] = useState(
    () =>
      typeof window.matchMedia === "function" &&
      window.matchMedia(CARDS_QUERY).matches,
  );
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const m = window.matchMedia(CARDS_QUERY);
    const on = () => setNarrow(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return narrow;
}

// FirstRows renders a long table's first rows (5 on phones, 25 wider) with
// Show All for the rest, so the tab stays short where rows are cards.
export function FirstRows<T>({
  items,
  noun,
  children,
}: {
  items: T[];
  noun: string;
  children: (shown: T[]) => ReactNode;
}) {
  const first = firstRows(useNarrow());
  const [all, setAll] = useState(false);
  return (
    <>
      {children(all ? items : items.slice(0, first))}
      {items.length > first && (
        <div className="toolbar">
          <button
            type="button"
            aria-expanded={all}
            onClick={() => setAll((a) => !a)}
          >
            {all
              ? `Show the First ${first}`
              : `Show All ${items.length} ${noun}`}
          </button>
        </div>
      )}
    </>
  );
}

function Diff({ lines }: { lines: IDSChangePreview["diff"] }) {
  if (!lines.length) return <p className="panel-note">No difference.</p>;
  return (
    <pre
      className="diff-view"
      aria-label="Difference in WeManageIt's rule files"
      tabIndex={0}
    >
      {lines.map((l, i) => (
        <span
          key={i}
          className={
            l.op === "+" ? "diff-add" : l.op === "-" ? "diff-remove" : undefined
          }
        >
          {(l.op === "=" ? "  " : l.op + " ") + l.text}
        </span>
      ))}
    </pre>
  );
}

async function downloadPacket(a: IDSAlert) {
  const response = await fetch(`/api/firewall/ids/alerts/${a.id}/packet`, {
    credentials: "same-origin",
  });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || "Download failed");
  }
  const blob = await response.blob();
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = `alert-${a.sid}-${a.id.slice(0, 8)}.pcap`;
  link.click();
  URL.revokeObjectURL(url);
}

function AlertDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const [a, setA] = useState<IDSAlertDetail | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<IDSAlertDetail>(`/firewall/ids/alerts/${id}`)
      .then(setA)
      .catch((e: unknown) => setError(message(e)));
  }, [id]);
  const sev = a ? severityText(a.severity) : null;
  return (
    <Modal title="Intrusion Detection Alert" onClose={onClose} wide>
      <ErrorBox error={error} />
      {!a ? (
        !error && <LoadingPlaceholder label="Loading the alert…" kind="card" />
      ) : (
        <>
          <p>
            <strong>{a.signature}</strong>
          </p>
          <dl className="facts">
            <dt>Severity</dt>
            <dd>
              <Status tone={sev!.tone}>{sev!.text}</Status>
            </dd>
            <dt>When</dt>
            <dd>{formatDateTime(a.at)}</dd>
            <dt>Server</dt>
            <dd>{a.server}</dd>
            <dt>Signature</dt>
            <dd>
              {a.gid}:{a.sid}:{a.rev}
              {a.category && <div className="muted">{a.category}</div>}
            </dd>
            <dt>From</dt>
            <dd>
              <code>{addressText(a.srcIp, a.srcPort)}</code>
              {a.geo && (
                <div className="muted">
                  {a.geo}
                  {a.asOrg && `, ${a.asOrg}`}
                </div>
              )}
            </dd>
            <dt>To</dt>
            <dd>
              <code>{addressText(a.dstIp, a.dstPort)}</code>{" "}
              {a.proto.toUpperCase()}
              {a.appProto && ` (${a.appProto})`}
            </dd>
            {a.name && (
              <>
                <dt>Name</dt>
                <dd>{a.name}</dd>
              </>
            )}
            {(a.ja3 || a.ja4) && (
              <>
                <dt>TLS Fingerprint</dt>
                <dd>
                  <code>{a.ja4 || a.ja3}</code>
                </dd>
              </>
            )}
            {a.communityId && (
              <>
                <dt>Community ID</dt>
                <dd>
                  <code>{a.communityId}</code>
                </dd>
              </>
            )}
          </dl>
          {a.truncated && (
            <p className="help-text">
              The addresses are truncated: the alert is older than the
              full-address period.
            </p>
          )}
          <h3>Records Around It</h3>
          {a.records.length === 0 ? (
            <p className="panel-note">No DNS, TLS or HTTP records nearby.</p>
          ) : (
            <div className="table-scroll">
              <table aria-label="DNS, TLS and HTTP records around the alert">
                <thead>
                  <tr>
                    <th>When</th>
                    <th>Kind</th>
                    <th>Detail</th>
                  </tr>
                </thead>
                <tbody>
                  {a.records.map((r, i) => (
                    <tr key={i}>
                      <td className="nowrap">{formatDateTime(r.at)}</td>
                      <td>{r.kind.toUpperCase()}</td>
                      <td>
                        {r.name || "-"}
                        <div className="muted">
                          {r.kind === "dns"
                            ? [r.qtype, r.rcode].filter(Boolean).join(" ")
                            : r.kind === "http"
                              ? [r.method, r.status || ""].join(" ")
                              : r.ja4 || r.ja3}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Close
            </button>
            {a.hasPacket && a.mayEvidence && (
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() => {
                  setBusy(true);
                  setError("");
                  downloadPacket(a)
                    .catch((e: unknown) => setError(message(e)))
                    .finally(() => setBusy(false));
                }}
              >
                <Download size={16} aria-hidden="true" /> Download Packet
              </button>
            )}
          </div>
          {a.hasPacket && !a.mayEvidence && (
            <p className="help-text">
              A packet was kept. Downloading it needs the Intrusion Detection
              Evidence right.
            </p>
          )}
          {a.hasPacket && a.mayEvidence && (
            <p className="help-text">
              The download is a pcap file of {a.packetLength} bytes and is
              audited. Packets may hold payloads.
            </p>
          )}
        </>
      )}
    </Modal>
  );
}

function ChangeDialog({
  host,
  onClose,
  onDone,
}: {
  host: IDSHost;
  onClose: () => void;
  onDone: () => void;
}) {
  const [mode, setMode] = useState<"auto" | "manual">("auto"),
    [windowSeconds, setWindowSeconds] = useState(0),
    [updateSources, setUpdateSources] = useState(false),
    [preview, setPreview] = useState<IDSChangePreview | null>(null),
    [server, setServer] = useState(""),
    [ruleSet, setRuleSet] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const body = () => ({ confirmMode: mode, windowSeconds, updateSources });
  async function check() {
    setBusy(true);
    setError("");
    try {
      setPreview(
        await api<IDSChangePreview>(
          `/environments/${host.environmentId}/firewall/ids/changes/preview`,
          "POST",
          body(),
        ),
      );
      setServer("");
      setRuleSet("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function apply() {
    if (!preview) return;
    setBusy(true);
    setError("");
    try {
      await api<IDSChange>(
        `/environments/${host.environmentId}/firewall/ids/changes`,
        "POST",
        {
          ...body(),
          windowSeconds: preview.windowSeconds,
          digest: preview.digest,
          confirmServer: server,
          confirmRuleSet: ruleSet,
        },
      );
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Apply Rules on ${host.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!preview ? (
        <>
          <p className="help-text">
            The preview shows exactly what changes in WeManageIt's own Suricata
            rule files for the rule set bound to this Server. Nothing changes
            yet.
          </p>
          <fieldset>
            <legend>Confirm</legend>
            {(
              [
                [
                  "auto",
                  "Automatic",
                  "WeManageIt confirms once the agent reaches Core after Suricata reloads its rules.",
                ],
                [
                  "manual",
                  "By Hand",
                  "You press Keep within the window, after checking the alerts.",
                ],
              ] as const
            ).map(([id, label, hint]) => (
              <label className="check" key={id}>
                <input
                  type="radio"
                  name="ids-confirm-mode"
                  checked={mode === id}
                  onChange={() => setMode(id)}
                />{" "}
                {label} <small className="help-text">{hint}</small>
              </label>
            ))}
          </fieldset>
          <Field
            label="Rollback Window (Seconds)"
            hint="30 to 600. Empty uses the setting. Unless the change is confirmed in time, the agent restores the previous rules."
            keepHint
          >
            <input
              type="number"
              min={30}
              max={600}
              value={windowSeconds || ""}
              onChange={(e) =>
                setWindowSeconds(Math.round(Number(e.target.value) || 0))
              }
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={updateSources}
              onChange={(e) => setUpdateSources(e.target.checked)}
            />{" "}
            Download the Latest ET Open Rules Too
            <small className="help-text">
              Off, the agent rebuilds the rules from what it already has.
            </small>
          </label>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy}
              onClick={() => void check()}
            >
              {busy ? "Checking…" : "Preview Change"}
            </button>
          </div>
        </>
      ) : (
        <>
          <MetricStrip
            label="Change preview"
            items={[
              { label: "Lines Added", value: preview.added },
              { label: "Lines Removed", value: preview.removed },
              { label: "Window", value: `${preview.windowSeconds} s` },
              {
                label: "Approval",
                value: preview.needsApproval ? "Needed" : "Not Needed",
              },
            ]}
          />
          {preview.unchanged && (
            <p className="notice" role="status">
              The Server already has these rules. There is nothing to apply.
            </p>
          )}
          {preview.broad && (
            <div className="notice warning" role="note">
              <strong>Broad Change</strong>
              <ul className="plain-list">
                {preview.broadReasons.map((r) => (
                  <li key={r}>This {r}.</li>
                ))}
              </ul>
            </div>
          )}
          {preview.warnings.map((w) => (
            <p className="notice warning" role="note" key={w}>
              {w}
            </p>
          ))}
          {preview.summary.length > 0 && (
            <ul className="plain-list">
              {preview.summary.map((s) => (
                <li key={s}>{s}</li>
              ))}
            </ul>
          )}
          <h3>Difference in WeManageIt's Rule Files</h3>
          <Diff lines={preview.diff} />
          <div className="form-grid">
            <Field
              label="Type the Server's Name"
              hint={preview.confirmServer}
              keepHint
            >
              <input
                value={server}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => setServer(e.target.value)}
              />
            </Field>
            <Field
              label="Type the Rule Set's Name"
              hint={preview.confirmRuleSet}
              keepHint
            >
              <input
                value={ruleSet}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => setRuleSet(e.target.value)}
              />
            </Field>
          </div>
          <p className="help-text">
            Applying asks you to sign in again and checks the change calendar.
            {preview.needsApproval
              ? " The change then waits for approval."
              : " The agent then applies it at once."}{" "}
            It restores the previous rules by itself unless the change is
            confirmed within {preview.windowSeconds} seconds, or if Suricata
            loads no rules.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setPreview(null)}>
              Back
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy || !idsConfirmReady(preview, server, ruleSet)}
              onClick={() => void apply()}
            >
              {busy ? "Applying…" : "Apply"}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

function RuleSetDialog({
  set,
  onClose,
  onSaved,
}: {
  set: IDSRuleSet | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(set?.name ?? ""),
    [description, setDescription] = useState(set?.description ?? ""),
    [rs, setRs] = useState<IDSRuleset>(set?.ruleset ?? emptyIDSRuleset()),
    [disabledText, setDisabledText] = useState(
      (set?.ruleset.disabled ?? []).join(", "),
    ),
    [bound, setBound] = useState<string[]>(
      set?.servers.map((s) => s.environmentId) ?? [],
    ),
    [servers, setServers] = useState<{ id: string; name: string }[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<Environment[]>("/environments").then(
      (envs) =>
        setServers(
          envs
            .filter((e) => e.endpoint.startsWith("agent://"))
            .map((e) => ({ id: e.id, name: e.name })),
        ),
      () => undefined,
    );
  }, []);
  const parsed = parseSIDs(disabledText);
  const patch = (p: Partial<IDSRuleset>) => setRs((r) => ({ ...r, ...p }));
  async function save() {
    setBusy(true);
    setError("");
    try {
      await api(
        set ? `/firewall/ids/rulesets/${set.id}` : "/firewall/ids/rulesets",
        set ? "PUT" : "POST",
        {
          name,
          description,
          ruleset: { ...rs, disabled: parsed.sids },
          servers: bound,
          version: set?.version ?? 0,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        set
          ? `Change Rule Set “${set.name}”`
          : "New Intrusion Detection Rule Set"
      }
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <p className="help-text">
          Saving applies nothing. Apply it on each Server with Preview Change.
          Custom signatures only alert; WeManageIt writes their rule text.
        </p>
        <div className="form-grid">
          <Field label="Name" required>
            <input
              value={name}
              maxLength={80}
              required
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Description">
            <input
              value={description}
              maxLength={500}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
        </div>
        <fieldset>
          <legend>Turn Off These ET Open Groups</legend>
          <div className="form-grid">
            {idsGroups.map((g) => (
              <label className="check" key={g}>
                <input
                  type="checkbox"
                  checked={rs.disabledGroups.includes(g)}
                  onChange={(e) =>
                    patch({
                      disabledGroups: e.target.checked
                        ? [...rs.disabledGroups, g]
                        : rs.disabledGroups.filter((x) => x !== g),
                    })
                  }
                />{" "}
                {groupLabel(g)}
              </label>
            ))}
          </div>
        </fieldset>
        <Field
          label="Turn Off These Signatures"
          hint="Signature IDs, separated by commas."
          keepHint
          error={
            parsed.bad.length
              ? `Not signature IDs: ${parsed.bad.join(", ")}`
              : ""
          }
        >
          <input
            value={disabledText}
            spellCheck={false}
            inputMode="numeric"
            onChange={(e) => setDisabledText(e.target.value)}
          />
        </Field>
        <h3>Suppressions</h3>
        <p className="help-text">
          Hide a signature's alerts for an address or network.
        </p>
        {rs.suppress.map((s, i) => (
          <div className="form-grid" key={i}>
            <Field label="Signature ID">
              <input
                type="number"
                value={s.sid || ""}
                onChange={(e) =>
                  patch({
                    suppress: rs.suppress.map((x, j) =>
                      j === i ? { ...x, sid: Number(e.target.value) || 0 } : x,
                    ),
                  })
                }
              />
            </Field>
            <Field label="Track">
              <select
                value={s.track}
                onChange={(e) =>
                  patch({
                    suppress: rs.suppress.map((x, j) =>
                      j === i ? { ...x, track: e.target.value } : x,
                    ),
                  })
                }
              >
                <option value="by_src">By Source</option>
                <option value="by_dst">By Destination</option>
                <option value="by_either">By Either</option>
              </select>
            </Field>
            <Field label="Address or Network">
              <input
                value={s.network}
                spellCheck={false}
                onChange={(e) =>
                  patch({
                    suppress: rs.suppress.map((x, j) =>
                      j === i ? { ...x, network: e.target.value } : x,
                    ),
                  })
                }
              />
            </Field>
            <button
              type="button"
              aria-label={`Remove suppression ${i + 1}`}
              onClick={() =>
                patch({ suppress: rs.suppress.filter((_, j) => j !== i) })
              }
            >
              <Trash2 size={16} aria-hidden="true" /> Remove
            </button>
          </div>
        ))}
        <button
          type="button"
          onClick={() =>
            patch({
              suppress: [
                ...rs.suppress,
                { sid: 0, track: "by_src", network: "" },
              ],
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Suppression
        </button>
        <h3>Thresholds</h3>
        <p className="help-text">
          Limit how often a signature alerts: at most Count times in Seconds.
        </p>
        {rs.thresholds.map((t, i) => (
          <div className="form-grid" key={i}>
            <Field label="Signature ID">
              <input
                type="number"
                value={t.sid || ""}
                onChange={(e) =>
                  patch({
                    thresholds: rs.thresholds.map((x, j) =>
                      j === i ? { ...x, sid: Number(e.target.value) || 0 } : x,
                    ),
                  })
                }
              />
            </Field>
            <Field label="Type">
              <select
                value={t.type}
                onChange={(e) =>
                  patch({
                    thresholds: rs.thresholds.map((x, j) =>
                      j === i ? { ...x, type: e.target.value } : x,
                    ),
                  })
                }
              >
                <option value="limit">Limit</option>
                <option value="threshold">Threshold</option>
                <option value="both">Both</option>
              </select>
            </Field>
            <Field label="Track">
              <select
                value={t.track}
                onChange={(e) =>
                  patch({
                    thresholds: rs.thresholds.map((x, j) =>
                      j === i ? { ...x, track: e.target.value } : x,
                    ),
                  })
                }
              >
                <option value="by_src">By Source</option>
                <option value="by_dst">By Destination</option>
                <option value="by_rule">By Rule</option>
                <option value="by_both">By Both</option>
              </select>
            </Field>
            <Field label="Count">
              <input
                type="number"
                min={1}
                value={t.count}
                onChange={(e) =>
                  patch({
                    thresholds: rs.thresholds.map((x, j) =>
                      j === i
                        ? { ...x, count: Number(e.target.value) || 0 }
                        : x,
                    ),
                  })
                }
              />
            </Field>
            <Field label="Seconds">
              <input
                type="number"
                min={1}
                value={t.seconds}
                onChange={(e) =>
                  patch({
                    thresholds: rs.thresholds.map((x, j) =>
                      j === i
                        ? { ...x, seconds: Number(e.target.value) || 0 }
                        : x,
                    ),
                  })
                }
              />
            </Field>
            <button
              type="button"
              aria-label={`Remove threshold ${i + 1}`}
              onClick={() =>
                patch({ thresholds: rs.thresholds.filter((_, j) => j !== i) })
              }
            >
              <Trash2 size={16} aria-hidden="true" /> Remove
            </button>
          </div>
        ))}
        <button
          type="button"
          onClick={() =>
            patch({
              thresholds: [
                ...rs.thresholds,
                {
                  sid: 0,
                  type: "limit",
                  track: "by_src",
                  count: 1,
                  seconds: 60,
                },
              ],
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Threshold
        </button>
        <h3>Custom Signatures</h3>
        <p className="help-text">
          Each alerts only, with a signature ID from 1,000,000. Addresses are
          any, $HOME_NET, $EXTERNAL_NET, an address or a network.
        </p>
        {rs.custom.map((c, i) => {
          const put = (p: Partial<typeof c>) =>
            patch({
              custom: rs.custom.map((x, j) => (j === i ? { ...x, ...p } : x)),
            });
          return (
            <fieldset key={i}>
              <legend>Custom Signature {c.sid}</legend>
              <div className="form-grid">
                <Field label="Signature ID">
                  <input
                    type="number"
                    min={1000000}
                    value={c.sid}
                    onChange={(e) => put({ sid: Number(e.target.value) || 0 })}
                  />
                </Field>
                <Field label="Message" required>
                  <input
                    value={c.message}
                    maxLength={120}
                    required
                    onChange={(e) => put({ message: e.target.value })}
                  />
                </Field>
                <Field label="Protocol">
                  <select
                    value={c.proto}
                    onChange={(e) => put({ proto: e.target.value })}
                  >
                    {idsProtocols.map((p) => (
                      <option key={p} value={p}>
                        {p.toUpperCase()}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label="Priority" hint="1 (highest) to 4.">
                  <input
                    type="number"
                    min={1}
                    max={4}
                    value={c.priority}
                    onChange={(e) =>
                      put({ priority: Number(e.target.value) || 0 })
                    }
                  />
                </Field>
                <Field label="Source">
                  <input
                    value={c.source}
                    spellCheck={false}
                    onChange={(e) => put({ source: e.target.value })}
                  />
                </Field>
                <Field label="Source Port">
                  <input
                    value={c.sourcePort}
                    spellCheck={false}
                    onChange={(e) => put({ sourcePort: e.target.value })}
                  />
                </Field>
                <Field label="Destination">
                  <input
                    value={c.dest}
                    spellCheck={false}
                    onChange={(e) => put({ dest: e.target.value })}
                  />
                </Field>
                <Field label="Destination Port">
                  <input
                    value={c.destPort}
                    spellCheck={false}
                    onChange={(e) => put({ destPort: e.target.value })}
                  />
                </Field>
                <Field
                  label="Content"
                  hint="Optional. Printable text to match."
                >
                  <input
                    value={c.content ?? ""}
                    maxLength={200}
                    spellCheck={false}
                    onChange={(e) => put({ content: e.target.value })}
                  />
                </Field>
              </div>
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!c.noCase}
                  onChange={(e) => put({ noCase: e.target.checked })}
                />{" "}
                Ignore Case
              </label>
              <button
                type="button"
                onClick={() =>
                  patch({ custom: rs.custom.filter((_, j) => j !== i) })
                }
              >
                <Trash2 size={16} aria-hidden="true" /> Remove Signature
              </button>
            </fieldset>
          );
        })}
        <button
          type="button"
          onClick={() =>
            patch({
              custom: [...rs.custom, emptyCustom(nextCustomSID(rs.custom))],
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Custom Signature
        </button>
        <fieldset>
          <legend>Bound to These Servers</legend>
          {servers.length === 0 && (
            <p className="muted">No agent-managed Servers.</p>
          )}
          {servers.map((s) => (
            <label className="check" key={s.id}>
              <input
                type="checkbox"
                checked={bound.includes(s.id)}
                onChange={(e) =>
                  setBound((b) =>
                    e.target.checked
                      ? [...b, s.id]
                      : b.filter((x) => x !== s.id),
                  )
                }
              />{" "}
              {s.name}
            </label>
          ))}
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || parsed.bad.length > 0}
          >
            {busy ? "Saving…" : set ? "Save Rule Set" : "Create Rule Set"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ServersPanel({
  view,
  onCollect,
  onChange,
  onKeep,
  onRollback,
  onRead,
  reading,
}: {
  view: IDSView;
  onCollect: (h: IDSHost) => void;
  onChange: (h: IDSHost) => void;
  onKeep: (c: IDSChange) => void;
  onRollback: (c: IDSChange) => void;
  onRead: (h: IDSHost) => void;
  reading: string;
}) {
  const now = useNow();
  if (view.servers.length === 0)
    return (
      <Empty title="No Servers to Watch">
        Intrusion detection reads the Suricata and Zeek add-ons on agent-managed
        Servers. Install them from Marketplace, Core Add-Ons.
      </Empty>
    );
  return (
    <Panel title="Servers" meta={`${view.servers.length}`} flush>
      <FirstRows items={view.servers} noun="Servers">
        {(shown) => (
          <div className="table-scroll">
            <table aria-label="Servers watched by intrusion detection">
              <thead>
                <tr>
                  <th>Server</th>
                  <th>Sensors</th>
                  <th>Rules</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {shown.map((h) => {
                  const st = hostText(h);
                  const capped = cappedText(h);
                  const drift = driftText(h.drift);
                  const open = h.open;
                  const left = open ? secondsLeft(open.until, now) : 0;
                  return (
                    <tr key={h.environmentId}>
                      <td>
                        {h.name}
                        <div>
                          <Status tone={st.tone}>{st.text}</Status>
                        </div>
                        {(h.staleReason || h.message) && (
                          <div className="muted">
                            {h.staleReason || h.message}
                          </div>
                        )}
                        {capped && (
                          <div>
                            <Status tone="warn">Capped</Status>{" "}
                            <span className="muted">{capped}</span>
                          </div>
                        )}
                      </td>
                      <td>
                        {h.engines.length === 0
                          ? "-"
                          : h.engines.map((e) => {
                              const t = engineText(e);
                              return (
                                <div key={e.engine}>
                                  <Status tone={t.tone}>{t.text}</Status>
                                  {e.interface && (
                                    <span className="muted">
                                      {" "}
                                      on {e.interface}
                                    </span>
                                  )}
                                  {!!e.rulesLoaded && (
                                    <div className="muted">
                                      {e.rulesLoaded.toLocaleString()} rules
                                      {!!e.rulesFailed &&
                                        `, ${e.rulesFailed} failed`}
                                    </div>
                                  )}
                                </div>
                              );
                            })}
                      </td>
                      <td>
                        {h.ruleSetName || "No rule set"}
                        <div>
                          <Status tone={drift.tone}>{drift.text}</Status>
                        </div>
                        {open && (
                          <div className="muted">
                            {changeStateText(open.state).text}
                            {open.state === "confirming" &&
                              left > 0 &&
                              `, rolls back in ${left} s`}
                          </div>
                        )}
                      </td>
                      <td className="nowrap">
                        {h.mayCollect && (
                          <button type="button" onClick={() => onCollect(h)}>
                            Collection
                          </button>
                        )}{" "}
                        <button
                          type="button"
                          disabled={
                            reading === h.environmentId || !h.collect.ids
                          }
                          onClick={() => onRead(h)}
                        >
                          <RefreshCw size={16} aria-hidden="true" /> Read Now
                        </button>{" "}
                        {h.mayChange &&
                          view.changes &&
                          h.ruleSetId &&
                          !open && (
                            <button type="button" onClick={() => onChange(h)}>
                              Preview Change
                            </button>
                          )}
                        {h.mayChange &&
                          open?.state === "confirming" &&
                          open.confirmMode === "manual" && (
                            <button type="button" onClick={() => onKeep(open)}>
                              Keep
                            </button>
                          )}{" "}
                        {h.mayChange && open?.state === "confirming" && (
                          <button
                            type="button"
                            onClick={() => onRollback(open)}
                          >
                            Roll Back
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </FirstRows>
    </Panel>
  );
}

export function IDSTab() {
  const [view, setView] = useState<IDSView | null>(null),
    [hours, setHours] = useState(24),
    [severity, setSeverity] = useState(0),
    [q, setQ] = useState(""),
    [alerts, setAlerts] = useState<IDSAlert[]>([]),
    [sets, setSets] = useState<IDSRuleSet[]>([]),
    [changes, setChanges] = useState<IDSChange[]>([]),
    [error, setError] = useState(""),
    [paused, setPaused] = useState(false),
    [reading, setReading] = useState(""),
    [detail, setDetail] = useState(""),
    [collecting, setCollecting] = useState<IDSHost | null>(null),
    [changing, setChanging] = useState<IDSHost | null>(null),
    [editing, setEditing] = useState<IDSRuleSet | "new" | null>(null);
  const load = useCallback(async () => {
    try {
      const params = new URLSearchParams({ hours: String(hours) });
      if (severity) params.set("severity", String(severity));
      if (q.trim()) params.set("q", q.trim());
      const [v, a, s, c] = await Promise.all([
        api<IDSView>(`/firewall/ids?hours=${hours}`),
        api<IDSAlert[]>(`/firewall/ids/alerts?${params}`),
        api<IDSRuleSet[]>("/firewall/ids/rulesets"),
        api<IDSChange[]>("/firewall/ids/changes"),
      ]);
      setView(v);
      setAlerts(a);
      setSets(s);
      setChanges(c);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [hours, severity, q]);
  useEffect(() => {
    void load();
  }, [load]);
  useLiveRead(load, 15, paused);
  async function read(h: IDSHost) {
    setReading(h.environmentId);
    try {
      await api(
        `/environments/${h.environmentId}/firewall/ids/refresh`,
        "POST",
      );
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setReading("");
    }
  }
  async function keep(c: IDSChange) {
    try {
      await api(`/firewall/ids/changes/${c.id}/keep`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function rollback(c: IDSChange) {
    const ok = await confirmAction({
      title: `Roll Back the Rules on ${c.server}?`,
      body: "The agent restores the rules the Server had before this change and reloads Suricata.",
      confirmLabel: "Roll Back",
    });
    if (!ok) return;
    try {
      await api(`/firewall/ids/changes/${c.id}/rollback`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function archive(s: IDSRuleSet) {
    const ok = await confirmAction({
      title: `Archive “${s.name}”?`,
      body: "It is kept, not deleted. A rule set still bound to a Server cannot be archived.",
      confirmLabel: "Archive",
    });
    if (!ok) return;
    try {
      await api(`/firewall/ids/rulesets/${s.id}/archive`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder
        label="Loading intrusion detection…"
        kind="overview"
      />
    );
  const fmtHour = (at: string) =>
    hours === 1
      ? formatTime(at, { hour: "2-digit", minute: "2-digit" })
      : formatFields(at, {
          weekday: hours > 24 ? "short" : undefined,
          hour: "2-digit",
        });
  const newSet = view.mayRules ? (
    <button type="button" className="primary" onClick={() => setEditing("new")}>
      <Plus size={16} aria-hidden="true" /> New Rule Set
    </button>
  ) : undefined;
  return (
    <>
      <ErrorBox error={error} />
      <div className="toolbar">
        <label className="inline-field">
          Period{" "}
          <select
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            {hourChoices.map(([n, label]) => (
              <option key={n} value={n}>
                {label}
              </option>
            ))}
          </select>
        </label>
        <button
          type="button"
          aria-pressed={paused}
          onClick={() => {
            setPaused((p) => !p);
            if (paused) void load();
          }}
        >
          {paused ? (
            <>
              <Play size={16} aria-hidden="true" /> Resume Updates
            </>
          ) : (
            <>
              <Pause size={16} aria-hidden="true" /> Pause Updates
            </>
          )}
        </button>
      </div>
      <p className="notice" role="note">
        {view.coverage}
      </p>
      <MetricStrip
        label="Intrusion detection"
        items={[
          { label: "Alerts", value: view.totals.alerts },
          { label: "High", value: view.totals.high },
          { label: "Medium", value: view.totals.medium },
          { label: "Low", value: view.totals.low },
          { label: "Source Addresses", value: view.totals.sources },
          { label: "Servers Watched", value: view.totals.servers },
        ]}
      />
      <ServersPanel
        view={view}
        onCollect={setCollecting}
        onChange={setChanging}
        onKeep={(c) => void keep(c)}
        onRollback={(c) => void rollback(c)}
        onRead={(h) => void read(h)}
        reading={reading}
      />
      <Panel title="Alerts Over Time">
        {view.points.some((p) => p.high + p.medium + p.low > 0) ? (
          <BarChart
            label={`Intrusion detection alerts by severity, ${hourChoices.find(([n]) => n === hours)?.[1].toLowerCase()}`}
            at={view.end}
            categories={view.points.map((p) => fmtHour(p.at))}
            series={[
              { label: "High", values: view.points.map((p) => p.high) },
              { label: "Medium", values: view.points.map((p) => p.medium) },
              { label: "Low", values: view.points.map((p) => p.low) },
            ]}
          />
        ) : (
          <p className="panel-text">No alerts in this period.</p>
        )}
      </Panel>
      <Panel title="Alerts" meta={`${alerts.length}`} flush>
        <div className="toolbar">
          <label className="inline-field">
            Severity{" "}
            <select
              value={severity}
              onChange={(e) => setSeverity(Number(e.target.value))}
            >
              <option value={0}>All</option>
              <option value={1}>High</option>
              <option value={2}>Medium</option>
              <option value={3}>Low</option>
            </select>
          </label>
          <label className="inline-field">
            Search{" "}
            <input
              type="search"
              value={q}
              maxLength={200}
              placeholder="Signature, address or name"
              onChange={(e) => setQ(e.target.value)}
            />
          </label>
        </div>
        {alerts.length === 0 ? (
          <p className="panel-note">No alerts match.</p>
        ) : (
          <FirstRows items={alerts} noun="Alerts">
            {(shown) => (
              <div className="table-scroll">
                <table aria-label="Intrusion detection alerts">
                  <thead>
                    <tr>
                      <th>When</th>
                      <th>Severity</th>
                      <th>Signature</th>
                      <th>From</th>
                      <th>To</th>
                      <th>
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((a) => {
                      const sev = severityText(a.severity);
                      return (
                        <tr key={a.id}>
                          <td className="nowrap">
                            {formatDateTime(a.at)}
                            <div className="muted">{a.server}</div>
                          </td>
                          <td>
                            <Status tone={sev.tone}>{sev.text}</Status>
                          </td>
                          <td>
                            {a.signature}
                            <div className="muted">SID {a.sid}</div>
                          </td>
                          <td>
                            <code>{addressText(a.srcIp, a.srcPort)}</code>
                            {a.geo && <div className="muted">{a.geo}</div>}
                          </td>
                          <td>
                            <code>{addressText(a.dstIp, a.dstPort)}</code>
                          </td>
                          <td>
                            <button
                              type="button"
                              onClick={() => setDetail(a.id)}
                            >
                              Details
                            </button>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </FirstRows>
        )}
      </Panel>
      <>
        <Panel title="Top Signatures" meta={`${view.signatures.length}`} flush>
          {view.signatures.length === 0 ? (
            <p className="panel-note">No signatures fired in this period.</p>
          ) : (
            <FirstRows items={view.signatures} noun="Signatures">
              {(shown) => (
                <div className="table-scroll">
                  <table aria-label="Signatures that fired most">
                    <thead>
                      <tr>
                        <th>Signature</th>
                        <th>Severity</th>
                        <th>Alerts</th>
                        <th>Sources</th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((s) => {
                        const sev = severityText(s.severity);
                        return (
                          <tr key={s.sid}>
                            <td>
                              {s.signature}
                              <div className="muted">
                                SID {s.sid}, on {s.servers} Server
                                {s.servers === 1 ? "" : "s"}
                              </div>
                            </td>
                            <td>
                              <Status tone={sev.tone}>{sev.text}</Status>
                            </td>
                            <td>{s.alerts}</td>
                            <td>{s.sources}</td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </FirstRows>
          )}
        </Panel>
        <Panel title="DNS Anomalies" meta={`${view.anomalies.length}`} flush>
          {view.anomalies.length === 0 ? (
            <p className="panel-note">No DNS anomalies in this period.</p>
          ) : (
            <FirstRows items={view.anomalies} noun="Anomalies">
              {(shown) => (
                <div className="table-scroll">
                  <table aria-label="DNS anomalies">
                    <thead>
                      <tr>
                        <th>When</th>
                        <th>Kind</th>
                        <th>Name or Client</th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((d) => (
                        <tr key={d.id}>
                          <td className="nowrap">
                            {formatDateTime(d.at)}
                            <div className="muted">{d.server}</div>
                          </td>
                          <td>
                            {anomalyText(d.kind)}
                            {d.seen > 1 && (
                              <div className="muted">{d.seen} times</div>
                            )}
                          </td>
                          <td>
                            {d.name || <code>{d.client}</code>}
                            {d.name && d.client && (
                              <div className="muted">
                                from <code>{d.client}</code>
                              </div>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </FirstRows>
          )}
        </Panel>
      </>
      <Panel
        title="TLS Fingerprints"
        meta={`${view.fingerprints.length}`}
        flush
      >
        {view.fingerprints.length === 0 ? (
          <p className="panel-note">No TLS fingerprints seen in this period.</p>
        ) : (
          <FirstRows items={view.fingerprints} noun="Fingerprints">
            {(shown) => (
              <div className="table-scroll">
                <table aria-label="TLS fingerprints">
                  <thead>
                    <tr>
                      <th>Fingerprint</th>
                      <th>Server</th>
                      <th>Seen</th>
                      <th>First Seen</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((f) => (
                      <tr key={`${f.environmentId}/${f.kind}/${f.fingerprint}`}>
                        <td>
                          <code>{f.fingerprint}</code>{" "}
                          {f.new && <Status tone="warn">New</Status>}
                          <div className="muted">
                            {f.kind.toUpperCase()}
                            {f.sampleName && `, ${f.sampleName}`}
                          </div>
                        </td>
                        <td>{f.server}</td>
                        <td>{f.seen}</td>
                        <td className="nowrap">
                          {formatDateTime(f.firstSeen)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </FirstRows>
        )}
      </Panel>
      {!view.changes && (
        <p className="notice" role="note">
          Rule changes for intrusion detection are off in the firewall settings:
          rule sets can be written but not applied.
        </p>
      )}
      {sets.length === 0 ? (
        <Empty title="No Rule Sets Yet" action={newSet}>
          {view.mayRules
            ? "A rule set turns off noisy ET Open groups or signatures, limits how often signatures alert, and adds your own alert-only signatures."
            : "People with the Intrusion Detection Rules right create rule sets."}
        </Empty>
      ) : (
        <Panel title="Rule Sets" meta={`${sets.length}`} action={newSet} flush>
          <FirstRows items={sets} noun="Rule Sets">
            {(shown) => (
              <div className="table-scroll">
                <table aria-label="Intrusion detection rule sets">
                  <thead>
                    <tr>
                      <th>Rule Set</th>
                      <th>Servers</th>
                      <th>Changed</th>
                      <th>
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((s) => (
                      <tr key={s.id}>
                        <td>
                          {s.name}{" "}
                          <span className="muted">version {s.version}</span>
                          {s.summary.map((line) => (
                            <div className="muted" key={line}>
                              {line}
                            </div>
                          ))}
                        </td>
                        <td>
                          {s.servers.length === 0
                            ? "None"
                            : s.servers.map((x) => {
                                const d = driftText(x.drift);
                                return (
                                  <div key={x.environmentId}>
                                    {x.name}{" "}
                                    <Status tone={d.tone}>{d.text}</Status>
                                  </div>
                                );
                              })}
                        </td>
                        <td className="nowrap">
                          {formatDateTime(s.updatedAt)}
                          <div className="muted">by {s.updatedBy}</div>
                        </td>
                        <td className="nowrap">
                          {view.mayRules && (
                            <>
                              <button
                                type="button"
                                onClick={() => setEditing(s)}
                              >
                                Change
                              </button>{" "}
                              <button
                                type="button"
                                disabled={s.servers.length > 0}
                                onClick={() => void archive(s)}
                              >
                                Archive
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
          </FirstRows>
        </Panel>
      )}
      <Panel title="Rule Changes" meta="Latest 100" flush>
        {changes.length === 0 ? (
          <p className="panel-note">No rule changes yet.</p>
        ) : (
          <FirstRows items={changes} noun="Changes">
            {(shown) => (
              <div className="table-scroll">
                <table aria-label="Intrusion detection rule changes">
                  <thead>
                    <tr>
                      <th>When</th>
                      <th>Server</th>
                      <th>Change</th>
                      <th>State</th>
                      <th>By</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((c) => {
                      const st = changeStateText(c.state);
                      return (
                        <tr key={c.id}>
                          <td className="nowrap">
                            {formatDateTime(c.createdAt)}
                          </td>
                          <td>{c.server}</td>
                          <td>
                            {c.ruleSetName} (version {c.ruleSetVersion})
                            {c.broad && <div className="muted">Broad</div>}
                          </td>
                          <td>
                            <Status tone={st.tone}>{st.text}</Status>
                            {c.message && (
                              <div className="muted">{c.message}</div>
                            )}
                            {!!c.rulesLoaded && (
                              <div className="muted">
                                {c.rulesLoaded.toLocaleString()} rules loaded
                              </div>
                            )}
                          </td>
                          <td>
                            {c.requestedByName}
                            {c.answeredBy && (
                              <div className="muted">
                                Approved by {c.answeredBy}
                              </div>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </FirstRows>
        )}
      </Panel>
      {detail && <AlertDialog id={detail} onClose={() => setDetail("")} />}
      {collecting && (
        <CollectDialog
          host={collecting}
          onClose={() => setCollecting(null)}
          onSaved={() => {
            setCollecting(null);
            void load();
          }}
        />
      )}
      {changing && (
        <ChangeDialog
          host={changing}
          onClose={() => setChanging(null)}
          onDone={() => {
            setChanging(null);
            void load();
          }}
        />
      )}
      {editing && (
        <RuleSetDialog
          set={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </>
  );
}

/** IDSSettings is the intrusion detection part of the settings. */
export function IDSSettings({
  s,
  set,
}: {
  s: FirewallSettings;
  set: (p: Partial<FirewallSettings>) => void;
}) {
  return (
    <Panel title="Intrusion Detection">
      <label className="check">
        <input
          type="checkbox"
          checked={s.idsChanges}
          onChange={(e) => set({ idsChanges: e.target.checked })}
        />{" "}
        Allow Rule Changes for Intrusion Detection
        <small className="help-text">
          Lets WeManageIt write its own Suricata rule files on Servers whose
          agent runs with -ids-manage. Turning this off cancels waiting changes
          and rolls back changes in their window.
        </small>
      </label>
      <div className="form-grid">
        <Field
          label="Intrusion Detection Changes Need Approval"
          hint="Broad means a whole group turned off, more than 50 signatures at once, or a suppression for a wide network."
          keepHint
        >
          <select
            value={s.idsApproval}
            onChange={(e) =>
              set({
                idsApproval: e.target.value as FirewallSettings["idsApproval"],
              })
            }
          >
            <option value="broad">When Broad</option>
            <option value="always">Always</option>
            <option value="never">Never</option>
          </select>
        </Field>
        <Field
          label="Keep Packets (Days)"
          hint="1 to 30, at most Keep Full Addresses."
          keepHint
        >
          <input
            type="number"
            min={1}
            max={Math.min(30, s.fullIpDays)}
            value={s.packetDays}
            onChange={(e) =>
              set({ packetDays: Math.round(Number(e.target.value) || 0) })
            }
          />
        </Field>
        <Field label="Alert on Severity">
          <select
            value={s.idsAlertSeverity}
            onChange={(e) => set({ idsAlertSeverity: Number(e.target.value) })}
          >
            <option value={1}>High</option>
            <option value={2}>High and Medium</option>
            <option value={3}>All</option>
          </select>
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={s.idsSelfApproval}
          onChange={(e) => set({ idsSelfApproval: e.target.checked })}
        />{" "}
        Requester May Approve Intrusion Detection Changes
      </label>
    </Panel>
  );
}
