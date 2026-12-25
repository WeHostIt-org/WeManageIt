import { useEffect, useState } from "react";
import { embedHost } from "./embed";
import {
  type Appearance,
  appearanceKey as key,
  parseAppearance,
  resolveAppearance,
  setAppearance,
  setThemeColor,
  withHost,
} from "./appearance";

// The preference itself (its type, defaults, parsing and the attributes it
// sets) lives in ./appearance, shared with the pre-paint script.
import { watchTables } from "./tableDensity";

export type { Appearance } from "./appearance";
export { colourVisions, defaultAppearance, textSizes } from "./appearance";

let sessionAppearance: Appearance | undefined;
const dark = window.matchMedia("(prefers-color-scheme: dark)"),
  more = window.matchMedia("(prefers-contrast: more)"),
  reduce = window.matchMedia("(prefers-reduced-motion: reduce)");

export function appearance(): Appearance {
  // Inside WeManageIt Desktop, the desktop's settings win (lib/embed.ts).
  if (sessionAppearance) return withHost(sessionAppearance, embedHost());
  let stored: string | null = null;
  try {
    stored = localStorage.getItem(key);
  } catch {
    // Storage refused: the default applies.
  }
  return withHost(parseAppearance(stored), embedHost());
}

export function resolved(a = appearance()) {
  return resolveAppearance(
    a,
    { dark: dark.matches, more: more.matches, reduce: reduce.matches },
    embedHost(),
  );
}

// themeColor keeps the browser's own colour (the address bar, the installed
// app's title bar) on the page's canvas, read from the stylesheet so it
// follows every theme and contrast. The pre-paint script set it from
// themeCanvas (./appearance) before the stylesheet loaded.
function themeColor() {
  const canvas = getComputedStyle(document.documentElement)
    .getPropertyValue("--canvas")
    .trim();
  if (canvas) setThemeColor(document, canvas);
}

export function applyAppearance() {
  watchTables();
  const a = appearance();
  setAppearance(document.documentElement, a, resolved(a), !!embedHost());
  themeColor();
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
reduce.addEventListener("change", applyAppearance);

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
