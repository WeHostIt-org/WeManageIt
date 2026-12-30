// Where community components come from. Administrators add sources by the
// address of their index (docs/COMPONENT-CATALOG.md).
import { useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { Ago, Status } from "../../components/workspace";
import { builtinSource, type Source } from "./shared";

export function Sources({
  sources,
  onChanged,
  onClose,
}: {
  sources: Source[];
  onChanged: () => void;
  onClose: () => void;
}) {
  const [list, setList] = useState(sources),
    [name, setName] = useState(""),
    [url, setUrl] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const send = (path: string, method: string, body?: object) => {
    setBusy(true);
    setError("");
    return api<Source[]>("/component-sources" + path, method, body)
      .then((l) => {
        setList(l);
        onChanged();
        return true;
      })
      .catch((e) => {
        setError(message(e));
        return false;
      })
      .finally(() => setBusy(false));
  };
  const remove = async (s: Source) => {
    if (
      await confirmAction({
        title: `Remove ${s.name}?`,
        body: "Its components leave the catalog. Copies in workspaces stay.",
        confirmLabel: "Remove Source",
        danger: true,
      })
    )
      await send("/" + s.id, "DELETE");
  };
  return (
    <Modal title="Community Sources" onClose={onClose} wide>
      <div className="cn-form cc-form">
        <ErrorBox error={error} />
        <TableWrap label="Community Sources">
          <table>
            <thead>
              <tr>
                <th>Source</th>
                <th>Components</th>
                <th>Read</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.id}>
                  <td data-label="Source">
                    <strong>{s.name}</strong>
                    {s.url && (
                      <small className="pl-under cc-url">{s.url}</small>
                    )}
                  </td>
                  <td data-label="Components">{s.components}</td>
                  <td data-label="Read">
                    {s.id === builtinSource ? (
                      <span className="muted">With each release</span>
                    ) : (
                      <>
                        {s.fetchedAt && <Ago at={s.fetchedAt} />}
                        {s.error && (
                          <small className="pl-under">
                            <Status tone="bad">{s.error}</Status>
                          </small>
                        )}
                      </>
                    )}
                  </td>
                  <td data-label="Actions" className="row-actions">
                    {s.id !== builtinSource && (
                      <>
                        <button
                          className="text-button"
                          aria-label={"Read Again: " + s.name}
                          disabled={busy}
                          onClick={() => void send(`/${s.id}/refresh`, "POST")}
                        >
                          Read Again
                        </button>
                        <button
                          className="text-button danger"
                          aria-label={"Remove " + s.name}
                          disabled={busy}
                          onClick={() => void remove(s)}
                        >
                          Remove
                        </button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        <form
          className="cn-form cc-form"
          onSubmit={(e) => {
            e.preventDefault();
            void send("", "POST", { name, url }).then((ok) => {
              if (!ok) return;
              setName("");
              setUrl("");
            });
          }}
        >
          <h3 className="cc-heading">Add a Source</h3>
          <p className="muted cc-about">
            Only add a source you trust. Its components are not reviewed here;
            whoever adds one sees its code first.
          </p>
          <div className="cn-row">
            <Field label="Name">
              <input
                value={name}
                required
                maxLength={60}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field
              label="Index Address"
              helpDoc="component-catalog"
              hint="The public https address of the source's index file."
            >
              <input
                type="url"
                value={url}
                required
                placeholder="https://example.com/components/index.json"
                onChange={(e) => setUrl(e.target.value)}
              />
            </Field>
          </div>
          <div className="form-actions">
            <button type="button" className="secondary" onClick={onClose}>
              Close
            </button>
            <button className="primary" disabled={busy}>
              Add Source
            </button>
          </div>
        </form>
      </div>
    </Modal>
  );
}
