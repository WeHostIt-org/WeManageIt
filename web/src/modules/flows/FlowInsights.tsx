import { useEffect, useId, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  cardLine,
  changeOf,
  count,
  failureRate,
  minutesInput,
  percent,
  periods,
  runTime,
  saved,
  spanOf,
  type Change,
  type FlowInsight,
  type Insights,
  type Period,
} from "./insights";
import "./insights.css";
import { HelpTip } from "../../components/HelpTip";

const periodKey = "wmi.flows.insights.period";

function storedPeriod(): Period {
  try {
    const p = localStorage.getItem(periodKey);
    if (p === "24h" || p === "7d" || p === "30d") return p;
  } catch {
    // Storage may be unavailable; the default applies.
  }
  return "7d";
}

// useFlowInsights loads the workspace's insights for the chosen period,
// again whenever a Flow run starts or ends, or a Flow changes.
export function useFlowInsights(workspace: string | undefined, on = true) {
  const [period, choose] = useState<Period>(storedPeriod);
  const [data, setData] = useState<Insights | null>(null);
  const query =
    "/flows/insights?period=" +
    period +
    (workspace ? "&workspace=" + workspace : "");
  async function load() {
    if (!on) return;
    try {
      setData(await api<Insights>(query));
    } catch {
      setData(null);
    }
  }
  useEffect(() => {
    void load();
  }, [query]);
  useLive(["api:/flows", "api:/flow-runs", "job@flow:*"], load);
  const setPeriod = (p: Period) => {
    choose(p);
    try {
      localStorage.setItem(periodKey, p);
    } catch {
      // Remembering the period is only a convenience.
    }
  };
  const byFlow = new Map<string, FlowInsight>(
    (data?.flows ?? []).map((f) => [f.flowId, f]),
  );
  return { period, setPeriod, data, byFlow };
}

function Delta({ change, none }: { change: Change | null; none: string }) {
  if (!change) return <span className="fi-change muted">{none}</span>;
  return <span className={"fi-change fi-" + change.tone}>{change.text}</span>;
}

// InsightsStrip sums up the workspace's production runs for a period.
export function InsightsStrip({
  period,
  setPeriod,
  data,
}: {
  period: Period;
  setPeriod: (p: Period) => void;
  data: Insights | null;
}) {
  const span = spanOf(period);
  const cur = data?.current,
    prev = data?.previous;
  const none = data && !data.previous.runs ? "No earlier runs" : "";
  return (
    <section className="fi-strip" aria-label="Flow insights">
      <div className="fi-period">
        <select
          aria-label="Insights period"
          value={period}
          onChange={(e) => setPeriod(e.target.value as Period)}
        >
          {periods.map((p) => (
            <option key={p.id} value={p.id}>
              {p.label}
            </option>
          ))}
        </select>
      </div>
      <div className="fi-tile">
        <span className="fi-label">Runs</span>
        <strong className="fi-value">{cur ? count(cur.runs) : "–"}</strong>
        {cur && prev && (
          <Delta change={changeOf("runs", cur, prev, span)} none={none} />
        )}
      </div>
      <div className="fi-tile">
        <span className="fi-label">Failed</span>
        <strong className="fi-value">
          {cur ? count(cur.failed) : "–"}
          {cur && cur.runs > 0 && (
            <small className="muted"> {percent(failureRate(cur))}</small>
          )}
        </strong>
        {cur && prev && (
          <Delta change={changeOf("failed", cur, prev, span)} none={none} />
        )}
      </div>
      <div className="fi-tile">
        <span className="fi-label">Average Run Time</span>
        <strong className="fi-value">
          {cur && cur.averageSeconds ? runTime(cur.averageSeconds) : "–"}
        </strong>
        {cur && prev && (
          <Delta change={changeOf("time", cur, prev, span)} none={none} />
        )}
      </div>
      <div className="fi-tile">
        <span className="fi-label">Time Saved</span>
        {data && !data.savedSet ? (
          <span className="fi-unset muted">Set per Flow in Settings</span>
        ) : (
          <>
            <strong className="fi-value">
              {cur ? saved(cur.savedSeconds) : "–"}
            </strong>
            {cur && prev && (
              <Delta change={changeOf("saved", cur, prev, span)} none={none} />
            )}
          </>
        )}
      </div>
    </section>
  );
}

// InsightLine is a Flow card's numbers for the period.
export function InsightLine({
  insight,
  savedMinutes,
  period,
}: {
  insight: FlowInsight | undefined;
  savedMinutes: number | null | undefined;
  period: Period;
}) {
  const line = cardLine(insight, savedMinutes, spanOf(period));
  if (typeof line === "string")
    return <span className="fi-line muted">{line}</span>;
  return (
    <span className="fi-line">
      {line.runs} ·{" "}
      <span className={insight?.failed ? "fi-bad" : undefined}>
        {line.failed}
      </span>{" "}
      · {line.rest}
    </span>
  );
}

// SavedTimeField sets a Flow's time saved per run. It saves on its own,
// outside the Flow's versions.
export function SavedTimeField({
  flowId,
  savedMinutes,
}: {
  flowId?: string;
  savedMinutes: number | null | undefined;
}) {
  const id = useId();
  const shown = savedMinutes == null ? "" : String(savedMinutes);
  const [text, setText] = useState(shown);
  const [status, setStatus] = useState<{ error?: string; saved?: boolean }>({});
  // Someone else's change shows unless this field is being edited.
  useEffect(() => setText(shown), [shown, flowId]);
  async function save() {
    if (!flowId) return;
    const v = minutesInput(text);
    if (v === "invalid")
      return setStatus({
        error: "Enter 0 to 10,080 minutes, with at most one decimal place.",
      });
    if ((v ?? null) === (savedMinutes ?? null)) return setStatus({});
    try {
      await api(`/flows/${flowId}/insights`, "PUT", { savedMinutes: v });
      setStatus({ saved: true });
    } catch (e) {
      setStatus({ error: message(e) });
    }
  }
  return (
    <section className="fi-settings" aria-label="Insights settings">
      <h3 className="flow-settings-heading">Insights</h3>
      <div className="field">
        <label htmlFor={id}>Time saved per run</label>
        <div className="fi-minutes">
          <input
            id={id}
            aria-describedby={id + "-hint"}
            type="number"
            inputMode="decimal"
            min={0}
            max={10080}
            step={0.1}
            disabled={!flowId}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setStatus({});
            }}
            onBlur={() => void save()}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                void save();
              }
            }}
          />
          <span className="muted">minutes</span>
        </div>
        <HelpTip
          as="small"
          doc="flows.insights"
          keep={!flowId}
          id={id + "-hint"}
        >
          {flowId
            ? "How long this would take someone by hand, for each successful run. Empty leaves this Flow out of time saved."
            : "Save the Flow first."}
        </HelpTip>
      </div>
      {status.error && (
        <p className="error small" role="alert">
          {status.error}
        </p>
      )}
      {status.saved && (
        <p className="muted small" role="status">
          Saved. It counts from the next run that ends.
        </p>
      )}
    </section>
  );
}
