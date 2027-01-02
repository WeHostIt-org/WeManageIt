import { Button } from "../../components/Button";
import {
  ContainmentFields,
  useContainmentName,
  type ContainmentSpec,
} from "../marketplace/Contributions";
import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  Archive,
  ArchiveRestore,
  Check,
  FileUp,
  ListChecks,
  RefreshCw,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";
import {
  PlanAmendment,
  PolicyMore,
  RunsPanel,
  StepPlaces,
} from "./Remediation";
import { runLabels, runTone } from "./runSummary";
import {
  PatchingPolicy,
  PlanReview,
  PlanSummary,
  StepDetail,
  riskTone,
} from "./Fixes";
import { api, message, type Environment } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import type { Job } from "../jobs/Executions";
import { serves, useEdition } from "../../lib/edition";
import { StepExclusions, wholeStep } from "./Exclusions";
import {
  bucketTone,
  buckets,
  date,
  day,
  type Exception,
  type GateDecision,
  type Overview,
  type Plan,
  type Policy,
} from "./shared";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

const kindLabels = {
  accept: "Risk acceptance",
  suppress: "Suppression",
  gate: "Gate exception",
  mitigate: "Mitigation",
};
const statusTone: Record<string, string> = {
  pending: "warn",
  approved: "good",
  rejected: "neutral",
  revoked: "neutral",
  expired: "neutral",
};
const inDays = (n: number) => {
  const d = new Date(Date.now() + n * 86400000);
  return d.toISOString().slice(0, 10);
};

// ExceptionForm asks for a risk acceptance, suppression or gate exception.
export function ExceptionForm({
  preset,
  environments,
  artifacts,
  onDone,
  onCancel,
}: {
  preset: Partial<
    Pick<Exception, "kind" | "advisory" | "package" | "scope" | "scopeId">
  >;
  environments: Environment[];
  artifacts: Overview["artifacts"];
  onDone: () => void;
  onCancel: () => void;
}) {
  const [kind, setKind] = useState(preset.kind ?? "accept"),
    [advisory, setAdvisory] = useState(preset.advisory ?? ""),
    [pkg, setPkg] = useState(preset.package ?? ""),
    [scope, setScope] = useState(preset.scope ?? "all"),
    [scopeId, setScopeId] = useState(preset.scopeId ?? ""),
    [justification, setJustification] = useState(""),
    [expires, setExpires] = useState(inDays(30)),
    [mitigation, setMitigation] = useState("restrict-network"),
    [residualRisk, setResidualRisk] = useState("medium"),
    [containment, setContainment] = useState<ContainmentSpec | null>(null),
    [restoreWhen, setRestoreWhen] = useState("expiry"),
    [error, setError] = useState("");
  const gate = kind === "gate";
  const effectiveScope = gate && scope === "all" ? "environment" : scope;
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api("/vulnerabilities/exceptions", "POST", {
        kind,
        advisory: gate ? "" : advisory,
        package: gate ? "" : pkg,
        scope: effectiveScope,
        scopeId: effectiveScope === "all" ? "" : scopeId,
        justification,
        expiresAt: new Date(expires + "T23:59:00").toISOString(),
        ...(kind === "mitigate" ? { mitigation, residualRisk } : {}),
        ...(kind === "mitigate" &&
        mitigation === "restrict-network" &&
        containment
          ? { containment, restoreWhen }
          : {}),
      });
      onDone();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <form
      onSubmit={submit}
      className="exception-form"
      aria-label="Exception request"
    >
      <ErrorBox error={error} />
      <div className="form-grid">
        <Field label="Exception">
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as Exception["kind"])}
          >
            <option value="accept">Accept the risk</option>
            <option value="suppress">Suppress (does not apply)</option>
            <option value="mitigate">
              Mitigate (no fix; record what limits it)
            </option>
            <option value="gate">Let deployments through the gate</option>
          </select>
        </Field>
        <Field
          helpDoc="vulnerabilities"
          label="Expires"
          hint="At most a year; it is re-evaluated before then."
        >
          <input
            type="date"
            value={expires}
            min={inDays(1)}
            max={inDays(365)}
            onChange={(e) => setExpires(e.target.value)}
          />
        </Field>
      </div>
      {kind === "mitigate" && (
        <div className="form-grid">
          <Field label="Mitigation">
            <select
              value={mitigation}
              onChange={(e) => setMitigation(e.target.value)}
            >
              <option value="disable-feature">
                Vulnerable feature disabled
              </option>
              <option value="restrict-network">
                Network access restricted
              </option>
              <option value="configuration">Configuration change</option>
              <option value="other">Other</option>
            </select>
          </Field>
          <Field
            helpDoc="vulnerabilities"
            label="Residual risk"
            hint="What is left with the mitigation in place."
          >
            <select
              value={residualRisk}
              onChange={(e) => setResidualRisk(e.target.value)}
            >
              <option value="low">Low</option>
              <option value="medium">Medium</option>
              <option value="high">High</option>
            </select>
          </Field>
        </div>
      )}
      {kind === "mitigate" && mitigation === "restrict-network" && (
        <ContainmentFields
          onChange={(spec, when) => {
            setContainment(spec);
            setRestoreWhen(when);
          }}
        />
      )}
      {!gate && (
        <div className="form-grid">
          <Field label="Advisory">
            <input
              className="mono"
              value={advisory}
              onChange={(e) => setAdvisory(e.target.value)}
              required
            />
          </Field>
          <Field
            label="Package"
            hint="Empty: every package with this advisory."
          >
            <input
              className="mono"
              value={pkg}
              onChange={(e) => setPkg(e.target.value)}
            />
          </Field>
        </div>
      )}
      <div className="form-grid">
        <Field label="Scope">
          <select
            value={effectiveScope}
            onChange={(e) => {
              setScope(e.target.value as Exception["scope"]);
              setScopeId("");
            }}
          >
            {!gate && <option value="all">Everywhere</option>}
            <option value="environment">One Server</option>
            <option value="artifact">One image or SBOM</option>
          </select>
        </Field>
        {effectiveScope === "environment" && (
          <Field label="Server">
            <select
              value={scopeId}
              onChange={(e) => setScopeId(e.target.value)}
              required
            >
              <option value="">Choose…</option>
              {environments
                .filter((e) => e.kind === "docker")
                .map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
            </select>
          </Field>
        )}
        {effectiveScope === "artifact" && (
          <Field label="Image or SBOM">
            <select
              value={scopeId}
              onChange={(e) => setScopeId(e.target.value)}
              required
            >
              <option value="">Choose…</option>
              {artifacts.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </Field>
        )}
      </div>
      <Field
        helpDoc="vulnerabilities"
        label="Justification"
        hint="Why it is acceptable, and what limits the risk. An administrator reviews it."
      >
        <textarea
          rows={3}
          value={justification}
          onChange={(e) => setJustification(e.target.value)}
          required
        />
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
        <button className="primary" disabled={!justification.trim()}>
          Ask for Approval
        </button>
      </div>
    </form>
  );
}

