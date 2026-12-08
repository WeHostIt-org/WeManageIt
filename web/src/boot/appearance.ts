// The pre-paint script. index.html and files.html load it, built on its own
// as a small classic script (vite.config.ts, bootScripts), in <head> before
// any stylesheet: it sets the stored theme, contrast, text size, density and
// motion on <html>, and the browser's theme-color, before the first paint, so
// the page never shows the wrong theme while the app's bundle loads. lib/theme.ts applies the same
// preference again once the app runs. Core's Content-Security-Policy allows
// no inline script, so this is a file of its own.
import type { EmbedHost } from "../lib/embed";
import {
  appearanceKey,
  canvasColour,
  parseAppearance,
  resolveAppearance,
  setAppearance,
  setThemeColor,
  withHost,
} from "../lib/appearance";
import { setSidebarAttribute, storedSidebarCollapsed } from "../lib/sidebar";

try {
  let stored: string | null = null;
  try {
    stored = localStorage.getItem(appearanceKey);
  } catch {
    // Storage refused: the default applies.
  }
  // WeManageIt Desktop sets its appearance before the page loads
  // (lib/embed.ts).
  const host = (window as unknown as { __WMI_EMBED__?: EmbedHost })
    .__WMI_EMBED__;
  const a = withHost(parseAppearance(stored), host);
  const r = resolveAppearance(
    a,
    {
      dark: matchMedia("(prefers-color-scheme: dark)").matches,
      more: matchMedia("(prefers-contrast: more)").matches,
      reduce: matchMedia("(prefers-reduced-motion: reduce)").matches,
    },
    host,
  );
  setAppearance(document.documentElement, a, r, !!host);
  // The browser's own colour follows the stored theme too, not the
  // operating system's, from the first paint.
  setThemeColor(document, canvasColour(r));
} catch {
  // The app applies the preference when it starts.
}

// The collapsed sidebar (lib/sidebar.ts), before the first paint too.
try {
  setSidebarAttribute(document.documentElement, storedSidebarCollapsed());
} catch {
  // The app applies it when it starts.
}

// The pixel wordmark font (graphite.css) is wanted by the sidebar, the boot
// screen, sign-in and the upgrade page. Ask for it now on those pages so the
// wordmark swaps in sooner; pages without the wordmark skip it.
try {
  if (!/^\/(apps|approve|form|chat|files|s)\//.test(location.pathname)) {
    const link = document.createElement("link");
    link.rel = "preload";
    link.as = "font";
    link.type = "font/ttf";
    link.crossOrigin = "anonymous";
    link.href = "/fonts/press-start-2p/PressStart2P-Regular.ttf";
    document.head.appendChild(link);
  }
} catch {
  // The stylesheet still loads the font when the wordmark is drawn.
}
