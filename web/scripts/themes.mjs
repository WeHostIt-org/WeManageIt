// Generates the colour themes from the light stylesheet.
//
// styles.css names every colour by its role and light value, for example
// var(--text-243633) or var(--surface-ffffff). This script rewrites any raw
// colour it finds into that form (by the CSS property it appears in) and
// writes src/theme.css with the light, dark, high-contrast and high-contrast
// dark value of each token, derived in OKLCH:
//
// - text: dark text is lightened for dark surfaces; light text (on dark
//   buttons and the sidebar) is kept;
// - surface: light surfaces become dark ones, keeping their hue, with the
//   page darkest and raised cards lighter; dark surfaces (sidebar, primary
//   buttons) are kept;
// - border: light borders become mid-dark ones.
//
// High contrast pushes text to the extremes and strengthens borders.
// Then it checks WCAG contrast for the main text and surface pairs in every
// theme. `node scripts/themes.mjs --check` fails when styles.css has raw
// colours, theme.css is stale or a pair falls below its minimum.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const stylesPath = path.join(root, "src", "styles.css"),
  themePath = path.join(root, "src", "theme.css");
const check = process.argv.includes("--check");

// ---- colour maths (sRGB <-> OKLab) -------------------------------------
const lin = (c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
const gam = (c) =>
  c <= 0.0031308 ? 12.92 * c : 1.055 * c ** (1 / 2.4) - 0.055;
function parse(hex) {
  let h = hex.slice(1).toLowerCase();
  if (h.length <= 4) h = [...h].map((c) => c + c).join("");
  const n = (i) => parseInt(h.slice(i, i + 2), 16) / 255;
  return { r: n(0), g: n(2), b: n(4), a: h.length === 8 ? n(6) : 1 };
}
function toOklch({ r, g, b }) {
  [r, g, b] = [r, g, b].map(lin);
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b),
    m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b),
    s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  const L = 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    A = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
    B = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s;
  return { L, C: Math.hypot(A, B), H: Math.atan2(B, A) };
}
function fromOklch({ L, C, H }) {
  // Reduce chroma until the colour fits sRGB.
  for (let c = C; ; c *= 0.94) {
    const A = c * Math.cos(H),
      B = c * Math.sin(H);
    const l = (L + 0.3963377774 * A + 0.2158037573 * B) ** 3,
      m = (L - 0.1055613458 * A - 0.0638541728 * B) ** 3,
      s = (L - 0.0894841775 * A - 1.291485548 * B) ** 3;
    const rgb = [
      4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
      -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
      -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
    ];
    if (rgb.every((v) => v >= -0.0005 && v <= 1.0005) || c < 0.001)
      return rgb.map((v) => gam(Math.min(1, Math.max(0, v))));
  }
}
const hex2 = (v) =>
  Math.round(v * 255)
    .toString(16)
    .padStart(2, "0");
function format(rgb, a) {
  return "#" + rgb.map(hex2).join("") + (a < 1 ? hex2(a) : "");
}
function luminance(hex) {
  const { r, g, b } = parse(hex);
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}
function contrast(a, b) {
  const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}
const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));
// The page background (L 0.965) becomes the darkest surface. Whiter, raised
// surfaces such as cards and darker tints both become lighter than it.
const page = 0.965;
const raised = (L, floor) =>
  L >= page ? floor + (L - page) * 1.4 : floor + (page - L) * 0.9;

// ---- theme rules --------------------------------------------------------
const rules = {
  dark: {
    text: (c) =>
      c.L < 0.7 ? { ...c, L: clamp(0.97 - (c.L - 0.2) * 0.42, 0.7, 0.96) } : c,
    surface: (c) =>
      c.L > 0.62
        ? { ...c, L: raised(c.L, 0.2), C: Math.min(c.C * 1.1, 0.05) }
        : c,
    border: (c) =>
      c.L > 0.6 ? { ...c, L: 0.3 + (1 - c.L) * 0.8, C: c.C * 0.8 } : c,
  },
  contrast: {
    // White text (on accent buttons) stays white; the rest darkens. The
    // sidebar lightens its own text instead (see sidebar below).
    text: (c) =>
      c.L < 0.97
        ? { ...c, L: Math.min(c.L * 0.62, 0.34) }
        : { L: 1, C: 0, H: 0 },
    surface: (c) => (c.L < 0.62 ? { ...c, L: c.L * 0.75 } : c),
    border: (c) =>
      c.L > 0.6 ? { ...c, L: 0.48, C: c.C * 0.6 } : { ...c, L: c.L * 0.8 },
  },
  "contrast-dark": {
    text: (c) =>
      c.L < 0.7 ? { ...c, L: 0.985, C: c.C * 0.5 } : { L: 1, C: 0, H: 0 },
    surface: (c) =>
      c.L > 0.62
        ? { ...c, L: raised(c.L, 0.12), C: Math.min(c.C, 0.04) }
        : { ...c, L: c.L * 0.75 },
    border: (c) => (c.L > 0.6 ? { ...c, L: 0.72, C: c.C * 0.6 } : c),
  },
};
function derive(theme, role, light) {
  const p = parse("#" + light);
  const c = theme === "light" ? toOklch(p) : rules[theme][role](toOklch(p));
  // Replace the former sage/forest identity with neutral graphite. Preserve
  // saturated red/amber/blue status colours and their accessible lightness.
  const original = toOklch(p);
  const degrees = ((original.H * 180) / Math.PI + 360) % 360;
  if ((degrees > 100 && degrees < 190) || original.C < 0.035) {
    c.C = 0.004;
    c.H = (250 * Math.PI) / 180;
    if (role === "surface" && theme === "dark" && original.L < 0.62)
      c.L = Math.min(c.L, 0.25);
  }
  return format(fromOklch(c), p.a);
}

