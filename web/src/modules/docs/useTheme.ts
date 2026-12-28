import { useSyncExternalStore } from "react";

const watch = (changed: () => void) => {
  const seen = new MutationObserver(changed);
  seen.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["data-theme"],
  });
  return () => seen.disconnect();
};

/** useTheme is the theme in use, "light" or "dark", for what is drawn once
 * for a theme (a diagram) and has to be drawn again when it changes. */
export const useTheme = () =>
  useSyncExternalStore(
    watch,
    () => document.documentElement.dataset.theme ?? "",
    () => "",
  );
