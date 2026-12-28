// Cloudflare changes (FW6, docs/FIREWALL.md#cloudflare-changes): access
// rules, Under Attack mode and pushing CrowdSec's bans, each previewed and
// confirmed by typing what it names. Administrators only.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { MetricStrip, Panel, Status } from "../../components/workspace";
import type { CloudflareConnection } from "./model";
import {
  cfRuleStateText,
  type CloudflareChanges,
  type CloudflareKind,
  type CloudflarePreview,
  type CloudflareRule,
} from "./fw6";

const titles: Record<CloudflareKind, string> = {
  block: "Block Address",
  unblock: "Remove Rules",
  under_attack: "Turn On Under Attack Mode",
  restore: "Restore Security Level",
  sync_on: "Push CrowdSec Bans",
  sync_off: "Stop Pushing CrowdSec Bans",
};

export function CloudflareChangeDialog({
  kind,
  connection,
  rules = [],
  maxHours,
  initialValue = "",
  onClose,
  onDone,
}: {
  kind: CloudflareKind;
  connection: CloudflareConnection;
  rules?: CloudflareRule[];
  maxHours: number;
  /** initialValue fills the address (from the Investigate tab). */
  initialValue?: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [zones, setZones] = useState<string[]>(
      connection.zones.length === 1 ? [connection.zones[0].id] : [],
    ),
    [value, setValue] = useState(initialValue),
    [mode, setMode] = useState("block"),
    [hours, setHours] = useState(
      kind === "under_attack" ? Math.min(4, maxHours) : 24,
    ),
    [max, setMax] = useState(200),
    [note, setNote] = useState(""),
    [preview, setPreview] = useState<CloudflarePreview | null>(null),
    [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const body = () => ({
    kind,
    connection: connection.id,
    zones,
    value,
    mode,
    hours,
    max,
    note,
    rules: rules.map((r) => r.id),
  });
  const pickZones = kind !== "unblock" && kind !== "sync_off";
  async function check() {
    setBusy(true);
    setError("");
    try {
      setPreview(
        await api<CloudflarePreview>(
          "/firewall/cloudflare/changes/preview",
          "POST",
          body(),
        ),
      );
      setTyped("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function run() {
    if (!preview) return;
    setBusy(true);
    setError("");
    try {
      await api("/firewall/cloudflare/changes", "POST", {
        ...body(),
        digest: preview.digest,
        confirm: typed,
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={titles[kind]} onClose={onClose} medium>
      <ErrorBox error={error} />
      {!preview ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void check();
          }}
        >
          {pickZones && (
            <fieldset>
              <legend>Zones of {connection.name}</legend>
              {connection.zones.map((z) => (
                <label className="check" key={z.id}>
                  <input
                    type="checkbox"
                    checked={zones.includes(z.id)}
                    onChange={(e) =>
                      setZones((list) =>
                        e.target.checked
                          ? [...list, z.id]
                          : list.filter((x) => x !== z.id),
                      )
                    }
                  />{" "}
                  {z.name}{" "}
                  <small className="help-text">
                    security level {z.securityLevel || "unknown"}
                  </small>
                </label>
              ))}
            </fieldset>
          )}
          {kind === "block" && (
            <div className="form-grid">
              <Field
                label="Address or Range"
                hint="A single address, an IPv4 /16 or /24, or an IPv6 /32, /48 or /64."
                keepHint
              >
                <input
                  value={value}
                  spellCheck={false}
                  placeholder="203.0.113.7"
                  onChange={(e) => setValue(e.target.value)}
                />
              </Field>
              <Field label="Action">
                <select value={mode} onChange={(e) => setMode(e.target.value)}>
                  <option value="block">Block</option>
                  <option value="managed_challenge">Challenge</option>
                </select>
              </Field>
              <Field label="For (Hours)" hint="1 to 720.">
                <input
                  type="number"
                  min={1}
                  max={720}
                  value={hours}
                  onChange={(e) =>
                    setHours(Math.round(Number(e.target.value) || 0))
                  }
                />
              </Field>
              <Field label="Note" hint="Optional, kept with the rule.">
                <input
                  value={note}
                  maxLength={200}
                  onChange={(e) => setNote(e.target.value)}
                />
              </Field>
            </div>
          )}
          {kind === "under_attack" && (
            <Field label="For (Hours)" hint={`1 to ${maxHours} (a setting).`}>
              <input
                type="number"
                min={1}
                max={maxHours}
                value={hours}
                onChange={(e) =>
                  setHours(Math.round(Number(e.target.value) || 0))
                }
              />
            </Field>
          )}
          {kind === "sync_on" && (
            <div className="form-grid">
              <Field label="Action">
                <select value={mode} onChange={(e) => setMode(e.target.value)}>
                  <option value="block">Block</option>
                  <option value="managed_challenge">Challenge</option>
                </select>
              </Field>
              <Field label="At Most (Bans)" hint="1 to 1,000.">
                <input
                  type="number"
                  min={1}
                  max={1000}
                  value={max}
                  onChange={(e) =>
                    setMax(Math.round(Number(e.target.value) || 0))
                  }
                />
              </Field>
            </div>
          )}
          {kind === "unblock" && (
            <ul className="plain-list">
              {rules.map((r) => (
                <li key={r.id}>
                  {r.kind === "security_level"
                    ? "Under Attack mode"
                    : `${r.mode === "managed_challenge" ? "Challenge" : "Block"} of ${r.value}`}{" "}
                  on {r.zone}
                </li>
              ))}
            </ul>
          )}
          <p className="help-text">
            The preview shows exactly what changes in Cloudflare. Nothing
            changes yet.
          </p>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="submit"
              className="primary"
              disabled={busy || (pickZones && zones.length === 0)}
            >
              {busy ? "Checking…" : "Preview Change"}
            </button>
          </div>
        </form>
      ) : (
        <>
          <ul className="plain-list">
            {preview.lines.map((l) => (
              <li key={l}>{l}</li>
            ))}
          </ul>
          {preview.warnings.map((w) => (
            <p className="notice warning" role="note" key={w}>
              {w}
            </p>
          ))}
          <Field label="Type to Confirm" hint={preview.confirm} keepHint>
            <input
              value={typed}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setTyped(e.target.value)}
            />
          </Field>
          <p className="help-text">
            This asks you to sign in again and checks the change calendar.
            {preview.needsApproval
              ? " It then waits for another administrator to approve it."
              : " It then runs at once."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setPreview(null)}>
              Back
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy || typed.trim() !== preview.confirm}
              onClick={() => void run()}
            >
              {busy ? "Starting…" : titles[kind]}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

function AllowDialog({
  connection,
  onClose,
  onDone,
}: {
  connection: CloudflareConnection;
  onClose: () => void;
  onDone: () => void;
}) {
  const [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const on = !connection.writes;
  async function save() {
    setBusy(true);
    setError("");
    try {
      await api(
        `/firewall/cloudflare/connections/${connection.id}/writes`,
        "PUT",
        { writes: on, confirm: typed },
      );
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={on ? "Allow Changes" : "Stop Changes"}
      onClose={onClose}
      medium
    >
      <ErrorBox error={error} />
      {on ? (
        <>
          <p className="help-text">
            WeManageIt may then add access rules, turn on Under Attack mode and
            push CrowdSec's bans on {connection.name}'s zones, each after a
            preview. The token needs Zone Firewall Services Edit and Zone
            Settings Edit.
          </p>
          <Field
            label="Type the Connection's Name"
            hint={connection.name}
            keepHint
          >
            <input
              value={typed}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setTyped(e.target.value)}
            />
          </Field>
        </>
      ) : (
        <p className="help-text">
          Changes waiting on {connection.name} are refused and pushing stops.
          Rules WeManageIt already made stay until their end date.
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || (on && typed.trim() !== connection.name)}
          onClick={() => void save()}
        >
          {on ? "Allow Changes" : "Stop Changes"}
        </button>
      </div>
    </Modal>
  );
}

/** CloudflareChangesPanel lists the rules WeManageIt made and the changes
 * asked for, with the actions on each connection. */
export function CloudflareChangesPanel({
  connections,
}: {
  connections: CloudflareConnection[];
}) {
  const [data, setData] = useState<CloudflareChanges | null>(null),
    [error, setError] = useState(""),
    [dialog, setDialog] = useState<{
      kind: CloudflareKind;
      connection: CloudflareConnection;
      rules?: CloudflareRule[];
    } | null>(null),
    [allowing, setAllowing] = useState<CloudflareConnection | null>(null);
  const load = useCallback(async () => {
    try {
      setData(await api<CloudflareChanges>("/firewall/cloudflare/changes"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall"], load);
  if (!data) return <ErrorBox error={error} />;
  const active = data.rules.filter((r) => r.state === "active");
  const done = () => {
    setDialog(null);
    setAllowing(null);
    void load();
  };
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Changes in Cloudflare">
        {!data.on && (
          <p className="notice" role="note">
            Cloudflare Changes are off in the firewall settings. WeManageIt
            changes nothing in Cloudflare.
          </p>
        )}
        <MetricStrip
          label="Cloudflare changes"
          items={[
            {
              label: "Access Rules Active",
              value: active.filter((r) => r.kind === "access_rule").length,
            },
            {
              label: "Under Attack Periods",
              value: active.filter((r) => r.kind === "security_level").length,
            },
            {
              label: "Waiting for Approval",
              value: data.actions.filter((a) => a.state === "approval").length,
            },
          ]}
        />
        {connections.map((c) => (
          <section key={c.id} aria-label={`Changes on ${c.name}`}>
            <div className="toolbar">
              <strong>{c.name}</strong>
              <Status tone={c.writes ? "good" : "neutral"}>
                {c.writes ? "Changes Allowed" : "Read Only"}
              </Status>
              {c.sync?.enabled && (
                <Status tone="good">
                  Pushing CrowdSec Bans ({c.sync.pushed})
                </Status>
              )}
              <button type="button" onClick={() => setAllowing(c)}>
                {c.writes ? "Stop Changes" : "Allow Changes"}
              </button>
              {data.on && c.writes && (
                <>
                  <button
                    type="button"
                    onClick={() => setDialog({ kind: "block", connection: c })}
                  >
                    Block Address
                  </button>
                  <button
                    type="button"
                    onClick={() =>
                      setDialog({ kind: "under_attack", connection: c })
                    }
                  >
                    Under Attack
                  </button>
                  {c.sync?.enabled ? (
                    <button
                      type="button"
                      onClick={() =>
                        setDialog({ kind: "sync_off", connection: c })
                      }
                    >
                      Stop Pushing
                    </button>
                  ) : (
                    <button
                      type="button"
                      onClick={() =>
                        setDialog({ kind: "sync_on", connection: c })
                      }
                    >
                      Push CrowdSec Bans
                    </button>
                  )}
                </>
              )}
            </div>
            {c.sync?.message && <p className="panel-note">{c.sync.message}</p>}
          </section>
        ))}
      </Panel>
      <Panel title="Rules WeManageIt Made" flush>
        {data.rules.length === 0 ? (
          <p className="panel-note">None yet.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Cloudflare rules WeManageIt made">
              <thead>
                <tr>
                  <th>Rule</th>
                  <th>Zone</th>
                  <th>State</th>
                  <th>Until</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {data.rules.map((r) => {
                  const st = cfRuleStateText(r.state);
                  const conn = connections.find((c) => c.name === r.connection);
                  return (
                    <tr key={r.id}>
                      <td>
                        {r.kind === "security_level" ? (
                          <>Under Attack mode</>
                        ) : (
                          <>
                            {r.mode === "managed_challenge"
                              ? "Challenge"
                              : "Block"}{" "}
                            <code>{r.value}</code>
                          </>
                        )}
                        <div className="muted">
                          {r.source === "crowdsec_sync"
                            ? "Pushed from CrowdSec"
                            : r.source === "response"
                              ? "Active response"
                              : `By ${r.createdBy}`}
                        </div>
                      </td>
                      <td>
                        {r.zone}
                        <div className="muted">{r.connection}</div>
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {r.message && <div className="muted">{r.message}</div>}
                      </td>
                      <td className="nowrap">
                        {formatDateTime(r.removedAt ?? r.expiresAt)}
                      </td>
                      <td>
                        {r.state === "active" && conn && (
                          <button
                            type="button"
                            onClick={() =>
                              setDialog(
                                r.kind === "security_level"
                                  ? {
                                      kind: "restore",
                                      connection: {
                                        ...conn,
                                        zones: conn.zones.filter(
                                          (z) => z.id === r.zoneId,
                                        ),
                                      },
                                    }
                                  : {
                                      kind: "unblock",
                                      connection: conn,
                                      rules: [r],
                                    },
                              )
                            }
                          >
                            {r.kind === "security_level" ? "Restore" : "Remove"}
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
      </Panel>
      <Panel title="Recent Cloudflare Changes" flush>
        {data.actions.length === 0 ? (
          <p className="panel-note">None yet.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Recent Cloudflare changes">
              <thead>
                <tr>
                  <th>When</th>
                  <th>Change</th>
                  <th>State</th>
                  <th>By</th>
                </tr>
              </thead>
              <tbody>
                {data.actions.map((a) => (
                  <tr key={a.id}>
                    <td className="nowrap">{formatDateTime(a.createdAt)}</td>
                    <td>
                      {titles[a.kind as CloudflareKind] ?? a.kind}
                      {a.value && (
                        <>
                          {" "}
                          <code>{a.value}</code>
                        </>
                      )}
                      <div className="muted">
                        {a.zones.map((z) => z.name).join(", ") || a.connection}
                      </div>
                    </td>
                    <td>
                      <Status
                        tone={
                          a.state === "done"
                            ? "good"
                            : a.state === "failed" || a.state === "rejected"
                              ? "bad"
                              : "warn"
                        }
                      >
                        {a.state === "approval"
                          ? "Waiting for Approval"
                          : a.state[0].toUpperCase() + a.state.slice(1)}
                      </Status>
                      {a.message && <div className="muted">{a.message}</div>}
                      {a.results
                        .filter((r) => !r.ok)
                        .map((r) => (
                          <div className="muted" key={r.zone}>
                            {r.zone}: {r.message}
                          </div>
                        ))}
                    </td>
                    <td>
                      {a.requestedByName}
                      {a.answeredBy && (
                        <div className="muted">approved by {a.answeredBy}</div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {dialog && (
        <CloudflareChangeDialog
          kind={dialog.kind}
          connection={dialog.connection}
          rules={dialog.rules}
          maxHours={data.underAttackHours}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      )}
      {allowing && (
        <AllowDialog
          connection={allowing}
          onClose={() => setAllowing(null)}
          onDone={done}
        />
      )}
    </>
  );
}
