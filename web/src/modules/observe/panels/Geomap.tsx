// Geomap (design §2.1, Partial): markers, heatmap and route layers over a
// bundled offline world outline (Natural Earth 1:110m). No tile basemaps
// here; exact figures are in the Show data table.
import { useMemo, useState } from "react";
import {
  getDisplayProcessor,
  namedSteps,
  type DisplayValue,
} from "../lib/fieldConfig";
import {
  fieldDisplayName,
  frameLength,
  type Field,
  type Frame,
} from "../lib/frames";
import { cssColour, rampVars } from "../lib/palette";
import { formattedValueToString } from "../lib/units";
import {
  describeValue,
  PanelFigure,
  StateIcon,
  Swatch,
  Tooltip,
} from "./common";
import {
  BORDER_PATH,
  LAND_PATH,
  WORLD_HEIGHT,
  WORLD_SCALE,
  WORLD_WIDTH,
} from "./geo/world110m";
import type { PanelProps } from "./types";

const B32 = "0123456789bcdefghjkmnpqrstuvwxyz";

// decodeGeohash returns the centre of a geohash cell.
export function decodeGeohash(
  hash: string,
): { lat: number; lon: number } | null {
  let even = true;
  const lat = [-90, 90],
    lon = [-180, 180];
  for (const c of hash.toLowerCase()) {
    const v = B32.indexOf(c);
    if (v < 0) return null;
    for (let bit = 4; bit >= 0; bit--) {
      const on = (v >> bit) & 1;
      const r = even ? lon : lat;
      const mid = (r[0] + r[1]) / 2;
      if (on) r[0] = mid;
      else r[1] = mid;
      even = !even;
    }
  }
  return { lat: (lat[0] + lat[1]) / 2, lon: (lon[0] + lon[1]) / 2 };
}

export type GeoPoint = {
  lat: number;
  lon: number;
  value: any;
  display?: DisplayValue;
  label: string;
  row: number;
  frame: Frame;
};

const findField = (f: Frame, names: string[]) =>
  f.fields.find((x) => names.includes(x.name.toLowerCase()));

// geoPoints reads locations from lat/lon fields or a geohash field.
export function geoPoints(
  frames: Frame[],
  layer: any = {},
  opts: { timeZone?: string; keepColours?: boolean } = {},
): { points: GeoPoint[]; valueField?: Field } {
  const points: GeoPoint[] = [];
  let valueField: Field | undefined;
  for (const frame of frames) {
    const loc = layer.location ?? {};
    const lat =
      (loc.latitude && frame.fields.find((x) => x.name === loc.latitude)) ||
      findField(frame, ["latitude", "lat"]);
    const lon =
      (loc.longitude && frame.fields.find((x) => x.name === loc.longitude)) ||
      findField(frame, ["longitude", "lon", "lng", "long"]);
    const gh =
      (loc.geohash && frame.fields.find((x) => x.name === loc.geohash)) ||
      findField(frame, ["geohash"]);
    if (!(lat && lon) && !gh) continue;
    const vName =
      layer.config?.color?.field ??
      layer.config?.size?.field ??
      layer.config?.weight?.field;
    const vf =
      (vName &&
        frame.fields.find(
          (x) => x.name === vName || fieldDisplayName(x, frame) === vName,
        )) ||
      frame.fields.find((x) => x.type === "number" && x !== lat && x !== lon);
    valueField ??= vf;
    const labelF = frame.fields.find(
      (x) => x.type === "string" && x !== gh && x !== lat && x !== lon,
    );
    const proc = vf ? getDisplayProcessor(vf, opts) : null;
    for (let r = 0; r < frameLength(frame); r++) {
      let p: { lat: number; lon: number } | null = null;
      if (lat && lon) {
        const a = Number(lat.values[r]),
          b = Number(lon.values[r]);
        if (
          Number.isFinite(a) &&
          Number.isFinite(b) &&
          Math.abs(a) <= 90 &&
          Math.abs(b) <= 180
        )
          p = { lat: a, lon: b };
      } else if (gh && typeof gh.values[r] === "string")
        p = decodeGeohash(gh.values[r]);
      if (!p) continue;
      const value = vf?.values[r];
      points.push({
        ...p,
        value,
        display: proc ? proc(value) : undefined,
        label: labelF
          ? String(labelF.values[r] ?? "")
          : `${p.lat.toFixed(2)}, ${p.lon.toFixed(2)}`,
        row: r,
        frame,
      });
    }
  }
  return { points, valueField };
}

