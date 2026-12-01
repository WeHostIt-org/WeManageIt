import { useMemo, useState, type DragEvent } from "react";
import {
  CircleAlert,
  CircleCheck,
  CircleX,
  FolderInput,
  Upload,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { Field, Modal, TableWrap } from "../../components/ui";
import type { RuntimeOption } from "./RuntimeFields";
import type { InputSchema } from "./SchemaForm";
import { languageMark } from "./ScriptExplorer";

type Script = {
  path: string;
  folder: string;
  name: string;
  description: string;
  language: string;
  runtime: string;
  dialect?: string;
  script: string;
  schema: InputSchema | null;
  warnings: string[];
};
type Preview = {
  scripts: Script[];
  skipped: { path: string; reason: string }[];
};
type Outcome = { path: string; id?: string; error?: string };

// Files larger than a script can be are skipped before upload.
const maxFile = 512 << 10;

async function readFiles(list: File[]) {
  const files: { path: string; content: string }[] = [];
  let skipped = 0;
  for (const f of list) {
    const path =
      (f as File & { webkitRelativePath?: string }).webkitRelativePath ||
      f.name;
    // Hidden folders (.git, node_modules caches) are never scripts.
    if (/(^|\/)(\.[^/]+|node_modules)\//.test(path) || f.size > maxFile) {
      skipped++;
      continue;
    }
    files.push({ path, content: await f.text() });
  }
  return { files, skipped };
}

// WindmillImport reads a `wmill sync pull` folder (or single scripts) and
// creates the scripts it finds in this workspace.
export default function WindmillImport({
  workspace,
  runtimes,
  servers,
  secrets,
  onClose,
  onImported,
}: {
  workspace?: string;
  runtimes: RuntimeOption[];
  servers: Environment[];
  secrets: string[];
  onClose: () => void;
  onImported: (first?: string) => void;
}) {
  const [preview, setPreview] = useState<Preview | null>(null),
    [chosen, setChosen] = useState<Set<string>>(new Set()),
    [server, setServer] = useState(servers[0]?.id ?? ""),
    [connection, setConnection] = useState(""),
    [folders, setFolders] = useState(true),
    [busy, setBusy] = useState(""),
    [error, setError] = useState(""),
    [ignored, setIgnored] = useState(0),
    [outcomes, setOutcomes] = useState<Outcome[] | null>(null),
    [dragging, setDragging] = useState(false);
  const kind = (runtime: string) =>
    runtimes.find((r) => r.id === runtime)?.kind;
  async function load(list: File[]) {
    if (!list.length) return;
    setBusy("Reading files…");
    setError("");
    try {
      const { files, skipped } = await readFiles(list);
      setIgnored(skipped);
      if (!files.length) throw new Error("None of the files can be imported.");
      const p = await api<Preview>("/actions/import/windmill", "POST", {
        files,
      });
      setPreview(p);
      setChosen(new Set(p.scripts.map((s) => s.path)));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  const selected = useMemo(
    () => preview?.scripts.filter((s) => chosen.has(s.path)) ?? [],
    [preview, chosen],
  );
  const needServer = selected.some((s) => kind(s.runtime) === "container"),
    needConnection = selected.some((s) => kind(s.runtime) === "sql");
  async function create() {
    setBusy("Importing…");
    setError("");
    const done: Outcome[] = [];
    try {
      // Folders named in the Windmill paths, created when missing.
      const folderIds = new Map<string, string>();
      if (workspace && folders) {
        const existing = await api<{ id: string; name: string }[]>(
          `/workspaces/${workspace}/folders`,
        );
        for (const f of existing) folderIds.set(f.name, f.id);
        for (const name of new Set(selected.map((s) => s.folder))) {
          if (!name || folderIds.has(name)) continue;
          const f = await api<{ id: string }>(
            `/workspaces/${workspace}/folders`,
            "POST",
            { name, description: "Imported from Windmill", owners: [] },
          );
          folderIds.set(name, f.id);
        }
      }
      for (const s of selected) {
        try {
          const k = kind(s.runtime);
          const a = await api<{ id: string }>("/actions", "POST", {
            name: s.name,
            description: s.description,
            runtime: s.runtime,
            settings:
              k === "container"
                ? { environmentId: server }
                : k === "sql"
                  ? { dialect: s.dialect, connection }
                  : {},
            script: s.script,
            arguments: {},
            schema: s.schema,
            version: 0,
            workspaceId: workspace,
            message: "Imported from Windmill " + s.path,
          });
          const folder = folderIds.get(s.folder);
          if (workspace && folder)
            await api(
              `/workspaces/${workspace}/items/action/${a.id}/folder`,
              "PUT",
              { folderId: folder },
            );
          done.push({ path: s.path, id: a.id });
        } catch (e) {
          done.push({ path: s.path, error: message(e) });
        }
        setOutcomes([...done]);
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
      setOutcomes([...done]);
    }
  }
  function drop(e: DragEvent) {
    e.preventDefault();
    setDragging(false);
    void load([...e.dataTransfer.files]);
  }
  const imported = outcomes?.filter((o) => !o.error) ?? [];
  return (
    <Modal title="Import Scripts From Windmill" onClose={onClose} wide>
      {!preview ? (
        <div className="import-start">
          <p>
            Run <code>wmill sync pull</code> in your Windmill workspace, then
            choose that folder. Each script is read with its{" "}
            <code>.script.yaml</code>: summary, description, language and
            inputs. You can also choose single script files.
          </p>
          <div
            className={"import-drop" + (dragging ? " dragging" : "")}
            onDragOver={(e) => {
              e.preventDefault();
              setDragging(true);
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={drop}
          >
            <Upload size={22} aria-hidden />
            <span>Drop files here, or</span>
            <span className="button-row">
              <label className="button">
                <FolderInput size={16} aria-hidden />
                Choose a folder
                <input
                  type="file"
                  className="sr-only"
                  // Folder picking is supported by every current browser.
                  {...({ webkitdirectory: "" } as object)}
                  multiple
                  disabled={!!busy}
                  onChange={(e) => void load([...(e.target.files ?? [])])}
                />
              </label>
              <label className="button">
                <Upload size={16} aria-hidden />
                Choose files
                <input
                  type="file"
                  className="sr-only"
                  multiple
                  disabled={!!busy}
                  onChange={(e) => void load([...(e.target.files ?? [])])}
                />
              </label>
            </span>
          </div>
          {busy && <p role="status">{busy}</p>}
          {error && (
            <p className="error" role="alert">
              {error}
            </p>
          )}
          <p className="muted small">
            Scripts are created as version 1 and run nowhere until you test or
            run them. Flows import under Flows as OpenFlow; resources and
            variables become Shared configuration.
          </p>
        </div>
      ) : outcomes && !busy ? (
        <div className="import-done">
          <p role="status">
            {imported.length === 1
              ? "Imported 1 script."
              : `Imported ${imported.length} scripts.`}
            {outcomes.length > imported.length &&
              ` ${outcomes.length - imported.length} could not be imported.`}
          </p>
          <ul className="import-outcomes">
            {outcomes.map((o) => (
              <li key={o.path}>
                {o.error ? (
                  <CircleX size={16} className="bad" aria-label="Failed" />
                ) : (
                  <CircleCheck
                    size={16}
                    className="good"
                    aria-label="Imported"
                  />
                )}
                <code>{o.path}</code>
                {o.error && <span className="error">{o.error}</span>}
              </li>
            ))}
          </ul>
          <div className="form-actions">
            <button
              type="button"
              className="primary"
              onClick={() => onImported(imported[0]?.id)}
            >
              {imported.length ? "Open the Scripts" : "Close"}
            </button>
          </div>
        </div>
      ) : (
        <div className="import-review">
          <p>
            Found {preview.scripts.length}{" "}
            {preview.scripts.length === 1 ? "script" : "scripts"}
            {preview.skipped.length > 0 &&
              `; ${preview.skipped.length} other files are listed below`}
            {ignored > 0 &&
              `; ${ignored} hidden or oversized files were ignored`}
            . Review what each needs before it runs here.
          </p>
          {preview.scripts.length > 0 && (
            <TableWrap>
              <table className="import-table">
                <thead>
                  <tr>
                    <th>
                      <input
                        type="checkbox"
                        aria-label="Import every script"
                        checked={chosen.size === preview.scripts.length}
                        onChange={(e) =>
                          setChosen(
                            new Set(
                              e.target.checked
                                ? preview.scripts.map((s) => s.path)
                                : [],
                            ),
                          )
                        }
                      />
                    </th>
                    <th>Windmill path</th>
                    <th>Name here</th>
                    <th>Runtime</th>
                    <th>Needs attention</th>
                  </tr>
                </thead>
                <tbody>
                  {preview.scripts.map((s) => (
                    <tr key={s.path}>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={"Import " + s.path}
                          checked={chosen.has(s.path)}
                          onChange={(e) => {
                            const next = new Set(chosen);
                            if (e.target.checked) next.add(s.path);
                            else next.delete(s.path);
                            setChosen(next);
                          }}
                        />
                      </td>
                      <td>
                        <code>{s.path}</code>
                      </td>
                      <td>
                        {s.name}
                        {s.folder && (
                          <small className="muted"> in {s.folder}</small>
                        )}
                      </td>
                      <td>
                        <span className="explorer-mark" aria-hidden>
                          {languageMark(s.runtime)}
                        </span>{" "}
                        {runtimes.find((r) => r.id === s.runtime)?.label ??
                          s.runtime}
                      </td>
                      <td>
                        {s.warnings.length === 0 ? (
                          <span className="muted">Nothing</span>
                        ) : (
                          <ul className="import-warnings">
                            {s.warnings.map((w) => (
                              <li key={w}>
                                <CircleAlert size={14} aria-hidden />
                                {w}
                              </li>
                            ))}
                          </ul>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {preview.skipped.length > 0 && (
            <details className="import-skipped">
              <summary>Not Imported ({preview.skipped.length})</summary>
              <ul>
                {preview.skipped.map((s) => (
                  <li key={s.path}>
                    <code>{s.path}</code> — {s.reason}
                  </li>
                ))}
              </ul>
            </details>
          )}
          <div className="form-grid">
            {needServer && (
              <Field
                label="Server for container scripts"
                hint="Python, Bun, Go and other container runtimes start short-lived containers here. Change it per script in Settings."
              >
                <select
                  value={server}
                  onChange={(e) => setServer(e.target.value)}
                >
                  <option value="">Choose a Server</option>
                  {servers.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {needConnection && (
              <Field
                label="Database connection for SQL scripts"
                hint="A Shared configuration secret with the connection URL."
              >
                <select
                  value={connection}
                  onChange={(e) => setConnection(e.target.value)}
                >
                  <option value="">Choose a secret</option>
                  {secrets.map((s) => (
                    <option key={s}>{s}</option>
                  ))}
                </select>
              </Field>
            )}
          </div>
          {workspace && selected.some((s) => s.folder) && (
            <label className="checkbox">
              <input
                type="checkbox"
                checked={folders}
                onChange={(e) => setFolders(e.target.checked)}
              />
              Put scripts in folders named after their Windmill folder, creating
              missing folders
            </label>
          )}
          {busy && <p role="status">{busy}</p>}
          {error && (
            <p className="error" role="alert">
              {error}
            </p>
          )}
          <div className="form-actions">
            <button type="button" onClick={() => setPreview(null)}>
              Choose Other Files
            </button>
            <button
              type="button"
              className="primary"
              disabled={
                !!busy ||
                selected.length === 0 ||
                (needServer && !server) ||
                (needConnection && !connection)
              }
              onClick={() => void create()}
            >
              Import {selected.length}{" "}
              {selected.length === 1 ? "Script" : "Scripts"}
            </button>
          </div>
        </div>
      )}
    </Modal>
  );
}
