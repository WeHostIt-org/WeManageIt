import { LoadingPlaceholder } from "../../components/Skeleton";
import { PageStar } from "../../components/QuickAccessStar";
import {
  Suspense,
  lazy,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
} from "react";
import { FilePlus2, FileText, RotateCcw, Search } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { Site } from "./Sites";
import { tabKeys } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { usePane } from "../../lib/panes";
import { workPane } from "../../lib/workpane";
import Splitter from "../../components/Splitter";

const CodeEditor = lazy(() => import("../actions/CodeEditor"));
const DiffView = lazy(() => import("../actions/DiffView"));

type CodeTree = {
  commit: string;
  files: { path: string; size: number; draft: boolean }[];
};
type CodeSource = {
  path: string;
  live: string;
  exists: boolean;
  draft: string | null;
  content: boolean;
};

// Website source imports packages the editor cannot see; declare them
// loosely so the editor highlights without false errors.
const declarations = `declare module "*";
declare namespace JSX { interface IntrinsicElements { [name: string]: any } }
`;

export function languageOf(path: string) {
  const ext = path.split(".").pop()?.toLowerCase() ?? "";
  return (
    {
      ts: "typescript",
      tsx: "typescript",
      js: "javascript",
      jsx: "javascript",
      mjs: "javascript",
      cjs: "javascript",
      css: "css",
      html: "html",
      md: "markdown",
      yml: "yaml",
      yaml: "yaml",
      sh: "shell",
      json: "javascript",
      go: "go",
      py: "python",
    }[ext] ?? "plaintext"
  );
}

type Save = "saved" | "saving" | "unsaved" | "failed";