const px = (lon: number) => (lon + 180) * WORLD_SCALE;
const py = (lat: number) => (90 - lat) * WORLD_SCALE;

export default function GeomapPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    width,
    height,
    title,
    timeZone,
    keepColours,
  } = props;
  const layers: any[] = options.layers?.length
    ? options.layers
    : [{ type: "markers" }];
  const data = useMemo(
    () =>
      layers.map((l) => ({
        layer: l,
        ...geoPoints(frames, l, { timeZone, keepColours }),
      })),
    [frames, layers, timeZone, keepColours],
  );
  const [hover, setHover] = useState<{
    p: GeoPoint;
    x: number;
    y: number;
  } | null>(null);
  const all = data.flatMap((d) => d.points);
  // The view: the whole world, given coordinates, or the points' extent.
  const view = options.view ?? {};
  let vb = { x: 0, y: 0, w: WORLD_WIDTH, h: WORLD_HEIGHT };
  if (
    view.id === "coords" &&
    Number.isFinite(view.lat) &&
    Number.isFinite(view.lon)
  ) {
    const span = 360 / 2 ** Math.max(0, (view.zoom ?? 1) - 1);
    vb = {
      x: px(view.lon - span / 2),
      y: py(view.lat + span / 4),
      w: span * WORLD_SCALE,
      h: (span / 2) * WORLD_SCALE,
    };
  } else if ((view.id === "fit" || view.id === undefined) && all.length) {
    const xs = all.map((p) => px(p.lon)),
      ys = all.map((p) => py(p.lat));
    const x0 = Math.min(...xs),
      x1 = Math.max(...xs),
      y0 = Math.min(...ys),
      y1 = Math.max(...ys);
    const pad = Math.max(40 * WORLD_SCALE, (x1 - x0) * 0.2, (y1 - y0) * 0.2);
    vb = {
      x: Math.max(0, x0 - pad),
      y: Math.max(0, y0 - pad),
      w: Math.min(WORLD_WIDTH, x1 - x0 + pad * 2),
      h: Math.min(WORLD_HEIGHT, y1 - y0 + pad * 2),
    };
  }
  // Keep the map's aspect so countries are not stretched.
  const aspect = width / Math.max(1, height);
  if (vb.w / vb.h < aspect) {
    const w = vb.h * aspect;
    vb.x -= (w - vb.w) / 2;
    vb.w = w;
  } else {
    const h = vb.w / aspect;
    vb.y -= (h - vb.h) / 2;
    vb.h = h;
  }
  const unit = vb.w / width; // map units per CSS pixel
  const legendSteps = data[0]?.valueField?.config?.thresholds
    ? namedSteps(data[0].valueField!.config!.thresholds)
    : [];
  const summary = all.length
    ? `${title}: map of ${all.length} location${all.length === 1 ? "" : "s"}. ` +
      all
        .slice(0, 10)
        .map(
          (p) =>
            `${p.label}${p.display ? `: ${describeValue(p.display)}` : ""}`,
        )
        .join(". ") +
      (all.length > 10 ? `. And ${all.length - 10} more` : "") +
      "."
    : `${title}: no locations in the data.`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-geomap"
    >
      <div
        className="obs-chart"
        style={{
          width,
          height: Math.max(60, height - (legendSteps.length ? 30 : 0)),
        }}
        onMouseLeave={() => setHover(null)}
      >
        <svg
          width={width}
          height={Math.max(60, height - (legendSteps.length ? 30 : 0))}
          viewBox={`${vb.x} ${vb.y} ${vb.w} ${vb.h}`}
          aria-hidden="true"
          className="obs-geo-svg"
        >
          <rect
            x={-WORLD_WIDTH}
            y={-WORLD_HEIGHT}
            width={WORLD_WIDTH * 3}
            height={WORLD_HEIGHT * 3}
            className="obs-geo-sea"
          />
          <path d={LAND_PATH} className="obs-geo-land" strokeWidth={unit} />
          <path
            d={BORDER_PATH}
            className="obs-geo-border"
            strokeWidth={unit * 0.75}
          />
          {data.map((d, li) => {
            const type = d.layer.type ?? "markers";
            if (type === "heatmap") {
              // Points binned into cells; the cell colour encodes the summed weight.
              const cell = Math.max(2, (d.layer.config?.radius ?? 16) * unit);
              const bins = new Map<
                string,
                { x: number; y: number; w: number }
              >();
              for (const p of d.points) {
                const x = Math.floor(px(p.lon) / cell),
                  y = Math.floor(py(p.lat) / cell);
                const k = `${x}:${y}`;
                const w =
                  typeof p.value === "number" ? Math.max(0, p.value) : 1;
                const b = bins.get(k);
                if (b) b.w += w;
                else bins.set(k, { x, y, w });
              }
              const max = Math.max(1e-9, ...[...bins.values()].map((b) => b.w));
              const ramp = rampVars("oranges");
              return (
                <g key={li} className="obs-geo-heat">
                  {[...bins.values()].map((b, k) => (
                    <rect
                      key={k}
                      x={b.x * cell}
                      y={b.y * cell}
                      width={cell}
                      height={cell}
                      style={{
                        fill: ramp[Math.round((b.w / max) * (ramp.length - 1))],
                      }}
                      opacity={0.85}
                    />
                  ))}
                </g>
              );
            }
            if (type === "route") {
              const pts = d.points
                .map((p) => `${px(p.lon)},${py(p.lat)}`)
                .join(" ");
              return (
                <polyline
                  key={li}
                  points={pts}
                  className="obs-geo-route"
                  strokeWidth={2 * unit}
                />
              );
            }
            const vals = d.points
              .map((p) => (typeof p.value === "number" ? p.value : NaN))
              .filter(Number.isFinite);
            const vmin = Math.min(...vals),
              vmax = Math.max(...vals);
            const sizeCfg = d.layer.config?.size ?? {};
            const rmin = sizeCfg.min ?? 4,
              rmax = sizeCfg.max ?? (sizeCfg.field || vals.length ? 14 : 6);
            return (
              <g key={li}>
                {d.points.map((p, k) => {
                  const t =
                    Number.isFinite(p.value) && vmax > vmin
                      ? Math.sqrt((p.value - vmin) / (vmax - vmin))
                      : 0.5;
                  const r =
                    (sizeCfg.fixed && !sizeCfg.field
                      ? sizeCfg.fixed
                      : rmin + (rmax - rmin) * t) * unit;
                  const colour =
                    d.layer.config?.color?.fixed &&
                    !d.layer.config?.color?.field
                      ? cssColour(d.layer.config.color.fixed, keepColours)
                      : (p.display?.color ?? "var(--obs-c-blue)");
                  return (
                    <circle
                      key={k}
                      cx={px(p.lon)}
                      cy={py(p.lat)}
                      r={r}
                      style={{ fill: colour }}
                      className="obs-geo-marker"
                      strokeWidth={unit}
                      onMouseEnter={() =>
                        setHover({
                          p,
                          x: ((px(p.lon) - vb.x) / vb.w) * width,
                          y: ((py(p.lat) - vb.y) / vb.h) * height,
                        })
                      }
                    />
                  );
                })}
              </g>
            );
          })}
        </svg>
        {hover && (
          <Tooltip left={hover.x} top={hover.y} width={width}>
            <div className="obs-tooltip-head">{hover.p.label}</div>
            <p>
              {hover.p.lat.toFixed(3)}, {hover.p.lon.toFixed(3)}
            </p>
            {hover.p.display && (
              <p className="obs-state-line">
                <StateIcon d={hover.p.display} />
                {describeValue(hover.p.display)}
              </p>
            )}
          </Tooltip>
        )}
      </div>
      {legendSteps.length > 0 && (
        <ul
          className="obs-legend obs-legend-list"
          aria-label={`${title} thresholds`}
        >
          {legendSteps.map((s, k) => (
            <li key={k}>
              <span className="obs-legend-key">
                <Swatch color={cssColour(s.color, keepColours)} shape="dot" />
                {s.name}
                {k > 0 && data[0].valueField
                  ? ` from ${formattedValueToString(getDisplayProcessor(data[0].valueField)(s.value))}`
                  : ""}
              </span>
            </li>
          ))}
        </ul>
      )}
    </PanelFigure>
  );
}
