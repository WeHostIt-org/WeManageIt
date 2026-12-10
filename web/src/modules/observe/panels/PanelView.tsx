// PanelView is the one component pages use to draw a panel: it applies
// transformations and field config (in the worker), handles loading,
// errors, "Not available to you" (403), no data and frame notices, and
// picks the panel type's lazy component from the registry.
import {
  Component,
  Suspense,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { AlertTriangle, Info, Lock, XCircle } from "lucide-react";
import "../observe-panels.css";
import type { FieldConfigSource } from "../lib/fieldConfig";
import { frameLength, type Frame } from "../lib/frames";
import type { TransformationConfig } from "../lib/transformations";
import { processPanelData, type PanelJobResult } from "../lib/worker";
import { panelTypeId, panelTypes, suggestPanels } from "./registry";
import { Freshness } from "./Freshness";
import type { Annotation, LogRow, PanelLink, TimeRange } from "./types";

export { suggestPanels, panelTypes };
export type { Annotation, LogRow, PanelLink, TimeRange };

export type PanelViewProps = {
  type: string;
  title: string;
  options?: any;
  fieldConfig?: FieldConfigSource;
  transformations?: TransformationConfig[];
  // Frames already decoded, or a response body (wmi-frames bytes, JSON
  // text or parsed JSON frames) to decode in the worker.
  frames?: Frame[];
  body?: ArrayBuffer | Uint8Array | string | unknown;
  width?: number;
  height?: number;
  timeRange: TimeRange;
  timeZone?: string;
  loading?: boolean;
  error?: string;
  // The query's HTTP status: 403 shows "Not available to you".
  status?: number;
  // updatedAt (ms) shows "Updated N s ago" while the view refreshes; stale
  // says why the last refresh failed while older data is still shown.
  updatedAt?: number;
  stale?: string;
  keepColours?: boolean;
  links?: PanelLink[];
  annotations?: Annotation[];
  // Dashboard variables for transformations that read them.
  vars?: Record<string, string | string[]>;
  onChangeTimeRange?: (r: TimeRange) => void;
  onShowContext?: (row: LogRow) => void;
  onOpenTrace?: (traceId: string) => void;
  onSelect?: (kind: string, id: string) => void;
  onRelated?: (labels: Record<string, string>) => void;
  // Called with the processed data (the editor's table view and debug).
  onData?: (r: PanelJobResult) => void;
  debug?: boolean;
  // Run the pipeline on the main thread (tests, tiny frames).
  sync?: boolean;
};

class Boundary extends Component<
  { children: ReactNode; title: string; resetKey: unknown },
  { error: Error | null; key: unknown }
> {
  state = { error: null as Error | null, key: undefined as unknown };
  static getDerivedStateFromError(error: Error) {
    return { error };
  }
  static getDerivedStateFromProps(
    props: { resetKey: unknown },
    state: { error: Error | null; key: unknown },
  ) {
    return props.resetKey !== state.key
      ? { error: null, key: props.resetKey }
      : null;
  }
  render() {
    if (this.state.error)
      return (
        <PanelMessage tone="bad" title={this.props.title}>
          This panel could not be drawn: {this.state.error.message}
        </PanelMessage>
      );
    return this.props.children;
  }
}

function PanelMessage({
  tone,
  title,
  children,
  busy,
}: {
  tone: "bad" | "warn" | "neutral" | "lock";
  title: string;
  children: ReactNode;
  busy?: boolean;
}) {
  const Icon =
    tone === "bad"
      ? XCircle
      : tone === "warn"
        ? AlertTriangle
        : tone === "lock"
          ? Lock
          : Info;
  return (
    <div
      className={"obs-panel-message tone-" + tone}
      role={tone === "bad" ? "alert" : "status"}
      aria-busy={busy || undefined}
      aria-label={title}
    >
      <Icon size={18} aria-hidden="true" />
      <span>{children}</span>
    </div>
  );
}

// mergeOptions lays saved options over the type's defaults, one level deep
// (legend, tooltip, reduceOptions…).
export function mergeOptions(defaults: any, saved: any) {
  const out: any = { ...(defaults ?? {}) };
  for (const [k, v] of Object.entries(saved ?? {})) {
    out[k] =
      v &&
      typeof v === "object" &&
      !Array.isArray(v) &&
      out[k] &&
      typeof out[k] === "object" &&
      !Array.isArray(out[k])
        ? { ...out[k], ...v }
        : v;
  }
  return out;
}

export function mergeFieldConfig(
  defaults: FieldConfigSource,
  saved: FieldConfigSource | undefined,
): FieldConfigSource {
  const d = defaults.defaults ?? {},
    s = saved?.defaults ?? {};
  return {
    defaults: {
      ...d,
      ...s,
      custom: { ...(d.custom ?? {}), ...(s.custom ?? {}) },
    },
    overrides: saved?.overrides ?? [],
  };
}

function useSize(width?: number, height?: number) {
  const ref = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: width ?? 0, h: height ?? 0 });
  useEffect(() => {
    if (width !== undefined && height !== undefined) return;
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([e]) =>
      setSize({
        w: Math.round(e.contentRect.width),
        h: Math.round(e.contentRect.height),
      }),
    );
    ro.observe(el);
    return () => ro.disconnect();
  }, [width, height]);
  return { ref, w: width ?? size.w, h: height ?? size.h };
}

