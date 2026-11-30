// Embedded mode: WeManageIt Desktop shows web pages inside its own window
// (docs/DESKTOP.md, "Web pages in the app"). Before the app loads, the
// desktop sets window.__WMI_EMBED__ with the page and its theme. The web
// app then shows the page alone, without its sidebar, top bar and footer,
// in the desktop's theme. The desktop also replaces EventSource with one it
// feeds, so live updates (lib/live.ts) work unchanged.
export type EmbedHost = {
  page?: string;
  theme?: "light" | "dark";
  contrast?: "standard" | "more";
  desktop?: boolean;
};

export function embedHost(): EmbedHost | undefined {
  return (window as unknown as { __WMI_EMBED__?: EmbedHost }).__WMI_EMBED__;
}

export function embedded() {
  return !!embedHost();
}
