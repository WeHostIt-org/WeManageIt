import { useEffect, useRef } from "react";
import * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import { useTheme, readingFontSize } from "../../lib/theme";

// DiffView compares a deployed version (left) with the editor (right).
// It shares Monaco with the code editor; both load lazily.
export default function DiffView({
  original,
  modified,
  language,
  label,
}: {
  original: string;
  modified: string;
  language: string;
  label: string;
}) {
  const host = useRef<HTMLDivElement>(null),
    diff = useRef<monaco.editor.IStandaloneDiffEditor | null>(null);
  useEffect(() => {
    if (!host.current) return;
    const left = monaco.editor.createModel(original, language),
      right = monaco.editor.createModel(modified, language);
    const editor = monaco.editor.createDiffEditor(host.current, {
      automaticLayout: true,
      readOnly: true,
      originalEditable: false,
      renderSideBySide: host.current.clientWidth > 700,
      minimap: { enabled: false },
      fontSize: readingFontSize(),
      fontFamily: '"Cascadia Code", Consolas, monospace',
      scrollBeyondLastLine: false,
      ariaLabel: label,
    });
    editor.setModel({ original: left, modified: right });
    diff.current = editor;
    return () => {
      editor.dispose();
      left.dispose();
      right.dispose();
      diff.current = null;
    };
  }, [original, modified, language]);
  const { theme, contrast } = useTheme();
  useEffect(() => {
    monaco.editor.setTheme(
      contrast === "more"
        ? theme === "dark"
          ? "hc-black"
          : "hc-light"
        : theme === "dark"
          ? "vs-dark"
          : "vs",
    );
  }, [theme, contrast]);
  return (
    <div
      className="code-editor-host diff-host"
      ref={host}
      data-testid="action-diff"
    />
  );
}