export default function PanelView(props: PanelViewProps) {
  const id = panelTypeId(props.type);
  const info = panelTypes[id] ?? panelTypes.placeholder;
  const unknown = !panelTypes[id];
  const options = useMemo(
    () =>
      unknown
        ? {
            reason: `The "${props.type}" panel type is not supported yet.`,
            original: props.options,
            ...(props.options?.reason ? { reason: props.options.reason } : {}),
          }
        : mergeOptions(info.defaults.options, props.options),
    [info, unknown, props.options, props.type],
  );
  const fieldConfig = useMemo(
    () => mergeFieldConfig(info.defaults.fieldConfig, props.fieldConfig),
    [info, props.fieldConfig],
  );
  const [result, setResult] = useState<PanelJobResult | null>(null);
  const [working, setWorking] = useState(false);
  const seq = useRef(0);
  const { frames, body, transformations, vars, timeZone, debug, sync, onData } =
    props;
  useEffect(() => {
    if (frames === undefined && body === undefined) {
      setResult(null);
      return;
    }
    const n = ++seq.current;
    setWorking(true);
    processPanelData(
      {
        frames,
        body,
        transformations,
        fieldConfig,
        ctx: { timeZone, vars },
        debug,
      },
      { sync },
    ).then((r) => {
      if (n !== seq.current) return;
      setResult(r);
      setWorking(false);
      onData?.(r);
    });
    // onData is a callback; the inputs are the data and configs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [frames, body, transformations, fieldConfig, timeZone, vars, debug, sync]);

  const { ref, w, h } = useSize(props.width, props.height);
  const notices = useMemo(() => {
    const out: { severity: string; text: string }[] = [];
    const seen = new Set<string>();
    for (const f of result?.raw ?? frames ?? [])
      for (const n of f.meta?.notices ?? []) {
        if (seen.has(n.text)) continue;
        seen.add(n.text);
        out.push(n);
      }
    for (const t of result?.notices ?? [])
      out.push({ severity: "warning", text: t });
    return out;
  }, [result, frames]);
  const shownNotices = notices.slice(0, 2);
  const noticeH =
    shownNotices.length * 30 +
    (notices.length > 2 ? 22 : 0) +
    // The freshness line: 1.25rem and its 4 px margin.
    (props.stale || props.updatedAt ? 26 : 0);
  const innerH = Math.max(40, h - noticeH);

  let content: ReactNode;
  const title = props.title || "Panel";
  if (props.status === 403)
    content = (
      <PanelMessage tone="lock" title={title}>
        Not available to you. You do not have access to this data source or to
        the data this panel queries.
      </PanelMessage>
    );
  else if (props.error || result?.error)
    content = (
      <PanelMessage tone="bad" title={title}>
        {props.error || `The data could not be read: ${result?.error}`}
      </PanelMessage>
    );
  else if ((props.loading || working) && !result && info.needsData !== false)
    content = (
      <PanelMessage tone="neutral" title={title} busy>
        Loading…
      </PanelMessage>
    );
  else {
    const data = result?.frames ?? [];
    const empty = !data.some((f) => f.fields.length && frameLength(f) > 0);
    if (info.needsData !== false && empty && !props.loading)
      content = (
        <PanelMessage tone="neutral" title={title}>
          {fieldConfig.defaults.noValue ?? "No data"}
        </PanelMessage>
      );
    else {
      const C = info.component;
      content = (
        <Boundary title={title} resetKey={result}>
          <Suspense
            fallback={
              <PanelMessage tone="neutral" title={title} busy>
                Loading…
              </PanelMessage>
            }
          >
            {w > 0 && (
              <C
                frames={data}
                options={options}
                fieldConfig={fieldConfig}
                width={w}
                height={innerH}
                timeRange={props.timeRange}
                timeZone={props.timeZone}
                title={title}
                onChangeTimeRange={props.onChangeTimeRange}
                keepColours={props.keepColours}
                links={props.links}
                annotations={props.annotations}
                onShowContext={props.onShowContext}
                onOpenTrace={props.onOpenTrace}
                onSelect={props.onSelect}
                onRelated={props.onRelated}
              />
            )}
          </Suspense>
        </Boundary>
      );
    }
  }
  return (
    <div
      ref={ref}
      className={
        "obs-panel-view" + (props.loading || working ? " refreshing" : "")
      }
      style={
        props.width !== undefined || props.height !== undefined
          ? { width: props.width, height: props.height }
          : undefined
      }
      data-panel-type={id}
      data-stale={props.stale ? "true" : undefined}
    >
      {(props.stale || props.updatedAt) && (
        <Freshness at={props.updatedAt} stale={props.stale} />
      )}
      {shownNotices.length > 0 && (
        <ul className="obs-notices" aria-label="Notices">
          {shownNotices.map((n, i) => {
            const Icon =
              n.severity === "error"
                ? XCircle
                : n.severity === "warning"
                  ? AlertTriangle
                  : Info;
            const word =
              n.severity === "error"
                ? "Error"
                : n.severity === "warning"
                  ? "Warning"
                  : "Note";
            return (
              <li
                key={i}
                className={
                  "tone-" +
                  (n.severity === "error"
                    ? "bad"
                    : n.severity === "warning"
                      ? "warn"
                      : "neutral")
                }
              >
                <Icon size={14} aria-hidden="true" />
                <span className="sr-only">{word}: </span>
                {n.text}
              </li>
            );
          })}
          {notices.length > 2 && (
            <li className="obs-note">
              <details>
                <summary>{notices.length - 2} More Notices</summary>
                <ul>
                  {notices.slice(2).map((n, i) => (
                    <li key={i}>
                      {n.severity === "error"
                        ? "Error"
                        : n.severity === "warning"
                          ? "Warning"
                          : "Note"}
                      : {n.text}
                    </li>
                  ))}
                </ul>
              </details>
            </li>
          )}
        </ul>
      )}
      {content}
    </div>
  );
}

export { PanelView };
