import { useEffect, useRef } from "react";
import { useTheme, readingFontSize } from "../../lib/theme";
import * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import { applyEditorTheme } from "./monacoTheme";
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
import "monaco-editor/esm/vs/basic-languages/perl/perl.contribution";
import "monaco-editor/esm/vs/basic-languages/lua/lua.contribution";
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
  onDiagnostics,
  onCursor,
  shortcuts,
  jump,
  insert,
  replace,
  readOnly = false,
  problems,
  options,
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
  // Problems the language service reports, for a status bar.
  onDiagnostics?: (d: {
    errors: number;
    warnings: number;
    first?: number;
  }) => void;
  onCursor?: (line: number, column: number) => void;
  // Editor keybindings: Ctrl/Cmd+S saves, Ctrl/Cmd+Enter runs.
  shortcuts?: { save?: () => void; run?: () => void };
  // A new object moves the cursor to its line (and column, when given).
  jump?: { line: number; column?: number };
  // A new object inserts its text at the cursor, as one undoable edit.
  insert?: { text: string };
  // A new object replaces the whole text, as one undoable edit that others
  // who co-edit see too.
  replace?: { text: string };
  readOnly?: boolean;
  problems?: { message: string; start: number; end: number }[];
  // More of Monaco's options, read when the editor is made.
  options?: monaco.editor.IStandaloneEditorConstructionOptions;
}) {
  const host = useRef<HTMLDivElement>(null),
    editor = useRef<monaco.editor.IStandaloneCodeEditor | null>(null),
    latest = useRef(onChange),
    events = useRef(collaboration),
    shared = useRef(false),
    hooks = useRef({ onDiagnostics, onCursor, shortcuts });
  latest.current = onChange;
  events.current = collaboration;
  hooks.current = { onDiagnostics, onCursor, shortcuts };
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
      readOnly,
      ...options,
    });
    const subscription = model.onDidChangeContent(() =>
      latest.current(model.getValue()),
    );
    const report = () => {
      const markers = monaco.editor.getModelMarkers({ resource: model.uri });
      const errors = markers.filter(
        (m) => m.severity === monaco.MarkerSeverity.Error,
      );
      hooks.current.onDiagnostics?.({
        errors: errors.length,
        warnings: markers.filter(
          (m) => m.severity === monaco.MarkerSeverity.Warning,
        ).length,
        first: (errors[0] ?? markers[0])?.startLineNumber,
      });
    };
    const markers = monaco.editor.onDidChangeMarkers((uris) => {
      if (uris.some((u) => u.toString() === model.uri.toString())) report();
    });
    const cursor = instance.onDidChangeCursorPosition((e) =>
      hooks.current.onCursor?.(e.position.lineNumber, e.position.column),
    );
    const save = instance.addAction({
      id: "wmi.save",
      label: "Save draft",
      keybindings: [monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS],
      run: () => hooks.current.shortcuts?.save?.(),
    });
    const run = instance.addAction({
      id: "wmi.run",
      label: "Test",
      keybindings: [monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter],
      run: () => hooks.current.shortcuts?.run?.(),
    });
    editor.current = instance;
    return () => {
      markers.dispose();
      cursor.dispose();
      save.dispose();
      run.dispose();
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
  useEffect(() => {
    const model = editor.current?.getModel();
    if (!model || !replace) return;
    // Only what differs is edited, so everyone's cursor keeps its place.
    const was = model.getValue(),
      now = replace.text;
    let top = 0,
      end = 0;
    const most = Math.min(was.length, now.length);
    while (top < most && was[top] === now[top]) top++;
    while (
      end < most - top &&
      was[was.length - 1 - end] === now[now.length - 1 - end]
    )
      end++;
    if (was === now) return;
    editor.current!.pushUndoStop();
    editor.current!.executeEdits("proposal", [
      {
        range: monaco.Range.fromPositions(
          model.getPositionAt(top),
          model.getPositionAt(was.length - end),
        ),
        text: now.slice(top, now.length - end),
      },
    ]);
    editor.current!.pushUndoStop();
  }, [replace]);
  // problems are checks made elsewhere (a query parsed on the server),
  // marked by character offsets.
  useEffect(() => {
    const model = editor.current?.getModel();
    if (!model || !problems) return;
    monaco.editor.setModelMarkers(
      model,
      "wmi-check",
      problems.map((p) => {
        const s = model.getPositionAt(p.start);
        const e = model.getPositionAt(Math.max(p.end, p.start + 1));
        return {
          severity: monaco.MarkerSeverity.Error,
          message: p.message,
          startLineNumber: s.lineNumber,
          startColumn: s.column,
          endLineNumber: e.lineNumber,
          endColumn: e.column,
        };
      }),
    );
  }, [problems]);
  // jump moves the cursor to a line, such as the first problem.
  useEffect(() => {
    if (!jump || !editor.current) return;
    editor.current.revealLineInCenter(jump.line);
    editor.current.setPosition({
      lineNumber: jump.line,
      column: jump.column ?? 1,
    });
    editor.current.focus();
  }, [jump]);
  // insert puts text at the cursor as one undoable edit.
  useEffect(() => {
    const instance = editor.current;
    const selection = instance?.getSelection();
    if (!insert || !instance || !selection) return;
    instance.executeEdits("wmi.insert", [
      { range: selection, text: insert.text, forceMoveMarkers: true },
    ]);
    instance.pushUndoStop();
    const at = instance.getPosition();
    if (at) instance.revealPositionInCenter(at);
    requestAnimationFrame(() => instance.focus());
  }, [insert]);
  useEffect(() => {
    editor.current?.updateOptions({ readOnly });
  }, [readOnly]);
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
          document.documentElement.dataset.reduceMotion === "true"
            ? "solid"
            : "blink",
      });
    update();
    window.addEventListener("wmi-appearance", update);
    return () => window.removeEventListener("wmi-appearance", update);
  }, []);
  useEffect(() => {
    applyEditorTheme(theme, contrast);
  }, [theme, contrast]);
  return (
    <div className="code-editor-host" ref={host} data-testid="action-editor" />
  );
}
