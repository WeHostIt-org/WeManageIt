// Canvas: text, values, shapes and links placed freely and bound to data.
// Elements are positioned HTML in list order, so screen readers and the
// keyboard meet them in the order the editor lists them; each one has a
// text equivalent, and the data table lists every element with its text.
import type { CSSProperties } from "react";
import { getDisplayProcessor, safeHref } from "../lib/fieldConfig";
import {
  fieldDisplayName,
  reduceField,
  type Field,
  type Frame,
} from "../lib/frames";
import { cssColour, resolveColour } from "../lib/palette";
import { formattedValueToString } from "../lib/units";
import { PanelFigure } from "./common";
import type { PanelProps } from "./types";

export type CanvasElement = {
  type: string;
  name?: string;
  config?: {
    text?: { mode?: "fixed" | "field"; fixed?: string; field?: string };
    color?: { fixed?: string; field?: string };
    size?: number;
    align?: "left" | "center" | "right";
    valign?: "top" | "middle" | "bottom";
    path?: { fixed?: string };
  };
  placement?: { left?: number; top?: number; width?: number; height?: number };
  background?: { color?: { fixed?: string; field?: string } };
  border?: { color?: { fixed?: string }; width?: number; radius?: number };
  links?: { title?: string; url: string; targetBlank?: boolean }[];
  // A frame (Grafana): a group of elements with its own placement.
  elements?: CanvasElement[];
};

export const canvasKinds: [string, string][] = [
  ["text", "Text"],
  ["metric-value", "Metric value"],
  ["rectangle", "Rectangle"],
  ["ellipse", "Ellipse"],
  ["triangle", "Triangle"],
  ["icon", "Icon"],
  ["button", "Link button"],
  ["server", "Server"],
];

const DEFAULT_W = 260,
  DEFAULT_H = 50;

// flatten turns nested frames into one list with absolute placements.
export function flatten(
  list: CanvasElement[] | undefined,
  dx = 0,
  dy = 0,
): CanvasElement[] {
  const out: CanvasElement[] = [];
  for (const e of list ?? []) {
    const p = e.placement ?? {};
    const left = (p.left ?? 0) + dx,
      top = (p.top ?? 0) + dy;
    if (e.type === "frame") out.push(...flatten(e.elements, left, top));
    else out.push({ ...e, placement: { ...p, left, top } });
  }
  return out.slice(0, 200);
}

function findField(frames: Frame[], name?: string): Field | undefined {
  if (!name) return undefined;
  for (const f of frames)
    for (const x of f.fields)
      if (x.name === name || fieldDisplayName(x, f, frames) === name) return x;
  return undefined;
}

// elementText is what an element says, for the canvas and its text
// equivalent: fixed text, or the bound field's last value with its unit.
export function elementText(
  e: CanvasElement,
  frames: Frame[],
  timeZone?: string,
): { text: string; colour?: string } {
  const t = e.config?.text;
  const wantsField = e.type === "metric-value" || t?.mode === "field";
  if (wantsField) {
    const f =
      findField(frames, t?.field) ??
      (t?.field
        ? undefined
        : frames[0]?.fields.find((x) => x.type === "number"));
    if (!f) return { text: t?.field ? `${t.field}: no data` : "No data" };
    const v = reduceField(f, ["lastNotNull"]).lastNotNull;
    if (typeof v !== "number") return { text: String(v ?? "No data") };
    const d = getDisplayProcessor(f, { timeZone })(v);
    return { text: formattedValueToString(d), colour: d.color };
  }
  return { text: t?.fixed ?? (e.type === "text" ? "" : (e.name ?? "")) };
}

export function canvasSize(els: CanvasElement[]) {
  let w = 0,
    h = 0;
  for (const e of els) {
    const p = e.placement ?? {};
    w = Math.max(w, (p.left ?? 0) + (p.width ?? DEFAULT_W));
    h = Math.max(h, (p.top ?? 0) + (p.height ?? DEFAULT_H));
  }
  return { w: Math.max(w, 1), h: Math.max(h, 1) };
}