export function Exceptions({
  data,
  role,
  username,
  environments,
  onChanged,
}: {
  data: Overview;
  role: string;
  username: string;
  environments: Environment[];
  onChanged: () => void;
}) {
  const [items, setItems] = useState<Exception[] | null>(null),
    [asking, setAsking] = useState(false),
    [deciding, setDeciding] = useState<{
      x: Exception;
      approve: boolean;
    } | null>(null),
    [note, setNote] = useState(""),
    [error, setError] = useState("");
  const admin = role === "admin";
  async function load() {
    try {
      setItems(await api<Exception[]>("/vulnerabilities/exceptions"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function act(fn: () => Promise<unknown>) {
    try {
      await fn();
      await load();
      onChanged();
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <div className="toolbar">
        <HelpTip as="span" doc="vulnerabilities" className="muted">
          Approved exceptions cover findings until they expire or a covered
          finding changes.
          {data.policy.secondApprover &&
            " Someone other than the requester approves."}
        </HelpTip>
        {role !== "viewer" && (
          <button onClick={() => setAsking(true)}>Ask for an Exception</button>
        )}
      </div>
      <ErrorBox error={error} />
      {items?.length === 0 && (
        <Empty
          title="No Exceptions"
          action={
            role !== "viewer" ? (
              <button type="button" onClick={() => setAsking(true)}>
                Ask for an Exception
              </button>
            ) : undefined
          }
        >
          Ask for one from a finding, or here for gate exceptions.
        </Empty>
      )}
      {items && items.length > 0 && (
        <TableWrap>
          <table aria-label="Exceptions">
            <thead>
              <tr>
                <th>Exception</th>
                <th>Scope</th>
                <th>Justification</th>
                <th>Status</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {items.map((x) => (
                <tr key={x.id}>
                  <td>
                    <strong>{kindLabels[x.kind]}</strong>
                    {x.advisory && (
                      <small className="mono">
                        {x.advisory}
                        {x.package && " in " + x.package}
                      </small>
                    )}
                    {x.kind === "mitigate" && (
                      <small>
                        {x.mitigation}, residual risk {x.residualRisk}
                      </small>
                    )}
                    {x.containment && <Contained exception={x} />}
                    {x.status === "approved" && x.kind !== "gate" && (
                      <small>{x.findings} findings covered</small>
                    )}
                  </td>
                  <td>
                    {x.scope === "all"
                      ? "Everywhere"
                      : x.scopeName || x.scopeId}
                  </td>
                  <td>
                    <small>{x.justification}</small>
                    <small className="muted">
                      {x.requester}, {day(x.requestedAt)}
                    </small>
                  </td>
                  <td>
                    <Badge tone={statusTone[x.status]}>{x.status}</Badge>
                    {x.decidedBy && (
                      <small>
                        {x.decidedBy}
                        {x.decisionNote && ": " + x.decisionNote}
                      </small>
                    )}
                    <small>Until {day(x.expiresAt)}</small>
                    {x.review && (
                      <span title={x.review}>
                        <Badge tone="warn">Needs review</Badge>
                      </span>
                    )}
                    {x.review && <small className="muted">{x.review}</small>}
                  </td>
                  <td>
                    <div className="button-row">
                      {admin && x.status === "pending" && (
                        <>
                          <button
                            className="icon-button"
                            aria-label={
                              "Approve " +
                              kindLabels[x.kind] +
                              " " +
                              (x.advisory || x.scopeName)
                            }
                            title="Approve"
                            disabled={
                              data.policy.secondApprover &&
                              x.requester === username
                            }
                            onClick={() => {
                              setNote("");
                              setDeciding({ x, approve: true });
                            }}
                          >
                            <Check size={16} />
                          </button>
                          <button
                            className="icon-button"
                            aria-label={
                              "Reject " +
                              kindLabels[x.kind] +
                              " " +
                              (x.advisory || x.scopeName)
                            }
                            title="Reject"
                            onClick={() => {
                              setNote("");
                              setDeciding({ x, approve: false });
                            }}
                          >
                            <X size={16} />
                          </button>
                        </>
                      )}
                      {(x.status === "approved" && admin) ||
                      (x.status === "pending" &&
                        (admin || x.requester === username)) ? (
                        <button
                          onClick={() =>
                            void act(() =>
                              api(
                                `/vulnerabilities/exceptions/${x.id}`,
                                "DELETE",
                              ),
                            )
                          }
                        >
                          {x.status === "pending" && !admin
                            ? "Withdraw"
                            : "Revoke"}
                        </button>
                      ) : null}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {asking && (
        <Modal
          title="Ask for an Exception"
          onClose={() => setAsking(false)}
          wide
        >
          <ExceptionForm
            preset={{ kind: "gate", scope: "environment" }}
            environments={environments}
            artifacts={data.artifacts}
            onCancel={() => setAsking(false)}
            onDone={() => {
              setAsking(false);
              void load();
              onChanged();
            }}
          />
        </Modal>
      )}
      {deciding && (
        <Modal
          title={deciding.approve ? "Approve Exception" : "Reject Exception"}
          onClose={() => setDeciding(null)}
        >
          <p>
            <strong>{kindLabels[deciding.x.kind]}</strong>{" "}
            {deciding.x.advisory && (
              <span className="mono">{deciding.x.advisory}</span>
            )}
            : {deciding.x.justification}
          </p>
          {deciding.approve && deciding.x.kind !== "gate" && (
            <p className="muted">
              It covers the matching findings as they are now. If one changes,
              it stops covering it and asks for review.
            </p>
          )}
          <Field label="Note">
            <input value={note} onChange={(e) => setNote(e.target.value)} />
          </Field>
          <div className="form-actions">
            <button onClick={() => setDeciding(null)}>Cancel</button>
            <button
              className={deciding.approve ? "primary" : "danger"}
              onClick={() =>
                void act(() =>
                  api(
                    `/vulnerabilities/exceptions/${deciding.x.id}/decision`,
                    "PUT",
                    { approve: deciding.approve, note },
                  ),
                ).then(() => setDeciding(null))
              }
            >
              {deciding.approve ? "Approve" : "Reject"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

const planStatus: Record<string, string> = {
  draft: "Draft",
  pending: "Waiting for approval",
  reviewed: "Approved",
  rejected: "Rejected",
  stale: "Out of date",
};

const actionLabels: Record<string, string> = {
  "upgrade-packages": "Upgrade packages",
  "update-image": "Update the image",
  "manual-update": "Update by hand",
  "install-packages": "Install packages",
  "kernel-upgrade": "Upgrade the kernel",
  "no-candidate": "No package with the fix",
  "use-fixed-image": "Deploy the fixed image",
  rebuild: "Run the build again",
  "rebuild-image": "Rebuild the image",
  "waiting-upstream": "Waiting on upstream",
  mitigated: "Mitigated",
  "no-fix": "No fix available",
};

// lastActivity is when anything last happened to a plan: made, reviewed
// or run.
function lastActivity(p: Plan) {
  return Math.max(
    Date.parse(p.createdAt),
    p.reviewedAt ? Date.parse(p.reviewedAt) : 0,
    p.lastRun ? Date.parse(p.lastRun.finishedAt ?? p.lastRun.createdAt) : 0,
  );
}

// planBusy is a plan waiting in Approvals or with a run in progress, which
// is not archived.
function planBusy(p: Plan) {
  return (
    p.status === "pending" ||
    ["scheduled", "queued", "running"].includes(p.lastRun?.status ?? "")
  );
}

type PlanBatch = {
  done: string[];
  skipped: { id: string; name: string; reason: string }[];
};

export function Plans({
  data,
  role,
  environments,
  onJob,
}: {
  data: Overview;
  role: string;
  environments: Environment[];
  onJob: (id: string) => void;
}) {
  const [plans, setPlans] = useState<Plan[] | null>(null),
    [open, setOpen] = useState<Plan | null>(null),
    [name, setName] = useState("Remediation " + formatDate(new Date())),
    [environment, setEnvironment] = useState(""),
    [priority, setPriority] = useState<string[]>(["P1", "P2"]),
    [note, setNote] = useState(""),
    [error, setError] = useState(""),
    [archived, setArchived] = useState(false),
    [status, setStatus] = useState(""),
    [lastRun, setLastRun] = useState(""),
    [idleDays, setIdleDays] = useState(0),
    [server, setServer] = useState(""),
    [selected, setSelected] = useState<string[]>([]),
    [notice, setNotice] = useState(""),
    [remove, setRemove] = useState<Plan | null>(null);
  const admin = role === "admin";
  async function load() {
    try {
      setPlans(
        await api<Plan[]>(
          "/vulnerabilities/plans" + (archived ? "?archived=true" : ""),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setSelected([]);
    void load();
  }, [archived]);
  useLive(["api:/vulnerabilities/plans"], load);
  // The open plan is read again when it opens and whenever it changes
  // (a dry run, a run, a review or an edit, by anyone), so the dialog never
  // shows the copy the list was loaded with.
  const openId = open?.id ?? "";
  async function refreshOpen() {
    if (!openId) return;
    try {
      const p = await api<Plan>(`/vulnerabilities/plans/${openId}`);
      setOpen((o) => (o?.id === p.id ? p : o));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void refreshOpen();
  }, [openId]);
  useLive(openId ? [`api:/vulnerabilities/plans/${openId}`] : [], refreshOpen);
  const shown = (plans ?? []).filter(
    (p) =>
      (!status || p.status === status) &&
      (!lastRun || (p.lastRun?.status ?? "never") === lastRun) &&
      (!idleDays || Date.now() - lastActivity(p) > idleDays * 86_400_000) &&
      (!server || p.filter.environment === server),
  );
  const selectable = shown.filter((p) => archived || !planBusy(p));
  const allSelected =
    selectable.length > 0 && selectable.every((p) => selected.includes(p.id));
  // Only selected plans the filters still show are archived or restored.
  const chosen = selected.filter((id) => shown.some((p) => p.id === id));
  // batch archives or restores plans and says what it skipped and why.
  async function batch(action: "archive" | "restore", ids: string[]) {
    try {
      const r = await api<PlanBatch>(
        `/vulnerabilities/plans/${action}`,
        "POST",
        { ids },
      );
      const n = r.done.length;
      setNotice(
        `${action === "archive" ? "Archived" : "Restored"} ${n} plan${n === 1 ? "" : "s"}.` +
          r.skipped
            .map((s) => ` Skipped ${s.name || s.id}: ${s.reason}.`)
            .join(""),
      );
      setSelected([]);
      setOpen(null);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function generate(e: FormEvent) {
    e.preventDefault();
    try {
      const p = await api<Plan>("/vulnerabilities/plans", "POST", {
        name,
        filter: { environment, priority },
      });
      setOpen(p);
      await load();
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <>
      {role !== "viewer" && (
        <form
          className="toolbar plan-toolbar"
          onSubmit={generate}
          aria-label="Generate a plan"
        >
          <input
            aria-label="Plan name"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <select
            aria-label="Plan Server"
            value={environment}
            onChange={(e) => setEnvironment(e.target.value)}
          >
            <option value="">Every Server</option>
            {environments
              .filter((e) => e.kind === "docker")
              .map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
          </select>
          {buckets.map((b) => (
            <label className="check" key={b}>
              <input
                type="checkbox"
                checked={priority.includes(b)}
                onChange={(e) =>
                  setPriority(
                    e.target.checked
                      ? [...priority, b]
                      : priority.filter((p) => p !== b),
                  )
                }
              />
              {b}
            </label>
          ))}
          <button className="primary">
            <ListChecks size={16} />
            Generate Plan
          </button>
        </form>
      )}
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {plans && (
        <div className="toolbar" aria-label="Filter plans" role="group">
          <select
            aria-label="Show"
            value={archived ? "archived" : "active"}
            onChange={(e) => {
              setNotice("");
              setArchived(e.target.value === "archived");
            }}
          >
            <option value="active">Active Plans</option>
            <option value="archived">Archived Plans</option>
          </select>
          <select
            aria-label="Status"
            value={status}
            onChange={(e) => setStatus(e.target.value)}
          >
            <option value="">Any Status</option>
            {Object.entries(planStatus).map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
          <select
            aria-label="Last run"
            value={lastRun}
            onChange={(e) => setLastRun(e.target.value)}
          >
            <option value="">Any Last Run</option>
            <option value="never">Never Run</option>
            {Object.entries(runLabels).map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
          <select
            aria-label="Idle for"
            value={idleDays}
            onChange={(e) => setIdleDays(Number(e.target.value))}
          >
            <option value={0}>Any Age</option>
            {[30, 90, 180, 365].map((d) => (
              <option key={d} value={d}>
                Idle {d}+ Days
              </option>
            ))}
          </select>
          <select
            aria-label="Server"
            value={server}
            onChange={(e) => setServer(e.target.value)}
          >
            <option value="">Every Server</option>
            {environments
              .filter((e) => e.kind === "docker")
              .map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
          </select>
        </div>
      )}
      {admin && chosen.length > 0 && (
        <div className="toolbar" role="group" aria-label="Selected plans">
          <span>
            {chosen.length} plan{chosen.length === 1 ? "" : "s"} selected
          </span>
          {archived ? (
            <Button
              busyLabel="Restoring…"
              className="primary"
              onClick={() => batch("restore", chosen)}
            >
              <ArchiveRestore size={16} />
              Restore Selected
            </Button>
          ) : (
            <Button
              busyLabel="Archiving…"
              className="primary"
              onClick={() => batch("archive", chosen)}
            >
              <Archive size={16} />
              Archive Selected
            </Button>
          )}
          <button onClick={() => setSelected([])}>
            <X size={16} />
            Clear Selection
          </button>
        </div>
      )}
      {plans?.length === 0 &&
        (archived ? (
          <Empty title="No Archived Plans">
            <HelpTip as="span" doc="vulnerabilities">
              Archived plans keep their history and can be restored.
            </HelpTip>
          </Empty>
        ) : (
          <Empty title="No Remediation Plans">
            <HelpTip as="span" doc="vulnerabilities">
              A plan turns open findings into steps.
            </HelpTip>
          </Empty>
        ))}
      {plans && plans.length > 0 && shown.length === 0 && (
        <p className="muted">No plans match these filters.</p>
      )}
      {shown.length > 0 && (
        <TableWrap>
          <table aria-label="Plans">
            <thead>
              <tr>
                {admin && (
                  <th>
                    <input
                      type="checkbox"
                      aria-label="Select all shown plans"
                      checked={allSelected}
                      disabled={selectable.length === 0}
                      onChange={(e) =>
                        setSelected(
                          e.target.checked ? selectable.map((p) => p.id) : [],
                        )
                      }
                    />
                  </th>
                )}
                <th>Plan</th>
                <th>Steps</th>
                <th>Status</th>
                <th>Last Run</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((p) => (
                <tr key={p.id}>
                  {admin && (
                    <td>
                      <input
                        type="checkbox"
                        aria-label={`Select ${p.name}`}
                        title={
                          !archived && planBusy(p)
                            ? "Waiting in Approvals or running"
                            : undefined
                        }
                        disabled={!archived && planBusy(p)}
                        checked={selected.includes(p.id)}
                        onChange={(e) =>
                          setSelected(
                            e.target.checked
                              ? [...selected, p.id]
                              : selected.filter((id) => id !== p.id),
                          )
                        }
                      />
                    </td>
                  )}
                  <td>
                    <button className="link-button" onClick={() => setOpen(p)}>
                      {p.name}
                    </button>
                    <small>
                      {p.createdBy}, {day(p.createdAt)}
                    </small>
                  </td>
                  <td>
                    {p.items.length} steps,{" "}
                    {p.items.reduce((n, i) => n + i.findings.length, 0)}{" "}
                    findings
                  </td>
                  <td>
                    <Badge
                      tone={
                        p.status === "reviewed"
                          ? "good"
                          : p.status === "rejected" || p.status === "stale"
                            ? "bad"
                            : "warn"
                      }
                    >
                      {planStatus[p.status] ?? p.status}
                    </Badge>
                    {p.auto && <Badge tone="neutral">Automatic</Badge>}
                    {p.reviewedBy && (
                      <small>
                        {p.reviewedBy}, {day(p.reviewedAt)}
                      </small>
                    )}
                    {p.archivedAt && (
                      <small>
                        Archived by {p.archivedBy}, {day(p.archivedAt)}
                      </small>
                    )}
                  </td>
                  <td>
                    {p.lastRun ? (
                      <>
                        <Badge tone={runTone[p.lastRun.status] ?? "neutral"}>
                          {runLabels[p.lastRun.status] ?? p.lastRun.status}
                        </Badge>
                        <small>
                          {day(p.lastRun.finishedAt ?? p.lastRun.createdAt)}
                        </small>
                      </>
                    ) : (
                      <span className="muted">Never run</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {open && (
        <Modal title={open.name} onClose={() => setOpen(null)} wide>
          {open.archivedAt && (
            <p className="notice" role="note">
              Archived by {open.archivedBy} on {day(open.archivedAt)}. It is not
              changed or run until it is restored.
            </p>
          )}
          {admin && (
            <div className="button-row">
              {open.archivedAt ? (
                <>
                  <Button
                    busyLabel="Restoring…"
                    onClick={() => batch("restore", [open.id])}
                  >
                    <ArchiveRestore size={16} />
                    Restore Plan
                  </Button>
                  <button className="danger" onClick={() => setRemove(open)}>
                    <Trash2 size={16} />
                    Delete Plan
                  </button>
                </>
              ) : (
                !planBusy(open) && (
                  <Button
                    busyLabel="Archiving…"
                    onClick={() => batch("archive", [open.id])}
                  >
                    <Archive size={16} />
                    Archive Plan
                  </Button>
                )
              )}
            </div>
          )}
          <PlanSummary plan={open} />
          <ol className="plain-list plan-items" aria-label="Plan steps">
            {open.items.map((item, i) => (
              <li
                key={i}
                className={wholeStep(open, i) ? "excluded" : undefined}
              >
                <Badge
                  tone={
                    item.action === "no-fix" ||
                    item.action === "waiting-upstream"
                      ? "warn"
                      : item.action === "mitigated"
                        ? "neutral"
                        : "good"
                  }
                >
                  {actionLabels[item.action] ?? item.action}
                </Badge>{" "}
                <strong>{item.target}</strong>
                {item.risk && (
                  <>
                    {" "}
                    <Badge tone={riskTone[item.risk]}>{item.risk} risk</Badge>
                  </>
                )}
                <p>{item.detail}</p>
                <StepDetail item={item} />
                <StepPlaces item={item} />
                <StepExclusions
                  plan={open}
                  index={i}
                  admin={role === "admin" && !open.auto}
                  onChanged={(p) => {
                    setOpen(p);
                    void load();
                  }}
                />
                {open.procedures?.[String(i)] && (
                  <p>
                    <Badge tone="warn">Procedure</Badge> Runs the Procedure{" "}
                    <span className="mono">{open.procedures[String(i)]}</span>{" "}
                    instead of this action.
                  </p>
                )}
                {item.command && (
                  <pre className="log-output">{item.command}</pre>
                )}
                <small className="mono muted">
                  {item.findings
                    .map((f) => `${f.advisory} (${f.bucket})`)
                    .join(", ")}
                </small>
              </li>
            ))}
          </ol>
          {role !== "viewer" && data.policy.ai.enabled && (
            <div className="button-row">
              {(["update-risk", "runbook"] as const).map((kind) => (
                <button
                  key={kind}
                  onClick={() =>
                    void api<Job>("/vulnerabilities/drafts", "POST", {
                      kind,
                      subject: open.id,
                    })
                      .then((j) => onJob(j.id))
                      .catch((e) => setError(message(e)))
                  }
                >
                  <Sparkles size={16} />
                  {kind === "runbook"
                    ? "Draft a Runbook"
                    : "Explain the Update Risk"}
                </button>
              ))}
            </div>
          )}
          <PlanReview
            plan={open}
            policy={data.policy}
            operator={role !== "viewer" && !open.archivedAt}
            onJob={onJob}
            onChanged={() =>
              void api<Plan>(`/vulnerabilities/plans/${open.id}`)
                .then((p) => {
                  setOpen(p);
                  void load();
                })
                .catch((e) => setError(message(e)))
            }
          />
          {admin &&
            !open.auto &&
            !open.archivedAt &&
            open.status !== "stale" && (
              <PlanAmendment
                plan={open}
                onChanged={(p) => {
                  setOpen(p);
                  void load();
                }}
              />
            )}
          <RunsPanel
            plan={open}
            admin={admin && !open.archivedAt}
            onJob={onJob}
          />
          {open.archivedAt ||
          open.status === "pending" ||
          open.status === "stale" ||
          (data.policy.patching?.approval?.mode === "approvals" &&
            open.status !== "reviewed") ? null : open.status === "reviewed" ? (
            <p className="muted">
              Reviewed by {open.reviewedBy} on {day(open.reviewedAt)}
              {open.reviewNote && ": " + open.reviewNote}
            </p>
          ) : (
            role === "admin" && (
              <div className="form-actions">
                <input
                  aria-label="Review note"
                  placeholder="Review note"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                />
                <button
                  className="primary"
                  onClick={() =>
                    void api(
                      `/vulnerabilities/plans/${open.id}/review`,
                      "PUT",
                      { note },
                    )
                      .then(() => {
                        setOpen(null);
                        void load();
                      })
                      .catch((e) => setError(message(e)))
                  }
                >
                  Mark Reviewed
                </button>
              </div>
            )
          )}
        </Modal>
      )}
      {remove && (
        <Modal title="Delete Plan?" onClose={() => setRemove(null)}>
          <p>
            <strong>{remove.name}</strong> is deleted with its runs and their
            step logs. The audit log keeps a record of the plan and what
            happened to it. This cannot be undone.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(`/vulnerabilities/plans/${remove.id}`, "DELETE")
                  .then(() => {
                    setNotice(`Deleted ${remove.name}.`);
                    setRemove(null);
                    setOpen(null);
                    void load();
                  })
                  .catch((e) => {
                    setRemove(null);
                    setError(message(e));
                  })
              }
            >
              Delete Plan
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

const hostLabels: Record<string, [string, string]> = {
  covered: ["Packages covered", "good"],
  failed: ["Packages not read", "warn"],
  "not-agent": ["No agent", "neutral"],
  "": ["—", "neutral"],
};

export function CoverageTab({ data }: { data: Overview }) {
  return (
    <>
      <HelpTip doc="vulnerabilities" className="muted">
        A Server with no findings is only covered if it was scanned.
      </HelpTip>
      <TableWrap>
        <table aria-label="Coverage">
          <thead>
            <tr>
              <th>Server</th>
              <th>Last Scan</th>
              <th>Images</th>
              <th>Server Packages</th>
              <th>Gaps</th>
            </tr>
          </thead>
          <tbody>
            {data.coverage.map((c) => (
              <tr key={c.environmentId}>
                <td>
                  <strong>{c.environment}</strong>
                  <small>
                    Criticality{" "}
                    {data.policy.criticality[c.environmentId] ?? "medium"}
                  </small>
                </td>
                <td>
                  {c.scannedAt ? (
                    <>
                      {date(c.scannedAt)}
                      <small>
                        {c.scope === "images"
                          ? "every image"
                          : "images used by containers"}
                      </small>
                    </>
                  ) : (
                    <Badge tone="warn">Never scanned</Badge>
                  )}
                </td>
                <td>
                  {c.scannedAt ? `${c.sboms} of ${c.images} with SBOMs` : "—"}
                </td>
                <td>
                  <Badge tone={hostLabels[c.host]?.[1] ?? "neutral"}>
                    {hostLabels[c.host]?.[0] ?? c.host}
                  </Badge>
                  {c.hostError && (
                    <small className="muted">{c.hostError}</small>
                  )}
                </td>
                <td>
                  {c.failed + c.unsupported + c.stale === 0 && c.scannedAt ? (
                    <Badge tone="good">None</Badge>
                  ) : (
                    <>
                      {c.failed > 0 && (
                        <small>{c.failed} images not scanned</small>
                      )}
                      {c.unsupported > 0 && (
                        <small>{c.unsupported} unsupported</small>
                      )}
                      {c.stale > 0 && <small>{c.stale} on stale data</small>}
                    </>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </>
  );
}

const outcomeTone = { passed: "good", warned: "warn", blocked: "bad" };

export function GateTab({ data }: { data: Overview }) {
  const [items, setItems] = useState<GateDecision[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<GateDecision[]>("/vulnerabilities/gate")
      .then(setItems)
      .catch((e) => setError(message(e)));
  }, []);
  const g = data.policy.gate;
  // The build gate holds up Image builds, where the edition runs them.
  const withBuilds = serves(useEdition(), "builds");
  return (
    <>
      <p className="muted">
        Deployments: <strong>{g.deployments}</strong>
        {withBuilds && (
          <>
            {" "}
            · builds: <strong>{g.builds}</strong>
          </>
        )}{" "}
        · blocking at {g.priority}
        {g.kev && " and known exploitation"} · stale scans {g.stale},
        unsupported {g.unsupported}, failed {g.failed}. Change it under Policy.
      </p>
      <ErrorBox error={error} />
      {items?.length === 0 && (
        <Empty title="No Gate Decisions Yet">
          {withBuilds
            ? "Deployments and builds are recorded here once a gate is on."
            : "Deployments are recorded here once a gate is on."}
        </Empty>
      )}
      {items && items.length > 0 && (
        <TableWrap>
          <table aria-label="Gate decisions">
            <thead>
              <tr>
                <th>When</th>
                <th>What</th>
                <th>Outcome</th>
                <th>Reasons</th>
              </tr>
            </thead>
            <tbody>
              {items.map((d) => (
                <tr key={d.id}>
                  <td>{date(d.at)}</td>
                  <td>
                    <strong>{d.subject}</strong>
                    <small>
                      {d.kind} on {d.environment}
                    </small>
                  </td>
                  <td>
                    <Badge tone={outcomeTone[d.outcome]}>{d.outcome}</Badge>
                    {d.exceptions.length > 0 && (
                      <small>{d.exceptions.length} exception used</small>
                    )}
                  </td>
                  <td>
                    {d.reasons.length === 0 ? (
                      <small className="muted">Nothing found</small>
                    ) : (
                      d.reasons
                        .slice(0, 4)
                        .map((r, i) => <small key={i}>{r}</small>)
                    )}
                    {d.reasons.length > 4 && (
                      <small className="muted">
                        and {d.reasons.length - 4} more
                      </small>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </>
  );
}

export function PolicyTab({
  data,
  admin,
  environments,
  onJob,
  onChanged,
}: {
  data: Overview;
  admin: boolean;
  environments: Environment[];
  onJob: (id: string) => void;
  onChanged: () => void;
}) {
  const [policy, setPolicy] = useState<Policy>(data.policy),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const feed = useRef<HTMLInputElement>(null);
  const [feedKind, setFeedKind] = useState<"kev" | "epss" | "msrc">("kev");
  // The build gate holds up Image builds, where the edition runs them.
  const withBuilds = serves(useEdition(), "builds");
  const i = data.intel;
  const g = policy.gate;
  const setGate = (change: Partial<Policy["gate"]>) =>
    setPolicy({ ...policy, gate: { ...g, ...change } });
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
    const response = await fetch(
      `/api/vulnerabilities/intel?feed=${feedKind}`,
      {
        method: "POST",
        credentials: "same-origin",
        headers: {
          "Content-Type": "application/octet-stream",
          "X-WMI-Request": "1",
        },
        body: file,
      },
    );
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.error || "Upload failed");
    setNotice("Loaded " + body.loaded + ".");
    onChanged();
  }
  const choice = (
    value: string,
    set: (v: never) => void,
    options: string[],
    label: string,
  ) => (
    <Field label={label}>
      <select
        value={value}
        disabled={!admin}
        onChange={(e) => set(e.target.value as never)}
      >
        {options.map((o) => (
          <option key={o} value={o}>
            {o}
          </option>
        ))}
      </select>
    </Field>
  );
  return (
    <div className="settings-grid">
      <section className="panel" aria-label="Exploitation data">
        <h3>Exploitation Data</h3>
        <ErrorBox error={error} />
        {notice && (
          <div className="success" role="status">
            {notice}
          </div>
        )}
        <dl className="finding-facts">
          <dt>Known exploited</dt>
          <dd>
            {i.kevVersion ? (
              `CISA KEV ${i.kevVersion}, ${i.kevCount} vulnerabilities`
            ) : (
              <Badge tone="warn">Not loaded</Badge>
            )}
            {i.kevFetched && (
              <small>
                Released {date(i.kevReleased)} · loaded {date(i.kevFetched)}
              </small>
            )}
          </dd>
          <dt>Exploit likelihood</dt>
          <dd>
            {i.epssModel ? (
              `FIRST EPSS ${i.epssModel}, ${i.epssCount} CVEs`
            ) : (
              <Badge tone="warn">Not loaded</Badge>
            )}
            {i.epssFetched && (
              <small>
                Scored {day(i.epssDate)} · loaded {date(i.epssFetched)}
              </small>
            )}
          </dd>
          <dt>Source</dt>
          <dd>{i.origin || "—"}</dd>
        </dl>
        {i.error && (
          <div className="error" role="alert">
            The last refresh failed: {i.error}
          </div>
        )}
        {admin && (
          <div className="button-row">
            <button
              disabled={busy}
              onClick={() =>
                void run(async () =>
                  onJob(
                    (await api<Job>("/vulnerabilities/intel/refresh", "POST"))
                      .id,
                  ),
                )
              }
            >
              <RefreshCw size={16} />
              Refresh Now
            </button>
            <select
              aria-label="Feed to upload"
              value={feedKind}
              onChange={(e) => setFeedKind(e.target.value as typeof feedKind)}
            >
              <option value="kev">KEV catalog (JSON)</option>
              <option value="epss">EPSS scores (CSV)</option>
              <option value="msrc">
                Microsoft security updates, one month (JSON)
              </option>
            </select>
            <button disabled={busy} onClick={() => feed.current?.click()}>
              <FileUp size={16} />
              Upload
            </button>
            <input
              ref={feed}
              type="file"
              hidden
              aria-label="Feed file"
              onChange={(e) => {
                const chosen = e.target.files?.[0];
                if (chosen) void run(() => upload(chosen));
                e.target.value = "";
              }}
            />
          </div>
        )}
      </section>
      <section className="panel">
        <h3>Policy</h3>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void run(async () => {
              const saved = await api<Policy>(
                "/vulnerabilities/policy",
                "PUT",
                { ...policy, version: data.settings.version },
              );
              setPolicy(saved);
              setNotice("Policy saved; priorities and due dates were updated.");
              onChanged();
            });
          }}
        >
          <SettingScope scope="instance" value={policy} saved={data.policy} />
          <h4>Server Criticality</h4>
          <div className="form-grid">
            {environments
              .filter((e) => e.kind === "docker")
              .map((e) => (
                <Field key={e.id} label={e.name}>
                  <select
                    aria-label={"Criticality of " + e.name}
                    disabled={!admin}
                    value={policy.criticality[e.id] ?? "medium"}
                    onChange={(ev) =>
                      setPolicy({
                        ...policy,
                        criticality: {
                          ...policy.criticality,
                          [e.id]: ev.target.value,
                        },
                      })
                    }
                  >
                    {["low", "medium", "high", "critical"].map((c) => (
                      <option key={c} value={c}>
                        {c}
                      </option>
                    ))}
                  </select>
                </Field>
              ))}
          </div>
          <h4>Days to Remediate</h4>
          <div className="form-grid sla-grid">
            {buckets.map((b) => (
              <Field key={b} label={b}>
                <input
                  type="number"
                  min={1}
                  max={3650}
                  disabled={!admin}
                  value={policy.sla[b]}
                  onChange={(e) =>
                    setPolicy({
                      ...policy,
                      sla: { ...policy.sla, [b]: Number(e.target.value) },
                    })
                  }
                />
              </Field>
            ))}
          </div>
          <h4>Gates</h4>
          <div className="form-grid">
            {choice(
              g.deployments,
              (v) => setGate({ deployments: v }),
              ["off", "warn", "block"],
              "Deployments",
            )}
            {withBuilds &&
              choice(
                g.builds,
                (v) => setGate({ builds: v }),
                ["off", "warn", "block"],
                "Builds",
              )}
            {choice(
              g.priority,
              (v) => setGate({ priority: v }),
              buckets,
              "Block findings at or above",
            )}
          </div>
          <label className="check">
            <input
              type="checkbox"
              disabled={!admin}
              checked={g.kev}
              onChange={(e) => setGate({ kev: e.target.checked })}
            />
            Also block anything known to be exploited
          </label>
          <div className="form-grid">
            {choice(
              g.stale,
              (v) => setGate({ stale: v }),
              ["allow", "warn", "block"],
              "Stale advisory data",
            )}
            {choice(
              g.unsupported,
              (v) => setGate({ unsupported: v }),
              ["allow", "warn", "block"],
              "Unsupported scans",
            )}
            {choice(
              g.failed,
              (v) => setGate({ failed: v }),
              ["allow", "warn", "block"],
              "Images not scanned",
            )}
          </div>
          <h4>Exceptions and Feeds</h4>
          <label className="check">
            <input
              type="checkbox"
              disabled={!admin}
              checked={policy.secondApprover}
              onChange={(e) =>
                setPolicy({ ...policy, secondApprover: e.target.checked })
              }
            />
            Exceptions need an approver other than the requester
          </label>
          <Field label="KEV feed">
            <input
              className="mono"
              disabled={!admin}
              value={policy.kevUrl}
              onChange={(e) => setPolicy({ ...policy, kevUrl: e.target.value })}
            />
          </Field>
          <Field label="EPSS feed">
            <input
              className="mono"
              disabled={!admin}
              value={policy.epssUrl}
              onChange={(e) =>
                setPolicy({ ...policy, epssUrl: e.target.value })
              }
            />
          </Field>
          <PolicyMore
            policy={policy}
            setPolicy={setPolicy}
            admin={admin}
            people={data.people}
            environments={environments}
          />
          <PatchingPolicy policy={policy} setPolicy={setPolicy} admin={admin} />
          {admin && (
            <div className="form-actions">
              <button className="primary" disabled={busy}>
                Save Policy
              </button>
            </div>
          )}
        </form>
      </section>
    </div>
  );
}

// Contained says which plugin restricts access for a mitigation, and when
// access comes back.
function Contained({ exception: x }: { exception: Exception }) {
  const name = useContainmentName(x.containment);
  return (
    <small>
      Access restricted through {name || "a plugin"}, restored{" "}
      {x.restoreWhen === "fixed" ? "when fixed" : "when it ends"}
    </small>
  );
}
