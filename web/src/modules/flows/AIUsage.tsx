import { useCallback, useEffect, useState, type FormEvent } from "react";
import { SlidersHorizontal } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Badge,
  ErrorBox,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import type { Workspace } from "../workspaces/shared";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// AI usage (docs/FLOWS-AI.md): what Flows' AI nodes used this month in a
// workspace, by provider, model and Flow, against the monthly limits the
// instance and the workspace set; calls stop at the lower. Instance
// administrators also price models here.

type Limit = {
  provider: string;
  monthlyUsd: number | null;
  monthlyTokens: number | null;
};
type ProviderUsage = {
  provider: string;
  title: string;
  spentUsd: number;
  tokens: number;
  instance: Limit;
  workspace: Limit;
  effective: Limit;
};
type ModelUsage = {
  provider: string;
  model: string;
  calls: number;
  unpricedCalls: number;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  costUsd: number;
};
type FlowUsage = {
  flowId: string;
  name: string;
  calls: number;
  tokens: number;
  costUsd: number;
};
type Usage = {
  month: string;
  models: ModelUsage[];
  providers: ProviderUsage[];
  flows: FlowUsage[];
  canSetInstance: boolean;
  canSetWorkspace: boolean;
};
type Price = {
  model: string;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  builtIn: boolean;
  custom: boolean;
};

const usd = (v: number) =>
  "$" +
  v.toLocaleString(undefined, {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  });
export function tokens(n: number) {
  if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 0 : 1) + "M";
  if (n >= 1e3) return (n / 1e3).toFixed(n >= 1e4 ? 0 : 1) + "K";
  return String(n);
}
const thisMonth = () => new Date().toISOString().slice(0, 7);
const monthName = (m: string) =>
  formatDate(m + "-01T00:00:00Z", {
    month: "long",
    year: "numeric",
    timeZone: "UTC",
  });

