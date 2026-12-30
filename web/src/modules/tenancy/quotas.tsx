// Plans, quotas and usage (docs/TENANTS.md "Plans, quotas and usage"):
// the platform's Plans and Usage tabs, a tenant's Quota tab, and the Usage
// tab of the tenant view. Limits are counted from each tenant's own rows.
import { TelemetryPanel } from "./telemetry";
import { PanelTitle } from "./title";
import { useEffect, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { formatDateTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { bytes, Status, type Tone } from "../../components/workspace";
import type {
  Consumer,
  Limit,
  Limits,
  Meter,
  Plan,
  Quota,
  QuotaKind,
  QuotaSaved,
  OwnUsage,
  UsageOverview,
} from "./types";

/** quotaKinds are the metered kinds (internal/tenancy/quota.go Kinds), in
 * the order pages show them. TestQuotaKinds checks they match. */
export const quotaKinds: QuotaKind[] = [
  {
    key: "members",
    label: "Members",
    unit: "count",
    period: "",
    enforced: true,
  },
  {
    key: "servers",
    label: "Servers",
    unit: "count",
    period: "",
    enforced: true,
  },
  { key: "stacks", label: "Stacks", unit: "count", period: "", enforced: true },
  { key: "flows", label: "Flows", unit: "count", period: "", enforced: true },
  {
    key: "flow_runs",
    label: "Flow Runs per Month",
    unit: "count",
    period: "month",
    enforced: true,
  },
  {
    key: "flow_runs_at_once",
    label: "Flow Runs at Once",
    unit: "count",
    period: "now",
    enforced: true,
  },
  {
    key: "plugin_connections",
    label: "Plugin Connections",
    unit: "count",
    period: "",
    enforced: true,
  },
  {
    key: "status_services",
    label: "Status Page Services",
    unit: "count",
    period: "",
    enforced: true,
  },
  {
    key: "api_keys",
    label: "API Keys",
    unit: "count",
    period: "",
    enforced: true,
  },
  {
    key: "backup_storage",
    label: "Backup Storage",
    unit: "bytes",
    period: "",
    enforced: false,
  },
  {
    key: "ai_tokens",
    label: "AI Tokens per Month",
    unit: "tokens",
    period: "month",
    enforced: true,
  },
  {
    key: "web_events",
    label: "Web Analytics Events per Month",
    unit: "count",
    period: "month",
    enforced: true,
  },
  {
    key: "error_events",
    label: "Error Events per Month",
    unit: "count",
    period: "month",
    enforced: true,
  },
  {
    key: "web_imported_rows",
    label: "Imported Web Analytics Rows",
    unit: "count",
    period: "",
    enforced: true,
  },
  {
    key: "error_source_maps",
    label: "Source Map Storage",
    unit: "bytes",
    period: "",
    enforced: true,
  },
  {
    key: "docs_files",
    label: "Docs File Storage",
    unit: "bytes",
    period: "",
    enforced: true,
  },
  {
    key: "sessions",
    label: "Signed-In Sessions",
    unit: "count",
    period: "",
    enforced: true,
  },
  {
    key: "log_ingest",
    label: "Logs per Day",
    unit: "bytes",
    period: "day",
    enforced: true,
  },
  {
    key: "metric_series",
    label: "Active Metric Series",
    unit: "count",
    period: "",
    enforced: true,
  },
  {
    key: "log_retention",
    label: "Days Logs Are Kept",
    unit: "days",
    period: "",
    enforced: true,
    limitOnly: true,
  },
  {
    key: "metric_retention",
    label: "Days Metrics Are Kept",
    unit: "days",
    period: "",
    enforced: true,
    limitOnly: true,
  },
  {
    key: "api_requests",
    label: "API Requests per Minute",
    unit: "requests",
    period: "minute",
    enforced: true,
  },
  {
    key: "containers",
    label: "Containers per Server",
    unit: "count",
    period: "",
    enforced: true,
    perServer: true,
  },
  {
    key: "container_memory",
    label: "Container Memory per Server",
    unit: "bytes",
    period: "",
    enforced: true,
    perServer: true,
  },
  {
    key: "container_cpus",
    label: "Container CPUs per Server",
    unit: "millicpus",
    period: "",
    enforced: true,
    perServer: true,
  },
  {
    key: "container_disk",
    label: "Container Disk per Server",
    unit: "bytes",
    period: "",
    enforced: true,
    perServer: true,
  },
];

const labelOf = (key: string) =>
  quotaKinds.find((k) => k.key === key)?.label ?? key;

/** amount writes a figure in its unit. */
export function amount(unit: string, n: number | null | undefined) {
  if (n === null || n === undefined) return "No limit";
  if (unit === "bytes") return bytes(n);
  if (unit === "millicpus") return `${(n / 1000).toLocaleString()} CPUs`;
  if (unit === "days") return n === 1 ? "1 day" : `${n.toLocaleString()} days`;
  return n.toLocaleString();
}

const stateText: Record<Meter["state"], string> = {
  ok: "Within limits",
  near: "Near limit",
  at: "At limit",
  over: "Over limit",
};
const stateTone: Record<Meter["state"], Tone> = {
  ok: "good",
  near: "warn",
  at: "bad",
  over: "bad",
};

/** usePhonePage shows the first rows of a long table on phones, with a
 * Show All button; elsewhere every row. */
function usePhonePage<T>(rows: T[], first = 10) {
  const [all, setAll] = useState(false);
  const [phone, setPhone] = useState(
    () => window.matchMedia("(max-width: 800px)").matches,
  );
  useEffect(() => {
    const mq = window.matchMedia("(max-width: 800px)");
    const on = () => setPhone(mq.matches);
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, []);
  const cut = phone && !all && rows.length > first;
  return {
    rows: cut ? rows.slice(0, first) : rows,
    more: cut ? (
      <p className="panel-note">
        <button type="button" onClick={() => setAll(true)}>
          Show All {rows.length}
        </button>
      </p>
    ) : null,
  };
}

/** MeterBar is a meter with its value in text: state never shows by
 * colour alone. */
function MeterBar({ m }: { m: Meter }) {
  const share =
    m.hard === null ? 0 : m.hard === 0 ? 1 : Math.min(1, m.used / m.hard);
  return (
    <div className="quota-meter">
      <span>
        {amount(m.unit, m.used)}
        {m.hard !== null && " of " + amount(m.unit, m.hard)}
      </span>
      {m.hard !== null && (
        <span
          className={"quota-bar quota-" + m.state}
          role="meter"
          aria-label={m.label}
          aria-valuemin={0}
          aria-valuemax={m.hard}
          aria-valuenow={Math.min(m.used, m.hard)}
          aria-valuetext={
            amount(m.unit, m.used) +
            " of " +
            amount(m.unit, m.hard) +
            ", " +
            stateText[m.state]
          }
        >
          <span style={{ width: share * 100 + "%" }} />
        </span>
      )}
    </div>
  );
}

/** MetersTable lists a tenant's use of every kind against its limits. */
export function MetersTable({ meters }: { meters: Meter[] }) {
  const page = usePhonePage(meters);
  return (
    <>
      <TableWrap label="Usage and limits">
        <table className="quota-table">
          <thead>
            <tr>
              <th scope="col">Quantity</th>
              <th scope="col">Use</th>
              <th scope="col">Warning At</th>
              <th scope="col">State</th>
            </tr>
          </thead>
          <tbody>
            {page.rows.map((m) => (
              <tr key={m.kind}>
                <th scope="row">
                  {m.label}
                  {!m.enforced && m.hard !== null && (
                    <div className="help-text">Warns only</div>
                  )}
                  {!!m.customers && (
                    <div className="muted">
                      {amount(m.unit, m.customers)} of it by its customers
                    </div>
                  )}
                </th>
                <td>
                  <MeterBar m={m} />
                </td>
                <td>{m.soft === null ? "None" : amount(m.unit, m.soft)}</td>
                <td>
                  <Status tone={stateTone[m.state]}>
                    {stateText[m.state]}
                  </Status>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {page.more}
    </>
  );
}

/** QuotaPanel is a tenant's Quota tab, for platform staff. */
export function QuotaPanel({
  base,
  readOnly,
}: {
  base: string;
  readOnly: boolean;
}) {
  const [quota, setQuota] = useState<Quota | null>(null),
    [plans, setPlans] = useState<Plan[]>([]),
    [error, setError] = useState(""),
    [editing, setEditing] = useState(false),
    [below, setBelow] = useState<string[]>([]);
  const load = () =>
    Promise.all([api<Quota>(base + "/quota"), api<Plan[]>("/tenancy/plans")])
      .then(([q, p]) => {
        setQuota(q);
        setPlans(p);
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [base]);
  return (
    <section className="panel tenancy-panel">
      <div className="tenancy-panel-head">
        <h2>Plan and Limits</h2>
        {quota && !readOnly && (
          <button type="button" onClick={() => setEditing(true)}>
            Change Plan and Limits
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {below.length > 0 && (
        <div className="notice" role="status">
          Now over the limit: {below.map(labelOf).join(", ")}. Nothing was
          removed or stopped; new ones are refused.
        </div>
      )}
      {!quota ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : (
        <>
          <p>
            {quota.planName ? (
              <>
                Plan: <strong>{quota.planName}</strong>
              </>
            ) : (
              "No plan."
            )}{" "}
            {Object.keys(quota.overrides).length > 0 &&
              "Own limits for " +
                Object.keys(quota.overrides).map(labelOf).join(", ") +
                "."}
            {quota.updatedAt &&
              " Changed " +
                formatDateTime(quota.updatedAt) +
                (quota.updatedBy ? " by " + quota.updatedBy : "") +
                "."}
          </p>
          <MetersTable meters={quota.usage} />
        </>
      )}
      {editing && quota && (
        <QuotaDialog
          base={base}
          quota={quota}
          plans={plans}
          onClose={() => setEditing(false)}
          onDone={(q) => {
            setEditing(false);
            setQuota(q);
            setBelow(q.below);
          }}
        />
      )}
    </section>
  );
}

/** LimitInputs edits one kind's warning level and limit; empty is none. */
function LimitInputs({
  kind,
  value,
  onChange,
  disabled,
}: {
  kind: QuotaKind;
  value: Limit;
  onChange: (l: Limit) => void;
  disabled?: boolean;
}) {
  const num = (v: string) => (v.trim() === "" ? null : Number(v));
  const unit =
    kind.unit === "bytes"
      ? " (bytes)"
      : kind.unit === "millicpus"
        ? " (thousandths of a CPU)"
        : "";
  return (
    <div className="quota-inputs">
      {!["minute", "now"].includes(kind.period) &&
        !kind.perServer &&
        !kind.limitOnly && (
          <Field label={"Warning At" + unit}>
            <input
              type="number"
              min={0}
              step={1}
              inputMode="numeric"
              disabled={disabled}
              value={value.soft ?? ""}
              onChange={(e) =>
                onChange({ ...value, soft: num(e.target.value) })
              }
            />
          </Field>
        )}
      <Field label={"Limit" + unit}>
        <input
          type="number"
          min={0}
          step={1}
          inputMode="numeric"
          disabled={disabled}
          value={value.hard ?? ""}
          onChange={(e) => onChange({ ...value, hard: num(e.target.value) })}
        />
      </Field>
    </div>
  );
}

/** QuotaDialog sets a tenant's plan and its own limits. */
function QuotaDialog({
  base,
  quota,
  plans,
  onClose,
  onDone,
}: {
  base: string;
  quota: Quota;
  plans: Plan[];
  onClose: () => void;
  onDone: (q: QuotaSaved) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [planId, setPlanId] = useState<number | null>(quota.planId),
    [overrides, setOverrides] = useState<Limits>(quota.overrides);
  const choices = plans.filter((p) => !p.archived || p.id === quota.planId);
  const plan = plans.find((p) => p.id === planId);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    try {
      onDone(
        await api<QuotaSaved>(base + "/quota", "PUT", {
          planId,
          overrides,
          version: quota.version,
        }),
      );
    } catch (err) {
      errs.fail(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Change Plan and Limits" onClose={onClose} medium>
      <form onSubmit={submit}>
        <ErrorBox error={errs.error} stay />
        <Field label="Plan">
          <select
            value={planId ?? ""}
            onChange={(e) =>
              setPlanId(e.target.value ? Number(e.target.value) : null)
            }
          >
            <option value="">No plan</option>
            {choices.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
                {p.archived ? " (archived)" : ""}
              </option>
            ))}
          </select>
        </Field>
        <p className="notice" role="note">
          Lowering a limit never removes or stops anything. Only new ones are
          refused.
        </p>
        <fieldset className="quota-overrides">
          <legend>Own Limits</legend>
          <p className="help-text">
            An own limit replaces the plan&apos;s for that quantity. Empty means
            none.
          </p>
          {quotaKinds.map((k) => {
            const own = k.key in overrides;
            const planLimit = plan?.limits[k.key];
            return (
              <div key={k.key} className="quota-override">
                <label className="check">
                  <input
                    type="checkbox"
                    checked={own}
                    onChange={(e) => {
                      const next = { ...overrides };
                      if (e.target.checked)
                        next[k.key] = planLimit ?? { soft: null, hard: null };
                      else delete next[k.key];
                      setOverrides(next);
                    }}
                  />{" "}
                  {k.label}
                </label>
                {own ? (
                  <LimitInputs
                    kind={k}
                    value={overrides[k.key]}
                    onChange={(l) => setOverrides({ ...overrides, [k.key]: l })}
                  />
                ) : (
                  <span className="muted">
                    {planLimit?.hard != null
                      ? "Plan: " + amount(k.unit, planLimit.hard)
                      : "No limit"}
                  </span>
                )}
              </div>
            );
          })}
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Limits
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** PlansPanel is the Plans tab of the Tenants page. */
export function PlansPanel() {
  const [plans, setPlans] = useState<Plan[] | null>(null),
    [error, setError] = useState(""),
    [editing, setEditing] = useState<Plan | "new" | null>(null);
  const load = () =>
    api<Plan[]>("/tenancy/plans")
      .then(setPlans)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  const page = usePhonePage(plans ?? []);
  const create = (
    <button type="button" className="primary" onClick={() => setEditing("new")}>
      <Plus size={18} aria-hidden="true" /> Create Plan
    </button>
  );
  return (
    <section className="panel tenancy-panel">
      <div className="tenancy-panel-head">
        <h2>Plans</h2>
        {plans && plans.length > 0 && create}
      </div>
      <ErrorBox error={error} />
      {plans === null ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : plans.length === 0 ? (
        <Empty title="No Plans Yet" action={create}>
          A plan is a named set of limits you give tenants. Without one, a
          tenant has no limits.
        </Empty>
      ) : (
        <>
          <TableWrap label="Plans">
            <table>
              <thead>
                <tr>
                  <th scope="col">Plan</th>
                  <th scope="col">Limits</th>
                  <th scope="col">Tenants</th>
                  <th scope="col">Changed</th>
                </tr>
              </thead>
              <tbody>
                {page.rows.map((p) => (
                  <tr key={p.id}>
                    <td>
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => setEditing(p)}
                      >
                        {p.name}
                      </button>
                      {p.archived && (
                        <div>
                          <Status tone="neutral">Archived</Status>
                        </div>
                      )}
                      {p.description && (
                        <div className="muted">{p.description}</div>
                      )}
                    </td>
                    <td>{limitSummary(p.limits)}</td>
                    <td>{p.tenants}</td>
                    <td>
                      {formatDateTime(p.updatedAt)}
                      {p.updatedBy && (
                        <div className="muted">{p.updatedBy}</div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          {page.more}
        </>
      )}
      {editing && (
        <PlanDialog
          plan={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

function limitSummary(l: Limits) {
  const parts = quotaKinds
    .filter((k) => l[k.key]?.hard != null)
    .map((k) => k.label + ": " + amount(k.unit, l[k.key].hard));
  return parts.length ? parts.join(", ") : "No limits";
}

/** PlanDialog creates or changes a plan. */
function PlanDialog({
  plan,
  onClose,
  onDone,
}: {
  plan: Plan | null;
  onClose: () => void;
  onDone: () => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [limits, setLimits] = useState<Limits>(plan?.limits ?? {});
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const clean: Limits = {};
    for (const [k, v] of Object.entries(limits))
      if (v.soft !== null || v.hard !== null) clean[k] = v;
    setBusy(true);
    try {
      await api<Plan>(
        plan ? "/tenancy/plans/" + plan.id : "/tenancy/plans",
        plan ? "PUT" : "POST",
        {
          name: f.get("name"),
          description: f.get("description"),
          archived: f.get("archived") === "on",
          limits: clean,
          version: plan?.version ?? 0,
        },
      );
      onDone();
    } catch (err) {
      errs.fail(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={plan ? "Edit Plan" : "Create Plan"} onClose={onClose} medium>
      <form onSubmit={submit}>
        <ErrorBox error={errs.error} stay />
        <Field label="Name">
          <input
            name="name"
            required
            maxLength={100}
            defaultValue={plan?.name}
          />
        </Field>
        <Field label="Description (optional)">
          <input
            name="description"
            maxLength={500}
            defaultValue={plan?.description}
          />
        </Field>
        {plan && plan.tenants > 0 && (
          <p className="notice" role="note">
            {plan.tenants === 1 ? "1 tenant is" : plan.tenants + " tenants are"}{" "}
            on this plan and get the new limits at once. Lowering a limit never
            removes or stops anything.
          </p>
        )}
        <fieldset className="quota-overrides">
          <legend>Limits</legend>
          <p className="help-text">Empty means none.</p>
          {quotaKinds.map((k) => (
            <div key={k.key} className="quota-override">
              <span>{k.label}</span>
              <LimitInputs
                kind={k}
                value={limits[k.key] ?? { soft: null, hard: null }}
                onChange={(l) => setLimits({ ...limits, [k.key]: l })}
              />
            </div>
          ))}
        </fieldset>
        {plan && (
          <label className="check">
            <input
              type="checkbox"
              name="archived"
              defaultChecked={plan.archived}
            />{" "}
            Archived: not offered for new choices
          </label>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {plan ? "Save Plan" : "Create Plan"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** UsageOverviewPanel is the Usage tab of the Tenants page: the tenants
 * using most of each kind. */
export function UsageOverviewPanel({
  onOpen,
}: {
  onOpen: (tenant: number) => void;
}) {
  const [data, setData] = useState<UsageOverview | null>(null),
    [error, setError] = useState(""),
    [kind, setKind] = useState("members");
  useEffect(() => {
    api<UsageOverview>("/tenancy/usage")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, []);
  const rows: Consumer[] = data?.consumers.filter((c) => c.kind === kind) ?? [];
  const page = usePhonePage(rows);
  return (
    <section className="panel tenancy-panel">
      <div className="tenancy-panel-head">
        <h2>Top Consumers</h2>
        {data && (
          <label className="quota-kind">
            <span>Quantity</span>
            <select value={kind} onChange={(e) => setKind(e.target.value)}>
              {data.kinds.map((k) => (
                <option key={k.key} value={k.key}>
                  {k.label}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      <ErrorBox error={error} />
      {!data ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : rows.length === 0 ? (
        <Empty title="No Usage Yet">
          No tenant uses any {labelOf(kind).toLowerCase()} or has a limit on
          them.
        </Empty>
      ) : (
        <>
          <TableWrap label={"Top consumers of " + labelOf(kind)}>
            <table className="quota-table">
              <thead>
                <tr>
                  <th scope="col">Tenant</th>
                  <th scope="col">Plan</th>
                  <th scope="col">Use</th>
                  <th scope="col">State</th>
                </tr>
              </thead>
              <tbody>
                {page.rows.map((c) => (
                  <tr key={c.tenantId}>
                    <td>
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => onOpen(c.tenantId)}
                      >
                        {c.name}
                      </button>
                      <div className="muted mono">{c.slug}</div>
                    </td>
                    <td>{c.plan || "None"}</td>
                    <td>
                      <MeterBar m={c} />
                    </td>
                    <td>
                      <Status tone={stateTone[c.state]}>
                        {stateText[c.state]}
                      </Status>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          {page.more}
        </>
      )}
    </section>
  );
}

/** OwnUsagePanel is the Usage tab of the tenant view: the tenant's own
 * plan, limits, use and the last 90 days. */
export function OwnUsagePanel({
  manage,
  slug,
}: {
  manage: boolean;
  slug: string;
}) {
  const [data, setData] = useState<OwnUsage | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<OwnUsage>("/tenant/usage")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, []);
  const page = usePhonePage(data?.history ?? []);
  const kinds = quotaKinds.filter((k) =>
    data?.history.some((d) => k.key in d.values),
  );
  return (
    <>
      <section className="panel tenancy-panel">
        <PanelTitle>Usage</PanelTitle>
        <ErrorBox error={error} />
        {!data ? (
          !error && <p aria-busy="true">Loading…</p>
        ) : (
          <>
            <p>
              {data.plan ? (
                <>
                  Plan: <strong>{data.plan}</strong>
                </>
              ) : (
                "No plan: no limits apply."
              )}
            </p>
            {data.usage.some((m) => m.state === "at" || m.state === "over") && (
              <div className="notice" role="status">
                At a limit, new ones are refused until use falls or the platform
                raises the limit. What you already have stays.
              </div>
            )}
            <MetersTable meters={data.usage} />
            <h3>Last 90 Days</h3>
            {data.history.length === 0 ? (
              <p className="muted">Recorded every 15 minutes from today.</p>
            ) : (
              <>
                <TableWrap label="Daily usage">
                  <table className="quota-history">
                    <thead>
                      <tr>
                        <th scope="col">Day</th>
                        {kinds.map((k) => (
                          <th scope="col" key={k.key}>
                            {k.label}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {page.rows.map((d) => (
                        <tr key={d.day}>
                          <th scope="row">{d.day}</th>
                          {kinds.map((k) => (
                            <td key={k.key}>
                              {k.key in d.values
                                ? amount(k.unit, d.values[k.key])
                                : "None"}
                            </td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
                {page.more}
              </>
            )}
          </>
        )}
      </section>
      <TelemetryPanel manage={manage} slug={slug} />
    </>
  );
}
