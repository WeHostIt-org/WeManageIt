import { useEffect, useRef } from "react";
import { useTheme, readingFontSize } from "../../lib/theme";
import * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import "monaco-editor/esm/vs/editor/editor.all";
import "monaco-editor/esm/vs/language/typescript/monaco.contribution";
import "monaco-editor/esm/vs/basic-languages/typescript/typescript.contribution";
// Highlighting for the other Action runtimes.
import "monaco-editor/esm/vs/basic-languages/python/python.contribution";
import "monaco-editor/esm/vs/basic-languages/go/go.contribution";
import "monaco-editor/esm/vs/basic-languages/rust/rust.contribution";
import "monaco-editor/esm/vs/basic-languages/php/php.contribution";
import "monaco-editor/esm/vs/basic-languages/csharp/csharp.contribution";
import "monaco-editor/esm/vs/basic-languages/java/java.contribution";
import "monaco-editor/esm/vs/basic-languages/ruby/ruby.contribution";
import "monaco-editor/esm/vs/basic-languages/r/r.contribution";
import "monaco-editor/esm/vs/basic-languages/shell/shell.contribution";
import "monaco-editor/esm/vs/basic-languages/powershell/powershell.contribution";
import "monaco-editor/esm/vs/basic-languages/sql/sql.contribution";
import "monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution";
// And for app frontends.
import "monaco-editor/esm/vs/basic-languages/javascript/javascript.contribution";
import "monaco-editor/esm/vs/basic-languages/html/html.contribution";
import "monaco-editor/esm/vs/basic-languages/css/css.contribution";
import "monaco-editor/esm/vs/basic-languages/markdown/markdown.contribution";
import EditorWorker from "monaco-editor/esm/vs/editor/editor.worker?worker";
import TypeScriptWorker from "monaco-editor/esm/vs/language/typescript/ts.worker?worker";
import { collaborate, type CollabEvents } from "./collaborate";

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
  // Scripts import local modules with their .ts extension.
  allowImportingTsExtensions: true,
  // Scripts run as ES modules, so top-level await is allowed.
  moduleDetection: 3,
  // App frontends write React JSX.
  jsx: ts.JsxEmit.ReactJSX,
} as monaco.languages.typescript.CompilerOptions);
// Deno's own APIs are available at run time; declare them loosely for the editor.
ts.typescriptDefaults.addExtraLib(
  "declare const Deno: any;\n",
  "file:///deno-globals.d.ts",
);
let declarationsLib: monaco.IDisposable | null = null;
let workflowLib: monaco.IDisposable | null = null;

// syncModels keeps a model for each of an app's source files, so imports
// between them resolve while one is edited.
export function syncModels(files: Record<string, string>) {
  const wanted = new Set<string>();
  for (const [path, content] of Object.entries(files)) {
    // The editor gets wmi.d.ts as declarations, current with the files.
    if (!/\.(tsx?|jsx?)$/.test(path) || path === "wmi.d.ts") continue;
    const uri = monaco.Uri.parse("file:///app/" + path);
    wanted.add(uri.toString());
    const model = monaco.editor.getModel(uri);
    if (!model)
      monaco.editor.createModel(
        content,
        path.endsWith("x") || path.endsWith("ts") ? "typescript" : "javascript",
        uri,
      );
    else if (model.getValue() !== content) model.setValue(content);
  }
  for (const model of monaco.editor.getModels())
    if (
      model.uri.toString().startsWith("file:///app/") &&
      !wanted.has(model.uri.toString())
    )
      model.dispose();
}

export default function CodeEditor({
  value,
  onChange,
  declarations,
  label,
  collaboration,
  language = "typescript",
  workflow,
  path,
}: {
  value: string;
  onChange: (value: string) => void;
  declarations: string;
  label: string;
  // Monaco's language ID for highlighting.
  language?: string;
  // Co-edits a saved Action with everyone else who has it open.
  collaboration?: { actionId: string } & CollabEvents;
  // workflow is the workflow helpers' source, importable as ./workflow.ts.
  workflow?: string;
  // path is an app file's path; its model is shared with syncModels.
  path?: string;
}) {
  const host = useRef<HTMLDivElement>(null),
    editor = useRef<monaco.editor.IStandaloneCodeEditor | null>(null),
    latest = useRef(onChange),
    events = useRef(collaboration),
    shared = useRef(false);
  latest.current = onChange;
  events.current = collaboration;
  useEffect(() => {
    declarationsLib?.dispose();
    declarationsLib = ts.typescriptDefaults.addExtraLib(
      declarations,
      "file:///wmi.d.ts",
    );
  }, [declarations]);
  useEffect(() => {
    if (!workflow) return;
    workflowLib?.dispose();
    workflowLib = ts.typescriptDefaults.addExtraLib(
      workflow,
      "file:///workflow.ts",
    );
  }, [workflow]);
  useEffect(() => {
    if (!host.current) return;
    const uri = monaco.Uri.parse(
      path ? "file:///app/" + path : "file:///action-" + Date.now() + ".ts",
    );
    const existing = path ? monaco.editor.getModel(uri) : null;
    const model = existing ?? monaco.editor.createModel(value, language, uri);
    if (existing && existing.getValue() !== value) existing.setValue(value);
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
      if (!existing) model.dispose();
      editor.current = null;
    };
  }, []);
  // The language changes before the script does, so a new runtime's template
  // is never checked as TypeScript. Checks already in flight can still
  // report afterwards; their markers are dropped for other languages.
  useEffect(() => {
    const model = editor.current?.getModel();
    if (!model) return;
    monaco.editor.setModelLanguage(model, language);
    if (language === "typescript") return;
    monaco.editor.setModelMarkers(model, "typescript", []);
    const watch = monaco.editor.onDidChangeMarkers((uris) => {
      if (
        uris.some((u) => u.toString() === model.uri.toString()) &&
        monaco.editor.getModelMarkers({
          owner: "typescript",
          resource: model.uri,
        }).length
      )
        monaco.editor.setModelMarkers(model, "typescript", []);
    });
    return () => watch.dispose();
  }, [language]);
  // While co-editing, the shared document drives the editor; pushing the
  // form value back could undo someone else's edit.
  useEffect(() => {
    const model = editor.current?.getModel();
    if (!shared.current && model && model.getValue() !== value)
      model.setValue(value);
  }, [value]);
  const actionId = collaboration?.actionId;
  useEffect(() => {
    if (!actionId || !editor.current) return;
    shared.current = true;
    const stop = collaborate(actionId, editor.current, {
      onPeers: (p) => events.current?.onPeers(p),
      onStatus: (s) => events.current?.onStatus(s),
      onSaved: (v, by, draft) => events.current?.onSaved(v, by, draft),
      onDeleted: (by) => events.current?.onDeleted(by),
    });
    return () => {
      stop();
      shared.current = false;
    };
  }, [actionId]);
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
