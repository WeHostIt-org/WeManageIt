// The pre-paint script. index.html and files.html load it, built on its own
// as a small classic script (vite.config.ts, bootScripts), in <head> before
// any stylesheet: it sets the stored theme, contrast, text size, density and
// motion on <html> before the first paint, so the page never shows the wrong
// theme while the app's bundle loads. lib/theme.ts applies the same
// preference again once the app runs. Core's Content-Security-Policy allows
// no inline script, so this is a file of its own.
import type { EmbedHost } from "../lib/embed";
import {
  appearanceKey,
  parseAppearance,
  resolveAppearance,
  setAppearance,
} from "../lib/appearance";

try {
  let stored: string | null = null;
  try {
    stored = localStorage.getItem(appearanceKey);
  } catch {
    // Storage refused: the default applies.
  }
  const a = parseAppearance(stored);
  // WeManageIt Desktop sets its theme before the page loads (lib/embed.ts).
  const host = (window as unknown as { __WMI_EMBED__?: EmbedHost })
    .__WMI_EMBED__;
  const r = resolveAppearance(
    a,
    {
      dark: matchMedia("(prefers-color-scheme: dark)").matches,
      more: matchMedia("(prefers-contrast: more)").matches,
    },
    host,
  );
  setAppearance(document.documentElement, a, r, !!host);
} catch {
  // The app applies the preference when it starts.
}
