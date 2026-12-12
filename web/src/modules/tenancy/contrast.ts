// A tenant's accent colours must keep Graphite's contrast. The server
// checks the same (internal/tenancy/brand.go); this lets the Branding tab
// say so before saving. The surfaces are Graphite's canvas, panel, raised
// panel and selected row in each theme and its high-contrast variant.

export const lightSurfaces = ["#f3f5f7", "#ffffff", "#edf1f4", "#e0f4f7"];
export const darkSurfaces = [
  "#0f1215",
  "#171b1f",
  "#20262c",
  "#12303a",
  "#080b0d",
  "#101418",
];
export const minAccentContrast = 4.5;

const hexColour = /^#[0-9a-f]{6}$/;

/** luminance is a #rrggbb colour's relative luminance (WCAG 2.2). */
export function luminance(hex: string) {
  const v = parseInt(hex.slice(1), 16);
  const ch = (c: number) => {
    const s = c / 255;
    return s <= 0.04045 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  };
  return (
    0.2126 * ch((v >> 16) & 0xff) +
    0.7152 * ch((v >> 8) & 0xff) +
    0.0722 * ch(v & 0xff)
  );
}

/** contrast is the contrast ratio of two #rrggbb colours. */
export function contrast(a: string, b: string) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

/** worstContrast is a colour's lowest contrast on a theme's surfaces. */
export function worstContrast(colour: string, theme: "light" | "dark") {
  const surfaces = theme === "light" ? lightSurfaces : darkSurfaces;
  return Math.min(...surfaces.map((s) => contrast(colour, s)));
}

/** accentProblem says why a colour cannot be a theme's accent, "" when it
 * can. Empty is allowed: it keeps Graphite's own. */
export function accentProblem(colour: string, theme: "light" | "dark") {
  const c = colour.trim().toLowerCase();
  if (c === "") return "";
  if (!hexColour.test(c))
    return `Give the ${theme} accent as #rrggbb, such as #0b5cad.`;
  const worst = worstContrast(c, theme);
  if (worst < minAccentContrast)
    return `Contrast ${worst.toFixed(1)}:1 on the ${theme} theme's backgrounds; it needs at least ${minAccentContrast}:1. Choose a ${theme === "light" ? "darker" : "lighter"} colour.`;
  return "";
}
