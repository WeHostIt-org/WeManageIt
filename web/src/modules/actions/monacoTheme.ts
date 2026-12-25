import * as monaco from "monaco-editor/esm/vs/editor/editor.api";

// Graphite editor themes: the editor sits on the panel surface, with the
// raised line highlight and the cyan accent for the cursor and selection.
// High contrast keeps Monaco's own high-contrast themes.
let defined = false;
function define() {
  if (defined) return;
  defined = true;
  monaco.editor.defineTheme("graphite-dark", {
    base: "vs-dark",
    inherit: true,
    // Monaco's own comment green and error red are under 4.5 to 1 here.
    rules: [
      { token: "comment", foreground: "7fb069" },
      { token: "invalid", foreground: "ff7b7b" },
    ],
    colors: {
      "editor.background": "#171b1f",
      "editorGutter.background": "#171b1f",
      "editor.lineHighlightBackground": "#1d2227",
      "editor.lineHighlightBorder": "#1d2227",
      "editorLineNumber.foreground": "#7a8692",
      "editorLineNumber.activeForeground": "#aab4bf",
      "editorCursor.foreground": "#00cbea",
      "editor.selectionBackground": "#00cbea38",
      "editor.inactiveSelectionBackground": "#00cbea1f",
      "editorIndentGuide.background1": "#262d34",
      "editorWidget.background": "#1d2227",
      "editorWidget.border": "#30373f",
      "editorHoverWidget.background": "#1d2227",
      "editorHoverWidget.border": "#30373f",
      "editorSuggestWidget.background": "#1d2227",
      "editorSuggestWidget.border": "#30373f",
      "scrollbarSlider.background": "#30373f99",
    },
  });
  monaco.editor.defineTheme("graphite-light", {
    base: "vs",
    inherit: true,
    rules: [],
    colors: {
      "editor.background": "#ffffff",
      "editorGutter.background": "#ffffff",
      "editor.lineHighlightBackground": "#f3f5f7",
      "editor.lineHighlightBorder": "#f3f5f7",
      "editorLineNumber.foreground": "#6b7682",
      "editorLineNumber.activeForeground": "#172027",
      "editorCursor.foreground": "#00788c",
      "editor.selectionBackground": "#00788c2e",
      "editor.inactiveSelectionBackground": "#00788c1a",
      "editorIndentGuide.background1": "#dde3e8",
      "editorWidget.background": "#f3f5f7",
      "editorWidget.border": "#cbd2d9",
      "editorHoverWidget.background": "#f3f5f7",
      "editorHoverWidget.border": "#cbd2d9",
      "editorSuggestWidget.background": "#f3f5f7",
      "editorSuggestWidget.border": "#cbd2d9",
    },
  });
}

/** editorTheme applies the Graphite theme matching the reading preferences. */
export function applyEditorTheme(theme: string, contrast: string) {
  define();
  monaco.editor.setTheme(
    contrast === "more"
      ? theme === "dark"
        ? "hc-black"
        : "hc-light"
      : theme === "dark"
        ? "graphite-dark"
        : "graphite-light",
  );
}
