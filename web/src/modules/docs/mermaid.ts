// Draws Mermaid diagrams for Docs pages. Loaded on demand (the library is
// large). The result is returned as a data: URL for an <img>, so even a
// diagram crafted to carry script or links shows only as a picture.
import mermaid from "mermaid";

let ready = "";
let seq = 0;

// setup takes the theme in use, again when it has changed.
function setup() {
  const dark = document.documentElement.dataset.theme !== "light";
  const theme = dark ? "dark" : "neutral";
  if (ready === theme) return;
  mermaid.initialize({
    startOnLoad: false,
    securityLevel: "strict",
    htmlLabels: false,
    flowchart: { htmlLabels: false },
    theme,
    // A picture cannot load the app's web font: a system font instead.
    fontFamily: "system-ui, -apple-system, Segoe UI, Roboto, sans-serif",
    maxTextSize: 50_000,
  });
  ready = theme;
}

/** renderMermaid turns diagram source into an image address. */
export async function renderMermaid(source: string): Promise<string> {
  setup();
  const { svg } = await mermaid.render("docs-mermaid-" + ++seq, source);
  return "data:image/svg+xml;charset=utf-8," + encodeURIComponent(svg);
}
