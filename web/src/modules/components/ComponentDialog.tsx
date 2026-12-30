// What a component is, its code and what it asks for, and the form that
// adds it to the workspace or updates the workspace's copy.
import { lazy, Suspense, useEffect, useState } from "react";
import { Download } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { Facts, Status } from "../../components/workspace";
import type { ConnectionResource } from "../connections/Connections";
import type { Workspace } from "../workspaces/shared";
import { connectionType, kindNames, type Card, type Detail } from "./shared";

const CodeEditor = lazy(() => import("../actions/CodeEditor"));

export function useDetail(workspace: string, id: string, version = "") {
  const [detail, setDetail] = useState<Detail | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    setDetail(null);
    setError("");
    api<Detail>(
      `/workspaces/${workspace}/components/${id}` +
        (version ? "?version=" + encodeURIComponent(version) : ""),
    )
      .then((d) => live && setDetail(d))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [workspace, id, version]);
  return { detail, error };
}

export function ComponentFiles({ detail }: { detail: Detail }) {
  const [name, setName] = useState(detail.files[0]?.name ?? "");
  const file = detail.files.find((f) => f.name === name) ?? detail.files[0];
  if (!file) return null;
  return (
    <div className="cc-files">
      {detail.files.length > 1 && (
        <Field label="File">
          <select value={file.name} onChange={(e) => setName(e.target.value)}>
            {detail.files.map((f) => (
              <option key={f.name}>{f.name}</option>
            ))}
          </select>
        </Field>
      )}
      <div className="pl-editor">
        <Suspense fallback={<LoadingPlaceholder label="Opening the code…" />}>
          <CodeEditor
            key={file.name}
            value={file.text}
            language={file.language}
            declarations=""
            label={"Code of " + file.name}
            onChange={() => {}}
            readOnly
          />
        </Suspense>
      </div>
    </div>
  );
}

export function ComponentDialog({
  workspace,
  card,
  canAdd,
  reviewer,
  onClose,
  onAdded,
  onRemoved,
  onOpenItem,
}: {
  workspace: Workspace;
  card: Card;
  canAdd: boolean;
  reviewer: boolean;
  onClose: () => void;
  onAdded: (name: string, updated: boolean) => void;
  onRemoved: () => void;
  onOpenItem?: (card: Card, id: string) => void;
}) {
  const { detail, error: loadError } = useDetail(workspace.id, card.id);
  const [name, setName] = useState(card.name),
    [connection, setConnection] = useState(""),
    [resources, setResources] = useState<ConnectionResource[] | null>(null),
    [replace, setReplace] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const added = detail?.added,
    base = `/workspaces/${workspace.id}/components/${card.id}`;
  const wanted =
    !added && detail?.dialect ? connectionType(detail.dialect) : "";
  useEffect(() => {
    if (!wanted || !canAdd) return;
    api<ConnectionResource[]>(
      `/connection-resources?workspaceId=${workspace.id}`,
    )
      .then((l) => {
        const fit = l.filter((r) => r.type === wanted);
        setResources(fit);
        if (fit.length === 1) setConnection("$res:" + fit[0].name);
      })
      .catch((e) => setError(message(e)));
  }, [wanted, canAdd, workspace.id]);
  const save = () => {
    if (!detail) return;
    setBusy(true);
    setError("");
    api<{ name: string }>(base + "/add", "POST", {
      name,
      version: detail.version,
      connection,
      replace,
    })
      .then((r) => onAdded(r.name, !!added))
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  const remove = async () => {
    if (
      !(await confirmAction({
        title: `Remove ${card.title}?`,
        body: "Nobody can add it from the catalog any more. Copies in workspaces stay.",
        confirmLabel: "Remove From Catalog",
        danger: true,
      }))
    )
      return;
    api(base, "DELETE")
      .then(onRemoved)
      .catch((e) => setError(message(e)));
  };
  const offer = canAdd && detail && (!added || added.update);
  return (
    <Modal title={card.title} onClose={onClose} wide>
      <form
        className="cn-form cc-form"
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <ErrorBox error={loadError || error} />
        <p className="cc-about">{card.description}</p>
        {!detail ? (
          !loadError && <LoadingPlaceholder label="Opening the component…" />
        ) : (
          <>
            <Facts
              items={[
                [
                  "Kind",
                  kindNames[detail.kind] +
                    (detail.detail && detail.kind !== "resource_type"
                      ? ", " + detail.detail
                      : ""),
                ],
                ["Version", detail.version],
                [
                  "From",
                  detail.source || `${detail.sharedBy}, ${detail.workspace}`,
                ],
                ["Asks For", detail.asks.join(", ") || "Nothing"],
              ]}
            />
            {detail.fill.length > 0 && (
              <div>
                <h3 className="cc-heading">Set After Adding</h3>
                <ul className="cc-list">
                  {detail.fill.map((f) => (
                    <li key={f}>{f}</li>
                  ))}
                </ul>
              </div>
            )}
            <ComponentFiles detail={detail} />
            {added && !added.update && (
              <p className="cc-row">
                <Status tone="good">In This Workspace</Status>
                {onOpenItem && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => onOpenItem(card, added.itemId)}
                  >
                    Open It
                  </button>
                )}
              </p>
            )}
            {offer && added && (
              <p className="muted cc-about">
                This workspace has version {added.version}. Updating keeps the
                copy's name, connections and credentials, and its earlier
                versions.
              </p>
            )}
            {offer && added?.changed && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={replace}
                  onChange={(e) => setReplace(e.target.checked)}
                />
                Replace the changes made to the copy in this workspace
              </label>
            )}
            {offer && !added && detail.kind !== "resource_type" && (
              <div className="cn-row">
                <Field label="Name in This Workspace">
                  <input
                    value={name}
                    required
                    maxLength={80}
                    onChange={(e) => setName(e.target.value)}
                  />
                </Field>
                {detail.dialect &&
                  (wanted ? (
                    <Field
                      label="Database Connection"
                      hint={
                        resources?.length === 0
                          ? "This workspace has no connection for this database yet. Make one on Connections first."
                          : undefined
                      }
                    >
                      <select
                        value={connection}
                        required
                        onChange={(e) => setConnection(e.target.value)}
                      >
                        <option value="">Choose a connection</option>
                        {resources?.map((r) => (
                          <option key={r.id} value={"$res:" + r.name}>
                            {r.name}
                          </option>
                        ))}
                      </select>
                    </Field>
                  ) : (
                    <Field
                      label="Database Connection"
                      hint="The name of the shared secret that holds it."
                    >
                      <input
                        value={connection}
                        required
                        onChange={(e) => setConnection(e.target.value)}
                      />
                    </Field>
                  ))}
              </div>
            )}
          </>
        )}
        <div className="form-actions cc-actions">
          {detail && (
            <a
              className="text-button"
              href={`/api${base}/export`}
              download
              title="The component as a source's index holds it"
            >
              <Download size={16} aria-hidden="true" /> Export
            </a>
          )}
          {reviewer && !card.source && (
            <button
              type="button"
              className="text-button danger"
              onClick={() => void remove()}
            >
              Remove From Catalog
            </button>
          )}
          <span className="cc-space" />
          <button type="button" className="secondary" onClick={onClose}>
            {offer ? "Cancel" : "Close"}
          </button>
          {offer && (
            <button
              className="primary"
              disabled={busy || (!!added?.changed && !replace)}
            >
              {added ? `Update to ${detail.version}` : "Add to Workspace"}
            </button>
          )}
        </div>
      </form>
    </Modal>
  );
}
