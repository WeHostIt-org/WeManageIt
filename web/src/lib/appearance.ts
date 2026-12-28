// The appearance preference without the app around it: how the stored choice
// is read, how "system" resolves, and the attributes it sets on <html>.
// lib/theme.ts uses it, and so does the small script that runs before the
// first paint (boot/appearance.ts), so the two can never disagree and the
// page never paints in the wrong theme while the app loads.
import type { EmbedHost } from "./embed";

// Appearance is a per-browser preference. "system" follows the operating
// system's colour scheme and contrast settings.
export type Appearance = {
  theme: "system" | "light" | "dark";
  contrast: "system" | "standard" | "more";
  textSize: number;
  readingSpacing: boolean;
  underlineLinks: boolean;
  // reduceMotion is the older on/off choice. motion replaces it; a stored
  // "true" still reads as Minimal.
  reduceMotion: boolean;
  // "auto" is Balanced, or Minimal when the operating system asks for less
  // motion. A choice made here overrides the operating system.
  motion: "auto" | "minimal" | "balanced" | "full";
  // Density changes padding and row height, never text size.
  density: "comfortable" | "compact" | "roomy";
  colourVision: ColourVision;
  bolderText: boolean;
  easyFont: boolean;
  // help shows the explanations on every page; off hides them.
  help: boolean;
  // clickOutside closes a dialog on a click outside it (components/ui.tsx).
  clickOutside: boolean;
};
export const colourVisions = [
  "standard",
  "protan",
  "deutan",
  "tritan",
  "mono",
] as const;
export type ColourVision = (typeof colourVisions)[number];
export type Resolved = {
  theme: "light" | "dark";
  contrast: "standard" | "more";
  motion: "minimal" | "balanced" | "full";
};
export const textSizes = [14, 16, 18, 20, 22, 24, 26, 28];
export const defaultAppearance: Appearance = {
  theme: "system",
  contrast: "system",
  textSize: 16,
  readingSpacing: false,
  underlineLinks: true,
  reduceMotion: false,
  motion: "auto",
  density: "comfortable",
  colourVision: "standard",
  bolderText: false,
  easyFont: false,
  help: false,
  clickOutside: true,
};
export const appearanceKey = "wmi.appearance";

// parseAppearance reads the stored preference (localStorage's value, or
// null), falling back to the default for anything missing or unreadable.
export function parseAppearance(stored: string | null): Appearance {
  try {
    const saved = JSON.parse(stored || "{}");
    return {
      ...defaultAppearance,
      textSize: textSizes.includes(saved.textSize) ? saved.textSize : 16,
      readingSpacing: saved.readingSpacing === true,
      underlineLinks: saved.underlineLinks !== false,
      reduceMotion: false,
      motion: ["minimal", "balanced", "full"].includes(saved.motion)
        ? saved.motion
        : saved.reduceMotion === true
          ? "minimal"
          : "auto",
      density: ["compact", "roomy"].includes(saved.density)
        ? saved.density
        : "comfortable",
      colourVision: colourVisions.includes(saved.colourVision)
        ? saved.colourVision
        : "standard",
      bolderText: saved.bolderText === true,
      easyFont: saved.easyFont === true,
      help: saved.help === true,
      clickOutside: saved.clickOutside !== false,
      theme: ["system", "light", "dark"].includes(saved.theme)
        ? saved.theme
        : "system",
      contrast: ["standard", "more"].includes(saved.contrast)
        ? saved.contrast
        : "system",
    };
  } catch {
    return { ...defaultAppearance };
  }
}

