// Rule sets and changes to WeManageIt's own nftables table (FW5,
// docs/FIREWALL.md#rule-sets-and-changes): the Rule Sets tab, the Managed
// Rules panel on a Server's Rules tab, the preview and apply dialog, the
// rule set editor and the Rule Changes settings.
import { useCallback, useEffect, useState } from "react";
import { Columns2, Plus, Trash2 } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { MetricStrip, Panel, Status } from "../../components/workspace";
import { useNow } from "./live";
import { BatchDialog, CompareDialog } from "./RuleTools";
import { engineLabel, type FirewallSettings } from "./model";
import {
  changeName,
  changeStateText,
  confirmReady,
  driftText,
  emptyRuleset,
  engineAbility,
  engineName,
  hostEngines,
  listText,
  nextRuleId,
  parseList,
  parsePortList,
  portsText,
  secondsLeft,
  type Change,
  type ChangeKind,
  type ChangePreview,
  type DeviceKind,
  type DiffLine,
  type HostGroup,
  type ManagedView,
  type Rule,
  type RuleSet,
  type Ruleset,
  type TemplateView,
} from "./rulesets";

export function Diff({ lines, label }: { lines: DiffLine[]; label: string }) {
  if (!lines.length) return <p className="panel-note">No difference.</p>;
  return (
    <pre className="diff-view" aria-label={label} tabIndex={0}>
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

function ChangeRows({ list, label }: { list: Change[]; label: string }) {
  if (!list.length) return <p className="panel-note">No changes yet.</p>;
  return (
    <div className="table-scroll">
      <table aria-label={label}>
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
          {list.map((c) => {
            const st = changeStateText(c.state);
            return (
              <tr key={c.id}>
                <td className="nowrap">{formatDateTime(c.createdAt)}</td>
                <td>{c.server}</td>
                <td>
                  {changeName(c)}
                  {c.broad && <div className="muted">Broad</div>}
                </td>
                <td>
                  <Status tone={st.tone}>{st.text}</Status>
                  {c.message && <div className="muted">{c.message}</div>}
                </td>
                <td>
                  {c.requestedByName}
                  {c.answeredBy && (
                    <div className="muted">Approved by {c.answeredBy}</div>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** ChangeDialog previews a change and applies it once the names are typed
 * back. */
export function ChangeDialog({
  environmentId,
  kind,
  onClose,
  onDone,
}: {
  environmentId: string;
  kind: ChangeKind;
  onClose: () => void;
  /** onDone gets the change that was asked for. */
  onDone: (change: Change) => void;
}) {
  const [mode, setMode] = useState<"auto" | "manual">("auto"),
    [windowSeconds, setWindowSeconds] = useState(0),
    [preview, setPreview] = useState<ChangePreview | null>(null),
    [server, setServer] = useState(""),
    [ruleSet, setRuleSet] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const body = () => ({ kind, confirmMode: mode, windowSeconds });
  async function check() {
    setBusy(true);
    setError("");
    try {
      setPreview(
        await api<ChangePreview>(
          `/environments/${environmentId}/firewall/changes/preview`,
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
      const change = await api<Change>(
        `/environments/${environmentId}/firewall/changes`,
        "POST",
        {
          ...body(),
          windowSeconds: preview.windowSeconds,
          digest: preview.digest,
          confirmServer: server,
          confirmRuleSet: ruleSet,
        },
      );
      onDone(change);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const title = {
    apply: "Apply Rule Set",
    remove: "Remove Managed Rules",
    isolate: "Isolate Server",
    release: "End Isolation",
  }[kind];
  // What is typed back: the rule set's name, or what is done.
  const verb = kind === "apply" ? "" : kind;
  return (
    <Modal title={title} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!preview ? (
        <>
          {kind === "isolate" && (
            <p>
              An isolated Server can be reached only by its agent and from the
              management networks, and can reach nothing but WeManageIt and DNS.
            </p>
          )}
          {kind === "release" && (
            <p>
              This brings back the rules WeManageIt had on the Server before it
              was isolated.
            </p>
          )}
          <p className="help-text">
            The preview reads the Server again and shows exactly what changes in
            WeManageIt's rules, and checks that SSH and the agent's connection
            stay open. Nothing changes yet.
          </p>
          <fieldset>
            <legend>Confirm</legend>
            {(
              [
                [
                  "auto",
                  "Automatic",
                  "WeManageIt confirms once the agent reaches Core after the change. This proves nothing about SSH or your own access.",
                ],
                [
                  "manual",
                  "By Hand",
                  "You press Keep Rules within the window, after checking a new SSH session works.",
                ],
              ] as const
            ).map(([id, label, hint]) => (
              <label className="check" key={id}>
                <input
                  type="radio"
                  name="confirm-mode"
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
              The Server already has these rules. Applying records that and
              changes nothing.
            </p>
          )}
          {preview.blocked && (
            <p className="notice error" role="alert">
              This change would block a management path below, so it cannot be
              applied. Change the rule set or the management networks in the
              settings.
            </p>
          )}
          {preview.warnings.map((w) => (
            <p className="notice warning" role="note" key={w}>
              {w}
            </p>
          ))}
          <h3>Management Paths</h3>
          <div className="table-scroll">
            <table aria-label="Management paths checked against the result">
              <thead>
                <tr>
                  <th>Path</th>
                  <th>Result</th>
                </tr>
              </thead>
              <tbody>
                {preview.checks.map((c) => (
                  <tr key={c.name}>
                    <td>{c.name}</td>
                    <td>
                      <Status tone={c.ok ? "good" : "bad"}>
                        {c.ok ? "Stays Open" : "Blocked"}
                      </Status>
                      {c.rule && <div className="muted">{c.rule}</div>}
                    </td>
                  </tr>
                ))}
                {preview.checks.length === 0 && (
                  <tr>
                    <td colSpan={2}>Removing the rules can only allow more.</td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <h3>Difference in WeManageIt's Rules</h3>
          <p className="help-text">Written to {engineName(preview.engine)}.</p>
          <Diff lines={preview.diff} label="Difference in the rules" />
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
              label={verb ? `Type ${verb}` : "Type the Rule Set's Name"}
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
            confirmed within {preview.windowSeconds} seconds.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setPreview(null)}>
              Back
            </button>
            <button
              type="button"
              className={kind === "isolate" ? "danger" : "primary"}
              disabled={busy || !confirmReady(preview, server, ruleSet)}
              onClick={() => void apply()}
            >
              {busy
                ? "Applying…"
                : {
                    apply: "Apply",
                    remove: "Remove",
                    isolate: "Isolate Server",
                    release: "End Isolation",
                  }[kind]}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

function RuleList({
  rules,
  policy,
  engine,
  label,
}: {
  rules: { id: string; text: string }[];
  policy?: string;
  engine?: string;
  label: string;
}) {
  return (
    <>
      {engine && (
        <p className="panel-note">
          Written to {engineName(engine)}. What no rule here decides goes on to
          its own rules.
        </p>
      )}
      {policy && !engine && (
        <p className="panel-note">
          Incoming traffic no rule matches:{" "}
          <strong>{policy === "drop" ? "Dropped" : "Allowed"}</strong>
        </p>
      )}
      {rules.length === 0 ? (
        <p className="panel-note">No rules.</p>
      ) : (
        <ol className="plain-list" aria-label={label}>
          {rules.map((r) => (
            <li key={r.id}>
              <code>{r.id}</code> {r.text}
            </li>
          ))}
        </ol>
      )}
    </>
  );
}

/** ManagedPanel is a Server's WeManageIt rules on its Rules tab. */
export function ManagedPanel({ environmentId }: { environmentId: string }) {
  const [view, setView] = useState<ManagedView | null>(null),
    [dialog, setDialog] = useState<"" | ChangeKind>(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const now = useNow();
  const load = useCallback(async () => {
    try {
      setView(
        await api<ManagedView>(
          `/environments/${environmentId}/firewall/managed`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [environmentId]);
  useEffect(() => {
    setView(null);
    void load();
  }, [load]);
  useLive(["api:/firewall/rules"], load);
  const open = view?.open;
  // While a change is under way, read every 2 seconds for its outcome.
  useEffect(() => {
    if (!open) return;
    const t = setInterval(() => void load(), 2000);
    return () => clearInterval(t);
  }, [open, load]);
  async function act(path: string) {
    setBusy(true);
    try {
      await api(path, "POST");
      setError("");
      void load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function adopt() {
    if (!view) return;
    const ok = await confirmAction({
      title: "Adopt Observed Rules?",
      body: `Make what WeManageIt's table on ${view.server} holds the declared rule set? Nothing changes on the Server.`,
      confirmLabel: "Adopt",
    });
    if (ok) await act(`/environments/${environmentId}/firewall/adopt`);
  }
  if (!view)
    return (
      <Panel title="Managed Rules">
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading managed rules…" kind="card" />
        )}
      </Panel>
    );
  const drift = driftText(view.drift);
  const left = open ? secondsLeft(open.until, now) : 0;
  const obs = view.observed;
  return (
    <Panel
      title="Managed Rules"
      meta={
        view.ruleSetName
          ? `${view.ruleSetName}, version ${view.version}`
          : "No rule set"
      }
    >
      <ErrorBox error={error} />
      <p>
        <Status tone={drift.tone}>{drift.text}</Status>
      </p>
      {!view.enabled && (
        <p className="help-text">
          Rule changes are off. An administrator turns them on in the firewall
          settings.
        </p>
      )}
      {view.enabled && !view.writable && (
        <p className="notice warning" role="note">
          {view.message}
        </p>
      )}
      {view.isolation && (
        <div className="notice warning" role="status">
          <strong>
            {view.drift === "isolated"
              ? "This Server is isolated."
              : "This Server should be isolated, but the rules that did it are gone or changed."}
          </strong>{" "}
          Isolated by {view.isolation.by}
          {view.isolation.since &&
            ` at ${formatDateTime(view.isolation.since)}`}
          . Ending the isolation brings back the rules from before it.
        </div>
      )}
      {!view.declared?.engine &&
        (view.controlling === "ufw" || view.controlling === "firewalld") && (
          <p className="help-text">
            WeManageIt's table works beside{" "}
            {view.controlling === "ufw" ? "UFW" : "firewalld"}: it can only
            narrow what it allows.
          </p>
        )}
      {open && (
        <div className="notice warning" role="status" aria-live="polite">
          <Status tone="warn">{changeStateText(open.state).text}</Status>{" "}
          {open.state === "confirming" &&
            (left > 0
              ? `The agent restores the previous rules in ${left} seconds unless the change is kept.`
              : "The window has ended; waiting for the agent's answer.")}
          {open.state === "approval" && " Waiting for an approver."}
          <div className="form-actions">
            {open.state === "confirming" && open.confirmMode === "manual" && (
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() => void act(`/firewall/changes/${open.id}/keep`)}
              >
                Keep Rules
              </button>
            )}
            <button
              type="button"
              disabled={busy}
              onClick={() => void act(`/firewall/changes/${open.id}/rollback`)}
            >
              {open.state === "confirming" ? "Roll Back Now" : "Cancel Change"}
            </button>
          </div>
        </div>
      )}
      {obs?.lastRollback && !open && (
        <p className="help-text">
          Last rollback {formatDateTime(obs.lastRollback.at)}:{" "}
          {obs.lastRollback.reason}
        </p>
      )}
      <div className="form-grid">
        <div>
          <h3>Declared</h3>
          {view.declared ? (
            <RuleList
              rules={view.declared.rules.map((r) => ({
                id: r.id,
                text: ruleWords(r),
              }))}
              policy={view.declared.inputPolicy}
              engine={view.declared.engine}
              label="Declared rules"
            />
          ) : (
            <p className="panel-note">
              No rule set is bound to this Server. Bind one on the Rule Sets
              tab.
            </p>
          )}
        </div>
        <div>
          <h3>On the Server</h3>
          {!obs ? (
            <p className="panel-note">{view.message}</p>
          ) : !obs.present ? (
            <p className="panel-note">
              WeManageIt has no table on this Server.
            </p>
          ) : !obs.readable ? (
            <p className="panel-note">
              The table was changed outside WeManageIt in a way it cannot read.
            </p>
          ) : (
            <RuleList
              rules={
                obs.ruleset
                  ? obs.ruleset.rules.map((r) => ({
                      id: r.id,
                      text: ruleWords(r),
                    }))
                  : view.observedRules
              }
              policy={obs.ruleset?.inputPolicy}
              engine={obs.ruleset?.engine}
              label="Rules on the Server"
            />
          )}
        </div>
      </div>
      {view.mayChange && !open && (
        <div className="form-actions">
          {view.declared && !view.isolation && (
            <button
              type="button"
              className="primary"
              onClick={() => setDialog("apply")}
            >
              {view.drift === "drifted" || view.drift === "missing"
                ? "Reapply Declared"
                : "Preview Change"}
            </button>
          )}
          {obs?.present && obs.readable && view.drift !== "in_sync" && (
            <button type="button" disabled={busy} onClick={() => void adopt()}>
              Adopt Observed
            </button>
          )}
          {obs?.present && !view.isolation && (
            <button type="button" onClick={() => setDialog("remove")}>
              Remove Managed Rules
            </button>
          )}
          {view.isolation ? (
            <button type="button" onClick={() => setDialog("release")}>
              End Isolation
            </button>
          ) : (
            <button type="button" onClick={() => setDialog("isolate")}>
              Isolate Server
            </button>
          )}
        </div>
      )}
      <h3>Recent Changes</h3>
      <ChangeRows list={view.history} label="Recent changes on this Server" />
      {dialog && (
        <ChangeDialog
          environmentId={environmentId}
          kind={dialog}
          onClose={() => setDialog("")}
          onDone={() => {
            setDialog("");
            void load();
          }}
        />
      )}
    </Panel>
  );
}

const protoLabels: Record<string, string> = {
  "": "Any",
  tcp: "TCP",
  udp: "UDP",
  icmp: "ICMP",
  icmpv6: "ICMPv6",
};

/** ruleWords says a rule in words, as Core does. */
export function ruleWords(r: Rule): string {
  const verb =
    r.action === "accept" ? "Allow" : r.action === "drop" ? "Drop" : "Reject";
  const parts = [
    verb,
    r.direction === "in"
      ? "incoming"
      : r.direction === "out"
        ? "outgoing"
        : "container-bound",
    r.proto ? (protoLabels[r.proto] ?? r.proto) : "traffic",
  ];
  if (r.ports?.length)
    parts.push(
      `on ${r.direction === "container" ? "published port " : ""}${portsText(r.ports)}`,
    );
  if (r.remote?.length)
    parts.push(
      `${r.direction === "out" ? "to" : "from"} ${listText(r.remote)}`,
    );
  if (r.local?.length)
    parts.push(`${r.direction === "out" ? "from" : "to"} ${listText(r.local)}`);
  if (r.interface) parts.push(`on ${r.interface}`);
  return parts.join(" ") + (r.comment ? ` (${r.comment})` : "");
}

const actionLabels = { accept: "Allow", drop: "Drop", reject: "Reject" };

const directionLabels = (device: boolean) => ({
  in: "Incoming",
  out: "Outgoing",
  container: device ? "Passed On" : "Published Container Port",
});

type Row = {
  rule: Rule;
  ports: string;
  remote: string;
  local: string;
};

function toRows(rs: Ruleset): Row[] {
  return rs.rules.map((r) => ({
    rule: r,
    ports: portsText(r.ports),
    remote: listText(r.remote),
    local: listText(r.local),
  }));
}

function fromRows(engine: string, policy: Ruleset["inputPolicy"], rows: Row[]) {
  let error = "";
  const rules = rows.map((row) => {
    const p = parsePortList(row.ports);
    if (p.error && !error) error = `${row.rule.id}: ${p.error}`;
    const r: Rule = {
      ...row.rule,
      ports: p.ports,
      remote: parseList(row.remote),
      local: parseList(row.local),
    };
    if (!r.local?.length) delete r.local;
    if (!r.proto) delete r.proto;
    return r;
  });
  return {
    ruleset: {
      ...(engine && { engine }),
      inputPolicy: engine ? "accept" : policy,
      rules,
    } as Ruleset,
    error,
  };
}

/** RuleSetDialog creates or changes a rule set. */
function RuleSetDialog({
  set,
  templates,
  servers,
  groups,
  kinds,
  onClose,
  onSaved,
}: {
  set: RuleSet | null;
  templates: TemplateView[];
  servers: { id: string; name: string }[];
  groups: HostGroup[];
  kinds: DeviceKind[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(set?.name ?? ""),
    [description, setDescription] = useState(set?.description ?? ""),
    [template, setTemplate] = useState(set?.template ?? ""),
    [policy, setPolicy] = useState<Ruleset["inputPolicy"]>(
      set?.ruleset.inputPolicy ?? "accept",
    ),
    [rows, setRows] = useState<Row[]>(() =>
      toRows(set?.ruleset ?? emptyRuleset()),
    ),
    [engine, setEngine] = useState(set?.ruleset.engine ?? ""),
    [bound, setBound] = useState<string[]>(
      set?.servers.filter((s) => !s.groupId).map((s) => s.environmentId) ?? [],
    ),
    [inGroups, setInGroups] = useState<string[]>(
      set?.groups.map((g) => g.id) ?? [],
    ),
    [groupsChanged, setGroupsChanged] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const can = engineAbility(engine, kinds),
    device = kinds.some((k) => k.id === engine);
  // Groups it has that this person may not change stay listed, but fixed.
  const allGroups = [
    ...groups.map((g) => ({
      id: g.id,
      name: g.name,
      servers: g.servers.length,
      may: true,
    })),
    ...(set?.groups ?? [])
      .filter((g) => !groups.some((x) => x.id === g.id))
      .map((g) => ({ id: g.id, name: g.name, servers: g.servers, may: false })),
  ];
  const byGroup = new Set(
    groups.filter((g) => inGroups.includes(g.id)).flatMap((g) => g.servers),
  );
  function applyTemplate(id: string, to = engine) {
    setTemplate(id);
    const t = templates.find((x) => x.id === id),
      rules = to === "windows" ? t?.windows : t?.ruleset;
    if (t && rules) {
      setPolicy(rules.inputPolicy);
      setRows(toRows(rules));
      if (!name) setName(t.name);
    }
  }
  function writeFor(to: string) {
    setEngine(to);
    // A template is not the same on Windows, so it starts again there.
    if (!set && template && (to === "windows") !== (engine === "windows"))
      applyTemplate(template, to);
  }
  const update = (i: number, p: Partial<Row>) =>
    setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...p } : r)));
  const updateRule = (i: number, p: Partial<Rule>) =>
    setRows((rs) =>
      rs.map((r, j) => (j === i ? { ...r, rule: { ...r.rule, ...p } } : r)),
    );
  async function save() {
    const built = fromRows(engine, policy, rows);
    if (built.error) {
      setError(built.error);
      return;
    }
    setBusy(true);
    setError("");
    try {
      const body = {
        name,
        description,
        template,
        ruleset: built.ruleset,
        servers: device ? [] : bound,
        ...(device
          ? { groups: [] }
          : (groupsChanged || !set) && { groups: inGroups }),
        version: set?.version ?? 0,
      };
      if (set) await api(`/firewall/rulesets/${set.id}`, "PUT", body);
      else await api("/firewall/rulesets", "POST", body);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const chosen = templates.find((t) => t.id === template);
  return (
    <Modal
      title={set ? `Edit ${set.name}` : "New Rule Set"}
      onClose={onClose}
      wide
    >
      <ErrorBox error={error} />
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <div className="form-grid">
          <Field label="Name" required>
            <input
              value={name}
              maxLength={80}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          {!set && (
            <Field label="Start From">
              <select
                value={template}
                onChange={(e) => applyTemplate(e.target.value)}
              >
                <option value="">Empty</option>
                {templates.map((t) => (
                  <option key={t.id} value={t.id} disabled={!t.ruleset}>
                    {t.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field
            label="Written For"
            hint={
              engine === ""
                ? "Works beside the Server's own firewall and can only narrow it."
                : engine === "windows"
                  ? "Kept as a group of their own. Windows lets a block win over an allow, so its own blocks still hold."
                  : "These rules come before its own, so they can also open what it refuses."
            }
            keepHint
          >
            <select value={engine} onChange={(e) => writeFor(e.target.value)}>
              <optgroup label="On a Server">
                {Object.entries(hostEngines).map(([id, label]) => (
                  <option key={id} value={id}>
                    {label}
                  </option>
                ))}
              </optgroup>
              {kinds.length > 0 && (
                <optgroup label="Appliances and Clouds">
                  {kinds.map((k) => (
                    <option key={k.id} value={k.id}>
                      {k.name}
                    </option>
                  ))}
                </optgroup>
              )}
            </select>
          </Field>
          <Field label="Incoming Traffic No Rule Matches">
            <select
              disabled={engine !== ""}
              value={engine ? "accept" : policy}
              onChange={(e) =>
                setPolicy(e.target.value as Ruleset["inputPolicy"])
              }
            >
              <option value="accept">
                {engine ? "Its Own Rules Decide" : "Allowed"}
              </option>
              <option value="drop">Dropped</option>
            </select>
          </Field>
        </div>
        {chosen && (
          <p className="help-text">
            {chosen.description}
            {engine === "windows" &&
              " On Windows it opens Remote Desktop (port 3389) instead of SSH, and Windows itself drops what nothing allows."}
            {chosen.problem && ` ${chosen.problem}`}
          </p>
        )}
        <Field label="Description">
          <input
            value={description}
            maxLength={500}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <h3>Rules</h3>
        <p className="help-text">
          In order; the first rule that matches decides. Ports and addresses are
          comma-separated, such as 22, 8000-8010 or 198.51.100.0/24.
          {can.directions.includes("container") &&
            !device &&
            " Choose Published Container Port for ports Docker opens: the other rules do not reach them."}
        </p>
        <div className="table-scroll">
          <table aria-label="Rules in this rule set">
            <thead>
              <tr>
                <th>ID</th>
                <th>Direction</th>
                <th>Action</th>
                <th>Protocol</th>
                <th>Ports</th>
                <th>Remote</th>
                {can.local && <th>This Side</th>}
                {can.interfaces && <th>Interface</th>}
                {can.log && <th>Log</th>}
                <th>Comment</th>
                <th>
                  <span className="sr-only">Remove</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row, i) => (
                <tr key={i}>
                  <td>
                    <input
                      aria-label={`Rule ${i + 1} ID`}
                      value={row.rule.id}
                      maxLength={24}
                      onChange={(e) => updateRule(i, { id: e.target.value })}
                    />
                  </td>
                  <td>
                    <select
                      aria-label={`Rule ${i + 1} direction`}
                      value={row.rule.direction}
                      onChange={(e) =>
                        updateRule(i, {
                          direction: e.target.value as Rule["direction"],
                        })
                      }
                    >
                      {Object.entries(directionLabels(device))
                        .filter(
                          ([id]) =>
                            can.directions.includes(id) ||
                            id === row.rule.direction,
                        )
                        .map(([id, label]) => (
                          <option key={id} value={id}>
                            {label}
                          </option>
                        ))}
                    </select>
                  </td>
                  <td>
                    <select
                      aria-label={`Rule ${i + 1} action`}
                      value={row.rule.action}
                      onChange={(e) =>
                        updateRule(i, {
                          action: e.target.value as Rule["action"],
                        })
                      }
                    >
                      {Object.entries(actionLabels)
                        .filter(
                          ([id]) =>
                            can.actions.includes(id) || id === row.rule.action,
                        )
                        .map(([id, label]) => (
                          <option key={id} value={id}>
                            {label}
                          </option>
                        ))}
                    </select>
                  </td>
                  <td>
                    <select
                      aria-label={`Rule ${i + 1} protocol`}
                      value={row.rule.proto ?? ""}
                      onChange={(e) => updateRule(i, { proto: e.target.value })}
                    >
                      {Object.entries(protoLabels).map(([id, label]) => (
                        <option key={id} value={id}>
                          {label}
                        </option>
                      ))}
                    </select>
                  </td>
                  <td>
                    <input
                      aria-label={`Rule ${i + 1} ports`}
                      value={row.ports}
                      onChange={(e) => update(i, { ports: e.target.value })}
                    />
                  </td>
                  <td>
                    <input
                      aria-label={`Rule ${i + 1} remote addresses`}
                      value={row.remote}
                      onChange={(e) => update(i, { remote: e.target.value })}
                    />
                  </td>
                  {can.local && (
                    <td>
                      <input
                        aria-label={`Rule ${i + 1} addresses on this side`}
                        value={row.local}
                        onChange={(e) => update(i, { local: e.target.value })}
                      />
                    </td>
                  )}
                  {can.interfaces && (
                    <td>
                      <input
                        aria-label={`Rule ${i + 1} interface`}
                        value={row.rule.interface ?? ""}
                        maxLength={16}
                        onChange={(e) =>
                          updateRule(i, { interface: e.target.value })
                        }
                      />
                    </td>
                  )}
                  {can.log && (
                    <td>
                      <input
                        type="checkbox"
                        aria-label={`Log what rule ${i + 1} matches`}
                        checked={!!row.rule.log}
                        onChange={(e) =>
                          updateRule(i, { log: e.target.checked })
                        }
                      />
                    </td>
                  )}
                  <td>
                    <input
                      aria-label={`Rule ${i + 1} comment`}
                      value={row.rule.comment ?? ""}
                      maxLength={64}
                      onChange={(e) =>
                        updateRule(i, { comment: e.target.value })
                      }
                    />
                  </td>
                  <td>
                    <button
                      type="button"
                      aria-label={`Remove rule ${row.rule.id || i + 1}`}
                      onClick={() =>
                        setRows((rs) => rs.filter((_, j) => j !== i))
                      }
                    >
                      <Trash2 size={16} aria-hidden="true" />
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <button
          type="button"
          onClick={() =>
            setRows((rs) => [
              ...rs,
              {
                rule: {
                  id: nextRuleId(rs.map((r) => r.rule)),
                  direction: "in",
                  action: "accept",
                  proto: "tcp",
                },
                ports: "",
                remote: "",
                local: "",
              },
            ])
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Rule
        </button>
        {device && (
          <p className="help-text">
            Choose this rule set on the firewall's entry on the Devices tab.
          </p>
        )}
        {!device && allGroups.length > 0 && (
          <fieldset>
            <legend>Groups</legend>
            {allGroups.map((g) => (
              <label className="check" key={g.id}>
                <input
                  type="checkbox"
                  disabled={!g.may}
                  checked={inGroups.includes(g.id)}
                  onChange={(e) => {
                    setGroupsChanged(true);
                    setInGroups((b) =>
                      e.target.checked
                        ? [...b, g.id]
                        : b.filter((x) => x !== g.id),
                    );
                  }}
                />{" "}
                {g.name}{" "}
                <span className="muted">
                  {g.servers === 1 ? "1 Server" : `${g.servers} Servers`}
                  {!g.may && ", not all of them yours to change"}
                </span>
              </label>
            ))}
            <p className="help-text">
              A Server that joins the group gets this rule set, and one that
              leaves loses it. A rule set bound to a Server by hand wins.
            </p>
          </fieldset>
        )}
        {!device && (
          <fieldset>
            <legend>Servers</legend>
            {servers.length === 0 && (
              <p className="panel-note">
                No agent-managed Server with host management on.
              </p>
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
                {byGroup.has(s.id) && !bound.includes(s.id) && (
                  <span className="muted"> through a group</span>
                )}
              </label>
            ))}
            <p className="help-text">
              A Server has one rule set; choosing it here moves it. Saving
              changes nothing on any Server until a change is applied.
            </p>
          </fieldset>
        )}
        <div className="form-actions sticky-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !name.trim()}
          >
            {busy ? "Saving…" : "Save Rule Set"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** RuleSetsTab lists rule sets, their Servers and recent changes. */
export function RuleSetsTab({
  admin,
  onOpenServer,
  onDevices,
}: {
  admin: boolean;
  onDevices: () => void;
  onOpenServer: (id: string) => void;
}) {
  const [sets, setSets] = useState<RuleSet[] | null>(null),
    [changes, setChanges] = useState<Change[]>([]),
    [templates, setTemplates] = useState<TemplateView[]>([]),
    [servers, setServers] = useState<{ id: string; name: string }[]>([]),
    [groups, setGroups] = useState<HostGroup[]>([]),
    [kinds, setKinds] = useState<DeviceKind[]>([]),
    [editing, setEditing] = useState<RuleSet | null | "new">(null),
    [batch, setBatch] = useState<RuleSet | null>(null),
    [comparing, setComparing] = useState(false),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const [s, c] = await Promise.all([
        api<RuleSet[]>("/firewall/rulesets"),
        api<Change[]>("/firewall/changes"),
      ]);
      setSets(s);
      setChanges(c);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/rules"], load);
  // What the editor and the comparison choose from.
  async function choices() {
    const [envs, g] = await Promise.all([
      api<Environment[]>("/environments"),
      api<HostGroup[]>("/firewall/rulesets/groups"),
    ]);
    setGroups(g);
    setServers(
      envs
        .filter((e) => e.endpoint.startsWith("agent://"))
        .map((e) => ({ id: e.id, name: e.name })),
    );
  }
  async function openCompare() {
    try {
      await choices();
      setComparing(true);
    } catch (e) {
      setError(message(e));
    }
  }
  async function openEditor(set: RuleSet | "new") {
    try {
      const [t, d] = await Promise.all([
        api<TemplateView[]>("/firewall/rule-templates"),
        admin
          ? api<{ kinds: DeviceKind[] }>("/firewall/devices")
          : Promise.resolve({ kinds: [] }),
        choices(),
      ]);
      setTemplates(t);
      setKinds(d.kinds);
      setEditing(set);
    } catch (e) {
      setError(message(e));
    }
  }
  async function archive(s: RuleSet) {
    const ok = await confirmAction({
      title: `Archive “${s.name}”?`,
      body: "It is kept, not deleted, and can no longer be bound to Servers.",
      confirmLabel: "Archive",
    });
    if (!ok) return;
    try {
      await api(`/firewall/rulesets/${s.id}/archive`, "POST");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!sets)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading rule sets…" kind="card" />
    );
  return (
    <>
      <ErrorBox error={error} />
      <p className="help-text">
        A rule set is written to WeManageIt's own nftables table, or to
        WeManageIt's own part of UFW, firewalld, iptables, CSF, APF or Windows
        Firewall, after a preview; the agent restores the previous rules unless
        the change is confirmed in time. Rules you or other programs made are
        never changed.
      </p>
      <div className="toolbar">
        <button
          type="button"
          className="primary"
          onClick={() => void openEditor("new")}
        >
          <Plus size={16} aria-hidden="true" /> New Rule Set
        </button>
        <button type="button" onClick={() => void openCompare()}>
          <Columns2 size={16} aria-hidden="true" /> Compare Servers
        </button>
      </div>
      {sets.length === 0 ? (
        <Empty title="No Rule Sets Yet">
          Start from a template such as Default Deny Inbound, then bind it to
          Servers.
        </Empty>
      ) : (
        <Panel title="Rule Sets" meta={`${sets.length}`} flush>
          <div className="table-scroll">
            <table aria-label="Rule sets">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Rules</th>
                  <th>Bound To</th>
                  <th>Updated</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {sets.map((s) => (
                  <tr key={s.id}>
                    <td>
                      {s.name}
                      <div className="muted">
                        Version {s.version}
                        {s.description && `. ${s.description}`}
                      </div>
                    </td>
                    <td>
                      {s.rules.length}
                      <div className="muted">
                        {s.ruleset.engine
                          ? `For ${engineLabel(s.ruleset.engine)}`
                          : `Incoming default: ${
                              s.ruleset.inputPolicy === "drop"
                                ? "Dropped"
                                : "Allowed"
                            }`}
                      </div>
                    </td>
                    <td>
                      {s.groups.map((g) => (
                        <div key={g.id}>
                          Group {g.name}{" "}
                          <span className="muted">
                            {g.servers === 1
                              ? "1 Server"
                              : `${g.servers} Servers`}
                            {g.elsewhere > 0 &&
                              `, ${g.elsewhere} with a rule set of its own`}
                          </span>
                        </div>
                      ))}
                      {s.devices.map((v) => {
                        const d = driftText(v.drift);
                        return (
                          <div key={v.id}>
                            <button
                              type="button"
                              className="link-button"
                              onClick={onDevices}
                            >
                              {v.name}
                            </button>{" "}
                            <Status tone={d.tone}>{d.text}</Status>
                          </div>
                        );
                      })}
                      {s.servers.length + s.groups.length + s.devices.length ===
                      0
                        ? "None"
                        : s.servers.map((sv) => {
                            const d = driftText(sv.drift);
                            return (
                              <div key={sv.environmentId}>
                                <button
                                  type="button"
                                  className="link-button"
                                  onClick={() => onOpenServer(sv.environmentId)}
                                >
                                  {sv.name}
                                </button>{" "}
                                <Status tone={d.tone}>{d.text}</Status>
                              </div>
                            );
                          })}
                    </td>
                    <td className="nowrap">
                      {formatDateTime(s.updatedAt)}
                      <div className="muted">{s.updatedBy}</div>
                    </td>
                    <td className="nowrap">
                      <button type="button" onClick={() => void openEditor(s)}>
                        Edit
                      </button>{" "}
                      {s.servers.length > 1 && (
                        <button type="button" onClick={() => setBatch(s)}>
                          Apply to Several
                        </button>
                      )}
                      {s.servers.length + s.groups.length + s.devices.length ===
                        0 && (
                        <button type="button" onClick={() => void archive(s)}>
                          Archive
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      <Panel title="Recent Changes" flush>
        <ChangeRows list={changes} label="Recent firewall changes" />
      </Panel>
      {editing && (
        <RuleSetDialog
          set={editing === "new" ? null : editing}
          templates={templates}
          servers={servers}
          groups={groups}
          kinds={kinds}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {batch && (
        <BatchDialog
          set={batch}
          onClose={() => setBatch(null)}
          onDone={() => {
            setBatch(null);
            void load();
          }}
        />
      )}
      {comparing && (
        <CompareDialog
          groups={groups}
          servers={servers}
          onClose={() => setComparing(false)}
        />
      )}
    </>
  );
}

/** RuleChangesSettings is the Rule Changes part of the settings. */
export function RuleChangesSettings({
  s,
  set,
}: {
  s: FirewallSettings;
  set: (p: Partial<FirewallSettings>) => void;
}) {
  const [sources, setSources] = useState(s.managementSources.join(", ")),
    [ports, setPorts] = useState(s.sshPorts.join(", "));
  return (
    <Panel title="Rule Changes">
      <label className="check">
        <input
          type="checkbox"
          checked={s.ruleChanges}
          onChange={(e) => set({ ruleChanges: e.target.checked })}
        />{" "}
        Allow Rule Changes
        <small className="help-text">
          Lets WeManageIt write its own rules on Servers whose agent runs with
          -firewall-manage (on Windows, its option Firewall Rules), and on
          firewall devices whose entry allows it. Turning this off cancels
          waiting changes and rolls back changes in their window.
        </small>
      </label>
      <div className="form-grid">
        <Field label="Confirmation Window (Seconds)" hint="30 to 600.">
          <input
            type="number"
            min={30}
            max={600}
            value={s.ruleWindowSeconds}
            onChange={(e) =>
              set({
                ruleWindowSeconds: Math.round(Number(e.target.value) || 0),
              })
            }
          />
        </Field>
        <Field
          label="Rule Changes Need Approval"
          hint="Broad means a new default for incoming traffic, a drop from every address, a removal, or more than 20 changed lines."
          keepHint
        >
          <select
            value={s.ruleApproval}
            onChange={(e) =>
              set({
                ruleApproval: e.target
                  .value as FirewallSettings["ruleApproval"],
              })
            }
          >
            <option value="broad">When Broad</option>
            <option value="always">Always</option>
            <option value="never">Never</option>
          </select>
        </Field>
        <Field
          label="Management Networks"
          hint="Addresses or networks you reach Servers from, comma-separated. SSH from them must stay open; none means SSH from everywhere must stay open."
          keepHint
        >
          <input
            value={sources}
            onChange={(e) => {
              setSources(e.target.value);
              set({ managementSources: parseList(e.target.value) });
            }}
          />
        </Field>
        <Field
          label="SSH Ports"
          hint="Besides the ports sshd is seen listening on."
        >
          <input
            value={ports}
            onChange={(e) => {
              setPorts(e.target.value);
              set({
                sshPorts: parseList(e.target.value)
                  .map(Number)
                  .filter((n) => Number.isInteger(n)),
              });
            }}
          />
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={s.ruleSelfApproval}
          onChange={(e) => set({ ruleSelfApproval: e.target.checked })}
        />{" "}
        Whoever Asked for a Change May Approve It
      </label>
    </Panel>
  );
}