export default function CanvasPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    width,
    height,
    title,
    timeZone,
    keepColours,
  } = props;
  const root = options.root ?? {};
  const els = flatten(root.elements);
  const size = canvasSize(els);
  // Scale the layout down to fit; never up, so text stays its set size.
  const scale = Math.min(1, width / size.w, height / size.h);
  const colour = (c?: string, fallback?: string) =>
    c ? resolveColour(cssColour(c, keepColours)) : fallback;
  const described = els.map((e) => ({
    e,
    ...elementText(e, frames, timeZone),
  }));
  const summary = els.length
    ? `${title}: ${els.length} elements. ` +
      described
        .slice(0, 30)
        .map(
          ({ e, text }) => `${e.name ?? e.type}: ${text || kindName(e.type)}`,
        )
        .join(". ") +
      "."
    : `${title}: no elements.`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-canvas"
      extraData={
        <table className="obs-data-table">
          <caption>Canvas elements</caption>
          <thead>
            <tr>
              <th scope="col">Element</th>
              <th scope="col">Kind</th>
              <th scope="col">Shows</th>
            </tr>
          </thead>
          <tbody>
            {described.map(({ e, text }, i) => (
              <tr key={i}>
                <th scope="row">{e.name ?? `Element ${i + 1}`}</th>
                <td>{kindName(e.type)}</td>
                <td>{text}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }
    >
      {!els.length ? (
        <p className="obs-empty">
          No elements yet. Add them in the panel options.
        </p>
      ) : (
        <div
          className="obs-canvas-root"
          style={{
            width: size.w * scale,
            height: size.h * scale,
            background: colour(root.background?.color?.fixed),
            border: root.border?.width
              ? `${root.border.width}px solid ${colour(root.border.color?.fixed, "var(--control-edge)")}`
              : undefined,
          }}
        >
          <div
            className="obs-canvas-layer"
            style={{ transform: `scale(${scale})`, transformOrigin: "0 0" }}
          >
            {described.map(({ e, text, colour: valueColour }, i) => {
              const p = e.placement ?? {};
              const c = e.config ?? {};
              const style: CSSProperties = {
                left: p.left ?? 0,
                top: p.top ?? 0,
                width: p.width ?? DEFAULT_W,
                height: p.height ?? DEFAULT_H,
                color:
                  colour(c.color?.fixed) ??
                  (e.type === "metric-value" ? colour(valueColour) : undefined),
                fontSize: c.size || undefined,
                justifyContent:
                  c.align === "left"
                    ? "flex-start"
                    : c.align === "right"
                      ? "flex-end"
                      : "center",
                alignItems:
                  c.valign === "top"
                    ? "flex-start"
                    : c.valign === "bottom"
                      ? "flex-end"
                      : "center",
                background: colour(e.background?.color?.fixed),
                border: e.border?.width
                  ? `${e.border.width}px solid ${colour(e.border.color?.fixed, "var(--control-edge)")}`
                  : undefined,
                borderRadius:
                  e.type === "ellipse"
                    ? "50%"
                    : (e.border?.radius ?? undefined),
              };
              const cls =
                "obs-canvas-el kind-" + e.type.replace(/[^a-z-]/g, "");
              const link = (e.links ?? [])
                .map((l) => ({ ...l, href: safeHref(l.url) }))
                .find((l) => l.href);
              if (link)
                return (
                  <a
                    key={i}
                    className={cls + (e.type === "button" ? " button" : "")}
                    style={style}
                    href={link.href!}
                    target={link.targetBlank ? "_blank" : undefined}
                    rel={link.targetBlank ? "noopener noreferrer" : undefined}
                  >
                    {text || link.title || e.name || "Link"}
                  </a>
                );
              return (
                <div
                  key={i}
                  className={cls}
                  style={style}
                  role={text ? undefined : "img"}
                  aria-label={text ? undefined : (e.name ?? kindName(e.type))}
                >
                  {e.type === "triangle" && (
                    <svg
                      className="obs-canvas-triangle"
                      viewBox="0 0 100 100"
                      preserveAspectRatio="none"
                      aria-hidden="true"
                    >
                      <polygon
                        points="50,0 100,100 0,100"
                        style={{
                          fill: colour(
                            e.background?.color?.fixed,
                            "var(--panel-raised)",
                          ),
                        }}
                      />
                    </svg>
                  )}
                  {e.type === "server" && (
                    <span className="obs-canvas-server" aria-hidden="true" />
                  )}
                  <span className="obs-canvas-text">{text}</span>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </PanelFigure>
  );
}

export const kindName = (t: string) =>
  canvasKinds.find(([k]) => k === t)?.[1] ?? t;
