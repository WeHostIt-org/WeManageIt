// The Graphite chart palette (design §10.5). Eight categorical colours,
// named as in internal/telemetry/grafana/palette.go, each a CSS variable
// with light, dark and high-contrast values that reach 3:1 against panels
// (defined in observe-panels.css). Sequential and diverging ramps serve
// heatmaps and continuous colour schemes; status tones reuse
// --status-good/warn/bad.
//
// Colours in field config are palette names ("blue", "text"). Other values
// (hex, rgb(), Grafana's named shades) map to the nearest palette entry,
// unless the dashboard keeps its original colours (keep_colours).

export const paletteNames = [
  "blue",
  "green",
  "yellow",
  "orange",
  "red",
  "purple",
  "teal",
  "gray",
] as const;
export type PaletteName = (typeof paletteNames)[number];

// Reference hexes (palette.go), used only for nearest-colour matching.
export const paletteHex: Record<PaletteName, string> = {
  blue: "#3B7DD8",
  green: "#3A9E58",
  yellow: "#E3B925",
  orange: "#E9822F",
  red: "#D93B42",
  purple: "#8E5CCF",
  teal: "#21A0A0",
  gray: "#8A9099",
};

export const TEXT_COLOUR = "text";

export const isPaletteName = (c: string): c is PaletteName | "text" =>
  c === TEXT_COLOUR || (paletteNames as readonly string[]).includes(c);

// The CSS variable that draws a palette name.
export const paletteVar = (name: string) =>
  name === TEXT_COLOUR ? "var(--foreground)" : `var(--obs-c-${name})`;

// Grafana's named colour table (classic palette, shades, common CSS names).
const grafanaNamed: Record<string, string> = {
  green: "#73BF69",
  "dark-green": "#37872D",
  "semi-dark-green": "#56A64B",
  "light-green": "#96D98D",
  "super-light-green": "#C8F2C2",
  yellow: "#FADE2A",
  "dark-yellow": "#E0B400",
  "semi-dark-yellow": "#F2CC0C",
  "light-yellow": "#FFEE52",
  "super-light-yellow": "#FFF899",
  red: "#F2495C",
  "dark-red": "#C4162A",
  "semi-dark-red": "#E02F44",
  "light-red": "#FF7383",
  "super-light-red": "#FFA6B0",
  blue: "#5794F2",
  "dark-blue": "#1F60C4",
  "semi-dark-blue": "#3274D9",
  "light-blue": "#8AB8FF",
  "super-light-blue": "#C0D8FF",
  orange: "#FF9830",
  "dark-orange": "#FA6400",
  "semi-dark-orange": "#FF780A",
  "light-orange": "#FFB357",
  "super-light-orange": "#FFCB7D",
  purple: "#B877D9",
  "dark-purple": "#8F3BB8",
  "semi-dark-purple": "#A352CC",
  "light-purple": "#CA95E5",
  "super-light-purple": "#DEB6F2",
  white: "#FFFFFF",
  black: "#000000",
  gray: "#808080",
  grey: "#808080",
  darkgray: "#A9A9A9",
  teal: "#008080",
  cyan: "#00FFFF",
  magenta: "#FF00FF",
  pink: "#FFC0CB",
  brown: "#A52A2A",
  lime: "#00FF00",
  navy: "#000080",
  gold: "#FFD700",
  violet: "#EE82EE",
  indigo: "#4B0082",
};

type RGB = [number, number, number];

// parseColour reads #rgb, #rgba, #rrggbb, #rrggbbaa, rgb(), rgba() and
// Grafana's named colours. Transparent colours are not colours.
export function parseColour(input: string): RGB | null {
  let s = input.trim().toLowerCase();
  if (grafanaNamed[s]) s = grafanaNamed[s].toLowerCase();
  if (s.startsWith("#")) {
    let h = s.slice(1);
    if (h.length === 3 || h.length === 4) h = [...h].map((c) => c + c).join("");
    if ((h.length !== 6 && h.length !== 8) || !/^[0-9a-f]+$/.test(h))
      return null;
    if (h.length === 8 && h.slice(6) === "00") return null;
    return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)) as RGB;
  }
  const m = /^rgba?\(([^)]*)\)$/.exec(s);
  if (m) {
    const parts = m[1].split(",").map((p) => p.trim());
    if (parts.length < 3) return null;
    const c = [0, 0, 0, 1];
    for (let i = 0; i < Math.min(4, parts.length); i++) {
      const pct = parts[i].endsWith("%");
      let f = Number(parts[i].replace("%", ""));
      if (!Number.isFinite(f)) return null;
      if (pct) f = i === 3 ? f / 100 : (f * 255) / 100;
      c[i] = f;
    }
    if (c[3] === 0) return null;
    return [c[0], c[1], c[2]];
  }
  return null;
}

