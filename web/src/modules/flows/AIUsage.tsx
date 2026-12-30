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
import { formatDate, formatDateTime } from "../../lib/datetime";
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
  // provider is set for a fetched price, which holds for its calls only.
  provider?: string;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  builtIn: boolean;
  custom: boolean;
  source: "custom" | "list" | "builtin";
  from?: string;
  updatedAt?: string;
  updatedBy?: string;
};
type PriceSource = {
  enabled: boolean;
  url: string;
  defaultUrl: string;
  checkedAt: string | null;
  updatedAt: string | null;
  models: number;
  changed: number;
  error: string;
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
          {usage.canSetInstance && <Prices usage={usage} />}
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

// perMillion shows a price: list prices go below a cent.
const perMillion = (v: number) =>
  "$" +
  v.toLocaleString(undefined, {
    minimumFractionDigits: 2,
    maximumFractionDigits: 4,
  });

// SHOWN is how many prices the list shows before a search narrows it.
const SHOWN = 25;

// Prices lists what models cost and where each price came from; instance
// administrators set or reset them, and may have Core fetch them daily.
function Prices({ usage }: { usage: Usage }) {
  const [prices, setPrices] = useState<Price[] | null>(null);
  const [source, setSource] = useState<PriceSource | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Price | null>(null);
  const [q, setQ] = useState("");
  const [all, setAll] = useState(false);
  const load = useCallback(async () => {
    try {
      const [p, s] = await Promise.all([
        api<Price[]>("/flows/ai/prices"),
        api<PriceSource>("/flows/ai/prices/source"),
      ]);
      setPrices(p);
      setSource(s);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/flows/ai/prices"], load);
  const titleOf = (provider?: string) =>
    usage.providers.find((p) => p.provider === provider)?.title ?? "";
  // Without a search, the prices people set and the models in use come
  // first: a fetched list has hundreds.
  const used = new Set(usage.models.map((m) => m.model));
  const rank = (p: Price) => (p.custom ? 0 : used.has(p.model) ? 1 : 2);
  const find = q.trim().toLowerCase();
  const found = (prices ?? [])
    .filter(
      (p) =>
        !find ||
        p.model.toLowerCase().includes(find) ||
        titleOf(p.provider).toLowerCase().includes(find),
    )
    .sort((a, b) => rank(a) - rank(b));
  const shown = all ? found : found.slice(0, SHOWN);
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
              source: "custom",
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
      {source && <PriceUpdates source={source} onChanged={load} />}
      {prices && prices.length > SHOWN && (
        <div className="field ai-price-search">
          <label htmlFor="ai-price-search">Search prices</label>
          <input
            id="ai-price-search"
            type="search"
            value={q}
            placeholder="A model or provider"
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
      )}
      {prices && !found.length && (
        <p className="muted">No price matches "{q.trim()}".</p>
      )}
      {found.length > 0 && (
        <TableWrap>
          <table aria-label="Model prices">
            <thead>
              <tr>
                <th>Model</th>
                <th>Input</th>
                <th>Output</th>
                <th>Cache Read</th>
                <th>Cache Write</th>
                <th>Source</th>
                <th>Updated</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {shown.map((p) => (
                <tr key={(p.provider ?? "") + " " + p.model}>
                  <td>
                    <span className="mono">{p.model}</span>{" "}
                    <small className="muted">{titleOf(p.provider)}</small>
                  </td>
                  <td>{perMillion(p.input)}</td>
                  <td>{perMillion(p.output)}</td>
                  <td>{perMillion(p.cacheRead)}</td>
                  <td>{perMillion(p.cacheWrite)}</td>
                  <td>
                    {p.source === "custom"
                      ? p.updatedBy
                        ? `Custom, by ${p.updatedBy}`
                        : "Custom"
                      : p.source === "list"
                        ? p.from || "Price list"
                        : "Built in"}
                  </td>
                  <td>
                    {p.updatedAt ? (
                      formatDate(p.updatedAt)
                    ) : (
                      <span className="muted">With WeManageIt</span>
                    )}
                  </td>
                  <td>
                    <button
                      type="button"
                      className="nd-link"
                      aria-label={`Edit the price of ${p.model}`}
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
      {found.length > SHOWN && (
        <button type="button" onClick={() => setAll(!all)}>
          {all ? "Show Fewer" : `Show All ${found.length} Prices`}
        </button>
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

// PriceUpdates turns daily price updates on, from LiteLLM's public list or
// a copy of it, and says how the last one went.
function PriceUpdates({
  source,
  onChanged,
}: {
  source: PriceSource;
  onChanged: () => unknown;
}) {
  const [url, setUrl] = useState(source.url);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  // The box follows the click; the answer from Core has the last word.
  const [on, setOn] = useState(source.enabled);
  useEffect(() => setUrl(source.url), [source.url]);
  useEffect(() => setOn(source.enabled), [source]);
  async function run(what: string, work: () => Promise<unknown>) {
    setBusy(what);
    setError("");
    try {
      await work();
    } catch (e) {
      setError(message(e));
    } finally {
      await onChanged();
      setBusy("");
    }
  }
  const fetchNow = () => api("/flows/ai/prices/fetch", "POST");
  return (
    <div className="panel ai-price-updates">
      <label className="check">
        <input
          type="checkbox"
          checked={on}
          disabled={!!busy}
          onChange={(e) => {
            const enabled = e.target.checked;
            setOn(enabled);
            void run("save", async () => {
              await api("/flows/ai/prices/source", "PUT", { enabled, url });
              if (enabled) await fetchNow();
            });
          }}
        />
        <span>
          <strong>Update Prices Automatically</strong>
          <small className="muted">
            Once a day Core downloads a public price list. Nothing about this
            instance is sent. Your own prices stay, and past costs do not
            change.
          </small>
        </span>
      </label>
      <ErrorBox error={error} />
      {source.enabled && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void run("save", async () => {
              await api("/flows/ai/prices/source", "PUT", {
                enabled: true,
                url,
              });
              await fetchNow();
            });
          }}
        >
          <div className="field">
            <label htmlFor="ai-price-url">Price list</label>
            <input
              id="ai-price-url"
              type="url"
              value={url}
              placeholder={source.defaultUrl}
              onChange={(e) => setUrl(e.target.value)}
            />
            <small>
              Leave empty for LiteLLM's list, or give the https address of a
              copy in the same format.
            </small>
          </div>
          <button type="submit" disabled={!!busy || url === source.url}>
            Save Price List
          </button>
          <button
            type="button"
            disabled={!!busy}
            onClick={() => void run("fetch", fetchNow)}
          >
            {busy ? "Updating…" : "Update Now"}
          </button>
        </form>
      )}
      {source.updatedAt && (
        <p className="muted small" role="status">
          Last updated {formatDateTime(source.updatedAt)}: {source.models}{" "}
          prices, {source.changed} new or changed.
        </p>
      )}
      {source.enabled && source.error && !error && (
        <p className="error small">
          The last try
          {source.checkedAt &&
            `, ${formatDateTime(source.checkedAt)},`} failed: {source.error}.
          The earlier prices are still used, and Core tries again within the
          hour.
        </p>
      )}
    </div>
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
      // Only what a price is: Core refuses fields it does not know.
      const { model, input, output, cacheRead, cacheWrite } = p;
      await api("/flows/ai/prices", "PUT", {
        model,
        input,
        output,
        cacheRead,
        cacheWrite,
        reset,
      });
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
        step="any"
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
              {price.builtIn ? "Use Standard Price" : "Remove Price"}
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