// ---- normalise styles.css ---------------------------------------------
const roleOf = (property) => {
  if (/^--(ink|muted|green)$/.test(property)) return "text";
  if (/^--(line)$/.test(property)) return "border";
  if (/^--/.test(property)) return "surface";
  if (
    /^(color|fill|caret-color|text-decoration-color|-webkit-text-fill-color|accent-color)$/.test(
      property,
    )
  )
    return "text";
  if (/^background/.test(property)) return "surface";
  return "border";
};
const named = { white: "#ffffff", black: "#000000" };
let styles = fs.readFileSync(stylesPath, "utf8");
let raw = 0;
const normalised = styles.replace(
  /(^|[;{\s])(--[\w-]+|[a-z-]+)(\s*:\s*)([^;{}]+)(?=[;}])/g,
  (all, lead, property, colon, value) => {
    const next = value.replace(
      /#[0-9a-fA-F]{3,8}\b|\b(?:white|black)\b(?![\w-])/g,
      (color) => {
        raw++;
        const hex = (named[color] ?? color).toLowerCase();
        let h = hex.slice(1);
        if (h.length <= 4) h = [...h].map((c) => c + c).join("");
        return `var(--${roleOf(property)}-${h})`;
      },
    );
    return lead + property + colon + next;
  },
);
if (check && raw) {
  console.error(
    `styles.css has ${raw} raw colour(s); run npm run themes to name them.`,
  );
  process.exitCode = 1;
}
if (!check) fs.writeFileSync(stylesPath, normalised);

// ---- generate theme.css ----------------------------------------------------
const tokens = [
  ...new Set(
    [
      ...normalised.matchAll(/var\(--(text|surface|border)-([0-9a-f]{6,8})\)/g),
    ].map((m) => m[1] + "-" + m[2]),
  ),
].sort();
const block = (selector, theme) =>
  `${selector} {\n` +
  (theme === "light"
    ? ""
    : `  color-scheme: ${theme.includes("dark") ? "dark" : "light"};\n`) +
  tokens
    .map((t) => {
      const [role, light] = t.split("-");
      return `  --${t}: ${derive(theme, role, light)};`;
    })
    .join("\n") +
  "\n}\n";
// In high contrast the dark sidebar lightens all of its text. Aliases such as
// --muted resolve where they are declared, so the sidebar declares them again.
const aliases = [
  ...normalised.matchAll(/^\s*(--[a-z]+): (var\(--text-[0-9a-f]+\));/gm),
].map((m) => `  ${m[1]}: ${m[2]};`);
const sidebar =
  ':root[data-contrast="more"]:not([data-theme="dark"]) .sidebar {\n' +
  tokens
    .filter((t) => t.startsWith("text-"))
    .map((t) => {
      const p = parse("#" + t.slice(5));
      const c = toOklch(p);
      const light = { ...c, L: 0.92 + c.L * 0.08, C: c.C * 0.5 };
      return `  --${t}: ${format(fromOklch(light), p.a)};`;
    })
    .concat(aliases)
    .join("\n") +
  "\n}\n";
const theme =
  "/* Generated by scripts/themes.mjs from styles.css. Do not edit. */\n" +
  block(":root", "light") +
  block(':root[data-theme="dark"]', "dark") +
  block(':root[data-contrast="more"]', "contrast") +
  sidebar +
  block(':root[data-theme="dark"][data-contrast="more"]', "contrast-dark");
if (check) {
  if (
    !fs.existsSync(themePath) ||
    fs.readFileSync(themePath, "utf8") !== theme
  ) {
    console.error("theme.css is stale; run npm run themes.");
    process.exitCode = 1;
  }
} else fs.writeFileSync(themePath, theme);

// ---- contrast report ---------------------------------------------------------
// [label, text token, surface token, minimum standard, minimum high contrast]
const value = (theme, token, inSidebar) => {
  const [role, light] = token.split("-");
  if (inSidebar && theme === "contrast" && role === "text")
    return sidebar.match(new RegExp(`--${token}: (#[0-9a-f]+)`))[1];
  return derive(theme, role, light);
};
const pairs = [
  ["body text on page", "text-243633", "surface-f5f6f2", 4.5, 7],
  ["body text on cards", "text-243633", "surface-ffffff", 4.5, 7],
  ["muted text on cards", "text-75827c", "surface-ffffff", 3, 7],
  ["accent text on cards", "text-217260", "surface-ffffff", 4.5, 7],
  ["button text on accent", "text-ffffff", "surface-217260", 4.5, 7],
  ["sidebar text", "text-ffffff", "surface-142c2b", 4.5, 7],
  ["sidebar muted text", "text-809b91", "surface-142c2b", 4.5, 7],
];
const report = [];
for (const theme of ["light", "dark", "contrast", "contrast-dark"])
  for (const [label, text, surface, minimum, high] of pairs) {
    if (!tokens.includes(text) || !tokens.includes(surface)) continue;
    const inSidebar = label.startsWith("sidebar");
    const ratio = contrast(
      value(theme, text, inSidebar),
      value(theme, surface, inSidebar),
    );
    const need = theme.startsWith("contrast") ? high : minimum;
    report.push({
      theme,
      pair: label,
      ratio: ratio.toFixed(2),
      need,
      ok: ratio >= need,
    });
    if (ratio < need) process.exitCode = 1;
  }
console.table(report);
console.log(
  `${tokens.length} colour tokens; ${raw} raw colour(s) ${check ? "found" : "named"}.`,
);
