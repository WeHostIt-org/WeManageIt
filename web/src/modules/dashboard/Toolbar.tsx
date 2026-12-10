// The dashboard toolbar: time picker, refresh picker, variables, ad hoc
// filters and annotation toggles. Every control has a label and words;
// nothing depends on colour.
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  CalendarClock,
  ChevronDown,
  Pause,
  Play,
  Plus,
  RefreshCw,
  X,
  ZoomOut,
} from "lucide-react";
import type { AdHocFilter, AnnotationQuery, Variable } from "./model";
import { allowedChoices, clampRefresh } from "./live";
import { metadata, type Datasource } from "./obsapi";
import {
  describeRange,
  formatDuration,
  formatTime,
  fromLocalInput,
  isValidTime,
  parseTime,
  refreshChoices,
  resolveRange,
  timePresets,
  timeZones,
  toLocalInput,
  zoomOut,
  type Range,
} from "./time";
import { ALL, currentValues, isAll, textOf } from "./variables";

// Popover is a disclosure that closes on Escape and outside clicks.
function Popover({
  label,
  summary,
  icon,
  children,
  className = "",
}: {
  label: string;
  summary: ReactNode;
  icon?: ReactNode;
  children: (close: () => void) => ReactNode;
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const ref = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const down = (e: PointerEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node))
        setOpen(false);
    };
    document.addEventListener("pointerdown", down);
    return () => document.removeEventListener("pointerdown", down);
  }, [open]);
  const close = () => {
    setOpen(false);
    button.current?.focus();
  };
  return (
    <div
      ref={ref}
      className={"dg-pop " + className}
      onKeyDown={(e) => {
        if (e.key === "Escape" && open) {
          e.stopPropagation();
          close();
        }
      }}
    >
      <button
        ref={button}
        type="button"
        aria-expanded={open}
        aria-controls={id}
        aria-label={label}
        onClick={() => setOpen((o) => !o)}
      >
        {icon}
        <span>{summary}</span>
        <ChevronDown size={15} aria-hidden="true" />
      </button>
      {open && (
        <div id={id} className="dg-pop-body" role="group" aria-label={label}>
          {children(close)}
        </div>
      )}
    </div>
  );
}

