// The Behaviour tab of Detections (docs/SECURITY-BEHAVIOUR.md), Security
// analytics phase SA1b: findings of the behaviour detectors on the Servers
// the reader may read, each detector's state, noise and source, and, for
// administrators, the detector settings and exclusions. Findings are leads:
// nothing here bans, blocks or changes a Server.
import { useCallback, useEffect, useState } from "react";
import { Download } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { splitList } from "./model";
import {
  behaviourStatuses,
  behaviourTone,
  noiseLabel,
  settingsProblems,
  stateLabel,
  warmupText,
  type BehaviourFinding,
  type BehaviourSettings,
  type BehaviourView,
  type DetectorView,
} from "./behaviourModel";
import { SettingScope } from "../../components/SettingsSection";
import { titleCase } from "../../lib/workspaces";

function Sev({ f }: { f: BehaviourFinding["finding"] }) {
  const label = f.severity[0].toUpperCase() + f.severity.slice(1);
  return (
    <Status tone={behaviourTone(f.severity)}>
      {label}
      {f.capped ? " (Capped)" : ""}
    </Status>
  );
}

async function download(id: string, format: "json" | "csv") {
  const response = await fetch(
    `/api/detections/behaviour/${encodeURIComponent(id)}/export?format=${format}`,
    { credentials: "same-origin", headers: { "X-WMI-Request": "1" } },
  );
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || "The export failed");
  }
  const url = URL.createObjectURL(await response.blob());
  const a = document.createElement("a");
  a.href = url;
  a.download = `finding-${id}.${format}`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function FindingDialog({
  item,
  canManage,
  onClose,
  onChanged,
}: {
  item: BehaviourFinding;
  canManage: boolean;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [b, setB] = useState(item),
    [note, setNote] = useState(item.note),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<BehaviourFinding>(`/detections/behaviour/${item.id}`)
      .then((full) => {
        setB(full);
        setNote(full.note);
      })
      .catch((e) => setError(message(e)));
  }, [item.id]);
  async function review(open: boolean, falsePositive: boolean) {
    setBusy(true);
    try {
      setB(
        await api<BehaviourFinding>(
          `/detections/behaviour/${b.id}/close`,
          "POST",
          { open, falsePositive, note },
        ),
      );
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const f = b.finding;
  const cols = Array.from(
    new Set((f.evidence ?? []).flatMap((e) => Object.keys(e.fields ?? {}))),
  ).sort();
  return (
    <Modal title={f.title} onClose={onClose} wide>
      <ErrorBox error={error} stay />
      <p>{f.summary}</p>
      <dl className="facts">
        <div>
          <dt>Severity</dt>
          <dd>
            <Sev f={f} />
          </dd>
        </div>
        <div>
          <dt>Server</dt>
          <dd>{b.server || "WeManageIt"}</dd>
        </div>
        <div>
          <dt>Subject</dt>
          <dd>
            <code>{f.subject}</code>
            {f.peer && (
              <>
                {" "}
                with <code>{f.peer}</code>
              </>
            )}
          </dd>
        </div>
        <div>
          <dt>Technique</dt>
          <dd>{f.technique}</dd>
        </div>
        <div>
          <dt>Seen</dt>
          <dd>
            {b.seen} {b.seen === 1 ? "pass" : "passes"}, from{" "}
            {formatDateTime(f.from)} to {formatDateTime(f.to)}
          </dd>
        </div>
        <div>
          <dt>State</dt>
          <dd>
            {b.open ? (
              <Status tone="warn">Open</Status>
            ) : b.falsePositive ? (
              <Status tone="neutral">False Positive</Status>
            ) : (
              <Status tone="unknown">Closed</Status>
            )}
            {b.closedBy && <span className="muted"> by {b.closedBy}</span>}
          </dd>
        </div>
      </dl>
      {f.capped && (
        <p className="muted">
          Timing or volume alone: this detector reports medium at most unless
          other evidence agrees.
        </p>
      )}
      <h3>Why</h3>
      <p>{f.explanation}</p>
      {(f.hints ?? []).length > 0 && (
        <>
          <h3>What to Check</h3>
          <ul>
            {(f.hints ?? []).map((h) => (
              <li key={h}>{h}</li>
            ))}
          </ul>
        </>
      )}
      {f.cannotSee && <p className="muted">Limits: {f.cannotSee}</p>}
      <h3>Evidence</h3>
      {b.ipTruncated ? (
        <p className="muted">
          Older than the full-address period: addresses are cut to their network
          and the evidence is no longer kept.
        </p>
      ) : (f.evidence ?? []).length === 0 ? (
        <p className="panel-note">No evidence kept.</p>
      ) : (
        <div className="table-scroll">
          <table aria-label="Evidence">
            <thead>
              <tr>
                <th>At</th>
                <th>Kind</th>
                {cols.map((c) => (
                  <th key={c}>{titleCase(c)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {(f.evidence ?? []).map((e, i) => (
                <tr key={i}>
                  <td>{formatDateTime(e.at)}</td>
                  <td>{e.kind}</td>
                  {cols.map((c) => (
                    <td key={c}>
                      <code>{e.fields?.[c] ?? ""}</code>
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <div className="form-actions">
        <button
          type="button"
          onClick={() =>
            download(b.id, "json").catch((e) => setError(message(e)))
          }
        >
          <Download size={16} aria-hidden="true" /> Export JSON
        </button>
        <button
          type="button"
          onClick={() =>
            download(b.id, "csv").catch((e) => setError(message(e)))
          }
        >
          <Download size={16} aria-hidden="true" /> Export CSV
        </button>
        {b.environmentId && (
          <a
            className="button"
            href={`#Hunt?replay=${encodeURIComponent(b.environmentId)}${f.peer && /^[0-9a-fA-F.:]+$/.test(f.peer) ? "&peer=" + encodeURIComponent(f.peer) : ""}`}
          >
            Replay Flows
          </a>
        )}
      </div>
      {canManage && (
        <>
          <h3>Review</h3>
          <Field label="Note" hint="At most 500 characters.">
            <textarea
              rows={2}
              maxLength={500}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            {b.open ? (
              <>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void review(false, false)}
                >
                  Close as Reviewed
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void review(false, true)}
                >
                  Mark False Positive
                </button>
              </>
            ) : (
              <button
                type="button"
                disabled={busy}
                onClick={() => void review(true, false)}
              >
                Open Again
              </button>
            )}
          </div>
        </>
      )}
    </Modal>
  );
}

function DetectorTable({ detectors }: { detectors: DetectorView[] }) {
  return (
    <div className="table-scroll">
      <table aria-label="Behaviour detectors">
        <thead>
          <tr>
            <th>Detector</th>
            <th>State</th>
            <th>Noise</th>
            <th>Reads</th>
          </tr>
        </thead>
        <tbody>
          {detectors.map((d) => (
            <tr key={d.name}>
              <td>
                <strong>{d.title}</strong>
                <div className="muted">
                  {d.technique}
                  {d.volume ? " · medium at most alone" : ""}
                  {d.optIn ? " · opt-in" : ""}
                </div>
              </td>
              <td>
                {d.setting.on ? (
                  <Status tone={d.state === "warming" ? "warn" : "neutral"}>
                    {stateLabel(d.state)}
                  </Status>
                ) : (
                  <Status tone="unknown">Off</Status>
                )}
                {d.setting.on && d.setting.groups.length > 0 && (
                  <div className="muted">
                    {d.setting.groups.length}{" "}
                    {d.setting.groups.length === 1 ? "group" : "groups"}
                  </div>
                )}
              </td>
              <td>{noiseLabel(d.noise)}</td>
              <td>{d.source}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

interface Group {
  id: string;
  name: string;
  kind: string;
}

function SettingsDialog({
  view,
  onClose,
  onSaved,
}: {
  view: BehaviourView;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [s, setS] = useState<BehaviourSettings | null>(null),
    [groups, setGroups] = useState<Group[]>([]),
    [servers, setServers] = useState<Environment[]>([]),
    [lists, setLists] = useState({
      networks: "",
      domains: "",
      users: "",
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<BehaviourSettings>("/detections/behaviour/settings")
      .then((x) => {
        setS(x);
        setLists({
          networks: x.excludeNetworks.join("\n"),
          domains: x.excludeDomains.join("\n"),
          users: x.excludeUsers.join("\n"),
        });
      })
      .catch((e) => setError(message(e)));
    api<Group[]>("/fleets/groups")
      .then((g) => setGroups(g.filter((x) => x.kind === "environment")))
      .catch(() => setGroups([]));
    api<Environment[]>("/environments")
      .then(setServers)
      .catch(() => setServers([]));
  }, []);
  if (!s)
    return (
      <Modal title="Behaviour Settings" onClose={onClose} wide>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </Modal>
    );
  const full: BehaviourSettings = {
    ...s,
    excludeNetworks: splitList(lists.networks),
    excludeDomains: splitList(lists.domains),
    excludeUsers: splitList(lists.users),
  };
  const problems = settingsProblems(full);
  const num = (v: string) => Math.round(Number(v) || 0);
  const setDetector = (name: string, on: boolean, gs: string[]) =>
    setS({ ...s, detectors: { ...s.detectors, [name]: { on, groups: gs } } });
  async function save() {
    setBusy(true);
    try {
      await api("/detections/behaviour/settings", "PUT", full);
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Behaviour Settings" onClose={onClose} wide>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <SettingScope scope="instance" value={s} />
        <label className="check">
          <input
            type="checkbox"
            checked={s.enabled}
            onChange={(e) => setS({ ...s, enabled: e.target.checked })}
          />{" "}
          Run Behaviour Detectors
          <small className="help-text">
            Every hour over flows, DNS records and WeManageIt's own sign-ins.
            Findings stay when this is off.
          </small>
        </label>
        <div className="form-grid">
          <Field label="Look Back (Hours)" hint="1 to 168.">
            <input
              type="number"
              min={1}
              max={168}
              value={s.windowHours}
              onChange={(e) => setS({ ...s, windowHours: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Baseline (Days)"
            hint="7 to 90. Baseline detectors wait for half of it."
          >
            <input
              type="number"
              min={7}
              max={90}
              value={s.baselineDays}
              onChange={(e) =>
                setS({ ...s, baselineDays: num(e.target.value) })
              }
            />
          </Field>
          <Field label="Alert From">
            <select
              value={s.alertSeverity}
              onChange={(e) =>
                setS({
                  ...s,
                  alertSeverity: e.target
                    .value as BehaviourSettings["alertSeverity"],
                })
              }
            >
              <option value="low">Low and Above</option>
              <option value="medium">Medium and Above</option>
              <option value="high">High Only</option>
              <option value="none">No Alerts</option>
            </select>
          </Field>
          <Field
            label="False Positive Holds (Days)"
            hint="1 to 365. After it, or when the severity rises, the finding opens again."
          >
            <input
              type="number"
              min={1}
              max={365}
              value={s.falsePositiveDays}
              onChange={(e) =>
                setS({ ...s, falsePositiveDays: num(e.target.value) })
              }
            />
          </Field>
        </div>
        <h3>Detectors</h3>
        <p className="help-text">
          Noisy detectors are off until you turn them on, for every Server or
          for some groups.
        </p>
        <ul className="plain-list behaviour-detectors">
          {view.detectors.map((d) => {
            const ds = s.detectors[d.name] ?? { on: false, groups: [] };
            return (
              <li key={d.name}>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={ds.on}
                    onChange={(e) =>
                      setDetector(d.name, e.target.checked, ds.groups)
                    }
                  />{" "}
                  {d.title} · {noiseLabel(d.noise)}
                </label>
                <p className="muted">{d.explain}</p>
                {ds.on && groups.length > 0 && d.kind !== "auth" && (
                  <Field
                    label={`Groups for ${d.title}`}
                    hint="None: every Server."
                  >
                    <select
                      multiple
                      value={ds.groups}
                      onChange={(e) =>
                        setDetector(
                          d.name,
                          true,
                          Array.from(e.target.selectedOptions, (o) => o.value),
                        )
                      }
                    >
                      {groups.map((g) => (
                        <option key={g.id} value={g.id}>
                          {g.name}
                        </option>
                      ))}
                    </select>
                  </Field>
                )}
              </li>
            );
          })}
        </ul>
        <h3>Exclusions</h3>
        <div className="form-grid">
          <Field
            label="Networks"
            hint="Addresses or ranges, one per line: your scanners, backups, monitoring."
          >
            <textarea
              rows={3}
              spellCheck={false}
              value={lists.networks}
              onChange={(e) => setLists({ ...lists, networks: e.target.value })}
            />
          </Field>
          <Field label="Domains" hint="One per line; covers subdomains.">
            <textarea
              rows={3}
              spellCheck={false}
              value={lists.domains}
              onChange={(e) => setLists({ ...lists, domains: e.target.value })}
            />
          </Field>
          <Field label="Accounts" hint="Usernames, one per line.">
            <textarea
              rows={3}
              spellCheck={false}
              value={lists.users}
              onChange={(e) => setLists({ ...lists, users: e.target.value })}
            />
          </Field>
          <Field label="Servers" hint="Servers no detector looks at.">
            <select
              multiple
              value={s.excludeServers}
              onChange={(e) =>
                setS({
                  ...s,
                  excludeServers: Array.from(
                    e.target.selectedOptions,
                    (o) => o.value,
                  ),
                })
              }
            >
              {servers.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={!!s.confirmBroad}
            onChange={(e) => setS({ ...s, confirmBroad: e.target.checked })}
          />{" "}
          Allow Broad Exclusions
          <small className="muted">
            Needed for a range shorter than /8 (IPv4) or /16 (IPv6), or a whole
            public suffix such as com: these leave out a large part of the
            internet.
          </small>
        </label>
        {problems.length > 0 && (
          <ul className="notice warning plain-list" role="status">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        )}
        <div className="form-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || problems.length > 0}
          >
            Save Settings
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

export default function BehaviourTab() {
  const [status, setStatus] = useState<string>("open"),
    [view, setView] = useState<BehaviourView | null>(null),
    [error, setError] = useState(""),
    [open, setOpen] = useState<BehaviourFinding | null>(null),
    [settings, setSettings] = useState(false);
  const load = useCallback(async () => {
    try {
      setView(
        await api<BehaviourView>(
          `/detections/behaviour?status=${encodeURIComponent(status)}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [status]);
  useEffect(() => {
    void load();
  }, [load]);
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading behaviour findings…" kind="overview" />
    );
  return (
    <>
      <ErrorBox error={error} />
      <div className="toolbar" role="group" aria-label="Behaviour findings">
        <label>
          Show{" "}
          <select value={status} onChange={(e) => setStatus(e.target.value)}>
            {behaviourStatuses.map((s) => (
              <option key={s.id} value={s.id}>
                {s.label}
              </option>
            ))}
          </select>
        </label>
        <span aria-live="polite">
          {view.lastRun ? (
            view.lastRun.running ? (
              <Status tone="neutral">Pass running</Status>
            ) : view.lastRun.error ? (
              <Status tone="bad">{view.lastRun.error}</Status>
            ) : (
              <Status tone="neutral">
                Last pass <Ago at={view.lastRun.at} />
              </Status>
            )
          ) : (
            <Status tone="unknown">
              {view.settings.enabled ? "No pass yet" : "Off"}
            </Status>
          )}
        </span>
        {view.canAdmin && (
          <button type="button" onClick={() => setSettings(true)}>
            Behaviour Settings
          </button>
        )}
        <HelpTip as="span" doc="security-behaviour">
          Findings are leads to check, not verdicts. Timing or volume alone is
          medium at most. Nothing here bans or blocks.
        </HelpTip>
      </div>
      <p className="muted">{warmupText(view)}</p>
      {view.lastRun?.truncated && (
        <div className="notice warning" role="status">
          The last pass hit a bound and read only part of the window
          {view.lastRun.leftOut
            ? `, and left out ${view.lastRun.leftOut} new findings about subjects that had many`
            : ""}
          .
        </div>
      )}
      <Panel title="Findings">
        {view.findings.length === 0 ? (
          <Empty title="No Findings">
            Nothing unusual in what the detectors read. Check their state below:
            a detector with no data or still learning finds nothing.
          </Empty>
        ) : (
          <div className="table-scroll">
            <table aria-label="Behaviour findings">
              <thead>
                <tr>
                  <th>Finding</th>
                  <th>Severity</th>
                  <th>Server</th>
                  <th>Last Seen</th>
                </tr>
              </thead>
              <tbody>
                {view.findings.map((b) => (
                  <tr key={b.id}>
                    <td>
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => setOpen(b)}
                      >
                        {b.finding.title}
                      </button>
                      <div className="muted">{b.finding.summary}</div>
                    </td>
                    <td>
                      <Sev f={b.finding} />
                    </td>
                    <td>{b.server || "WeManageIt"}</td>
                    <td>
                      <Ago at={b.updatedAt} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Detectors">
        <DetectorTable detectors={view.detectors} />
        <p className="help-text">
          TLS certificates, cloud audit logs and syslog or journal files are
          read offline by wmi security hunt; Core reads flows, DNS records from
          the IDS add-ons and its own sign-ins.
        </p>
      </Panel>
      {open && (
        <FindingDialog
          item={open}
          canManage={view.canManage}
          onClose={() => setOpen(null)}
          onChanged={() => void load()}
        />
      )}
      {settings && (
        <SettingsDialog
          view={view}
          onClose={() => setSettings(false)}
          onSaved={() => {
            setSettings(false);
            void load();
          }}
        />
      )}
    </>
  );
}
