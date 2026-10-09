import { useEffect, useRef } from "react";
import { useTheme, readingFontSize } from "../../lib/theme";
import * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import "monaco-editor/esm/vs/editor/editor.all";
import "monaco-editor/esm/vs/language/typescript/monaco.contribution";
import "monaco-editor/esm/vs/basic-languages/typescript/typescript.contribution";
import EditorWorker from "monaco-editor/esm/vs/editor/editor.worker?worker";
import TypeScriptWorker from "monaco-editor/esm/vs/language/typescript/ts.worker?worker";

// Loaded lazily by the Actions page so Monaco stays out of the main bundle.
self.MonacoEnvironment = {
  getWorker: (_: string, label: string) =>
    label === "typescript" || label === "javascript"
      ? new TypeScriptWorker()
      : new EditorWorker(),
};
const ts = monaco.languages.typescript;
ts.typescriptDefaults.setCompilerOptions({
  target: ts.ScriptTarget.ESNext,
  module: ts.ModuleKind.ESNext,
  moduleResolution: ts.ModuleResolutionKind.NodeJs,
  strict: true,
  noEmit: true,
  allowNonTsExtensions: true,
  // Scripts run as ES modules, so top-level await is allowed.
  moduleDetection: 3,
} as monaco.languages.typescript.CompilerOptions);
// Deno's own APIs are available at run time; declare them loosely for the editor.
ts.typescriptDefaults.addExtraLib(
  "declare const Deno: any;\n",
  "file:///deno-globals.d.ts",
);
let declarationsLib: monaco.IDisposable | null = null;

export default function CodeEditor({
  value,
  onChange,
  declarations,
  label,
}: {
  value: string;
  onChange: (value: string) => void;
  declarations: string;
  label: string;
}) {
  const host = useRef<HTMLDivElement>(null),
    editor = useRef<monaco.editor.IStandaloneCodeEditor | null>(null),
    latest = useRef(onChange);
  latest.current = onChange;
  useEffect(() => {
    declarationsLib?.dispose();
    declarationsLib = ts.typescriptDefaults.addExtraLib(
      declarations,
      "file:///wmi.d.ts",
    );
  }, [declarations]);
  useEffect(() => {
    if (!host.current) return;
    const model = monaco.editor.createModel(
      value,
      "typescript",
      monaco.Uri.parse("file:///action-" + Date.now() + ".ts"),
    );
    const instance = monaco.editor.create(host.current, {
      model,
      automaticLayout: true,
      minimap: { enabled: false },
      fontSize: readingFontSize(),
      fontFamily: '"Cascadia Code", Consolas, monospace',
      scrollBeyondLastLine: false,
      tabSize: 2,
      fixedOverflowWidgets: true,
      ariaLabel: label,
    });
    const subscription = model.onDidChangeContent(() =>
      latest.current(model.getValue()),
    );
    editor.current = instance;
    return () => {
      subscription.dispose();
      instance.dispose();
      model.dispose();
      editor.current = null;
    };
  }, []);
  useEffect(() => {
    const model = editor.current?.getModel();
    if (model && model.getValue() !== value) model.setValue(value);
  }, [value]);
  const { theme, contrast } = useTheme();
  useEffect(() => {
    const update = () =>
      editor.current?.updateOptions({
        fontSize: readingFontSize(),
        cursorBlinking:
          document.documentElement.dataset.reduceMotion === "true" ||
          matchMedia("(prefers-reduced-motion: reduce)").matches
            ? "solid"
            : "blink",
      });
    update();
    window.addEventListener("wmi-appearance", update);
    return () => window.removeEventListener("wmi-appearance", update);
  }, []);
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
    <div className="code-editor-host" ref={host} data-testid="action-editor" />
  );
}