function toLab([r, g, b]: RGB): [number, number, number] {
  const lin = (v: number) => {
    v /= 255;
    return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  };
  const R = lin(r),
    G = lin(g),
    B = lin(b);
  const x = (0.4124 * R + 0.3576 * G + 0.1805 * B) / 0.95047;
  const y = 0.2126 * R + 0.7152 * G + 0.0722 * B;
  const z = (0.0193 * R + 0.1192 * G + 0.9505 * B) / 1.08883;
  const f = (t: number) =>
    t > 216 / 24389 ? Math.cbrt(t) : ((24389 / 27) * t + 16) / 116;
  const fx = f(x),
    fy = f(y),
    fz = f(z);
  return [116 * fy - 16, 500 * (fx - fy), 200 * (fy - fz)];
}

const paletteLab = paletteNames.map((n) => toLab(parseColour(paletteHex[n])!));

// nearestPaletteColour mirrors palette.go's NearestPaletteColour.
export function nearestPaletteColour(c: string): string | null {
  if (isPaletteName(c)) return c;
  const rgb = parseColour(c);
  if (!rgb) return null;
  const [l, a, b] = toLab(rgb);
  if (Math.hypot(a, b) < 12 && (l > 90 || l < 15)) return TEXT_COLOUR;
  let best: string = paletteNames[0],
    bestD = Infinity;
  paletteLab.forEach((p, i) => {
    const d = Math.sqrt(
      0.25 * (l - p[0]) ** 2 + (a - p[1]) ** 2 + (b - p[2]) ** 2,
    );
    if (d < bestD) {
      best = paletteNames[i];
      bestD = d;
    }
  });
  return best;
}

// cssColour turns a config colour into something CSS can draw: a palette
// variable, or the original value when keepColours is set and it parses.
// Unknown values fall back to the given default.
export function cssColour(
  c: string | undefined | null,
  keepColours = false,
  fallback = paletteVar("blue"),
): string {
  if (!c) return fallback;
  if (isPaletteName(c)) return paletteVar(c);
  if (c.startsWith("var(--")) return c;
  if (keepColours && parseColour(c)) return c;
  const n = nearestPaletteColour(c);
  return n ? paletteVar(n) : fallback;
}

// A dashboard's own series palette (look.palette): palette names or
// contrast-checked hex colours, used in place of the eight defaults while
// that dashboard is shown. Dash patterns still tell series apart.
let seriesPalette: string[] | null = null;
export function setSeriesPalette(list: string[] | null | undefined) {
  seriesPalette = list?.length ? list.slice(0, 12) : null;
}

// The categorical colour for the nth series.
export const seriesColour = (i: number) =>
  seriesPalette
    ? cssColour(
        seriesPalette[
          ((i % seriesPalette.length) + seriesPalette.length) %
            seriesPalette.length
        ],
        true,
      )
    : defaultSeriesColour(i);
const defaultSeriesColour = (i: number) =>
  paletteVar(
    paletteNames[
      ((i % paletteNames.length) + paletteNames.length) % paletteNames.length
    ],
  );
export const seriesName = (i: number): PaletteName =>
  paletteNames[
    ((i % paletteNames.length) + paletteNames.length) % paletteNames.length
  ];

// Dash patterns pair with colours so series never differ by hue alone.
export const seriesDash = (i: number): number[] =>
  [[], [6, 4], [2, 3], [10, 3, 2, 3], [1, 4], [8, 2], [4, 2, 1, 2], [12, 4]][
    ((i % 8) + 8) % 8
  ];

// ---- ramps --------------------------------------------------------------

export const RAMP_STEPS = 9;

export type RampId =
  | "sequential"
  | "blues"
  | "greens"
  | "reds"
  | "purples"
  | "oranges"
  | "diverging"
  | "GrYlRd"
  | "RdYlGr"
  | "BlYlRd"
  | "YlRd"
  | "BlPu"
  | "YlBl";

// rampVars lists a ramp's CSS variables from low to high. Single-hue
// ramps run from near the panel to the full hue; the three-stop status
// ramps use palette colours.
export function rampVars(id: string): string[] {
  const seq = (name: string) =>
    Array.from({ length: RAMP_STEPS }, (_, i) => `var(--obs-${name}-${i})`);
  switch (id) {
    case "blues":
    case "sequential":
      return seq("seq");
    case "greens":
      return seq("seq-green");
    case "reds":
      return seq("seq-red");
    case "purples":
    case "BlPu":
      return seq("seq-purple");
    case "oranges":
    case "YlRd":
      return seq("seq-orange");
    case "diverging":
    case "BlYlRd":
    case "YlBl":
      return seq("div");
    case "GrYlRd":
      return [paletteVar("green"), paletteVar("yellow"), paletteVar("red")];
    case "RdYlGr":
      return [paletteVar("red"), paletteVar("yellow"), paletteVar("green")];
  }
  return seq("seq");
}

