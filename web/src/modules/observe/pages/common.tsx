// Building blocks the Observe pages share: data loading, a measured panel,
// the time picker, label editors, frame tables and copy buttons.
import { SuggestInput } from "../../../components/Combobox";
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { Check, Clock, Copy, Plus, RefreshCw, Trash2 } from "lucide-react";
import { message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Field, LiveNotice } from "../../../components/ui";
import PanelView from "../panels/PanelView";
import type { Annotation } from "../panels/types";
import {
  absolute,
  cellText,
  describeRange,
  presets,
  rowsOf,
  toMs,
  type Frame,
  type Range,
} from "./api";
import type { Completions } from "./CodeField";
import { HelpTip } from "../../../components/HelpTip";
import { useWorkHeight } from "../../../lib/workpane";

export const CodeField = lazy(() => import("./CodeField"));

// LazyCode shows a plain text area until Monaco has loaded.
export function Code(props: {
  value: string;
  onChange: (v: string) => void;
  language: string;
  label: string;
  onRun?: () => void;
  completions?: Completions;
  readOnly?: boolean;
}) {
  return (
    <Suspense
      fallback={
        <textarea
          className="ox-code-fallback"
          aria-label={props.label}
          value={props.value}
          readOnly={props.readOnly}
          onChange={(e) => props.onChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && e.shiftKey && props.onRun) {
              e.preventDefault();
              props.onRun();
            }
          }}
        />
      }
    >
      <CodeField {...props} />
    </Suspense>
  );
}

// LiveLoad makes useLoad follow changes (docs/LIVE-UPDATES.md): keys such
// as api:/observe/rules, and dirty for a view holding unsaved input, which
// then only turns stale.
export type LiveLoad = {
  keys: string[];
  dirty?: () => boolean;
  poll?: number;
  enabled?: boolean;
};