// withHost lays the desktop's settings over the stored preference inside
// WeManageIt Desktop (lib/embed.ts), so an embedded page matches the app.
// A value the desktop does not send, or does not know, keeps the stored
// choice. Theme and contrast are settled in resolveAppearance.
export function withHost(a: Appearance, host?: EmbedHost): Appearance {
  if (!host) return a;
  const out = { ...a };
  if (typeof host.help === "boolean") out.help = host.help;
  if (typeof host.bolderText === "boolean") out.bolderText = host.bolderText;
  if (typeof host.easyFont === "boolean") out.easyFont = host.easyFont;
  if (["auto", "minimal", "balanced", "full"].includes(host.motion ?? ""))
    out.motion = host.motion as Appearance["motion"];
  if (["compact", "comfortable", "roomy"].includes(host.density ?? ""))
    out.density = host.density as Appearance["density"];
  if (colourVisions.includes(host.colourVision as ColourVision))
    out.colourVision = host.colourVision as ColourVision;
  if (textSizes.includes(host.textSize ?? 0))
    out.textSize = host.textSize as number;
  return out;
}

// resolveAppearance settles "system" against the operating system. Inside
// WeManageIt Desktop the page takes the desktop's theme.
export function resolveAppearance(
  a: Appearance,
  system: { dark: boolean; more: boolean; reduce?: boolean },
  host?: EmbedHost,
): Resolved {
  const motion =
    a.motion === "auto" ? (system.reduce ? "minimal" : "balanced") : a.motion;
  if (host?.theme)
    return {
      theme: host.theme,
      contrast: host.contrast === "more" ? "more" : "standard",
      motion,
    };
  return {
    motion,
    theme: a.theme === "system" ? (system.dark ? "dark" : "light") : a.theme,
    contrast:
      a.contrast === "system"
        ? system.more
          ? "more"
          : "standard"
        : a.contrast,
  };
}

// themeCanvas is each theme's --canvas in graphite.css (appearance.test.ts
// checks they match), and the theme-color pair in index.html and
// files.html. The pre-paint script gives it to the browser's own colour
// (the address bar, an installed app's title bar) before any stylesheet
// has loaded; once the app runs, lib/theme.ts reads --canvas itself.
export const themeCanvas = {
  light: "#f3f5f7",
  dark: "#0f1215",
  darkMore: "#080b0d",
};

// canvasColour is the page colour of the resolved theme and contrast.
export function canvasColour(r: Resolved) {
  if (r.theme === "light") return themeCanvas.light;
  return r.contrast === "more" ? themeCanvas.darkMore : themeCanvas.dark;
}

// setThemeColor leaves one theme-color tag, without a media query, on the
// colour of the theme in effect. The media pair in the page's <head> only
// follows the operating system; before the pair is parsed (the pre-paint
// script runs first in <head>) it adds its own tag, which comes first and
// so wins over the pair.
export function setThemeColor(doc: Document, colour: string) {
  const metas = doc.querySelectorAll<HTMLMetaElement>(
    'meta[name="theme-color"]',
  );
  let meta = metas[0];
  if (!meta) {
    meta = doc.createElement("meta");
    meta.name = "theme-color";
    doc.head.appendChild(meta);
  }
  meta.removeAttribute("media");
  meta.content = colour;
  metas.forEach((m, i) => {
    if (i > 0) m.remove();
  });
}

// setAppearance writes the preference onto <html>: text size, the data-*
// attributes the stylesheets key on, and the colour scheme, so the browser's
// own canvas and controls match before any stylesheet has loaded.
export function setAppearance(
  root: HTMLElement,
  a: Appearance,
  r: Resolved,
  embedded: boolean,
) {
  root.style.fontSize = `${(a.textSize / 16) * 100}%`;
  root.style.colorScheme = r.theme;
  root.dataset.readingSpacing = String(a.readingSpacing);
  root.dataset.underlineLinks = String(a.underlineLinks);
  root.dataset.reduceMotion = String(r.motion === "minimal");
  root.dataset.motion = r.motion;
  root.dataset.density = a.density;
  root.dataset.colourVision = a.colourVision;
  root.dataset.bolderText = String(a.bolderText);
  root.dataset.easyFont = String(a.easyFont);
  root.dataset.help = a.help ? "on" : "off";
  root.dataset.clickOutside = String(a.clickOutside);
  root.dataset.theme = r.theme;
  root.dataset.contrast = r.contrast;
  root.dataset.embedded = String(embedded);
}