// colourModeRamp maps Grafana's continuous-* colour modes to a ramp.
export function colourModeRamp(mode: string): string | null {
  if (!mode.startsWith("continuous-")) return null;
  return mode.slice("continuous-".length);
}

export type StatusTone = "good" | "warn" | "bad" | "neutral" | "unknown";
export const toneVar = (t: StatusTone) =>
  t === "good"
    ? "var(--status-good)"
    : t === "warn"
      ? "var(--status-warn)"
      : t === "bad"
        ? "var(--status-bad)"
        : "var(--secondary)";

// toneForColour reads a status tone from a palette colour, so a threshold
// coloured red reads "bad" with its icon.
export function toneForColour(c: string | undefined | null): StatusTone {
  if (!c) return "neutral";
  const n = isPaletteName(c) ? c : nearestPaletteColour(c);
  if (n === "green") return "good";
  if (n === "yellow" || n === "orange") return "warn";
  if (n === "red") return "bad";
  return "neutral";
}

// ---- resolving variables for canvas drawing -----------------------------

const resolved = new Map<string, string>();
let resolvedFor = "";

const themeKey = () =>
  typeof document === "undefined"
    ? ""
    : `${document.documentElement.dataset.theme ?? ""}|${document.documentElement.dataset.contrast ?? ""}`;

// resolveColour turns var(--x) into the computed colour, for canvas (uPlot)
// drawing. The cache resets when the theme changes.
export function resolveColour(css: string): string {
  const m = /^var\((--[\w-]+)\)$/.exec(css.trim());
  if (
    !m ||
    typeof document === "undefined" ||
    typeof getComputedStyle === "undefined"
  )
    return css;
  const key = themeKey();
  if (key !== resolvedFor) {
    resolved.clear();
    resolvedFor = key;
  }
  const hit = resolved.get(m[1]);
  if (hit) return hit;
  const v =
    getComputedStyle(document.documentElement).getPropertyValue(m[1]).trim() ||
    "#808080";
  // A nested var() (--foreground pointing at another token) resolves too.
  const out = v.startsWith("var(") ? resolveColour(v) : v;
  resolved.set(m[1], out);
  return out;
}

// withAlpha makes a translucent fill from a resolved #rrggbb colour.
export function withAlpha(colour: string, alpha: number): string {
  const c = parseColour(colour);
  if (!c) return colour;
  return `rgba(${c[0]}, ${c[1]}, ${c[2]}, ${alpha})`;
}

// rampColour picks the ramp step for t in [0, 1].
export function rampColour(id: string, t: number): string {
  const vars = rampVars(id);
  if (!Number.isFinite(t)) return vars[0];
  const i = Math.round(Math.min(1, Math.max(0, t)) * (vars.length - 1));
  return vars[i];
}

// onThemeChange calls back when data-theme or data-contrast changes.
export function onThemeChange(cb: () => void): () => void {
  if (
    typeof MutationObserver === "undefined" ||
    typeof document === "undefined"
  )
    return () => {};
  const mo = new MutationObserver(cb);
  mo.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["data-theme", "data-contrast"],
  });
  return () => mo.disconnect();
}

// contrastRatio is the WCAG contrast of two colours as the current theme
// draws them (palette names resolve to the theme's values).
export function contrastRatio(a: string, b: string): number {
  const lum = (c: string) => {
    const rgb = parseColour(resolveColour(cssColour(c, true)));
    if (!rgb) return null;
    const ch = (v: number) => {
      const x = v / 255;
      return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4);
    };
    return 0.2126 * ch(rgb[0]) + 0.7152 * ch(rgb[1]) + 0.0722 * ch(rgb[2]);
  };
  const la = lum(a),
    lb = lum(b);
  if (la === null || lb === null) return 21;
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

// panelStyle turns a panel's style setting into CSS. The text colour is
// used only when it reaches 4.5:1 on the background in the current theme;
// otherwise the theme's text colour stays.
export function panelStyle(
  s:
    | {
        background?: string;
        text?: string;
        border?: string;
        backgroundImage?: string;
      }
    | undefined,
): Record<string, string> {
  if (!s) return {};
  const out: Record<string, string> = {};
  const bg = s.background ? cssColour(s.background, true) : "";
  if (bg) out.background = bg;
  if (s.backgroundImage === "gradient")
    out.backgroundImage = `linear-gradient(180deg, color-mix(in srgb, ${bg || "var(--panel)"} 85%, var(--foreground)) 0%, ${bg || "var(--panel)"} 100%)`;
  if (s.border) out.borderColor = cssColour(s.border, true);
  const against = s.background ?? "var(--panel)";
  if (s.text && contrastRatio(s.text, against) >= 4.5)
    out.color = cssColour(s.text, true);
  else if (s.background && contrastRatio("text", against) < 4.5)
    // The theme's text does not suit this background: pick black or white.
    out.color =
      contrastRatio("#000000", against) >= contrastRatio("#ffffff", against)
        ? "#000000"
        : "#ffffff";
  return out;
}
