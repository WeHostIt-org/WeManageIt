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
  reduceMotion: boolean;
  // Density changes padding and row height, never text size.
  density: "comfortable" | "compact";
};
export type Resolved = {
  theme: "light" | "dark";
  contrast: "standard" | "more";
};
export const textSizes = [14, 16, 18, 20, 22, 24, 26, 28];
export const defaultAppearance: Appearance = {
  theme: "dark",
  contrast: "system",
  textSize: 16,
  readingSpacing: false,
  underlineLinks: true,
  reduceMotion: false,
  density: "comfortable",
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
      reduceMotion: saved.reduceMotion === true,
      density: saved.density === "compact" ? "compact" : "comfortable",
      theme: ["system", "light", "dark"].includes(saved.theme)
        ? saved.theme
        : "dark",
      contrast: ["standard", "more"].includes(saved.contrast)
        ? saved.contrast
        : "system",
    };
  } catch {
    return { ...defaultAppearance };
  }
}

// resolveAppearance settles "system" against the operating system. Inside
// WeManageIt Desktop the page takes the desktop's theme.
export function resolveAppearance(
  a: Appearance,
  system: { dark: boolean; more: boolean },
  host?: EmbedHost,
): Resolved {
  if (host?.theme)
    return {
      theme: host.theme,
      contrast: host.contrast === "more" ? "more" : "standard",
    };
  return {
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
  root.dataset.reduceMotion = String(a.reduceMotion);
  root.dataset.density = a.density;
  root.dataset.theme = r.theme;
  root.dataset.contrast = r.contrast;
  root.dataset.embedded = String(embedded);
}
