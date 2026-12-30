import { SuggestInput } from "../../../components/Combobox";
import { useCallback, useContext, useEffect, useState } from "react";
import { InTenant } from "../../../lib/in-tenant";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { StateIcon } from "../../../components/ui";
import type { GraphNode } from "./graph";
import { INTERVALS, WEEKDAYS, WEEKDAY_LABELS, scheduleCron } from "./schedule";
import {
  formatDateTime,
  formatFields,
  inWeekOrder,
  shownZone,
} from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

// The Schedule node's settings (docs/flow-nodes/schedule.md): Interval or
// Cron, a time zone, an end date and missed runs, with the next five runs
// and the state of the Schedule the saved Flow registered for it.

type Managed = {
  id: string;
  nodeId: string;
  enabled: boolean;
  nextRun: string;
  owner: string;
  timezone: string;
  endsAt: string | null;
};
type Occurrence = { outcome: string; detail: string };

const browserZone = () => shownZone() || "UTC";

function zones(): string[] {
  const intl = Intl as unknown as {
    supportedValuesOf?: (k: string) => string[];
  };
  try {
    return intl.supportedValuesOf?.("timeZone") ?? [];
  } catch {
    return [];
  }
}

function when(value: string, timezone: string) {
  try {
    return formatFields(new Date(value), {
      weekday: "short",
      day: "numeric",
      month: "short",
      year: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      timeZone: timezone,
      timeZoneName: "short",
    });
  } catch {
    return formatDateTime(value);
  }
}

// endTime reads the node's end date (a local date and time in its zone, or
// RFC 3339) as an instant, roughly, for hiding previewed runs after it.
function endTime(value: string, timezone: string): number | null {
  if (!value) return null;
  if (/[zZ]|[+-]\d\d:\d\d$/.test(value)) return Date.parse(value);
  const local = Date.parse(value + "Z");
  if (Number.isNaN(local)) return null;
  try {
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone: timezone,
      hourCycle: "h23",
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    }).formatToParts(new Date(local));
    const get = (t: string) => Number(parts.find((p) => p.type === t)?.value);
    const shown = Date.UTC(
      get("year"),
      get("month") - 1,
      get("day"),
      get("hour"),
      get("minute"),
    );
    return local - (shown - local);
  } catch {
    return local;
  }
}