// useLoad reads once and on reload, keeping the last answer and error.
// With live, it reads again when what it shows changes, without showing
// loading, so the view does not flicker.
export function useLoad<T>(
  load: () => Promise<T>,
  deps: unknown[] = [],
  live?: LiveLoad,
) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const latest = useRef(load);
  latest.current = load;
  const read = useCallback(
    () =>
      latest
        .current()
        .then((d) => {
          setData(d);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [],
  );
  const updates = useLive(live?.keys ?? [], read, {
    dirty: live?.dirty,
    poll: live?.poll,
    enabled: live?.enabled ?? !!live,
  });
  const reload = useCallback(() => {
    setLoading(true);
    return updates.reload().finally(() => setLoading(false));
    // updates.reload reads through latest refs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => {
    void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
  return {
    data,
    error,
    loading,
    reload,
    setData,
    setError,
    stale: updates.stale,
  };
}

// useLiveForm keeps an edit form in step with its record while the record
// changes elsewhere. record is the latest copy (null for a new one,
// undefined once deleted). Unedited, the form takes the new values; edited,
// it keeps the input and turns stale, for LiveForm to offer Reload. Save
// with base's version, so a change made meanwhile is refused (409), never
// overwritten.
export function useLiveForm<R, V>(
  record: R | null | undefined,
  o: {
    values: V;
    init: (r: R) => V;
    apply: (v: V) => void;
    /** version identifies a revision; the whole record by default. */
    version?: (r: R) => unknown;
  },
) {
  const [base, setBase] = useState<R | null>(record ?? null);
  const [stale, setStale] = useState(false);
  const latest = useRef(o);
  latest.current = o;
  const sig = (r: R) =>
    JSON.stringify(latest.current.version ? latest.current.version(r) : r);
  const dirty = () =>
    base !== null &&
    JSON.stringify(latest.current.values) !==
      JSON.stringify(latest.current.init(base));
  const take = (r: R) => {
    latest.current.apply(latest.current.init(r));
    setBase(r);
    setStale(false);
  };
  const signature = record ? sig(record) : "";
  useEffect(() => {
    if (!record || !base || signature === sig(base)) return;
    // The input already matches it (this form saved it): nothing to keep.
    const same =
      JSON.stringify(latest.current.values) ===
      JSON.stringify(latest.current.init(record));
    if (dirty() && !same) setStale(true);
    else take(record);
    // signature stands for record.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [signature]);
  return {
    base,
    stale,
    gone: base !== null && record === undefined,
    reload: () => record && take(record),
  };
}

// LiveForm shows what useLiveForm found: a change made elsewhere to a form
// being edited, or its record deleted.
export function LiveForm({
  form,
}: {
  form: { stale: boolean; gone: boolean; reload: () => unknown };
}) {
  if (form.gone)
    return (
      <div className="notice live-notice" role="status">
        This was deleted elsewhere. Saving will fail; close to go back.
      </div>
    );
  return <LiveNotice stale={form.stale} onReload={form.reload} />;
}

// useWidth measures an element's width.
export function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    setWidth(el.clientWidth);
    return () => ro.disconnect();
  }, []);
  return [ref, width] as const;
}

// Viz draws frames with the panel library at the container's width.
export function Viz({
  type,
  frames,
  title,
  range,
  height: usual = 280,
  fill = false,
  options,
  fieldConfig,
  error,
  status,
  loading,
  onRange,
  onOpenTrace,
  onSelect,
  onRelated,
  annotations,
}: {
  type: string;
  frames: Frame[];
  title: string;
  range: Range | { from: number; to: number };
  height?: number;
  /** Takes the rest of the window on a full page (lib/workpane.ts). */
  fill?: boolean;
  options?: unknown;
  fieldConfig?: unknown;
  error?: string;
  status?: number;
  loading?: boolean;
  onRange?: (r: Range) => void;
  onOpenTrace?: (id: string) => void;
  onSelect?: (kind: string, id: string) => void;
  onRelated?: (labels: Record<string, string>) => void;
  annotations?: Annotation[];
}) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const height = useWorkHeight(ref, usual, fill);
  const timeRange =
    typeof range.from === "number"
      ? (range as { from: number; to: number })
      : absolute(range as Range);
  return (
    <div className="ox-viz" ref={ref} style={{ minHeight: height }}>
      {width > 0 && (
        <PanelView
          type={type}
          title={title}
          frames={frames}
          options={options ?? {}}
          fieldConfig={
            (fieldConfig as never) ?? { defaults: {}, overrides: [] }
          }
          width={width}
          height={height}
          timeRange={timeRange}
          error={error}
          status={status}
          loading={loading}
          onChangeTimeRange={
            onRange
              ? (r) =>
                  onRange({
                    from: String(Math.round(r.from)),
                    to: String(Math.round(r.to)),
                  })
              : undefined
          }
          onOpenTrace={onOpenTrace}
          onSelect={onSelect}
          onRelated={onRelated}
          annotations={annotations}
        />
      )}
    </div>
  );
}

// TimePicker chooses a relative preset or an absolute range, in the
// strings the query API accepts.
export function TimePicker({
  value,
  onChange,
  onRefresh,
  busy,
}: {
  value: Range;
  onChange: (r: Range) => void;
  onRefresh?: () => void;
  busy?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [from, setFrom] = useState(value.from);
  const [to, setTo] = useState(value.to);
  const id = useId();
  useEffect(() => {
    setFrom(value.from);
    setTo(value.to);
  }, [value.from, value.to]);
  const local = (t: string) => {
    const d = new Date(toMs(t));
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
  };
  return (
    <div className="ox-time">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
      >
        <Clock size={16} aria-hidden="true" />
        {describeRange(value)}
      </button>
      {onRefresh && (
        <button
          type="button"
          onClick={onRefresh}
          disabled={busy}
          aria-label="Refresh"
          title="Refresh"
        >
          <RefreshCw size={16} aria-hidden="true" />
        </button>
      )}
      {open && (
        <div
          className="ox-time-menu"
          id={id}
          role="group"
          aria-label="Time range"
        >
          <ul>
            {presets.map((p) => (
              <li key={p.from}>
                <button
                  type="button"
                  aria-pressed={value.from === p.from && value.to === "now"}
                  onClick={() => {
                    onChange({ from: p.from, to: "now" });
                    setOpen(false);
                  }}
                >
                  {p.label}
                </button>
              </li>
            ))}
          </ul>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              onChange({
                from: from.trim() || "now-1h",
                to: to.trim() || "now",
              });
              setOpen(false);
            }}
          >
            <label>
              From
              <input
                value={from}
                onChange={(e) => setFrom(e.target.value)}
                placeholder="now-6h"
              />
            </label>
            <label>
              To
              <input
                value={to}
                onChange={(e) => setTo(e.target.value)}
                placeholder="now"
              />
            </label>
            <label>
              Or pick the start
              <input
                type="datetime-local"
                value={local(from)}
                onChange={(e) =>
                  setFrom(String(new Date(e.target.value).getTime()))
                }
              />
            </label>
            <label>
              And the end
              <input
                type="datetime-local"
                value={local(to)}
                onChange={(e) =>
                  setTo(String(new Date(e.target.value).getTime()))
                }
              />
            </label>
            <p className="muted">
              Relative times such as now-6h, milliseconds or RFC 3339.
            </p>
            <button type="submit" className="primary">
              Apply Time Range
            </button>
          </form>
        </div>
      )}
    </div>
  );
}

