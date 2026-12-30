import { lazy, Suspense, useState, type FormEvent } from "react";
import { FileUp, Plus, RefreshCw, Trash2 } from "lucide-react";
import { LoadingPlaceholder } from "../../../components/Skeleton";
import { confirmAction } from "../../../components/ConfirmDialog";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import { ambient } from "../Files";
import { componentPath, template, type Own } from "./model";

const CodeEditor = lazy(() => import("../../actions/CodeEditor"));

type FileSet = Record<string, string>;
type Package = { dependencies?: Record<string, string> };

const readPackage = (files: FileSet): Package => {
  try {
    return JSON.parse(files["package.json"] ?? "{}") as Package;
  } catch {
    return {};
  }
};

// NewComponent starts a component from a template or from a file of one's
// own.
function NewComponent({
  files,
  close,
  add,
}: {
  files: FileSet;
  close: () => void;
  add: (path: string, source: string) => void;
}) {
  const [name, setName] = useState(""),
    [source, setSource] = useState<string | null>(null),
    [error, setError] = useState("");
  function save(e: FormEvent) {
    e.preventDefault();
    const path = `components/${name}.tsx`;
    if (!componentPath.test(path))
      return setError(
        "Start the name with a capital letter and use only letters and digits.",
      );
    if (path in files || `components/${name}.jsx` in files)
      return setError(`This app already has a component named ${name}.`);
    add(path, source ?? template(name));
  }
  return (
    <Modal title="New Component" onClose={close}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Component name" hint="Such as OrderMap.">
          <input
            required
            maxLength={64}
            spellCheck={false}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          label="Import a React component (optional)"
          keepHint
          hint="A .tsx or .jsx file whose default export is the component. Without one it starts from an example."
        >
          <input
            type="file"
            accept=".tsx,.jsx"
            onChange={async (e) => {
              const f = e.target.files?.[0];
              if (!f) return setSource(null);
              if (f.size > 256 * 1024)
                return setError("A component is at most 256 KB.");
              setSource(await f.text());
              if (!name) {
                const base = f.name.replace(/\.[jt]sx$/, "");
                setName(
                  base
                    .split(/[^A-Za-z0-9]+/)
                    .filter(Boolean)
                    .map((w) => w[0].toUpperCase() + w.slice(1))
                    .join(""),
                );
              }
            }}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button className="primary">
            {source === null ? (
              <Plus size={16} aria-hidden="true" />
            ) : (
              <FileUp size={16} aria-hidden="true" />
            )}{" "}
            {source === null ? "Create Component" : "Import Component"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// OwnComponents edits the React components an app brings along, and the
// packages they import.
export function OwnComponents({
  files,
  setFiles,
  types,
  own,
  busy,
  stale,
  onUpdate,
}: {
  files: FileSet;
  setFiles: (f: FileSet) => void;
  types: string;
  own: Own[];
  busy: boolean;
  // stale says the canvas still shows the components as they were.
  stale: boolean;
  onUpdate: () => void;
}) {
  const paths = Object.keys(files)
    .filter((p) => p.startsWith("components/"))
    .sort();
  const [file, setFile] = useState(paths[0] ?? ""),
    [creating, setCreating] = useState(false),
    [pack, setPack] = useState("");
  const open = file in files ? file : (paths[0] ?? "");
  const packages = readPackage(files).dependencies ?? {};
  const setPackages = (dependencies: Record<string, string>) => {
    const next = { ...files };
    if (Object.keys(dependencies).length)
      next["package.json"] =
        JSON.stringify({ ...readPackage(files), dependencies }, null, 2) + "\n";
    else delete next["package.json"];
    setFiles(next);
  };
  const found = own.find(
    (o) => o.name === (componentPath.exec(open)?.[1] ?? ""),
  );
  return (
    <div className="va-own">
      <div
        className="va-queries"
        role="navigation"
        aria-label="Your Components"
      >
        <button type="button" onClick={() => setCreating(true)}>
          <Plus size={16} aria-hidden="true" /> New Component
        </button>
        {paths.map((p) => (
          <button
            key={p}
            type="button"
            className="va-query"
            aria-current={p === open ? "true" : undefined}
            onClick={() => setFile(p)}
          >
            <span>{p.slice("components/".length)}</span>
          </button>
        ))}
        <section aria-label="Packages">
          <h4>Packages</h4>
          {Object.entries(packages).map(([n, v]) => (
            <span key={n} className="va-row">
              <code className="va-grow">
                {n} {v}
              </code>
              <button
                type="button"
                className="va-icon"
                aria-label={"Remove " + n}
                onClick={() => {
                  const { [n]: _gone, ...rest } = packages;
                  setPackages(rest);
                }}
              >
                <Trash2 size={15} aria-hidden="true" />
              </button>
            </span>
          ))}
          <form
            className="va-row"
            onSubmit={(e) => {
              e.preventDefault();
              const m = /^(@?[^@\s]+)(?:@(\S+))?$/.exec(pack.trim());
              if (!m) return;
              setPackages({ ...packages, [m[1]]: m[2] ?? "latest" });
              setPack("");
            }}
          >
            <input
              aria-label="Package from npm"
              placeholder="date-fns@^4"
              spellCheck={false}
              value={pack}
              onChange={(e) => setPack(e.target.value)}
            />
            <button disabled={!pack.trim()}>Add</button>
          </form>
        </section>
      </div>
      <div className="va-source">
        {open ? (
          <>
            <header className="va-head">
              <h3>{open}</h3>
              <button
                type="button"
                disabled={busy || !stale}
                onClick={onUpdate}
              >
                <RefreshCw size={15} aria-hidden="true" />{" "}
                {busy ? "Updating…" : "Update the Page"}
              </button>
              <button
                type="button"
                className="va-icon"
                aria-label={"Delete " + open}
                onClick={async () => {
                  if (
                    !(await confirmAction({
                      title: "Delete This Component?",
                      body: `${open} is removed from the app when you save.`,
                      confirmLabel: "Delete Component",
                      danger: true,
                    }))
                  )
                    return;
                  const next = { ...files };
                  delete next[open];
                  setFiles(next);
                }}
              >
                <Trash2 size={16} aria-hidden="true" />
              </button>
            </header>
            {found && !stale && (
              <p className="muted small">
                On the page as {found.name}. Settings:{" "}
                {Object.keys(found.inputs).join(", ") || "none"}. Outputs:{" "}
                {found.outputs.join(", ") || "none"}. Events:{" "}
                {found.events.join(", ") || "none"}.
              </p>
            )}
            <Suspense
              fallback={
                <LoadingPlaceholder label="Loading the editor…" kind="detail" />
              }
            >
              <CodeEditor
                key={open}
                path={open}
                label={"Source of " + open}
                value={files[open]}
                language="typescript"
                declarations={ambient + types}
                onChange={(v) => setFiles({ ...files, [open]: v })}
              />
            </Suspense>
          </>
        ) : (
          <p className="muted va-none">
            Bring your own React components. They get their settings as props,
            sit on the page beside the built-in ones, and share what they set
            with queries and other components.
          </p>
        )}
      </div>
      {creating && (
        <NewComponent
          files={files}
          close={() => setCreating(false)}
          add={(path, source) => {
            setFiles({ ...files, [path]: source });
            setFile(path);
            setCreating(false);
          }}
        />
      )}
    </div>
  );
}
