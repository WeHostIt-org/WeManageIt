// Deploy Policies (#deploy-policies): rules every stack, container and
// cluster workload is checked against before it is deployed, what already runs and breaks them,
// what was held, and exceptions. The policy form is in PolicyDialog.tsx and
// Check Policy in CheckPolicy.tsx.
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Pencil, Plus, RefreshCw, ShieldOff, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { ListState, ReadStatus } from "../../components/ListState";
import { confirmAction } from "../../components/ConfirmDialog";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import {
  Ago,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { BreachList, CheckView } from "./CheckPolicy";
import { PolicyDialog } from "./PolicyDialog";
import {
  blankPolicy,
  canOverride,
  counted,
  decisionWords,
  fixHref,
  isDeployPolicies,
  listOf,
  modeName,
  modeTone,
  scopeWords,
  severityName,
  severityTone,
  subjectOf,
  viewFrom,
  viewHref,
  type Catalog,
  type Decision,
  type Exception,
  type Policy,
  type View,
  type Violation,
} from "./model";
import "./deploypolicies.css";

const tabs: { id: View; label: string }[] = [
  { id: "policies", label: "Policies" },
  { id: "violations", label: "Violations" },
  { id: "decisions", label: "Decisions" },
  { id: "exceptions", label: "Exceptions" },
  { id: "check", label: "Check Policy" },
];

type NewException = {
  policyId: string;
  rule: string;
  server: string;
  subject: string;
};

export default function DeployPolicies({
  environments,
  operator,
  admin,
}: {
  environments: Environment[];
  operator: boolean;
  admin: boolean;
}) {
  const [view, setView] = useState(() => viewFrom(location.hash));
  useEffect(() => {
    const follow = () => {
      if (isDeployPolicies(location.hash)) setView(viewFrom(location.hash));
    };
    addEventListener("hashchange", follow);
    return () => removeEventListener("hashchange", follow);
  }, []);
  const read = useList<Policy[]>("/deploy-policies");
  const catalog = useList<Catalog>("/deploy-policies/rules", {
    isEmpty: () => false,
  }).data;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const nameOf = (id: string) =>
    environments.find((e) => e.id === id)?.name ?? "";
  const manage = !!catalog?.manage;
  const run = () => {
    setBusy(true);
    setError("");
    setNote("");
    api("/deploy-policies/run", "POST")
      .then(() =>
        setNote("Checking what runs. New results show under Violations."),
      )
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[{ label: "Security & Access" }, { label: "Deploy Policies" }]}
        title="Deploy Policies"
        actions={
          operator ? (
            <button type="button" disabled={busy} onClick={run}>
              <RefreshCw size={16} aria-hidden="true" /> Check What Runs
            </button>
          ) : undefined
        }
      />
      <HelpTip className="help-text" doc="deploy-policies">
        Stacks, containers, Swarm services and Kubernetes workloads are checked
        against these rules before they are deployed. A rule warns, asks for an
        approval or blocks.
      </HelpTip>
      <ErrorBox error={error} />
      {note && <p role="status">{note}</p>}
      <Tabs
        label="Deploy policy views"
        tabs={tabs}
        active={view}
        onChange={(id) => (location.hash = viewHref(id as View))}
      >
        {view === "policies" && (
          <PoliciesView
            read={read}
            catalog={catalog}
            environments={environments}
            nameOf={nameOf}
            admin={admin}
          />
        )}
        {view === "violations" && (
          <ViolationsView
            manage={manage}
            catalog={catalog}
            environments={environments}
            policies={read.data ?? []}
          />
        )}
        {view === "decisions" && (
          <DecisionsView override={!!catalog?.override} nameOf={nameOf} />
        )}
        {view === "exceptions" && (
          <ExceptionsView
            manage={manage}
            catalog={catalog}
            environments={environments}
            policies={read.data ?? []}
            nameOf={nameOf}
          />
        )}
        {view === "check" && (
          <CheckView environments={environments} policies={read.data ?? []} />
        )}
      </Tabs>
    </div>
  );
}

