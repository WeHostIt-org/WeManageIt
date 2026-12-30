// Firewalls that are not on a Server (docs/FIREWALL.md#appliances-and-cloud-firewalls):
// appliances and cloud firewalls WeManageIt reads and, where their entry
// allows it, writes a rule set to. For administrators.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import { useNow } from "./live";
import { Diff } from "./Managed";
import {
  changeStateText,
  driftText,
  secondsLeft,
  type DeviceKind,
  type DiffLine,
  type ProbeCheck,
  type RuleSet,
} from "./rulesets";

type DeviceRule = {
  direction: string;
  action: string;
  protocol: string;
  source: string;
  destination: string;
  ports: string;
  interface: string;
  comment: string;
  off: boolean;
  managed: boolean;
};

type DeviceChange = {
  id: string;
  deviceId: string;
  device: string;
  ruleSetName: string;
  ruleSetVersion: number;
  kind: "apply" | "remove";
  state: string;
  confirmMode: "auto" | "manual";
  message: string;
  requestedByName: string;
  answeredBy: string;
  createdAt: string;
  until?: string;
};

type Device = {
  id: string;
  name: string;
  kind: string;
  kindName: string;
  cloud: boolean;
  url: string;
  target: string;
  user: string;
  ca: string;
  writes: boolean;
  ruleSetId: string;
  ruleSetName: string;
  ruleSetVersion: number;
  appliedVersion: number;
  drift: string;
  state: string;
  message: string;
  model: string;
  version: string;
  rules: DeviceRule[];
  readAt?: string;
  revision: number;
  change?: DeviceChange;
};

type DevicesView = {
  devices: Device[];
  kinds: DeviceKind[];
  changes: boolean;
};

type Preview = {
  device: string;
  ruleSetName: string;
  ruleSetVersion: number;
  diff: DiffLine[];
  added: number;
  removed: number;
  others: number;
  checks: ProbeCheck[];
  blocked: boolean;
  warnings: string[];
  needsApproval: boolean;
  windowSeconds: number;
  confirmMode: "auto" | "manual";
  unchanged: boolean;
  digest: string;
  confirmDevice: string;
  confirmRuleSet: string;
};

/** What each kind's address, target and credentials are called there. */
const words: Record<
  string,
  { user?: string; secret: string; extra?: string; target?: string }
> = {
  opnsense: {
    user: "API Key",
    secret: "API Secret",
    target: "Interface for Rules Without One",
  },
  pfsense: {
    secret: "API Key",
    target: "Interface for Rules Without One",
  },
  mikrotik: { user: "User Name", secret: "Password" },
  openwrt: {
    user: "User Name",
    secret: "Password",
    target: "Zone for Rules Without One",
  },
  hetzner: { secret: "API Token", target: "Firewall" },
  digitalocean: { secret: "API Token", target: "Firewall" },
  ovh: {
    user: "Application Key",
    secret: "Application Secret",
    extra: "Consumer Key",
    target: "Address Block and Address",
  },
};

