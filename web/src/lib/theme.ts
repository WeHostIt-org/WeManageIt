import { useEffect, useState } from "react";

// Appearance is a per-browser preference. "system" follows the operating
// system's colour scheme and contrast settings.
export type Appearance = {
  theme: "system" | "light" | "dark";
  contrast: "system" | "standard" | "more";
};
const key = "wmi.appearance";
const dark = window.matchMedia("(prefers-color-scheme: dark)"),
  more = window.matchMedia("(prefers-contrast: more)");

export function appearance(): Appearance {
  try {
    const saved = JSON.parse(localStorage.getItem(key) || "{}");
    return {
      theme: ["system", "light", "dark"].includes(saved.theme)
        ? saved.theme
        : "dark",
      contrast: ["standard", "more"].includes(saved.contrast)
        ? saved.contrast
        : "system",
    };
  } catch {
    return { theme: "dark", contrast: "system" };
  }
}

export function resolved(a = appearance()) {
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
  const r = resolved();
  document.documentElement.dataset.theme = r.theme;
  document.documentElement.dataset.contrast = r.contrast;
  window.dispatchEvent(new Event("wmi-appearance"));
}

export function saveAppearance(a: Appearance) {
  try {
    localStorage.setItem(key, JSON.stringify(a));
  } catch {
    // Private windows may refuse storage; the choice lasts for this page.
  }
  applyAppearance();
}

dark.addEventListener("change", applyAppearance);
more.addEventListener("change", applyAppearance);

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