function Table({
  label,
  heads,
  children,
}: {
  label: string;
  heads: string[];
  children: ReactNode;
}) {
  return (
    <div className="table-scroll" tabIndex={0} role="region" aria-label={label}>
      <table className="dp-table">
        <thead>
          <tr>
            {heads.map((h) => (
              <th key={h} scope="col">
                {h === "Actions" ? <span className="sr-only">{h}</span> : h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}

// --- Policies --------------------------------------------------------------

function PoliciesView({
  read,
  catalog,
  environments,
  nameOf,
  admin,
}: {
  read: ReturnType<typeof useList<Policy[]>>;
  catalog: Catalog | undefined | null;
  environments: Environment[];
  nameOf: (id: string) => string;
  admin: boolean;
}) {
  const [editing, setEditing] = useState<Policy | null>(null);
  const [picking, setPicking] = useState(false);
  const [error, setError] = useState("");
  const manage = !!catalog?.manage;
  async function remove(p: Policy) {
    if (
      !(await confirmAction({
        title: `Delete Policy “${p.name}”?`,
        body: "Deployments are no longer checked against it, and its violations resolve. This cannot be undone.",
        confirmLabel: "Delete Policy",
        danger: true,
      }))
    )
      return;
    try {
      await api("/deploy-policies/" + p.id, "DELETE");
      setError("");
      void read.retry();
    } catch (e) {
      setError(message(e));
    }
  }
  const add = manage ? (
    <button type="button" onClick={() => setPicking(true)}>
      <Plus size={16} aria-hidden="true" /> New Policy
    </button>
  ) : undefined;
  return (
    <>
      <ErrorBox error={error} />
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading policies…"
        empty={
          <Empty title="No Deploy Policies" action={add}>
            Start from a pack. Its rules only warn until you make them stricter.
          </Empty>
        }
      >
        <Panel
          title="Policies"
          meta={String(read.data?.length ?? 0)}
          action={add}
          flush
        >
          <PolicyTable
            policies={read.data ?? []}
            nameOf={nameOf}
            actions={
              manage
                ? (p) => [
                    {
                      label: "Edit",
                      icon: Pencil,
                      onSelect: () => setEditing(p),
                    },
                    {
                      label: "Delete",
                      icon: Trash2,
                      danger: true,
                      onSelect: () => void remove(p),
                    },
                  ]
                : undefined
            }
          />
        </Panel>
      </ListState>
      {picking && catalog && (
        <Modal title="New Policy" medium onClose={() => setPicking(false)}>
          <ul className="dp-breaches">
            {[blankPolicy(), ...catalog.packs.map(blankPolicy)].map((p, i) => (
              <li key={i}>
                <button
                  type="button"
                  onClick={() => {
                    setPicking(false);
                    setEditing(p);
                  }}
                >
                  {p.name || "Empty Policy"}
                </button>
                <span className="dp-detail">
                  {p.description || "Choose every rule yourself."}
                  {p.rules.length > 0 &&
                    ` ${p.rules.length} rules, as warnings.`}
                </span>
              </li>
            ))}
          </ul>
        </Modal>
      )}
      {editing && catalog && (
        <PolicyDialog
          policy={editing}
          rules={catalog.rules}
          environments={environments}
          admin={admin}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void read.retry();
          }}
        />
      )}
    </>
  );
}

export function PolicyTable({
  policies,
  nameOf,
  actions,
}: {
  policies: Policy[];
  nameOf: (id: string) => string;
  actions?: (p: Policy) => RowAction[];
}) {
  return (
    <Table
      label="Deploy policies"
      heads={[
        "Policy",
        "Rules",
        "Covers",
        "Open Violations",
        "State",
        ...(actions ? ["Actions"] : []),
      ]}
    >
      {policies.map((p) => (
        <tr key={p.id}>
          <th scope="row">
            {p.name}
            {p.description && (
              <span className="dp-detail">{p.description}</span>
            )}
          </th>
          <td>{counted(p.rules)}</td>
          <td>{scopeWords(p.scope, nameOf)}</td>
          <td>
            {p.openViolations ? (
              <a
                href={viewHref("violations")}
                aria-label={`${p.openViolations} open violations of ${p.name}`}
              >
                {p.openViolations}
              </a>
            ) : (
              "0"
            )}
          </td>
          <td>
            <Status tone={p.enabled ? "good" : "neutral"}>
              {p.enabled ? "On" : "Off"}
            </Status>
          </td>
          {actions && (
            <td>
              <RowMenu label={p.name} actions={actions(p)} />
            </td>
          )}
        </tr>
      ))}
    </Table>
  );
}

// --- Violations ------------------------------------------------------------

type Pages = {
  manage: boolean;
  catalog: Catalog | undefined | null;
  environments: Environment[];
  policies: Policy[];
};

function ViolationsView({ manage, catalog, environments, policies }: Pages) {
  const read = useList<Violation[]>("/deploy-policies/violations");
  const [q, setQ] = useState("");
  const [policy, setPolicy] = useState("");
  const [except, setExcept] = useState<NewException | null>(null);
  const list = read.data ?? [];
  const shown = list.filter(
    (v) =>
      (!policy || v.policyId === policy) &&
      `${v.container} ${v.stack ?? ""} ${v.environmentName} ${v.ruleName} ${v.message}`
        .toLowerCase()
        .includes(q.trim().toLowerCase()),
  );
  return (
    <>
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading violations…"
        empty={
          <Empty title="No Violations">
            Nothing that runs breaks a policy. What runs is checked every six
            hours and after a stack is deployed.
          </Empty>
        }
      >
        <div className="dp-pair">
          <Field label="Search">
            <input
              type="search"
              value={q}
              onChange={(e) => setQ(e.target.value)}
            />
          </Field>
          <Field label="Policy">
            <select value={policy} onChange={(e) => setPolicy(e.target.value)}>
              <option value="">All Policies</option>
              {policies.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Panel
          title="What Runs and Breaks a Policy"
          meta={`${shown.length} of ${list.length}`}
          flush
        >
          <ViolationTable
            violations={shown}
            actions={
              manage
                ? (v) => [
                    {
                      label: "Add Exception",
                      icon: ShieldOff,
                      onSelect: () =>
                        setExcept({
                          policyId: v.policyId,
                          rule: v.rule,
                          server: v.environmentId,
                          subject: subjectOf(v),
                        }),
                    },
                  ]
                : undefined
            }
          />
          {!shown.length && <p className="muted">No violation matches.</p>}
        </Panel>
      </ListState>
      {except && catalog && (
        <ExceptionDialog
          start={except}
          catalog={catalog}
          environments={environments}
          policies={policies}
          onClose={() => setExcept(null)}
          onSaved={() => {
            setExcept(null);
            void read.retry();
          }}
        />
      )}
    </>
  );
}

export function ViolationTable({
  violations,
  actions,
}: {
  violations: Violation[];
  actions?: (v: Violation) => RowAction[];
}) {
  return (
    <Table
      label="Deploy policy violations"
      heads={[
        "Container",
        "Violation",
        "Severity",
        "On a New Deployment",
        "Since",
        ...(actions ? ["Actions"] : []),
      ]}
    >
      {violations.map((v) => (
        <tr key={v.id}>
          <th scope="row">
            <a href={fixHref(v)}>{v.stack || v.container}</a>
            <span className="dp-detail">
              {v.stack && v.stack !== v.container && `${v.container}, `}
              {v.environmentName}
            </span>
          </th>
          <td>
            {v.message}
            <span className="dp-detail">
              {v.policy}, {v.ruleName}. {v.fix}
            </span>
          </td>
          <td>
            <Status tone={severityTone(v.severity)}>
              {severityName(v.severity)}
            </Status>
          </td>
          <td>
            <Status tone={modeTone(v.mode)}>{modeName(v.mode)}</Status>
          </td>
          <td>
            <Ago at={v.firstSeen} />
          </td>
          {actions && (
            <td>
              <RowMenu label={v.container} actions={actions(v)} />
            </td>
          )}
        </tr>
      ))}
    </Table>
  );
}

// --- Decisions -------------------------------------------------------------

function DecisionsView({
  override,
  nameOf,
}: {
  override: boolean;
  nameOf: (id: string) => string;
}) {
  const read = useList<Decision[]>("/deploy-policies/decisions");
  const [letting, setLetting] = useState<Decision | null>(null);
  return (
    <>
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading decisions…"
        empty={
          <Empty title="No Decisions">
            A deployment that breaks a policy shows here, with what happened to
            it.
          </Empty>
        }
      >
        <Panel
          title="Deployments That Broke a Policy"
          meta={String(read.data?.length ?? 0)}
          flush
        >
          <DecisionTable
            decisions={read.data ?? []}
            nameOf={nameOf}
            onOverride={override ? setLetting : undefined}
          />
        </Panel>
      </ListState>
      {letting && (
        <OverrideDialog
          decision={letting}
          server={nameOf(letting.environmentId ?? "")}
          onClose={() => setLetting(null)}
          onSaved={() => {
            setLetting(null);
            void read.retry();
          }}
        />
      )}
    </>
  );
}

export function DecisionTable({
  decisions,
  nameOf,
  onOverride,
}: {
  decisions: Decision[];
  nameOf: (id: string) => string;
  onOverride?: (d: Decision) => void;
}) {
  return (
    <Table
      label="Deploy policy decisions"
      heads={[
        "Deployment",
        "Result",
        "What It Broke",
        "When",
        ...(onOverride ? ["Actions"] : []),
      ]}
    >
      {decisions.map((d) => {
        const [words, tone] = decisionWords[d.outcome] ?? [
          d.outcome,
          "unknown",
        ];
        return (
          <tr key={d.id}>
            <th scope="row">
              {d.subject}
              <span className="dp-detail">
                {[nameOf(d.environmentId ?? ""), d.actor && "by " + d.actor]
                  .filter(Boolean)
                  .join(", ")}
              </span>
            </th>
            <td>
              <Status tone={tone}>{words}</Status>
              {d.reason && <span className="dp-detail">{d.reason}</span>}
            </td>
            <td>
              <BreachList breaches={d.breaches} />
            </td>
            <td>
              <Ago at={d.at} />
            </td>
            {onOverride && (
              <td>
                {canOverride(d) && (
                  <button
                    type="button"
                    aria-label={`Override ${d.subject}`}
                    onClick={() => onOverride(d)}
                  >
                    Override
                  </button>
                )}
              </td>
            )}
          </tr>
        );
      })}
    </Table>
  );
}

export function OverrideDialog({
  decision,
  server,
  onClose,
  onSaved,
}: {
  decision: Decision;
  server: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    api(`/deploy-policies/decisions/${decision.id}/override`, "POST", {
      reason,
    })
      .then(onSaved)
      .catch((x) => setError(message(x)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal title={`Override ${decision.subject}`} onClose={onClose}>
      <form onSubmit={submit}>
        <p role="note">
          For emergencies. This lets exactly this change be deployed
          {server && ` on ${server}`} for one hour. It raises an alert and is
          written to the audit log with your reason.
        </p>
        <BreachList breaches={decision.breaches} />
        <Field label="Reason" required hint="At least 10 characters" keepHint>
          <textarea
            required
            minLength={10}
            maxLength={1000}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="danger" disabled={busy}>
            {busy ? "Overriding…" : "Override Policy"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

// --- Exceptions ------------------------------------------------------------

function ExceptionsView({
  manage,
  catalog,
  environments,
  policies,
  nameOf,
}: Pages & { nameOf: (id: string) => string }) {
  const read = useList<Exception[]>("/deploy-policies/exceptions");
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState("");
  async function end(x: Exception) {
    if (
      !(await confirmAction({
        title: "End Exception?",
        body: `${x.policy} counts again for ${x.subjects.join(", ")} at once. The next deployment is checked.`,
        confirmLabel: "End Exception",
        danger: true,
      }))
    )
      return;
    try {
      await api("/deploy-policies/exceptions/" + x.id, "DELETE");
      setError("");
      void read.retry();
    } catch (e) {
      setError(message(e));
    }
  }
  const add =
    manage && policies.length ? (
      <button type="button" onClick={() => setAdding(true)}>
        <Plus size={16} aria-hidden="true" /> New Exception
      </button>
    ) : undefined;
  return (
    <>
      <ErrorBox error={error} />
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading exceptions…"
        empty={
          <Empty title="No Exceptions" action={add}>
            An exception lets one stack, container, service or workload break a
            rule until a day you choose.
          </Empty>
        }
      >
        <Panel
          title="Exceptions"
          meta={String(read.data?.length ?? 0)}
          action={add}
          flush
        >
          <ExceptionTable
            exceptions={read.data ?? []}
            nameOf={nameOf}
            onEnd={manage ? (x) => void end(x) : undefined}
          />
        </Panel>
      </ListState>
      {adding && catalog && (
        <ExceptionDialog
          start={{
            policyId: policies[0].id,
            rule: "",
            server: "",
            subject: "",
          }}
          catalog={catalog}
          environments={environments}
          policies={policies}
          onClose={() => setAdding(false)}
          onSaved={() => {
            setAdding(false);
            void read.retry();
          }}
        />
      )}
    </>
  );
}

export function ExceptionTable({
  exceptions,
  nameOf,
  onEnd,
}: {
  exceptions: Exception[];
  nameOf: (id: string) => string;
  onEnd?: (x: Exception) => void;
}) {
  return (
    <Table
      label="Deploy policy exceptions"
      heads={[
        "For",
        "Policy",
        "Reason",
        "Owner",
        "Ends",
        "State",
        ...(onEnd ? ["Actions"] : []),
      ]}
    >
      {exceptions.map((x) => (
        <tr key={x.id}>
          <th scope="row">
            {x.subjects.join(", ")}
            <span className="dp-detail">
              {x.environmentIds.length
                ? x.environmentIds
                    .map((id) => nameOf(id) || "A server")
                    .join(", ")
                : "Every server"}
            </span>
          </th>
          <td>
            {x.policy}
            <span className="dp-detail">{x.ruleName || "Every rule"}</span>
          </td>
          <td>{x.reason}</td>
          <td>{x.ownerName}</td>
          <td>{formatDateTime(x.expiresAt)}</td>
          <td>
            <Status tone={x.status === "active" ? "warn" : "neutral"}>
              {severityName(x.status)}
            </Status>
          </td>
          {onEnd && (
            <td>
              {x.status === "active" && (
                <button
                  type="button"
                  aria-label={`End exception for ${x.subjects.join(", ")}`}
                  onClick={() => onEnd(x)}
                >
                  End
                </button>
              )}
            </td>
          )}
        </tr>
      ))}
    </Table>
  );
}

export function ExceptionDialog({
  start,
  catalog,
  environments,
  policies,
  onClose,
  onSaved,
}: {
  start: NewException;
  catalog: Catalog;
  environments: Environment[];
  policies: Policy[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [x, setX] = useState({ ...start, reason: "", until: "" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const policy = policies.find((p) => p.id === x.policyId);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const at = Date.parse(x.until);
    if (Number.isNaN(at)) return setError("Choose when the exception ends");
    setBusy(true);
    setError("");
    api("/deploy-policies/exceptions", "POST", {
      policyId: x.policyId,
      rule: x.rule,
      environmentIds: x.server ? [x.server] : [],
      subjects: listOf(x.subject),
      reason: x.reason,
      expiresAt: new Date(at).toISOString(),
    })
      .then(onSaved)
      .catch((err) => setError(message(err)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal title="New Exception" onClose={onClose}>
      <form onSubmit={submit}>
        <Field
          label="What It Is For"
          required
          hint="One per line: stack NAME, container NAME, swarm-stack NAME, swarm-service NAME or workload NAMESPACE/NAME"
          keepHint
        >
          <textarea
            required
            rows={2}
            value={x.subject}
            onChange={(e) => setX({ ...x, subject: e.target.value })}
          />
        </Field>
        <Field label="Policy" required>
          <select
            required
            value={x.policyId}
            onChange={(e) => setX({ ...x, policyId: e.target.value, rule: "" })}
          >
            {policies.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Rule">
          <select
            value={x.rule}
            onChange={(e) => setX({ ...x, rule: e.target.value })}
          >
            <option value="">Every Rule</option>
            {policy?.rules.map((r) => (
              <option key={r.rule} value={r.rule}>
                {catalog.rules.find((i) => i.id === r.rule)?.name ?? r.rule}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Server">
          <select
            value={x.server}
            onChange={(e) => setX({ ...x, server: e.target.value })}
          >
            <option value="">Every Server</option>
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Reason" required>
          <textarea
            required
            maxLength={1000}
            value={x.reason}
            onChange={(e) => setX({ ...x, reason: e.target.value })}
          />
        </Field>
        <Field label="Until" required>
          <input
            type="datetime-local"
            required
            value={x.until}
            onChange={(e) => setX({ ...x, until: e.target.value })}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : "Create Exception"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