function DeviceDialog({
  device,
  kinds,
  sets,
  onClose,
  onSaved,
}: {
  device: Device | null;
  kinds: DeviceKind[];
  sets: RuleSet[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [f, setF] = useState({
      name: device?.name ?? "",
      kind: device?.kind ?? kinds[0]?.id ?? "",
      url: device?.url ?? "",
      target: device?.target ?? "",
      user: device?.user ?? "",
      secret: "",
      extra: "",
      ca: device?.ca ?? "",
      writes: device?.writes ?? false,
      ruleSetId: device?.ruleSetId ?? "",
    }),
    [targets, setTargets] = useState<{ id: string; name: string }[] | null>(
      null,
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }));
  const kind = kinds.find((k) => k.id === f.kind),
    word = words[f.kind] ?? { secret: "Secret" };
  const fitting = sets.filter((s) => s.ruleset.engine === f.kind);
  const kept = device ? "Leave empty to keep the stored one." : undefined;
  async function run(step: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await step();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const list = () =>
    run(async () => {
      const t = await api<{ id: string; name: string }[]>(
        "/firewall/devices/targets",
        "POST",
        { id: device?.id ?? "", kind: f.kind, secret: f.secret },
      );
      setTargets(t);
      if (!t.some((x) => x.id === f.target)) set({ target: t[0]?.id ?? "" });
    });
  const save = (e: FormEvent) => {
    e.preventDefault();
    void run(async () => {
      const body = { ...f, revision: device?.revision ?? 0 };
      if (device) await api(`/firewall/devices/${device.id}`, "PUT", body);
      else await api("/firewall/devices", "POST", body);
      onSaved();
    });
  };
  return (
    <Modal
      title={device ? `Edit ${device.name}` : "Add Device"}
      onClose={onClose}
      wide
    >
      <ErrorBox error={error} />
      <form onSubmit={save}>
        <div className="form-grid">
          <Field label="Kind">
            <select
              value={f.kind}
              disabled={!!device}
              onChange={(e) => {
                setTargets(null);
                set({
                  kind: e.target.value,
                  url: e.target.value === "ovh" ? "eu" : "",
                  target: "",
                  ruleSetId: "",
                });
              }}
            >
              {kinds.map((k) => (
                <option key={k.id} value={k.id}>
                  {k.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Name" required>
            <input
              value={f.name}
              maxLength={80}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          {f.kind === "ovh" && (
            <Field label="Region">
              <select
                value={f.url}
                onChange={(e) => set({ url: e.target.value })}
              >
                <option value="eu">Europe</option>
                <option value="ca">Canada and Asia</option>
                <option value="us">United States</option>
              </select>
            </Field>
          )}
          {!kind?.cloud && (
            <Field
              label="Address"
              hint="Such as https://192.0.2.1. Changing it asks for the credentials again."
            >
              <input
                value={f.url}
                spellCheck={false}
                onChange={(e) => set({ url: e.target.value })}
              />
            </Field>
          )}
          {word.user && (
            <Field label={word.user}>
              <input
                value={f.user}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => set({ user: e.target.value })}
              />
            </Field>
          )}
          <Field label={word.secret} hint={kept}>
            <input
              type="password"
              value={f.secret}
              autoComplete="new-password"
              onChange={(e) => set({ secret: e.target.value })}
            />
          </Field>
          {word.extra && (
            <Field label={word.extra} hint={kept}>
              <input
                type="password"
                value={f.extra}
                autoComplete="new-password"
                onChange={(e) => set({ extra: e.target.value })}
              />
            </Field>
          )}
          {word.target &&
            (kind?.lists ? (
              <Field
                label={word.target}
                hint={
                  targets?.length === 0
                    ? "The account has none yet. Make one there first."
                    : undefined
                }
              >
                <select
                  value={f.target}
                  onChange={(e) => set({ target: e.target.value })}
                >
                  {!targets && (
                    <option value={f.target}>
                      {f.target || "Load the List First"}
                    </option>
                  )}
                  {targets?.map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.name}
                    </option>
                  ))}
                </select>
              </Field>
            ) : (
              <Field
                label={word.target}
                hint={
                  f.kind === "ovh"
                    ? "Such as 192.0.2.0/28 192.0.2.4"
                    : "Such as wan"
                }
              >
                <input
                  value={f.target}
                  spellCheck={false}
                  onChange={(e) => set({ target: e.target.value })}
                />
              </Field>
            ))}
          <Field
            label="Rule Set"
            hint={
              fitting.length
                ? undefined
                : `No rule set is written for ${kind?.name ?? "this kind"} yet.`
            }
          >
            <select
              value={f.ruleSetId}
              onChange={(e) => set({ ruleSetId: e.target.value })}
            >
              <option value="">None, Read Only</option>
              {fitting.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        {kind?.lists && (
          <button
            type="button"
            disabled={busy || (!f.secret && !device)}
            onClick={() => void list()}
          >
            Load Firewalls
          </button>
        )}
        {!kind?.cloud && (
          <Field
            label="Certificate Authority"
            hint="In PEM form, for a certificate that is not publicly trusted. The connection is always checked."
          >
            <textarea
              rows={3}
              value={f.ca}
              spellCheck={false}
              onChange={(e) => set({ ca: e.target.value })}
            />
          </Field>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={f.writes}
            onChange={(e) => set({ writes: e.target.checked })}
          />{" "}
          Allow Changes
          <small className="help-text">
            Off only reads the device. With it on, a change still needs a
            preview and the names typed back. WeManageIt never touches rules it
            did not make.
          </small>
        </label>
        <div className="form-actions sticky-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !f.name.trim()}
          >
            {busy ? "Saving…" : device ? "Save" : "Add Device"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ApplyDialog({
  device,
  kind,
  onClose,
  onDone,
}: {
  device: Device;
  kind: "apply" | "remove";
  onClose: () => void;
  onDone: () => void;
}) {
  const [p, setP] = useState<Preview | null>(null),
    [name, setName] = useState(""),
    [ruleSet, setRuleSet] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    api<Preview>(`/firewall/devices/${device.id}/changes/preview`, "POST", {
      kind,
    })
      .then((x) => live && setP(x))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [device.id, kind]);
  async function apply() {
    if (!p) return;
    setBusy(true);
    setError("");
    try {
      await api(`/firewall/devices/${device.id}/changes`, "POST", {
        kind,
        confirmMode: p.confirmMode,
        windowSeconds: p.windowSeconds,
        digest: p.digest,
        confirmDevice: name,
        confirmRuleSet: ruleSet,
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        kind === "apply"
          ? `Apply ${device.ruleSetName} to ${device.name}`
          : `Remove WeManageIt's Rules from ${device.name}`
      }
      onClose={onClose}
      wide
    >
      <ErrorBox error={error} />
      {!p && !error && (
        <p className="panel-note" role="status">
          Reading {device.name}…
        </p>
      )}
      {p && (
        <>
          <MetricStrip
            label="Change preview"
            items={[
              { label: "Rules Added", value: p.added },
              { label: "Rules Removed", value: p.removed },
              { label: "Rules of Others, Kept", value: p.others },
              {
                label: "Approval",
                value: p.needsApproval ? "Needed" : "Not Needed",
              },
            ]}
          />
          {p.unchanged && (
            <p className="notice" role="status">
              {device.name} already has these rules.
            </p>
          )}
          {p.blocked && (
            <p className="notice error" role="alert">
              This change would block a management path below, so it cannot be
              applied.
            </p>
          )}
          {p.warnings.map((w) => (
            <p className="notice warning" role="note" key={w}>
              {w}
            </p>
          ))}
          {p.checks.length > 0 && (
            <ul className="plain-list" aria-label="Management paths">
              {p.checks.map((c) => (
                <li key={c.name}>
                  <Status tone={c.ok ? "good" : "bad"}>
                    {c.ok ? "Stays Open" : "Blocked"}
                  </Status>{" "}
                  {c.name}
                </li>
              ))}
            </ul>
          )}
          <Diff lines={p.diff} label="Difference in WeManageIt's rules" />
          <div className="form-grid">
            <Field
              label="Type the Device's Name"
              hint={p.confirmDevice}
              keepHint
            >
              <input
                value={name}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field
              label={
                kind === "remove" ? "Type remove" : "Type the Rule Set's Name"
              }
              hint={p.confirmRuleSet}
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
            {p.confirmMode === "manual"
              ? `Check that you can still get in, then press Keep Rules within ${p.windowSeconds} seconds. Otherwise the previous rules come back.`
              : `The previous rules come back unless Core still reaches the device within ${p.windowSeconds} seconds.`}
          </p>
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={
            busy ||
            !p ||
            p.blocked ||
            p.unchanged ||
            name.trim() !== p.confirmDevice ||
            ruleSet.trim() !== p.confirmRuleSet
          }
          onClick={() => void apply()}
        >
          {busy ? "Applying…" : kind === "remove" ? "Remove" : "Apply"}
        </button>
      </div>
    </Modal>
  );
}

function RulesDialog({
  device,
  onClose,
}: {
  device: Device;
  onClose: () => void;
}) {
  return (
    <Modal title={`Rules on ${device.name}`} onClose={onClose} wide>
      {device.rules.length === 0 ? (
        <p className="panel-note">No rules.</p>
      ) : (
        <div className="table-scroll">
          <table aria-label={`Rules on ${device.name}`}>
            <thead>
              <tr>
                <th>Rule</th>
                <th>From</th>
                <th>To</th>
                <th>Interface</th>
                <th>Kept By</th>
              </tr>
            </thead>
            <tbody>
              {device.rules.map((r, i) => (
                <tr key={i}>
                  <td>
                    {[r.action, r.direction, r.protocol || "any"].join(" ")}
                    {r.off && <Status tone="neutral">Off</Status>}
                    {r.comment && <div className="muted">{r.comment}</div>}
                  </td>
                  <td>
                    <code>{r.source || "any"}</code>
                  </td>
                  <td>
                    <code>
                      {r.destination || "any"}
                      {r.ports && ` port ${r.ports}`}
                    </code>
                  </td>
                  <td>{r.interface || "-"}</td>
                  <td>{r.managed ? "WeManageIt" : "Others, read only"}</td>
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
      </div>
    </Modal>
  );
}

/** DevicesTab lists the appliances and cloud firewalls. */
export function DevicesTab() {
  const [view, setView] = useState<DevicesView | null>(null),
    [changes, setChanges] = useState<DeviceChange[]>([]),
    [sets, setSets] = useState<RuleSet[]>([]),
    [dialog, setDialog] = useState<{
      at: "edit" | "apply" | "remove" | "rules";
      device: Device | null;
    } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const now = useNow();
  const load = useCallback(async () => {
    try {
      const [v, c, s] = await Promise.all([
        api<DevicesView>("/firewall/devices"),
        api<DeviceChange[]>("/firewall/device-changes"),
        api<RuleSet[]>("/firewall/rulesets"),
      ]);
      setView(v);
      setChanges(c);
      setSets(s);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/devices", "api:/firewall/rules"], load);
  async function act(path: string, method = "POST") {
    setBusy(true);
    try {
      await api(path, method);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove(d: Device) {
    const own = d.rules.filter((r) => r.managed).length;
    if (
      await confirmAction({
        title: `Remove “${d.name}”?`,
        body: own
          ? `WeManageIt forgets this device and its credentials. Its ${own} rules stay on the device; remove them first if you do not want them there.`
          : "WeManageIt forgets this device and its credentials. Nothing changes on the device.",
        confirmLabel: "Remove",
      })
    )
      await act(
        `/firewall/devices/${d.id}?revision=${d.revision}${own ? "&leaveRules=true" : ""}`,
        "DELETE",
      );
  }
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading firewall devices…" kind="card" />
    );
  const done = () => {
    setDialog(null);
    void load();
  };
  return (
    <>
      <ErrorBox error={error} />
      {view.devices
        .filter((d) => d.change)
        .map((d) => {
          const c = d.change!,
            left = secondsLeft(c.until ?? null, now);
          return (
            <div className="notice warning" role="status" key={d.id}>
              <strong>{d.name}:</strong> {changeStateText(c.state).text}.{" "}
              {c.state === "confirming" &&
                (left > 0
                  ? `The previous rules come back in ${left} seconds unless the change is kept.`
                  : "The window has ended.")}
              {c.message}
              <div className="form-actions">
                {c.state === "confirming" && c.confirmMode === "manual" && (
                  <button
                    type="button"
                    className="primary"
                    disabled={busy}
                    onClick={() =>
                      void act(`/firewall/device-changes/${c.id}/keep`)
                    }
                  >
                    Keep Rules
                  </button>
                )}
                {c.state !== "restoring" && (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() =>
                      void act(`/firewall/device-changes/${c.id}/rollback`)
                    }
                  >
                    {c.state === "confirming"
                      ? "Roll Back Now"
                      : "Cancel Change"}
                  </button>
                )}
              </div>
            </div>
          );
        })}
      <div className="toolbar">
        <button
          type="button"
          className="primary"
          onClick={() => setDialog({ at: "edit", device: null })}
        >
          <Plus size={16} aria-hidden="true" /> Add Device
        </button>
      </div>
      {view.devices.length === 0 ? (
        <Empty title="No Appliances or Cloud Firewalls Yet">
          Add an OPNsense, pfSense, MikroTik or OpenWrt router, or a Hetzner
          Cloud, DigitalOcean or OVHcloud firewall, to see its rules here.
        </Empty>
      ) : (
        <Panel
          title="Appliances and Cloud Firewalls"
          detail="Read every 10 minutes. WeManageIt changes only the rules it made itself."
          flush
        >
          <div className="table-scroll">
            <table aria-label="Appliances and cloud firewalls">
              <thead>
                <tr>
                  <th>Device</th>
                  <th>State</th>
                  <th>Rules</th>
                  <th>Rule Set</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {view.devices.map((d) => {
                  const own = d.rules.filter((r) => r.managed).length,
                    drift = driftText(d.drift),
                    ready = d.writes && view.changes && !d.change;
                  return (
                    <tr key={d.id}>
                      <td>
                        {d.name}
                        <div className="muted">
                          {[d.kindName, d.version, d.model]
                            .filter(Boolean)
                            .join(", ")}
                        </div>
                      </td>
                      <td>
                        {d.state === "error" ? (
                          <>
                            <Status tone="bad">Cannot Be Read</Status>
                            <div className="muted">{d.message}</div>
                          </>
                        ) : d.readAt ? (
                          <Status tone="good">Read</Status>
                        ) : (
                          <Status tone="unknown">Not Read Yet</Status>
                        )}
                        {d.readAt && (
                          <div className="muted">
                            <Ago at={d.readAt} />
                          </div>
                        )}
                      </td>
                      <td>
                        {own} of WeManageIt
                        <div className="muted">
                          {d.rules.length - own} of others
                        </div>
                      </td>
                      <td>
                        {d.ruleSetName || "None"}
                        {d.ruleSetName && (
                          <div>
                            <Status tone={drift.tone}>{drift.text}</Status>
                          </div>
                        )}
                        {!d.writes && <div className="muted">Read only</div>}
                      </td>
                      <td>
                        <ActionGroup
                          target={d.name}
                          main={[
                            ...(ready && d.ruleSetId
                              ? [
                                  {
                                    label: "Apply",
                                    onSelect: () =>
                                      setDialog({ at: "apply", device: d }),
                                  },
                                ]
                              : []),
                            {
                              label: "Rules",
                              onSelect: () =>
                                setDialog({ at: "rules", device: d }),
                            },
                          ]}
                          more={[
                            {
                              label: "Read Now",
                              disabled: busy,
                              onSelect: () =>
                                void act(`/firewall/devices/${d.id}/read`),
                            },
                            {
                              label: "Edit",
                              onSelect: () =>
                                setDialog({ at: "edit", device: d }),
                            },
                            ...(ready && own > 0
                              ? [
                                  {
                                    label: "Remove Rules",
                                    danger: true,
                                    onSelect: () =>
                                      setDialog({ at: "remove", device: d }),
                                  },
                                ]
                              : []),
                            {
                              label: "Remove Device",
                              danger: true,
                              disabled: busy || !!d.change,
                              reason: d.change
                                ? "A change is still waiting to be kept."
                                : undefined,
                              onSelect: () => void remove(d),
                            },
                          ]}
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {!view.changes && view.devices.some((d) => d.writes) && (
        <p className="help-text">
          Rule changes are off. Turn them on in the firewall settings to apply a
          rule set.
        </p>
      )}
      {changes.length > 0 && (
        <Panel title="Changes" flush>
          <div className="table-scroll">
            <table aria-label="Changes to firewall devices">
              <thead>
                <tr>
                  <th>When</th>
                  <th>Device</th>
                  <th>Change</th>
                  <th>State</th>
                  <th>By</th>
                </tr>
              </thead>
              <tbody>
                {changes.map((c) => {
                  const st = changeStateText(c.state);
                  return (
                    <tr key={c.id}>
                      <td className="nowrap">{formatDateTime(c.createdAt)}</td>
                      <td>{c.device}</td>
                      <td>
                        {c.kind === "remove"
                          ? "Remove WeManageIt's rules"
                          : `${c.ruleSetName} (version ${c.ruleSetVersion})`}
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {c.message && <div className="muted">{c.message}</div>}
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
        </Panel>
      )}
      {dialog?.at === "edit" && (
        <DeviceDialog
          device={dialog.device}
          kinds={view.kinds}
          sets={sets}
          onClose={() => setDialog(null)}
          onSaved={done}
        />
      )}
      {dialog?.device && (dialog.at === "apply" || dialog.at === "remove") && (
        <ApplyDialog
          device={dialog.device}
          kind={dialog.at}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {dialog?.at === "rules" && dialog.device && (
        <RulesDialog device={dialog.device} onClose={() => setDialog(null)} />
      )}
    </>
  );
}
