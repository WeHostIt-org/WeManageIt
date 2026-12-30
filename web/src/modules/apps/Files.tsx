import { lazy, Suspense, type ReactNode } from "react";
import { FilePlus } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";

const CodeEditor = lazy(() => import("../actions/CodeEditor"));

// Apps compile against packages the editor cannot see; declare them
// loosely so only the app's own code is checked.
export const ambient = `declare module "*.svelte" { const component: any; export default component; }
declare module "*.css";
declare module "react" { export const useState: any, useEffect: any, useMemo: any, useRef: any, useCallback: any, useReducer: any, useContext: any, createContext: any, Fragment: any; const React: any; export default React; }
declare module "react-dom/client" { export const createRoot: any; }
declare module "react/jsx-runtime" { export const jsx: any, jsxs: any, Fragment: any; }
declare module "svelte" { export const mount: any, onMount: any, tick: any; }
declare namespace JSX { interface IntrinsicElements { [name: string]: { [prop: string]: unknown; [handler: \`on\${string}\`]: ((event: any) => void) | undefined } } }
`;

export const languageOf = (path: string) =>
  /\.(tsx?|mts)$/.test(path)
    ? "typescript"
    : /\.(jsx?|mjs)$/.test(path)
      ? "javascript"
      : /\.(html|svelte)$/.test(path)
        ? "html"
        : path.endsWith(".css")
          ? "css"
          : path.endsWith(".py")
            ? "python"
            : path.endsWith(".md")
              ? "markdown"
              : "plaintext";

// Files edits an app's source files: the list on the left, one file open.
export function Files({
  files,
  file,
  types,
  setFiles,
  setFile,
  instead,
  locked = [],
}: {
  files: Record<string, string>;
  file: string;
  types: string;
  setFiles: (
    f:
      | Record<string, string>
      | ((f: Record<string, string>) => Record<string, string>),
  ) => void;
  setFile: (path: string) => void;
  // instead replaces the source, such as with a proposed change.
  instead?: ReactNode;
  // locked files cannot be renamed or deleted.
  locked?: string[];
}) {
  const paths = Object.keys(files).sort();
  return (
    <>
      <nav className="apps-files" aria-label="Files">
        <ul>
          {paths.map((p) => (
            <li key={p}>
              <button
                type="button"
                aria-current={p === file ? "true" : undefined}
                onClick={() => setFile(p)}
              >
                {p}
              </button>
            </li>
          ))}
        </ul>
        <div className="form-actions">
          <button
            type="button"
            onClick={() => {
              const p = prompt(
                "New file path, such as src/Chart.tsx or backend/orders.ts",
              )?.trim();
              if (!p) return;
              setFiles({ ...files, [p]: files[p] ?? "" });
              setFile(p);
            }}
          >
            <FilePlus size={15} /> New File
          </button>
          {file && !locked.includes(file) && (
            <button
              type="button"
              onClick={() => {
                const p = prompt("Rename " + file + " to", file)?.trim();
                if (!p || p === file) return;
                const next = { ...files, [p]: files[file] };
                delete next[file];
                setFiles(next);
                setFile(p);
              }}
            >
              Rename
            </button>
          )}
          {file && !locked.includes(file) && (
            <button
              type="button"
              className="danger"
              onClick={() => {
                const next = { ...files };
                delete next[file];
                setFiles(next);
                setFile(Object.keys(next).sort()[0] ?? "");
              }}
            >
              Delete File
            </button>
          )}
        </div>
      </nav>
      <div className="apps-source">
        {instead ? (
          instead
        ) : file ? (
          <Suspense
            fallback={
              <LoadingPlaceholder label="Loading the editor…" kind="detail" />
            }
          >
            <CodeEditor
              key={file}
              path={file}
              label={"Source of " + file}
              value={files[file] ?? ""}
              language={languageOf(file)}
              declarations={ambient + types}
              onChange={(v) => setFiles((f) => ({ ...f, [file]: v }))}
            />
          </Suspense>
        ) : (
          <p className="muted">Add a file.</p>
        )}
      </div>
    </>
  );
}
