// Active Response tab (FW6, docs/FIREWALL.md#active-response): rules that
// ban addresses which keep being refused, through CrowdSec's and Fail2ban's
// own guarded paths or Cloudflare access rules. Rules start in Dry Run;
// enforcing one is previewed and confirmed by typing its name.
import { useCallback, useEffect, useState } from "react";
import { Pause, Play, Plus } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { MetricStrip, Panel, Status } from "../../components/workspace";
import { sourceLabel, sourceLabels, type FirewallSettings } from "./model";
import {
  emptySpec,
  engineNames,
  modeText,
  responseActions,
  responseStateText,
  type ActiveResponseItem,
  type ActiveResponseView,
  type ResponseRule,
  type ResponseSpec,
  type RulePreview,
  type ThreatView,
} from "./fw6";
import type { CloudflareConnection } from "./model";

type Choice = { id: string; name: string };

const num = (v: string) => Math.round(Number(v) || 0);

function toggle(list: string[], id: string, on: boolean) {
  return on ? [...new Set([...list, id])] : list.filter((x) => x !== id);
}

function Checks({
  legend,
  options,
  value,
  onChange,
}: {
  legend: string;
  options: Choice[];
  value: string[];
  onChange: (v: string[]) => void;
}) {
  return (
    <fieldset>
      <legend>{legend}</legend>
      {options.length === 0 && <p className="help-text">None to choose.</p>}
      {options.map((o) => (
        <label className="check" key={o.id}>
          <input
            type="checkbox"
            checked={value.includes(o.id)}
            onChange={(e) => onChange(toggle(value, o.id, e.target.checked))}
          />{" "}
          {o.name}
        </label>
      ))}
    </fieldset>
  );
}

