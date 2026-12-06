// Embedded mode: WeManageIt Desktop shows web pages inside its own window
// (docs/DESKTOP.md, "Web pages in the app"). Before the app loads, the
// desktop sets window.__WMI_EMBED__ with the page and its appearance. The
// web app then shows the page alone, without its sidebar, top bar and
// footer, in the desktop's appearance (lib/appearance.ts, withHost). When
// the person changes a setting in the desktop, it updates the values and
// sends "wmi-embed-theme", and the page applies them at once. The desktop
// also replaces EventSource with one it feeds, so live updates
// (lib/live.ts) work unchanged.
export type EmbedHost = {
  page?: string;
  theme?: "light" | "dark";
  contrast?: "standard" | "more";
  // The desktop's accessibility settings. One the desktop does not send
  // (or an unknown value) leaves the page's own choice.
  help?: boolean;
  motion?: "auto" | "minimal" | "balanced" | "full";
  density?: "compact" | "comfortable" | "roomy";
  colourVision?: string;
  bolderText?: boolean;
  easyFont?: boolean;
  textSize?: number;
  desktop?: boolean;
};

export function embedHost(): EmbedHost | undefined {
  return (window as unknown as { __WMI_EMBED__?: EmbedHost }).__WMI_EMBED__;
}

export function embedded() {
  return !!embedHost();
}