// Code lets administrators change the site's repository files as part of
// the same draft as content and images.
export default function Code({
  site,
  onContent,
}: {
  site: Site;
  onContent: () => void;
}) {
  const [filesSize, setFilesSize] = usePane("website-code/files", 15);
  const [tree, setTree] = useState<CodeTree | null>(null),
    [path, setPath] = useState(""),
    [source, setSource] = useState<CodeSource | null>(null),
    [text, setText] = useState(""),
    [mode, setMode] = useState<"edit" | "compare">("edit"),
    [query, setQuery] = useState(""),
    [save, setSave] = useState<Save>("saved"),
    [creating, setCreating] = useState(false),
    [error, setError] = useState("");
  const timer = useRef<number>(undefined),
    latest = useRef({ path, text });
  latest.current = { path, text };
  async function loadTree() {
    try {
      setTree(await api<CodeTree>(`/websites/sites/${site.id}/code`));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void loadTree();
    return () => window.clearTimeout(timer.current);
  }, [site.id]);
  async function open(p: string, fresh = false) {
    window.clearTimeout(timer.current);
    if (save === "unsaved") await persist();
    setPath(p);
    setMode("edit");
    if (fresh) {
      setSource({
        path: p,
        live: "",
        exists: false,
        draft: "",
        content: false,
      });
      setText("");
      setSave("saved");
      return;
    }
    try {
      const s = await api<CodeSource>(
        `/websites/sites/${site.id}/code/file?path=${encodeURIComponent(p)}`,
      );
      setSource(s);
      setText(s.draft ?? s.live);
      setSave("saved");
      setError("");
    } catch (e) {
      setSource(null);
      setError(message(e));
    }
  }
  async function persist() {
    const { path, text } = latest.current;
    if (!path) return;
    setSave("saving");
    try {
      await api(
        `/websites/sites/${site.id}/code/file?path=${encodeURIComponent(path)}`,
        "PUT",
        { content: text },
      );
      setSource((s) =>
        s && s.path === path
          ? { ...s, draft: s.exists && text === s.live ? null : text }
          : s,
      );
      setSave(latest.current.text === text ? "saved" : "unsaved");
      setError("");
      void loadTree();
    } catch (e) {
      setSave("failed");
      setError(message(e));
    }
  }
  function edit(value: string) {
    setText(value);
    setSave("unsaved");
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => void persist(), 900);
  }
  async function discard() {
    try {
      await api(
        `/websites/sites/${site.id}/code/file?path=${encodeURIComponent(path)}`,
        "DELETE",
      );
      await loadTree();
      if (source?.exists) await open(path);
      else {
        setPath("");
        setSource(null);
      }
    } catch (e) {
      setError(message(e));
    }
  }
  const shown = useMemo(
    () =>
      (tree?.files ?? []).filter((f) =>
        f.path.toLowerCase().includes(query.toLowerCase()),
      ),
    [tree, query],
  );
  const changed = tree?.files.filter((f) => f.draft).length ?? 0;
  const dirty = source ? source.draft !== null || text !== source.live : false;
  return (
    <div className="code-page">
      <div className="section-title">
        <div>
          <div className="title-with-star">
            <h1>Code</h1>
            <PageStar />
          </div>
          <p>
            <HelpTip as="span" doc="websites">
              Changes join the same draft as content and images.{" "}
            </HelpTip>
            {changed > 0 &&
              `${changed} file${changed === 1 ? "" : "s"} changed.`}
          </p>
        </div>
        <button onClick={() => setCreating(true)}>
          <FilePlus2 size={18} />
          New File
        </button>
      </div>
      <ErrorBox error={error} />
      <div
        className="code-layout pane-split"
        style={{ "--side": filesSize + "%" } as CSSProperties}
      >
        <nav className="panel code-files" aria-label="Repository files">
          <label className="content-search">
            <Search size={16} />
            <span className="sr-only">Find files</span>
            <input
              type="search"
              placeholder="Find files"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          <ul>
            {shown.map((f) => (
              <li key={f.path}>
                <button
                  aria-current={f.path === path ? "true" : undefined}
                  onClick={() => void open(f.path)}
                  title={f.path}
                >
                  <FileText size={16} />
                  <span>{f.path}</span>
                  {f.draft && <span className="tag-changed">Changed</span>}
                </button>
              </li>
            ))}
            {tree && shown.length === 0 && (
              <li className="muted">Nothing matches “{query}”.</li>
            )}
          </ul>
        </nav>
        <Splitter
          label="Resize the file list"
          orientation="vertical"
          value={filesSize}
          min={10}
          max={35}
          floor={224}
          grow={1}
          onChange={setFilesSize}
        />
        <section className="panel code-main" aria-label="File">
          {!source ? (
            <p className="muted">
              {tree
                ? "Choose a file to read or change it."
                : "Reading the repository…"}
            </p>
          ) : (
            <>
              <div className="code-head">
                <code className="code-path">{source.path}</code>
                <span className="muted small" role="status">
                  {!source.exists && "New file · "}
                  {
                    {
                      saved: dirty ? "Changed in the draft" : "Live version",
                      saving: "Saving…",
                      unsaved: "Unsaved changes",
                      failed: "Not saved",
                    }[save]
                  }
                </span>
                <div
                  className="segmented code-modes"
                  role="tablist"
                  aria-label="View"
                >
                  <button
                    type="button"
                    role="tab"
                    aria-selected={mode === "edit"}
                    tabIndex={mode === "edit" ? 0 : -1}
                    onKeyDown={tabKeys}
                    onClick={() => setMode("edit")}
                  >
                    Edit
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={mode === "compare"}
                    tabIndex={mode === "compare" ? 0 : -1}
                    onKeyDown={tabKeys}
                    disabled={!dirty}
                    onClick={() => setMode("compare")}
                  >
                    Compare with Live
                  </button>
                </div>
                {source.draft !== null && (
                  <button onClick={() => void discard()}>
                    <RotateCcw size={16} />
                    Discard Changes to This File
                  </button>
                )}
              </div>
              {source.content && (
                <p className="notice notice-row">
                  <span>
                    This is a content file. Editors change it in Content; change
                    it here only for what the forms cannot do.
                  </span>
                  <button onClick={onContent}>Open Content</button>
                </p>
              )}
              <Suspense
                fallback={
                  <LoadingPlaceholder
                    label="Loading the editor…"
                    kind="detail"
                  />
                }
              >
                <div className="code-editor" ref={workPane}>
                  {mode === "edit" ? (
                    <CodeEditor
                      key={source.path}
                      value={text}
                      onChange={edit}
                      declarations={declarations}
                      language={languageOf(source.path)}
                      label={`Edit ${source.path}`}
                    />
                  ) : (
                    <DiffView
                      original={source.live}
                      modified={text}
                      language={languageOf(source.path)}
                      label={`Changes to ${source.path}`}
                    />
                  )}
                </div>
              </Suspense>
            </>
          )}
        </section>
      </div>
      {creating && (
        <NewFile
          onClose={() => setCreating(false)}
          onCreate={(p) => {
            setCreating(false);
            void open(p, true);
          }}
        />
      )}
    </div>
  );
}

function NewFile({
  onClose,
  onCreate,
}: {
  onClose: () => void;
  onCreate: (path: string) => void;
}) {
  const [path, setPath] = useState("");
  const valid =
    /^[A-Za-z0-9._@-][A-Za-z0-9._@/-]*$/.test(path) &&
    !path.includes("..") &&
    !path.startsWith(".git/") &&
    !path.endsWith("/");
  return (
    <Modal title="New File" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (valid) onCreate(path);
        }}
      >
        <Field
          label="Path"
          keepHint
          hint="Relative to the repository root, such as src/app/Banner.tsx."
        >
          <input
            className="mono"
            autoFocus
            value={path}
            onChange={(e) => setPath(e.target.value.trim())}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={!valid}>
            Create
          </button>
        </div>
      </form>
    </Modal>
  );
}
