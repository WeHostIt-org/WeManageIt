import { useEffect, useState } from "react";
import { embedHost } from "./embed";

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
let sessionAppearance: Appearance | undefined;
const key = "wmi.appearance";
const dark = window.matchMedia("(prefers-color-scheme: dark)"),
  more = window.matchMedia("(prefers-contrast: more)");

export function appearance(): Appearance {
  if (sessionAppearance) return sessionAppearance;
  try {
    const saved = JSON.parse(localStorage.getItem(key) || "{}");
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

export function resolved(a = appearance()) {
  // Inside WeManageIt Desktop the page takes the desktop's theme.
  const host = embedHost();
  if (host?.theme)
    return {
      theme: host.theme,
      contrast: host.contrast === "more" ? "more" : "standard",
    } as { theme: "light" | "dark"; contrast: "standard" | "more" };
  return {
    theme: a.theme === "system" ? (dark.matches ? "dark" : "light") : a.theme,
    contrast:
      a.contrast === "system"
        ? more.matches
          ? "more"
          : "standard"
        : a.contrast,
  } as { theme: "light" | "dark"; contrast: "standard" | "more" };
}

export function applyAppearance() {
  const a = appearance();
  const r = resolved(a);
  const root = document.documentElement;
  root.style.fontSize = `${(a.textSize / 16) * 100}%`;
  root.dataset.readingSpacing = String(a.readingSpacing);
  root.dataset.underlineLinks = String(a.underlineLinks);
  root.dataset.reduceMotion = String(a.reduceMotion);
  root.dataset.density = a.density;
  document.documentElement.dataset.theme = r.theme;
  document.documentElement.dataset.contrast = r.contrast;
  root.dataset.embedded = String(!!embedHost());
  window.dispatchEvent(new Event("wmi-appearance"));
}

export function saveAppearance(a: Appearance) {
  sessionAppearance = a;
  try {
    localStorage.setItem(key, JSON.stringify(a));
  } catch {
    // Private windows may refuse storage; the choice lasts for this page.
  }
  applyAppearance();
}

dark.addEventListener("change", applyAppearance);
window.addEventListener("wmi-embed-theme", applyAppearance);
more.addEventListener("change", applyAppearance);
window
  .matchMedia("(prefers-reduced-motion: reduce)")
  .addEventListener("change", applyAppearance);

// useTheme returns the theme in effect, for canvases and editors that cannot
// read CSS variables.
export function useTheme() {
  const [current, setCurrent] = useState(resolved);
  useEffect(() => {
    const update = () => setCurrent(resolved());
    window.addEventListener("wmi-appearance", update);
    return () => window.removeEventListener("wmi-appearance", update);
  }, []);
  return current;
}

window.addEventListener("storage", (event) => {
  if (event.key === key || event.key === null) {
    sessionAppearance = undefined;
    applyAppearance();
  }
});
export function readingFontSize() {
  return (
    parseFloat(getComputedStyle(document.documentElement).fontSize) * 0.9375
  );
}