export default function AIUsage({ workspace }: { workspace: Workspace }) {
  const [month, setMonth] = useState(thisMonth);
  const [usage, setUsage] = useState<Usage | null>(null);
  const [error, setError] = useState("");
  const [limits, setLimits] = useState(false);
  const load = useCallback(async () => {
    try {
      setUsage(
        await api<Usage>(
          `/flows/ai/usage?workspaceId=${encodeURIComponent(workspace.id)}&month=${month}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [workspace.id, month]);
  useEffect(() => void load(), [load]);
  useLive(["api:/flows/ai"], load);

  const used = usage?.providers.filter(
    (p) =>
      p.spentUsd > 0 ||
      p.tokens > 0 ||
      p.effective.monthlyUsd !== null ||
      p.effective.monthlyTokens !== null,
  );
  return (
    <section className="page ai-usage">
      <SectionTitle
        helpDoc="flows.ai"
        eyebrow="Artificial Intelligence"
        title="AI Usage"
        description={`What Flows' AI nodes in ${workspace.name} used in ${monthName(month)}, against this workspace's monthly limits.`}
        action={
          usage &&
          (usage.canSetInstance || usage.canSetWorkspace) && (
            <button type="button" onClick={() => setLimits(true)}>
              <SlidersHorizontal size={16} /> Set Limits
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      <div className="field ai-month">
        <label htmlFor="ai-month">Month</label>
        <input
          id="ai-month"
          type="month"
          value={month}
          max={thisMonth()}
          onChange={(e) => e.target.value && setMonth(e.target.value)}
        />
      </div>
      {usage && (
        <>
          <div className="ai-providers">
            {used?.length ? (
              used.map((p) => <ProviderCard key={p.provider} p={p} />)
            ) : (
              <p className="muted">
                No AI calls in {monthName(month)}, and no limits set.
              </p>
            )}
          </div>
          {usage.models.length > 0 && (
            <>
              <h2>By Model</h2>
              <TableWrap>
                <table>
                  <thead>
                    <tr>
                      <th>Model</th>
                      <th>Calls</th>
                      <th>Input</th>
                      <th>Output</th>
                      <th>Cached</th>
                      <th>Cost</th>
                    </tr>
                  </thead>
                  <tbody>
                    {usage.models.map((m) => (
                      <tr key={m.provider + m.model}>
                        <td>
                          <span className="mono">{m.model}</span>{" "}
                          <small className="muted">
                            {
                              usage.providers.find(
                                (p) => p.provider === m.provider,
                              )?.title
                            }
                          </small>
                        </td>
                        <td>{m.calls.toLocaleString()}</td>
                        <td>{tokens(m.inputTokens)}</td>
                        <td>{tokens(m.outputTokens)}</td>
                        <td>{tokens(m.cacheReadTokens)}</td>
                        <td>
                          {m.unpricedCalls === m.calls ? (
                            <span className="muted">No price</span>
                          ) : (
                            usd(m.costUsd)
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </>
          )}
          {usage.flows.length > 0 && (
            <>
              <h2>By Flow</h2>
              <TableWrap>
                <table>
                  <thead>
                    <tr>
                      <th>Flow</th>
                      <th>Calls</th>
                      <th>Tokens</th>
                      <th>Cost</th>
                    </tr>
                  </thead>
                  <tbody>
                    {usage.flows.map((f) => (
                      <tr key={f.flowId}>
                        <td>
                          {f.name || (
                            <span className="muted">
                              A Flow you cannot read
                            </span>
                          )}
                        </td>
                        <td>{f.calls.toLocaleString()}</td>
                        <td>{tokens(f.tokens)}</td>
                        <td>{usd(f.costUsd)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </>
          )}
          {usage.canSetInstance && <Prices />}
        </>
      )}
      {limits && usage && (
        <LimitsDialog
          workspace={workspace}
          usage={usage}
          onClose={() => setLimits(false)}
          onSaved={load}
        />
      )}
    </section>
  );
}

function ProviderCard({ p }: { p: ProviderUsage }) {
  const { monthlyUsd: cap, monthlyTokens: budget } = p.effective;
  const share = Math.max(
    cap ? p.spentUsd / cap : cap === 0 ? 1 : 0,
    budget ? p.tokens / budget : budget === 0 ? 1 : 0,
  );
  const parts = [
    cap !== null ? `${usd(p.spentUsd)} of ${usd(cap)}` : usd(p.spentUsd),
    budget !== null
      ? `${tokens(p.tokens)} of ${tokens(budget)} tokens`
      : `${tokens(p.tokens)} tokens`,
  ];
  return (
    <div
      className={
        "panel ai-provider" +
        (share >= 1 ? " over" : share >= 0.8 ? " near" : "")
      }
    >
      <div className="ai-provider-head">
        <strong>{p.title}</strong>
        {share >= 1 ? (
          <Badge tone="bad">Limit reached</Badge>
        ) : share >= 0.8 ? (
          <Badge tone="warn">Over 80%</Badge>
        ) : null}
      </div>
      <p>{parts.join(" · ")}</p>
      {(cap !== null || budget !== null) && (
        <div
          className="ai-meter"
          role="meter"
          aria-label={`${p.title} use of its limit`}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(Math.min(share, 1) * 100)}
        >
          <span style={{ width: `${Math.min(share, 1) * 100}%` }} />
        </div>
      )}
      <small className="muted">
        {cap === null && budget === null
          ? "No limit."
          : p.workspace.monthlyUsd !== null ||
              p.workspace.monthlyTokens !== null
            ? "This workspace's own limit applies where it is lower than the instance's."
            : "The instance's limit."}
      </small>
    </div>
  );
}

// LimitsDialog sets the workspace's limits for each provider: the
// instance's (instance administrators) and the workspace's own lower ones
// (its Admins).
function LimitsDialog({
  workspace,
  usage,
  onClose,
  onSaved,
}: {
  workspace: Workspace;
  usage: Usage;
  onClose: () => void;
  onSaved: () => unknown;
}) {
  const [provider, setProvider] = useState(usage.providers[0]?.provider ?? "");
  const [scope, setScope] = useState<"instance" | "workspace">(
    usage.canSetInstance ? "instance" : "workspace",
  );
  const p = usage.providers.find((x) => x.provider === provider);
  const current = p?.[scope];
  const [cap, setCap] = useState("");
  const [budget, setBudget] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    setCap(current?.monthlyUsd != null ? String(current.monthlyUsd) : "");
    setBudget(
      current?.monthlyTokens != null ? String(current.monthlyTokens) : "",
    );
  }, [provider, scope]);
  async function save(e: FormEvent) {
    e.preventDefault();
    setSaving(true);
    try {
      await api("/flows/ai/limits", "PUT", {
        workspaceId: workspace.id,
        provider,
        scope,
        monthlyUsd: cap.trim() === "" ? null : Number(cap),
        monthlyTokens: budget.trim() === "" ? null : Math.round(Number(budget)),
      });
      await onSaved();
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setSaving(false);
    }
  }
  return (
    <Modal title="Set Limits" onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="field">
          <label htmlFor="ai-limit-provider">Provider</label>
          <select
            id="ai-limit-provider"
            value={provider}
            onChange={(e) => setProvider(e.target.value)}
          >
            {usage.providers.map((x) => (
              <option key={x.provider} value={x.provider}>
                {x.title}
              </option>
            ))}
          </select>
        </div>
        {usage.canSetInstance && usage.canSetWorkspace && (
          <div className="field">
            <label htmlFor="ai-limit-scope">Limit</label>
            <select
              id="ai-limit-scope"
              value={scope}
              onChange={(e) =>
                setScope(e.target.value as "instance" | "workspace")
              }
            >
              <option value="instance">
                The instance's limit for {workspace.name}
              </option>
              <option value="workspace">{workspace.name}'s own limit</option>
            </select>
            <small>Calls stop at whichever is lower.</small>
          </div>
        )}
        <div className="field">
          <label htmlFor="ai-limit-cap">Monthly spending cap (USD)</label>
          <input
            id="ai-limit-cap"
            type="number"
            min={0}
            step="0.01"
            value={cap}
            placeholder="No cap"
            onChange={(e) => setCap(e.target.value)}
          />
        </div>
        <div className="field">
          <label htmlFor="ai-limit-budget">Monthly token budget</label>
          <input
            id="ai-limit-budget"
            type="number"
            min={0}
            step={1}
            value={budget}
            placeholder="No budget"
            onChange={(e) => setBudget(e.target.value)}
          />
          <HelpTip as="small" doc="flows.ai">
            Every input, output and cache token counts. Models without a price
            count against the token budget only.
          </HelpTip>
        </div>
        <p className="muted small">
          Alerters hear at 80% and at 100%; at 100% AI nodes' calls fail until
          the month ends or the limit is raised.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={saving || !provider}
          >
            Save Limit
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Prices lists what models cost; instance administrators set or reset
// them.
function Prices() {
  const [prices, setPrices] = useState<Price[] | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Price | null>(null);
  const load = useCallback(async () => {
    try {
      setPrices(await api<Price[]>("/flows/ai/prices"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/flows/ai/prices"], load);
  return (
    <>
      <div className="ai-prices-head">
        <h2>Prices</h2>
        <button
          type="button"
          onClick={() =>
            setEditing({
              model: "",
              input: 0,
              output: 0,
              cacheRead: 0,
              cacheWrite: 0,
              builtIn: false,
              custom: false,
            })
          }
        >
          Price a Model
        </button>
      </div>
      <HelpTip doc="flows.ai" section="Prices" className="muted small">
        Dollars per million tokens. Claude models' prices are built in; price
        other models for their calls to count against spending caps.
      </HelpTip>
      <ErrorBox error={error} />
      {prices && (
        <TableWrap>
          <table>
            <thead>
              <tr>
                <th>Model</th>
                <th>Input</th>
                <th>Output</th>
                <th>Cache Read</th>
                <th>Cache Write</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {prices.map((p) => (
                <tr key={p.model}>
                  <td>
                    <span className="mono">{p.model}</span>{" "}
                    <small className="muted">
                      {p.custom ? "Custom" : "Built in"}
                    </small>
                  </td>
                  <td>{usd(p.input)}</td>
                  <td>{usd(p.output)}</td>
                  <td>{usd(p.cacheRead)}</td>
                  <td>{usd(p.cacheWrite)}</td>
                  <td>
                    <button
                      type="button"
                      className="nd-link"
                      onClick={() => setEditing(p)}
                    >
                      Edit
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {editing && (
        <PriceDialog
          price={editing}
          onClose={() => setEditing(null)}
          onSaved={load}
        />
      )}
    </>
  );
}

function PriceDialog({
  price,
  onClose,
  onSaved,
}: {
  price: Price;
  onClose: () => void;
  onSaved: () => unknown;
}) {
  const [p, setP] = useState(price);
  const [error, setError] = useState("");
  async function save(reset: boolean) {
    try {
      await api("/flows/ai/prices", "PUT", { ...p, reset });
      await onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    }
  }
  const num = (
    k: "input" | "output" | "cacheRead" | "cacheWrite",
    label: string,
  ) => (
    <div className="field">
      <label htmlFor={"ai-price-" + k}>{label}</label>
      <input
        id={"ai-price-" + k}
        type="number"
        min={0}
        step="0.01"
        value={p[k]}
        onChange={(e) => setP({ ...p, [k]: Number(e.target.value) || 0 })}
      />
    </div>
  );
  return (
    <Modal
      title={price.model ? "Edit Price" : "Price a Model"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save(false);
        }}
      >
        <ErrorBox error={error} />
        <div className="field">
          <label htmlFor="ai-price-model">Model</label>
          <input
            id="ai-price-model"
            className="mono"
            value={p.model}
            readOnly={!!price.model}
            placeholder="gpt-5"
            onChange={(e) => setP({ ...p, model: e.target.value.trim() })}
          />
          <small>As the provider names it.</small>
        </div>
        {num("input", "Input, per million tokens")}
        {num("output", "Output, per million tokens")}
        {num("cacheRead", "Cache read, per million tokens")}
        {num("cacheWrite", "Cache write, per million tokens")}
        <div className="form-actions">
          {price.custom && (
            <button type="button" onClick={() => void save(true)}>
              {price.builtIn ? "Use Built-in Price" : "Remove Price"}
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={!p.model}>
            Save Price
          </button>
        </div>
      </form>
    </Modal>
  );
}