function RuleDialog({
  rule,
  admin,
  engines,
  onClose,
  onSaved,
}: {
  rule: ResponseRule | null;
  admin: boolean;
  engines: string[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(rule?.name ?? ""),
    [description, setDescription] = useState(rule?.description ?? ""),
    [spec, setSpec] = useState<ResponseSpec>(rule?.spec ?? emptySpec()),
    [servers, setServers] = useState<Choice[]>([]),
    [feeds, setFeeds] = useState<Choice[]>([]),
    [zones, setZones] = useState<Choice[]>([]),
    [connections, setConnections] = useState<Choice[]>([]),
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
    void api<ThreatView>("/firewall/threat-intel").then(
      (v) =>
        setFeeds(
          v.feeds
            .filter((f) => f.action === "block")
            .map((f) => ({ id: f.id, name: f.name })),
        ),
      () => undefined,
    );
    if (!admin) return;
    void api<CloudflareConnection[]>("/firewall/cloudflare/connections").then(
      (list) =>
        setZones(
          list.flatMap((c) =>
            c.zones.map((z) => ({
              id: `${c.id}/${z.id}`,
              name: `${z.name} (${c.name})`,
            })),
          ),
        ),
      () => undefined,
    );
    if (engines.includes("crowdsec"))
      void api<{ id: string; name: string }[]>("/crowdsec/connections").then(
        (list) => setConnections(list.map((c) => ({ id: c.id, name: c.name }))),
        () => undefined,
      );
  }, [admin, engines]);
  const set = (p: Partial<ResponseSpec>) => setSpec((s) => ({ ...s, ...p }));
  const has = (e: string) => spec.engines.includes(e);
  async function save() {
    setBusy(true);
    setError("");
    try {
      await api(
        rule
          ? `/firewall/response/rules/${rule.id}`
          : "/firewall/response/rules",
        rule ? "PUT" : "POST",
        { name, description, spec, version: rule?.version ?? 0 },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const engineChoices = engines
    .filter((e) => admin || e !== "cloudflare")
    .map((e) => ({ id: e, name: engineNames[e] ?? e }));
  return (
    <Modal
      title={rule ? `Change Rule “${rule.name}”` : "New Active Response Rule"}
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
          A saved rule is in Dry Run: it records whom it would ban and bans
          nothing until it is enforced.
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
        <h3>Condition</h3>
        <div className="form-grid">
          <Field label="Refusals" hint="1 to 100,000.">
            <input
              type="number"
              min={1}
              max={100000}
              value={spec.threshold}
              onChange={(e) => set({ threshold: num(e.target.value) })}
            />
          </Field>
          <Field label="Within (Minutes)" hint="1 to 1,440.">
            <input
              type="number"
              min={1}
              max={1440}
              value={spec.windowMinutes}
              onChange={(e) => set({ windowMinutes: num(e.target.value) })}
            />
          </Field>
          <Field label="Seen by at Least (Sources)" hint="1 to 8.">
            <input
              type="number"
              min={1}
              max={8}
              value={spec.minSources}
              onChange={(e) => set({ minSources: num(e.target.value) })}
            />
          </Field>
        </div>
        <div className="workspace-columns">
          <Checks
            legend="Count These Refusals"
            options={responseActions.map(([id, label]) => ({
              id,
              name: label,
            }))}
            value={spec.actions}
            onChange={(actions) => set({ actions })}
          />
          <Checks
            legend="From These Sources (None Means All)"
            options={Object.keys(sourceLabels)
              .filter((id) => id !== "netflow")
              .map((id) => ({ id, name: sourceLabel(id) }))}
            value={spec.sources}
            onChange={(sources) => set({ sources })}
          />
        </div>
        <Checks
          legend="Only Addresses Listed by These Feeds (Optional)"
          options={feeds}
          value={spec.feeds}
          onChange={(f) => set({ feeds: f })}
        />
        {spec.feeds.length > 0 && (
          <Field label="Minimum Feed Confidence" hint="0 to 100.">
            <input
              type="number"
              min={0}
              max={100}
              value={spec.minConfidence}
              onChange={(e) => set({ minConfidence: num(e.target.value) })}
            />
          </Field>
        )}
        <h3>Action</h3>
        <Checks
          legend="Ban Through"
          options={engineChoices}
          value={spec.engines}
          onChange={(e) => set({ engines: e })}
        />
        {(has("crowdsec") || has("fail2ban")) && (
          <Checks
            legend="On These Servers"
            options={servers}
            value={spec.servers}
            onChange={(s) => set({ servers: s })}
          />
        )}
        {has("crowdsec") && admin && connections.length > 0 && (
          <Checks
            legend="And These CrowdSec Local APIs"
            options={connections}
            value={spec.connections}
            onChange={(c) => set({ connections: c })}
          />
        )}
        {has("fail2ban") && (
          <Field label="Fail2ban Jail" hint="Such as sshd." keepHint>
            <input
              value={spec.jail}
              maxLength={64}
              spellCheck={false}
              onChange={(e) => set({ jail: e.target.value })}
            />
          </Field>
        )}
        {has("cloudflare") && (
          <>
            <Checks
              legend="On These Cloudflare Zones"
              options={zones}
              value={spec.zones}
              onChange={(z) => set({ zones: z })}
            />
            <Field label="Cloudflare Action">
              <select
                value={spec.cloudflareMode}
                onChange={(e) =>
                  set({
                    cloudflareMode: e.target
                      .value as ResponseSpec["cloudflareMode"],
                  })
                }
              >
                <option value="block">Block</option>
                <option value="managed_challenge">Challenge</option>
              </select>
            </Field>
          </>
        )}
        <div className="form-grid">
          <Field label="Ban for (Minutes)" hint="1 minute to 30 days.">
            <input
              type="number"
              min={1}
              max={43200}
              value={spec.durationMinutes}
              onChange={(e) => set({ durationMinutes: num(e.target.value) })}
            />
          </Field>
          <Field label="At Most (Bans an Hour)" hint="1 to 1,000.">
            <input
              type="number"
              min={1}
              max={1000}
              value={spec.maxPerHour}
              onChange={(e) => set({ maxPerHour: num(e.target.value) })}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : rule ? "Save Rule" : "Create Rule"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function EnforceDialog({
  rule,
  onClose,
  onDone,
}: {
  rule: ResponseRule;
  onClose: () => void;
  onDone: () => void;
}) {
  const [preview, setPreview] = useState<RulePreview | null>(null),
    [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<RulePreview>(`/firewall/response/rules/${rule.id}/preview`, "POST")
      .then(setPreview)
      .catch((e: unknown) => setError(message(e)));
  }, [rule.id]);
  async function enforce() {
    if (!preview) return;
    setBusy(true);
    setError("");
    try {
      await api(`/firewall/response/rules/${rule.id}/enforce`, "POST", {
        digest: preview.digest,
        confirmName: typed,
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Enforce “${rule.name}”`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!preview ? (
        !error && (
          <LoadingPlaceholder label="Previewing the rule…" kind="card" />
        )
      ) : (
        <>
          <p>{preview.text}.</p>
          <MetricStrip
            label="Rule preview"
            items={[
              {
                label: "Would Ban Now",
                value: preview.candidates.filter(
                  (c) => !c.protected && !c.responded,
                ).length,
              },
              {
                label: "Protected",
                value: preview.candidates.filter((c) => c.protected).length,
              },
              {
                label: "Approval",
                value: preview.needsApproval ? "Needed" : "Not Needed",
              },
            ]}
          />
          {preview.warnings.map((w) => (
            <p className="notice warning" role="note" key={w}>
              {w}
            </p>
          ))}
          <h3>Where It Bans</h3>
          <ul className="plain-list">
            {preview.places.map((p) => (
              <li key={p.engine}>
                <strong>{engineNames[p.engine] ?? p.engine}</strong>:{" "}
                {p.places.join(", ") || "nowhere"}
                {p.problem && (
                  <div>
                    <Status tone="bad">{p.problem}</Status>
                  </div>
                )}
              </li>
            ))}
          </ul>
          <h3>Addresses Its Condition Holds for Now</h3>
          {preview.candidates.length === 0 ? (
            <p className="panel-text">None right now.</p>
          ) : (
            <div className="table-scroll">
              <table aria-label="Addresses the rule would act on now">
                <thead>
                  <tr>
                    <th>Address</th>
                    <th>Refusals</th>
                    <th>Sources</th>
                    <th>Result</th>
                  </tr>
                </thead>
                <tbody>
                  {preview.candidates.slice(0, 50).map((c) => (
                    <tr key={c.address}>
                      <td>
                        <code>{c.address}</code>
                        {c.servers.length > 0 && (
                          <div className="muted">{c.servers.join(", ")}</div>
                        )}
                      </td>
                      <td>{c.events}</td>
                      <td>{c.sources.join(", ")}</td>
                      <td>
                        {c.protected ? (
                          <Status tone="neutral">Protected</Status>
                        ) : c.responded ? (
                          <Status tone="neutral">Already Acted On</Status>
                        ) : (
                          <Status tone="warn">Would Ban</Status>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <Field
            label="Type the Rule's Name"
            hint={preview.confirmName}
            keepHint
          >
            <input
              value={typed}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setTyped(e.target.value)}
            />
          </Field>
          <p className="help-text">
            Enforcing asks you to sign in again and checks the change calendar.
            {preview.needsApproval
              ? " The rule then waits for someone else to approve it."
              : " The rule then bans at once."}{" "}
            You own its bans: each goes through CrowdSec's or Fail2ban's own
            checks as you.
          </p>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={
                busy || !preview.on || typed.trim() !== preview.confirmName
              }
              onClick={() => void enforce()}
            >
              {busy ? "Enforcing…" : "Enforce Rule"}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

function UndoDialog({
  item,
  onClose,
  onDone,
}: {
  item: ActiveResponseItem;
  onClose: () => void;
  onDone: () => void;
}) {
  const [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function undo() {
    setBusy(true);
    setError("");
    try {
      await api(`/firewall/response/${item.id}/undo`, "POST", {
        confirm: typed,
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Undo Ban of ${item.address}`} onClose={onClose} medium>
      <ErrorBox error={error} />
      <p className="help-text">
        The ban is lifted at once everywhere the rule made it, through each
        engine's own checks, as you.
      </p>
      <ul className="plain-list">
        {item.steps.map((s, i) => (
          <li key={i}>
            {engineNames[s.engine] ?? s.engine}: {s.where}
          </li>
        ))}
      </ul>
      <Field label="Type the Address" hint={item.address} keepHint>
        <input
          value={typed}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => setTyped(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || typed.trim() !== item.address}
          onClick={() => void undo()}
        >
          {busy ? "Undoing…" : "Undo Ban"}
        </button>
      </div>
    </Modal>
  );
}

export function ResponseTab({ admin }: { admin: boolean }) {
  const [view, setView] = useState<ActiveResponseView | null>(null),
    [error, setError] = useState(""),
    [paused, setPaused] = useState(false),
    [editing, setEditing] = useState<ResponseRule | "new" | null>(null),
    [enforcing, setEnforcing] = useState<ResponseRule | null>(null),
    [undoing, setUndoing] = useState<ActiveResponseItem | null>(null);
  const load = useCallback(async () => {
    try {
      setView(await api<ActiveResponseView>("/firewall/response"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/response"], load, { enabled: !paused });
  async function dryRun(r: ResponseRule) {
    const ok = await confirmAction({
      title: `Return “${r.name}” to Dry Run?`,
      body: "The rule stops banning. Bans it already made end with their duration, or undo them below.",
      confirmLabel: "Back to Dry Run",
    });
    if (!ok) return;
    try {
      await api(`/firewall/response/rules/${r.id}/dry-run`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function archive(r: ResponseRule) {
    const ok = await confirmAction({
      title: `Archive “${r.name}”?`,
      body: "It is kept, not deleted, and no longer runs.",
      confirmLabel: "Archive",
    });
    if (!ok) return;
    try {
      await api(`/firewall/response/rules/${r.id}/archive`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading active response…" kind="overview" />
    );
  const add = view.mayManage ? (
    <button type="button" className="primary" onClick={() => setEditing("new")}>
      <Plus size={16} aria-hidden="true" /> New Rule
    </button>
  ) : undefined;
  return (
    <>
      <ErrorBox error={error} />
      <div className="toolbar">
        <p className="help-text">
          Rules ban addresses that keep being refused, through CrowdSec's and
          Fail2ban's own checks or Cloudflare. They never ban the Never Ban
          list, the management networks or WeManageIt's own addresses.
        </p>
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
      {!view.on && (
        <p className="notice warning" role="note">
          Active Response is off in the firewall settings: rules only run in Dry
          Run and ban nothing.
        </p>
      )}
      <MetricStrip
        label="Active response"
        items={[
          { label: "Bans in Force", value: view.active },
          { label: "Bans in 24 Hours", value: view.bans24h },
          { label: "Protected in 24 Hours", value: view.spared24h },
          {
            label: "Rules Enforcing",
            value: view.rules.filter((r) => r.mode === "enforce").length,
          },
        ]}
      />
      {view.rules.length === 0 ? (
        <Empty title="No Rules Yet" action={add}>
          {view.mayManage
            ? "Create a rule such as: 20 failed sign-ins in 10 minutes from 2 sources bans for 4 hours. It starts in Dry Run."
            : "People with the Firewall Active Response right create rules."}
        </Empty>
      ) : (
        <Panel title="Rules" meta={`${view.rules.length}`} action={add} flush>
          <div className="table-scroll">
            <table aria-label="Active response rules">
              <thead>
                <tr>
                  <th>Rule</th>
                  <th>Mode</th>
                  <th>Last 24 Hours</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {view.rules.map((r) => {
                  const m = modeText(r.mode);
                  return (
                    <tr key={r.id}>
                      <td>
                        {r.name}
                        <div className="muted">{r.text}</div>
                      </td>
                      <td>
                        <Status tone={m.tone}>{m.text}</Status>
                        {r.ownerName && r.mode !== "dry_run" && (
                          <div className="muted">by {r.ownerName}</div>
                        )}
                        {r.message && <div className="muted">{r.message}</div>}
                      </td>
                      <td>
                        {r.bans24h} banned
                        <div className="muted">{r.dryRuns24h} would ban</div>
                      </td>
                      <td className="nowrap">
                        {view.mayManage &&
                          (r.mode === "dry_run" || r.mode === "paused") && (
                            <>
                              <button
                                type="button"
                                onClick={() => setEnforcing(r)}
                              >
                                Enforce
                              </button>{" "}
                              <button
                                type="button"
                                onClick={() => setEditing(r)}
                              >
                                Change
                              </button>{" "}
                              <button
                                type="button"
                                onClick={() => void archive(r)}
                              >
                                Archive
                              </button>
                            </>
                          )}
                        {view.mayManage &&
                          (r.mode === "enforce" || r.mode === "approval") && (
                            <button
                              type="button"
                              onClick={() => void dryRun(r)}
                            >
                              Back to Dry Run
                            </button>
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
      <Panel title="Responses" meta="Latest 200" flush>
        {view.responses.length === 0 ? (
          <p className="panel-note">No responses yet.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Active responses">
              <thead>
                <tr>
                  <th>When</th>
                  <th>Address</th>
                  <th>Rule</th>
                  <th>State</th>
                  <th>Until</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {view.responses.map((x) => {
                  const st = responseStateText(x.state);
                  return (
                    <tr key={x.id}>
                      <td className="nowrap">{formatDateTime(x.createdAt)}</td>
                      <td>
                        <code>{x.address}</code>
                        <div className="muted">
                          {x.events} refusals, {x.sources.join(", ")}
                        </div>
                      </td>
                      <td>{x.ruleName}</td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {x.steps.map((s, i) => (
                          <div className="muted" key={i}>
                            {engineNames[s.engine] ?? s.engine}: {s.where} (
                            {s.state}){s.message && `, ${s.message}`}
                          </div>
                        ))}
                        {x.message && <div className="muted">{x.message}</div>}
                      </td>
                      <td className="nowrap">
                        {x.state === "dry_run" || x.state === "protected"
                          ? "-"
                          : formatDateTime(x.finishedAt ?? x.expiresAt)}
                        {x.finishedBy && (
                          <div className="muted">by {x.finishedBy}</div>
                        )}
                      </td>
                      <td>
                        {view.mayManage &&
                          (x.state === "active" || x.state === "partial") && (
                            <button type="button" onClick={() => setUndoing(x)}>
                              Undo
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
      {editing && (
        <RuleDialog
          rule={editing === "new" ? null : editing}
          admin={admin}
          engines={view.engines}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {enforcing && (
        <EnforceDialog
          rule={enforcing}
          onClose={() => setEnforcing(null)}
          onDone={() => {
            setEnforcing(null);
            void load();
          }}
        />
      )}
      {undoing && (
        <UndoDialog
          item={undoing}
          onClose={() => setUndoing(null)}
          onDone={() => {
            setUndoing(null);
            void load();
          }}
        />
      )}
    </>
  );
}

/** ResponseSettings is the Active Response and Cloudflare Changes part of
 * the settings. */
export function ResponseSettings({
  s,
  set,
}: {
  s: FirewallSettings;
  set: (p: Partial<FirewallSettings>) => void;
}) {
  return (
    <>
      <Panel title="Active Response">
        <label className="check">
          <input
            type="checkbox"
            checked={s.activeResponse}
            onChange={(e) => set({ activeResponse: e.target.checked })}
          />{" "}
          Allow Active Response
          <small className="help-text">
            Lets enforced rules ban. Off, rules only run in Dry Run. Turning it
            off stops every rule; bans already made end with their duration.
          </small>
        </label>
        <div className="form-grid">
          <Field label="Enforcing Needs Approval">
            <select
              value={s.responseApproval}
              onChange={(e) =>
                set({
                  responseApproval: e.target
                    .value as FirewallSettings["responseApproval"],
                })
              }
            >
              <option value="always">Always</option>
              <option value="never">Never</option>
            </select>
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={s.responseSelfApproval}
            onChange={(e) => set({ responseSelfApproval: e.target.checked })}
          />{" "}
          Whoever Enforces a Rule May Approve It
        </label>
      </Panel>
      <Panel title="Cloudflare Changes">
        <label className="check">
          <input
            type="checkbox"
            checked={s.cloudflareWrites}
            onChange={(e) => set({ cloudflareWrites: e.target.checked })}
          />{" "}
          Allow Cloudflare Changes
          <small className="help-text">
            Lets administrators add access rules, turn on Under Attack mode and
            push CrowdSec's bans, on connections that allow changes. Turning it
            off refuses changes waiting and stops pushing; rules already made
            end with their end date.
          </small>
        </label>
        <div className="form-grid">
          <Field
            label="Cloudflare Changes Need Approval"
            hint="Only changes that block more wait."
            keepHint
          >
            <select
              value={s.cloudflareApproval}
              onChange={(e) =>
                set({
                  cloudflareApproval: e.target
                    .value as FirewallSettings["cloudflareApproval"],
                })
              }
            >
              <option value="always">Always</option>
              <option value="never">Never</option>
            </select>
          </Field>
          <Field label="Longest Under Attack Period (Hours)" hint="1 to 168.">
            <input
              type="number"
              min={1}
              max={168}
              value={s.underAttackHours}
              onChange={(e) => set({ underAttackHours: num(e.target.value) })}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={s.cloudflareSelfApproval}
            onChange={(e) => set({ cloudflareSelfApproval: e.target.checked })}
          />{" "}
          Requester May Approve Cloudflare Changes
        </label>
      </Panel>
    </>
  );
}