export function ScheduleSettings({
  node,
  params,
  flowId,
  readOnly,
  setParam,
}: {
  node: GraphNode;
  params: Record<string, unknown>;
  flowId?: string;
  readOnly?: boolean;
  setParam: (name: string, value: unknown) => void;
}) {
  const inTenant = useContext(InTenant);
  const id = (p: string) => "nd-p-" + node.id + "-" + p;
  const repeat = String(params.repeat ?? "interval");
  const interval = String(params.interval ?? "days");
  const timezone = String(params.timezone ?? "") || "UTC";
  const weekdays = Array.isArray(params.weekdays)
    ? (params.weekdays as string[])
    : ["mon"];
  const { cron, error } = scheduleCron(params);
  const [preview, setPreview] = useState<string[]>([]),
    [previewError, setPreviewError] = useState("");
  const [managed, setManaged] = useState<Managed | null>(null),
    [last, setLast] = useState<Occurrence | null>(null),
    [loaded, setLoaded] = useState(false);

  // A new node starts in the browser's time zone.
  useEffect(() => {
    if (!readOnly && params.timezone === undefined)
      setParam("timezone", browserZone());
  }, [node.id]);

  useEffect(() => {
    if (!cron) {
      setPreview([]);
      setPreviewError(error ?? "");
      return;
    }
    let current = true;
    const timer = setTimeout(() => {
      api<string[]>("/schedules/preview", "POST", {
        expression: cron,
        timezone,
      })
        .then((times) => {
          if (!current) return;
          const end = endTime(String(params.endAt ?? ""), timezone);
          setPreview(
            end === null ? times : times.filter((t) => Date.parse(t) <= end),
          );
          setPreviewError("");
        })
        .catch((e) => current && setPreviewError(message(e)));
    }, 250);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [cron, error, timezone, params.endAt]);

  const load = useCallback(async () => {
    // A tenant has no Schedules page to read the state from.
    if (!flowId || inTenant) return;
    const list = await api<Managed[]>(
      "/schedules?target=" + encodeURIComponent("flow:" + flowId),
    ).catch(() => [] as Managed[]);
    const mine = list.find((s) => s.nodeId === node.id) ?? null;
    setManaged(mine);
    setLast(
      mine
        ? ((
            await api<Occurrence[]>(`/schedules/${mine.id}/history`).catch(
              () => [] as Occurrence[],
            )
          )[0] ?? null)
        : null,
    );
    setLoaded(true);
  }, [flowId, node.id, inTenant]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(flowId ? ["api:/schedules*", "api:/flows/" + flowId] : [], load);

  const disabled = !!node.settings?.disabled;
  let state: { tone: string; title: string; detail?: React.ReactNode };
  if (disabled) {
    state = { tone: "off", title: "Off · this node is disabled" };
  } else if (!managed) {
    state = {
      tone: "wait",
      title: "Not scheduled yet",
      detail: "Save the Flow to start this Schedule.",
    };
  } else if (last?.outcome === "blocked") {
    state = {
      tone: "bad",
      title: "Blocked",
      detail: last.detail + ". Saving the Flow again makes you its owner.",
    };
  } else if (!managed.enabled && managed.endsAt) {
    state = {
      tone: "off",
      title: "Ended · " + when(managed.endsAt, managed.timezone),
    };
  } else if (managed.enabled) {
    state = {
      tone: "ok",
      title: "Active · next run " + when(managed.nextRun, managed.timezone),
      detail: (
        <>
          Runs as {managed.owner}, who last saved this Flow.{" "}
          <a href="#Schedules">Open in Schedules</a>
        </>
      ),
    };
  } else {
    state = { tone: "off", title: "Off" };
  }

  return (
    <>
      {flowId && loaded && (
        <div
          className={"nd-schedule-state state-surface " + state.tone}
          role="status"
        >
          <strong>
            {state.tone !== "off" && (
              <StateIcon
                state={
                  state.tone === "ok"
                    ? "good"
                    : state.tone === "bad"
                      ? "bad"
                      : "warn"
                }
                size={14}
              />
            )}
            {state.title}
          </strong>
          {state.detail && <span className="muted">{state.detail}</span>}
        </div>
      )}
      <div className="field">
        <span className="nd-label" id={id("repeat")}>
          Repeat
        </span>
        <div className="segmented" role="group" aria-labelledby={id("repeat")}>
          {[
            ["interval", "Interval"],
            ["cron", "Cron"],
          ].map(([v, label]) => (
            <button
              key={v}
              type="button"
              aria-pressed={repeat === v}
              onClick={() => setParam("repeat", v)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      {repeat === "cron" ? (
        <div className="field">
          <label htmlFor={id("expression")}>Cron expression</label>
          <input
            id={id("expression")}
            className="mono"
            spellCheck={false}
            maxLength={128}
            value={String(params.expression ?? "0 2 * * *")}
            onChange={(e) => setParam("expression", e.target.value)}
          />
          <small>Minute · hour · day of month · month · day of week.</small>
        </div>
      ) : (
        <>
          <div className="field">
            <span className="nd-label" id={id("every")}>
              Every
            </span>
            <div className="nd-schedule-row" aria-labelledby={id("every")}>
              {interval !== "weeks" && (
                <input
                  type="number"
                  aria-label="How many"
                  className="nd-schedule-num"
                  min={1}
                  value={String(params.every ?? 1)}
                  onChange={(e) =>
                    setParam(
                      "every",
                      e.target.value === ""
                        ? undefined
                        : Number(e.target.value),
                    )
                  }
                />
              )}
              <select
                aria-label="Interval"
                value={interval}
                onChange={(e) => {
                  setParam("interval", e.target.value);
                }}
              >
                {INTERVALS.map((v) => (
                  <option key={v} value={v}>
                    {v === "weeks" ? "Week" : v[0].toUpperCase() + v.slice(1)}
                  </option>
                ))}
              </select>
              {interval === "hours" && (
                <>
                  <span className="muted">at minute</span>
                  <input
                    type="number"
                    aria-label="At minute"
                    className="nd-schedule-num"
                    min={0}
                    max={59}
                    value={String(params.minute ?? 0)}
                    onChange={(e) =>
                      setParam(
                        "minute",
                        e.target.value === ""
                          ? undefined
                          : Number(e.target.value),
                      )
                    }
                  />
                </>
              )}
              {["days", "weeks", "months"].includes(interval) && (
                <>
                  <span className="muted">at</span>
                  <input
                    type="time"
                    aria-label="At time"
                    value={String(params.time ?? "02:00")}
                    onChange={(e) => setParam("time", e.target.value)}
                  />
                </>
              )}
            </div>
          </div>
          {interval === "weeks" && (
            <div className="field">
              <span className="nd-label" id={id("weekdays")}>
                On
              </span>
              <div
                className="weekday-picker"
                role="group"
                aria-labelledby={id("weekdays")}
              >
                {inWeekOrder(WEEKDAYS).map(([d, i]) => (
                  <button
                    key={d}
                    type="button"
                    aria-pressed={weekdays.includes(d)}
                    onClick={() =>
                      setParam(
                        "weekdays",
                        weekdays.includes(d)
                          ? weekdays.filter((x) => x !== d)
                          : WEEKDAYS.filter(
                              (x) => x === d || weekdays.includes(x),
                            ),
                      )
                    }
                  >
                    {WEEKDAY_LABELS[i]}
                  </button>
                ))}
              </div>
            </div>
          )}
          {interval === "months" && (
            <div className="field">
              <label htmlFor={id("dayOfMonth")}>On day</label>
              <input
                id={id("dayOfMonth")}
                type="number"
                className="nd-schedule-num"
                min={1}
                max={31}
                value={String(params.dayOfMonth ?? 1)}
                onChange={(e) =>
                  setParam(
                    "dayOfMonth",
                    e.target.value === "" ? undefined : Number(e.target.value),
                  )
                }
              />
            </div>
          )}
        </>
      )}
      <div className="field">
        <label htmlFor={id("timezone")}>Time zone</label>
        <SuggestInput
          id={id("timezone")}
          suggestions={zones()}
          spellCheck={false}
          maxLength={100}
          value={String(params.timezone ?? "")}
          placeholder="UTC"
          onChange={(e) => setParam("timezone", e.target.value)}
        />
      </div>
      <div className="field">
        <label htmlFor={id("endAt")}>End date</label>
        <div className="nd-schedule-row">
          <input
            id={id("endAt")}
            type="datetime-local"
            value={String(params.endAt ?? "").slice(0, 16)}
            onChange={(e) => setParam("endAt", e.target.value)}
          />
          {!!params.endAt && !readOnly && (
            <button type="button" onClick={() => setParam("endAt", undefined)}>
              Clear
            </button>
          )}
        </div>
        <small>
          Optional. Nothing runs after this, in the node's time zone.
        </small>
      </div>
      <div className="field">
        <span className="nd-label" id={id("missed")}>
          Missed runs
        </span>
        <div className="segmented" role="group" aria-labelledby={id("missed")}>
          {[
            ["skip", "Skip"],
            ["once", "Run Once"],
          ].map(([v, label]) => (
            <button
              key={v}
              type="button"
              aria-pressed={String(params.missed ?? "skip") === v}
              onClick={() => setParam("missed", v)}
            >
              {label}
            </button>
          ))}
        </div>
        <HelpTip as="small" doc="flows.builder">
          When Core was down or jobs were paused at the time.
        </HelpTip>
      </div>
      <section className="nd-schedule-preview" aria-live="polite">
        <h4>Next Five Runs</h4>
        {previewError ? (
          <p className="error small">{previewError}</p>
        ) : preview.length ? (
          <ol>
            {preview.map((t) => (
              <li key={t}>{when(t, timezone)}</li>
            ))}
          </ol>
        ) : (
          <p className="muted small">
            {params.endAt ? "Nothing runs before the end date." : "Checking…"}
          </p>
        )}
      </section>
    </>
  );
}