// Pairs edits a map of names to values (labels, annotations).
export function Pairs({
  label,
  value,
  onChange,
  names,
  placeholder = ["name", "value"],
}: {
  label: string;
  value: [string, string][];
  onChange: (v: [string, string][]) => void;
  names?: string[];
  placeholder?: [string, string];
}) {
  return (
    <fieldset className="ox-pairs">
      <legend>{label}</legend>
      {value.map(([k, v], i) => (
        <div className="ox-pair" key={i}>
          <SuggestInput
            aria-label={`${label}: ${placeholder[0]} ${i + 1}`}
            placeholder={placeholder[0]}
            value={k}
            suggestions={names ?? []}
            onChange={(e) =>
              onChange(
                value.map((p, j) => (j === i ? [e.target.value, p[1]] : p)),
              )
            }
          />
          <input
            aria-label={`${label}: ${placeholder[1]} ${i + 1}`}
            placeholder={placeholder[1]}
            value={v}
            onChange={(e) =>
              onChange(
                value.map((p, j) => (j === i ? [p[0], e.target.value] : p)),
              )
            }
          />
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove ${k || placeholder[0] + " " + (i + 1)}`}
            onClick={() => onChange(value.filter((_, j) => j !== i))}
          >
            <Trash2 size={16} />
          </button>
        </div>
      ))}
      <button type="button" onClick={() => onChange([...value, ["", ""]])}>
        <Plus size={16} aria-hidden="true" /> Add
      </button>
    </fieldset>
  );
}

// Copy copies text and says so.
export function Copy_({
  text,
  label = "Copy",
}: {
  text: string;
  label?: string;
}) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      onClick={() => {
        void navigator.clipboard?.writeText(text).then(() => {
          setDone(true);
          setTimeout(() => setDone(false), 2000);
        });
      }}
    >
      {done ? (
        <Check size={16} aria-hidden="true" />
      ) : (
        <Copy size={16} aria-hidden="true" />
      )}
      {done ? "Copied" : label}
    </button>
  );
}
export { Copy_ as CopyButton };

// FrameTable shows a frame's rows as a data table.
export function FrameTable({
  frame,
  max = 500,
}: {
  frame: Frame;
  max?: number;
}) {
  const n = rowsOf(frame);
  const shown = Math.min(n, max);
  const caption =
    frame.name ||
    (frame.refId ? `Query ${frame.refId}` : "Results") +
      (frame.fields.find((f) => f.labels && Object.keys(f.labels).length)
        ? " " +
          JSON.stringify(
            frame.fields.find((f) => f.labels && Object.keys(f.labels).length)!
              .labels,
          )
        : "");
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label={caption}
    >
      <table className="ox-table">
        <caption className="ox-caption">
          {caption} · {n} {n === 1 ? "row" : "rows"}
          {n > shown ? `, the first ${shown} shown` : ""}
        </caption>
        <thead>
          <tr>
            {frame.fields.map((f, i) => (
              <th scope="col" key={i}>
                {f.config?.displayName ?? f.name}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {Array.from({ length: shown }, (_, r) => (
            <tr key={r}>
              {frame.fields.map((f, i) => (
                <td key={i} className={f.type === "number" ? "num" : undefined}>
                  {cellText(f.values[r], f.type)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Note is a quiet inset line. A help note shows only with Help on.
export function Note({
  children,
  help = false,
}: {
  children: ReactNode;
  help?: boolean;
}) {
  return (
    <HelpTip doc="observe" keep={!help} className="ox-note" role="note">
      {children}
    </HelpTip>
  );
}

// splitList reads a comma or newline separated list.
export const splitList = (s: string) =>
  s
    .split(/[\n,]/)
    .map((x) => x.trim())
    .filter(Boolean);

// IntervalHint says what an interval means: the default it falls back to,
// and the samples per second it writes for the series it collects.
export function IntervalHint({
  seconds,
  effective,
  series,
}: {
  seconds: number;
  effective?: number;
  series?: number;
}) {
  const every = seconds > 0 ? seconds : (effective ?? 15);
  return (
    <span className="help-text">
      {seconds > 0 ? "" : `0 uses the default (every ${every} s). `}
      {series
        ? `About ${Math.round(series / every).toLocaleString()} samples per second for ${series.toLocaleString()} series.`
        : "Shorter intervals give fresher data and write more samples."}
    </span>
  );
}

// StoredSecret is a stored secret's field: empty keeps it, and it can be removed.
export function StoredSecret({
  label,
  hint,
  stored,
  value,
  onChange,
}: {
  label: string;
  hint?: string;
  stored: boolean;
  value: string | undefined;
  onChange: (v: string | undefined) => void;
}) {
  const removed = stored && value === "";
  return (
    <div>
      <Field label={label} hint={hint} keepHint>
        <input
          type="password"
          autoComplete="new-password"
          value={value ?? ""}
          placeholder={
            removed
              ? "Removed when saved"
              : stored
                ? "Set; type to replace"
                : ""
          }
          onChange={(e) => onChange(e.target.value || undefined)}
        />
      </Field>
      {stored && value === undefined && (
        <button
          type="button"
          className="text-button"
          onClick={() => onChange("")}
        >
          Remove the Stored {label}
        </button>
      )}
    </div>
  );
}
