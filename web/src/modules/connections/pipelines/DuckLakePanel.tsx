// DuckLakePanel shows where a workspace keeps its DuckLake tables: Parquet
// files in its storage, with their catalog in its data tables database.
import { useEffect, useState } from "react";
import { api, message } from "../../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../../components/ui";
import { Facts, Panel, bytes } from "../../../components/workspace";
import { HelpTip } from "../../../components/HelpTip";
import { confirmAction } from "../../../components/ConfirmDialog";
import type { Workspace } from "../../workspaces/shared";

type Lake = {
  configured: boolean;
  folder: string;
  schema: string;
  ready: boolean;
  bytes: number;
  tables: {
    name: string;
    rows: number;
    files: number;
    bytes: number;
    columns: number;
  }[];
  error?: string;
};

export function DuckLakePanel({ workspace }: { workspace: Workspace }) {
  const [lake, setLake] = useState<Lake | null>(null),
    [edit, setEdit] = useState<{ folder: string; schema: string } | null>(null),
    [error, setError] = useState(""),
    [failed, setFailed] = useState("");
  const path = `/workspaces/${workspace.id}/ducklake`;
  const admin = ["owner", "admin"].includes(workspace.role);
  useEffect(() => {
    api<Lake>(path)
      .then(setLake)
      .catch((e) => setError(message(e)));
  }, [path]);
  if (!lake) return <ErrorBox error={error} />;
  const change = () => {
    setFailed("");
    setEdit({ folder: lake.folder, schema: lake.schema });
  };
  return (
    <Panel
      title="DuckLake"
      className="cn-storage-files"
      action={
        admin && (
          <button onClick={change} disabled={!lake.configured && !lake.ready}>
            {lake.configured ? "Change" : "Turn On DuckLake"}
          </button>
        )
      }
    >
      <ErrorBox error={error || lake.error || ""} />
      <HelpTip as="p" doc="pipelines" className="muted">
        Tables kept as Parquet files in the workspace's storage, with their
        catalog in its data tables database.
      </HelpTip>
      {!lake.configured ? (
        <p className="muted">
          {lake.ready
            ? "Not in use. DuckDB models named lake.… need it."
            : "Choose the workspace's storage and its data tables first."}
        </p>
      ) : (
        <>
          <Facts
            items={[
              ["Schema", <code key="s">{lake.schema}</code>],
              ["Files", `Storage: ${lake.folder}, ${bytes(lake.bytes)}`],
            ]}
          />
          {lake.tables.length > 0 && (
            <TableWrap>
              <table aria-label="DuckLake tables" className="cn-files">
                <thead>
                  <tr>
                    <th>Table</th>
                    <th className="numeric">Rows</th>
                    <th className="numeric">Columns</th>
                    <th className="numeric">Files</th>
                    <th className="numeric">Size</th>
                  </tr>
                </thead>
                <tbody>
                  {lake.tables.map((t) => (
                    <tr key={t.name}>
                      <th scope="row">
                        <code>lake.{t.name}</code>
                      </th>
                      <td className="numeric">{t.rows.toLocaleString()}</td>
                      <td className="numeric">{t.columns}</td>
                      <td className="numeric">{t.files}</td>
                      <td className="numeric">{bytes(t.bytes)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </>
      )}
      {edit && (
        <Modal title="DuckLake" onClose={() => setEdit(null)}>
          <form
            className="cn-form"
            onSubmit={(e) => {
              e.preventDefault();
              api<Lake>(path, "PUT", edit)
                .then((l) => {
                  setLake(l);
                  setEdit(null);
                })
                .catch((x) => setFailed(message(x)));
            }}
          >
            <ErrorBox error={failed} />
            <Field label="Folder in Storage" hint="Holds the tables' files.">
              <input
                value={edit.folder}
                required
                onChange={(e) => setEdit({ ...edit, folder: e.target.value })}
              />
            </Field>
            <Field
              label="Catalog Schema"
              hint="A schema of its own in the data tables database."
            >
              <input
                value={edit.schema}
                required
                onChange={(e) => setEdit({ ...edit, schema: e.target.value })}
              />
            </Field>
            <div className="form-actions">
              {lake.configured && (
                <button
                  type="button"
                  className="danger"
                  onClick={async () => {
                    if (
                      !(await confirmAction({
                        title: "Turn Off DuckLake?",
                        body: "Models named lake.… stop building. The files and their catalog stay.",
                        confirmLabel: "Turn Off",
                        danger: true,
                      }))
                    )
                      return;
                    api<Lake>(path, "DELETE")
                      .then((l) => {
                        setLake(l);
                        setEdit(null);
                      })
                      .catch((x) => setFailed(message(x)));
                  }}
                >
                  Turn Off
                </button>
              )}
              <button type="button" onClick={() => setEdit(null)}>
                Cancel
              </button>
              <button className="primary">Save</button>
            </div>
          </form>
        </Modal>
      )}
    </Panel>
  );
}
