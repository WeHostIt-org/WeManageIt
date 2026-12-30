// MacroLibraries are named sets of DuckDB macros. Scripts and models use
// one with a -- @use line.
import { lazy, Suspense, useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../../lib/api";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../../components/ui";
import { Ago, Panel } from "../../../components/workspace";
import { HelpTip } from "../../../components/HelpTip";
import { confirmAction } from "../../../components/ConfirmDialog";
import type { Workspace } from "../../workspaces/shared";

const CodeEditor = lazy(() => import("../../actions/CodeEditor"));

type Library = {
  id: string;
  name: string;
  description: string;
  script: string;
  macros: string[];
  version: number;
  updatedAt: string;
  updatedBy: string;
};

const blank = {
  id: "",
  name: "",
  description: "",
  script:
    "CREATE MACRO bucket_day(at) AS date_trunc('day', at);\n\nCREATE MACRO latest(n) AS TABLE\n  SELECT * FROM events ORDER BY at DESC LIMIT n;\n",
  version: 0,
};

export function MacroLibraries({ workspace }: { workspace: Workspace }) {
  const [list, setList] = useState<Library[] | null>(null),
    [edit, setEdit] = useState<typeof blank | null>(null),
    [error, setError] = useState(""),
    [failed, setFailed] = useState(""),
    [busy, setBusy] = useState(false);
  const develop = ["owner", "admin", "developer"].includes(workspace.role);
  const path = `/workspaces/${workspace.id}/duckdb-macros`;
  const load = () =>
    api<Library[]>(path)
      .then((l) => {
        setList(l);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [path]);
  const open = (l: typeof blank) => {
    setFailed("");
    setEdit({
      id: l.id,
      name: l.name,
      description: l.description,
      script: l.script,
      version: l.version,
    });
  };
  const save = () => {
    if (!edit) return;
    const { id, ...body } = edit;
    setBusy(true);
    api(id ? `${path}/${id}` : path, id ? "PUT" : "POST", body)
      .then(() => {
        setEdit(null);
        return load();
      })
      .catch((e) => setFailed(message(e)))
      .finally(() => setBusy(false));
  };
  const add = develop && (
    <button type="button" onClick={() => open(blank)}>
      <Plus size={18} /> New Library
    </button>
  );
  return (
    <>
      <ErrorBox error={error} />
      {list?.length === 0 && (
        <Empty title="No Macro Libraries Yet" action={add || undefined}>
          Keep DuckDB macros in a library, and use them in any DuckDB script or
          model with <code>-- @use</code> and the library's name.
        </Empty>
      )}
      {list && list.length > 0 && (
        <Panel title="Macro Libraries" action={add} flush>
          <TableWrap className="flush">
            <table aria-label="Macro libraries" className="cn-files">
              <thead>
                <tr>
                  <th>Library</th>
                  <th>Macros</th>
                  <th>Use It With</th>
                  <th>Changed</th>
                </tr>
              </thead>
              <tbody>
                {list.map((l) => (
                  <tr key={l.id}>
                    <th scope="row">
                      <button
                        className="text-button row-link"
                        onClick={() => open(l)}
                      >
                        {l.name}
                      </button>
                      {l.description && (
                        <small className="muted pl-under">
                          {l.description}
                        </small>
                      )}
                    </th>
                    <td>
                      {l.macros.map((m) => (
                        <code key={m} className="pl-lineage">
                          {m}
                        </code>
                      ))}
                    </td>
                    <td>
                      <code>-- @use {l.name}</code>
                    </td>
                    <td>
                      <Ago at={l.updatedAt} />
                      {l.updatedBy && ` by ${l.updatedBy}`}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      )}
      {edit && (
        <Modal
          title={edit.id ? edit.name : "New Macro Library"}
          onClose={() => setEdit(null)}
          wide
        >
          <form
            className="cn-form"
            onSubmit={(e) => {
              e.preventDefault();
              save();
            }}
          >
            <ErrorBox error={failed} />
            <div className="cn-row">
              <Field label="Name" hint="Small letters, digits and underscores.">
                <input
                  value={edit.name}
                  required
                  maxLength={63}
                  readOnly={!develop}
                  onChange={(e) => setEdit({ ...edit, name: e.target.value })}
                />
              </Field>
              <Field label="Description">
                <input
                  value={edit.description}
                  maxLength={500}
                  readOnly={!develop}
                  onChange={(e) =>
                    setEdit({ ...edit, description: e.target.value })
                  }
                />
              </Field>
            </div>
            <div className="pl-editor">
              <Suspense fallback={<p className="muted">Loading the editor…</p>}>
                <CodeEditor
                  key={edit.id || "new"}
                  label="Macros"
                  language="sql"
                  declarations=""
                  value={edit.script}
                  readOnly={!develop}
                  onChange={(script) =>
                    setEdit((x) => (x ? { ...x, script } : x))
                  }
                />
              </Suspense>
            </div>
            <HelpTip as="p" doc="pipelines" className="muted small">
              A library holds CREATE MACRO statements only. Runs that start
              after a change use it.
            </HelpTip>
            <div className="form-actions">
              {develop && edit.id && (
                <button
                  type="button"
                  className="danger"
                  onClick={async () => {
                    if (
                      !(await confirmAction({
                        title: `Delete Library “${edit.name}”?`,
                        body: "Scripts and models that use it fail until they no longer name it.",
                        confirmLabel: "Delete Library",
                        danger: true,
                      }))
                    )
                      return;
                    api(`${path}/${edit.id}`, "DELETE")
                      .then(() => {
                        setEdit(null);
                        return load();
                      })
                      .catch((e) => setFailed(message(e)));
                  }}
                >
                  Delete Library
                </button>
              )}
              <button type="button" onClick={() => setEdit(null)}>
                {develop ? "Cancel" : "Close"}
              </button>
              {develop && (
                <button className="primary" disabled={busy}>
                  Save Library
                </button>
              )}
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