export function TimePicker({
  value,
  timezone,
  onChange,
  onTimezone,
  weekStart,
  fiscalYearStartMonth,
}: {
  value: Range;
  timezone?: string;
  onChange: (r: Range) => void;
  onTimezone?: (tz: string) => void;
  weekStart?: string;
  fiscalYearStartMonth?: number;
}) {
  const [from, setFrom] = useState(value.from),
    [to, setTo] = useState(value.to),
    [err, setErr] = useState(""),
    [recent, setRecent] = useState<Range[]>(() => {
      try {
        return JSON.parse(
          localStorage.getItem("wmi.dashboard.recentRanges") ?? "[]",
        );
      } catch {
        return [];
      }
    });
  useEffect(() => {
    setFrom(value.from);
    setTo(value.to);
  }, [value.from, value.to]);
  const opts = { timezone, weekStart, fiscalYearStartMonth };
  const apply = (r: Range, close: () => void) => {
    if (!isValidTime(r.from) || !isValidTime(r.to)) {
      setErr("Use now, now-6h, now-1d/d, a date and time, or ms since 1970.");
      return;
    }
    const abs = resolveRange(r, opts);
    if (abs.from >= abs.to) {
      setErr("The start must come before the end.");
      return;
    }
    setErr("");
    onChange(r);
    const next = [
      r,
      ...recent.filter((x) => x.from !== r.from || x.to !== r.to),
    ].slice(0, 5);
    setRecent(next);
    try {
      localStorage.setItem("wmi.dashboard.recentRanges", JSON.stringify(next));
    } catch {
      /* private windows */
    }
    close();
  };
  const abs = resolveRange(value, opts);
  const zones = useMemo(() => timeZones(), []);
  return (
    <div className="dg-time-group">
      <Popover
        label={`Time range: ${describeRange(value, timezone)}`}
        summary={describeRange(value, timezone)}
        icon={<CalendarClock size={16} aria-hidden="true" />}
        className="dg-time"
      >
        {(close) => (
          <div className="dg-time-body">
            <form
              className="dg-time-absolute"
              onSubmit={(e) => {
                e.preventDefault();
                apply({ from: from.trim(), to: to.trim() }, close);
              }}
            >
              <h3>Range</h3>
              <label>
                From
                <input
                  value={from}
                  onChange={(e) => setFrom(e.target.value)}
                  aria-describedby="dg-time-help"
                />
              </label>
              <label>
                <span className="sr-only">From, as a date and time</span>
                <input
                  type="datetime-local"
                  value={toLocalInput(
                    parseTime(from, false, opts) || abs.from,
                    timezone,
                  )}
                  onChange={(e) => {
                    const ms = fromLocalInput(e.target.value, timezone);
                    if (Number.isFinite(ms))
                      setFrom(new Date(ms).toISOString());
                  }}
                />
              </label>
              <label>
                To
                <input
                  value={to}
                  onChange={(e) => setTo(e.target.value)}
                  aria-describedby="dg-time-help"
                />
              </label>
              <label>
                <span className="sr-only">To, as a date and time</span>
                <input
                  type="datetime-local"
                  value={toLocalInput(
                    parseTime(to, true, opts) || abs.to,
                    timezone,
                  )}
                  onChange={(e) => {
                    const ms = fromLocalInput(e.target.value, timezone);
                    if (Number.isFinite(ms)) setTo(new Date(ms).toISOString());
                  }}
                />
              </label>
              <small id="dg-time-help">
                now, now-6h, now-1d/d (yesterday), now/w (this week), or a date.
              </small>
              {err && (
                <p className="inline-error" role="alert">
                  {err}
                </p>
              )}
              <button type="submit" className="primary">
                Apply Time Range
              </button>
              {recent.length > 0 && (
                <>
                  <h3>Recent</h3>
                  <ul className="dg-time-list">
                    {recent.map((r, i) => (
                      <li key={i}>
                        <button type="button" onClick={() => apply(r, close)}>
                          {describeRange(r, timezone)}
                        </button>
                      </li>
                    ))}
                  </ul>
                </>
              )}
              {onTimezone && (
                <label>
                  Time zone
                  <select
                    value={timezone || "browser"}
                    onChange={(e) => onTimezone(e.target.value)}
                  >
                    <option value="browser">This browser's time zone</option>
                    <option value="utc">UTC</option>
                    {zones.map((z) => (
                      <option key={z} value={z}>
                        {z}
                      </option>
                    ))}
                  </select>
                </label>
              )}
            </form>
            <div className="dg-time-presets">
              <h3>Quick Ranges</h3>
              <ul className="dg-time-list">
                {timePresets.map((p) => (
                  <li key={p.label}>
                    <button
                      type="button"
                      aria-pressed={
                        value.from === p.from && value.to === (p.to ?? "now")
                      }
                      onClick={() =>
                        apply({ from: p.from, to: p.to ?? "now" }, close)
                      }
                    >
                      {p.label}
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          </div>
        )}
      </Popover>
      <button
        type="button"
        aria-label="Zoom out the time range"
        title="Zoom out"
        onClick={() => {
          const z = zoomOut(abs);
          onChange({
            from: String(z.from),
            to: String(Math.min(z.to, Date.now())),
          });
        }}
      >
        <ZoomOut size={16} aria-hidden="true" />
        <span className="dg-hide-narrow">Zoom Out</span>
      </button>
      <span className="sr-only">
        From {formatTime(abs.from, timezone)} to {formatTime(abs.to, timezone)}
      </span>
    </div>
  );
}

// RefreshPicker refreshes now, chooses how often the view refreshes (at or
// above the instance's minimum), and pauses and resumes live updates: a
// view that updates itself can always be stopped (WCAG 2.2.2).
export function RefreshPicker({
  value,
  onChange,
  onRefresh,
  busy,
  choices,
  minSeconds = 5,
  paused,
  onPause,
  streaming,
  hideRefresh,
}: {
  value: string;
  onChange: (v: string) => void;
  onRefresh: () => void;
  busy: boolean;
  // hideRefresh leaves out Refresh where the page has its own.
  hideRefresh?: boolean;
  choices?: string[];
  minSeconds?: number;
  paused?: boolean;
  onPause?: (paused: boolean) => void;
  streaming?: boolean;
}) {
  const list = allowedChoices(
    choices?.length ? choices : refreshChoices.filter(Boolean),
    minSeconds,
  );
  const shown = list.includes(value) ? value : clampRefresh(value, minSeconds);
  const options = shown && !list.includes(shown) ? [...list, shown] : list;
  return (
    <div className="dg-refresh">
      {!hideRefresh && (
        <button type="button" onClick={onRefresh} aria-busy={busy || undefined}>
          <RefreshCw
            size={16}
            aria-hidden="true"
            className={busy ? "spin" : undefined}
          />{" "}
          {busy ? "Refreshing…" : "Refresh"}
        </button>
      )}
      <label>
        <span className="sr-only">Refresh every</span>
        <select
          value={shown}
          onChange={(e) => onChange(e.target.value)}
          aria-label="Refresh every"
        >
          {options.map((c) => (
            <option key={c} value={c}>
              {c ? `Every ${c}` : "Auto refresh off"}
            </option>
          ))}
        </select>
      </label>
      {shown && onPause && (
        <button
          type="button"
          className="dg-live-toggle"
          aria-pressed={!!paused}
          onClick={() => onPause(!paused)}
        >
          {paused ? (
            <Play size={16} aria-hidden="true" />
          ) : (
            <Pause size={16} aria-hidden="true" />
          )}
          {paused ? "Resume Live Updates" : "Pause Live Updates"}
        </button>
      )}
      {shown && (
        <span
          className={"dg-live-state" + (paused ? " is-paused" : " is-live")}
        >
          {paused ? "Paused" : streaming ? "Live" : `Every ${shown}`}
        </span>
      )}
    </div>
  );
}

// VariablePicker chooses a variable's value(s).
function VariablePicker({
  v,
  onChange,
}: {
  v: Variable;
  onChange: (values: string[]) => void;
}) {
  const label = v.label || v.name;
  const [q, setQ] = useState("");
  const [text, setText] = useState(currentValues(v)[0] ?? "");
  useEffect(() => setText(currentValues(v)[0] ?? ""), [v]);
  if (v.type === "textbox")
    return (
      <form
        className="dg-var"
        onSubmit={(e) => {
          e.preventDefault();
          onChange([text]);
        }}
      >
        {v.hide !== 1 && <label htmlFor={"var-" + v.name}>{label}</label>}
        <input
          id={"var-" + v.name}
          aria-label={v.hide === 1 ? label : undefined}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onBlur={() =>
            text !== (currentValues(v)[0] ?? "") && onChange([text])
          }
        />
      </form>
    );
  const options = v.options ?? [];
  const chosen = currentValues(v);
  if (!v.multi)
    return (
      <div className="dg-var">
        {v.hide !== 1 && <label htmlFor={"var-" + v.name}>{label}</label>}
        <select
          id={"var-" + v.name}
          aria-label={v.hide === 1 ? label : undefined}
          value={chosen[0] ?? ""}
          onChange={(e) => onChange([e.target.value])}
        >
          {!options.length && <option value="">No values</option>}
          {options.map((o) => (
            <option key={o.value} value={o.value}>
              {o.text}
            </option>
          ))}
        </select>
      </div>
    );
  const shown = options.filter(
    (o) => !q || o.text.toLowerCase().includes(q.toLowerCase()),
  );
  return (
    <div className="dg-var">
      {v.hide !== 1 && <span className="dg-var-label">{label}</span>}
      <Popover
        label={`${label}: ${textOf(v) || "none"}`}
        summary={textOf(v) || "None"}
      >
        {(close) => (
          <div className="dg-var-multi">
            <label>
              <span className="sr-only">Search {label}</span>
              <input
                type="search"
                placeholder="Search values"
                value={q}
                onChange={(e) => setQ(e.target.value)}
                autoFocus
              />
            </label>
            <fieldset>
              <legend className="sr-only">{label}</legend>
              {shown.map((o) => (
                <label key={o.value} className="check">
                  <input
                    type="checkbox"
                    checked={
                      o.value === ALL
                        ? isAll(v)
                        : !isAll(v) && chosen.includes(o.value)
                    }
                    onChange={(e) => {
                      if (o.value === ALL)
                        return onChange(e.target.checked ? [ALL] : []);
                      const base = chosen.filter((x) => x !== ALL);
                      onChange(
                        e.target.checked
                          ? [...base, o.value]
                          : base.filter((x) => x !== o.value),
                      );
                    }}
                  />
                  {o.text}
                </label>
              ))}
              {!shown.length && <p className="dg-note">No value matches.</p>}
            </fieldset>
            <div className="form-actions">
              <button
                type="button"
                onClick={() =>
                  onChange(
                    options.filter((o) => o.value !== ALL).map((o) => o.value),
                  )
                }
              >
                Select All
              </button>
              <button type="button" onClick={() => onChange([])}>
                Clear
              </button>
              <button type="button" className="primary" onClick={close}>
                Done
              </button>
            </div>
          </div>
        )}
      </Popover>
    </div>
  );
}

const operators = ["=", "!=", "=~", "!~", "<", ">"];

// AdHoc edits an ad hoc variable's filter pills.
function AdHoc({
  v,
  sources,
  onChange,
}: {
  v: Variable;
  sources: Datasource[];
  onChange: (filters: AdHocFilter[]) => void;
}) {
  const [adding, setAdding] = useState<AdHocFilter | null>(null);
  const [keys, setKeys] = useState<string[]>([]);
  const [values, setValues] = useState<string[]>([]);
  const uid =
    typeof v.datasource === "string"
      ? v.datasource
      : (v.datasource?.uid ??
        sources.find((s) => s.isDefault)?.uid ??
        "wmi-metrics");
  useEffect(() => {
    if (!adding) return;
    metadata(uid, "labels")
      .then(setKeys)
      .catch(() => setKeys([]));
  }, [adding !== null, uid]);
  useEffect(() => {
    if (!adding?.key) return;
    metadata(uid, "values", { label: adding.key })
      .then(setValues)
      .catch(() => setValues([]));
  }, [adding?.key, uid]);
  const filters = v.filters ?? [];
  const listId = useId();
  return (
    <div
      className="dg-adhoc"
      role="group"
      aria-label={`${v.label || v.name}: filters added to every query of ${uid}`}
    >
      <span className="dg-var-label">{v.label || v.name}</span>
      {filters.map((f, i) => (
        <span key={i} className="dg-pill">
          <code>
            {f.key} {f.operator} {f.value}
          </code>
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove filter ${f.key} ${f.operator} ${f.value}`}
            onClick={() => onChange(filters.filter((_, j) => j !== i))}
          >
            <X size={14} aria-hidden="true" />
          </button>
        </span>
      ))}
      {adding ? (
        <form
          className="dg-adhoc-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (!adding.key) return;
            onChange([...filters, adding]);
            setAdding(null);
          }}
        >
          <label>
            <span className="sr-only">Label</span>
            <input
              list={listId + "k"}
              placeholder="Label"
              value={adding.key}
              onChange={(e) => setAdding({ ...adding, key: e.target.value })}
              autoFocus
              required
            />
          </label>
          <datalist id={listId + "k"}>
            {keys.slice(0, 500).map((k) => (
              <option key={k} value={k} />
            ))}
          </datalist>
          <label>
            <span className="sr-only">Operator</span>
            <select
              value={adding.operator}
              onChange={(e) =>
                setAdding({ ...adding, operator: e.target.value })
              }
            >
              {operators.map((o) => (
                <option key={o}>{o}</option>
              ))}
            </select>
          </label>
          <label>
            <span className="sr-only">Value</span>
            <input
              list={listId + "v"}
              placeholder="Value"
              value={adding.value}
              onChange={(e) => setAdding({ ...adding, value: e.target.value })}
            />
          </label>
          <datalist id={listId + "v"}>
            {values.slice(0, 500).map((k) => (
              <option key={k} value={k} />
            ))}
          </datalist>
          <button type="submit">Add Filter</button>
          <button type="button" onClick={() => setAdding(null)}>
            Cancel
          </button>
        </form>
      ) : (
        <button
          type="button"
          onClick={() => setAdding({ key: "", operator: "=", value: "" })}
        >
          <Plus size={15} aria-hidden="true" /> Add Filter
        </button>
      )}
    </div>
  );
}

export function VariablesBar({
  vars,
  loading,
  errors,
  sources,
  onChange,
  onFilters,
}: {
  vars: Variable[];
  loading: Record<string, boolean>;
  errors: Record<string, string>;
  sources: Datasource[];
  onChange: (name: string, values: string[]) => void;
  onFilters: (name: string, filters: AdHocFilter[]) => void;
}) {
  const shown = vars.filter((v) => v.hide !== 2 && v.type !== "constant");
  if (!shown.length) return null;
  return (
    <div className="dg-vars" role="group" aria-label="Variables">
      {shown.map((v) =>
        v.type === "adhoc" ? (
          <AdHoc
            key={v.name}
            v={v}
            sources={sources}
            onChange={(f) => onFilters(v.name, f)}
          />
        ) : (
          <div
            key={v.name}
            className="dg-var-wrap"
            aria-busy={loading[v.name] || undefined}
          >
            <VariablePicker v={v} onChange={(vals) => onChange(v.name, vals)} />
            {loading[v.name] && <small className="dg-note">Loading…</small>}
            {errors[v.name] && (
              <small className="dg-var-error" role="status">
                Could not load: {errors[v.name]}
              </small>
            )}
          </div>
        ),
      )}
    </div>
  );
}

export function AnnotationToggles({
  queries,
  enabled,
  onToggle,
  errors,
}: {
  queries: AnnotationQuery[];
  enabled: Record<string, boolean>;
  onToggle: (name: string, on: boolean) => void;
  errors: string[];
}) {
  const shown = queries.filter((q) => !q.hide);
  if (!shown.length) return null;
  return (
    <fieldset className="dg-annos">
      <legend>Annotations</legend>
      {shown.map((q) => (
        <label key={q.name} className="check">
          <input
            type="checkbox"
            checked={enabled[q.name] ?? q.enable !== false}
            onChange={(e) => onToggle(q.name, e.target.checked)}
          />
          {q.name}
        </label>
      ))}
      {errors.map((e) => (
        <small key={e} className="dg-var-error">
          {e}
        </small>
      ))}
    </fieldset>
  );
}

export { formatDuration };
