import { useCallback, useEffect, useState } from "react";
import { ChevronRight, Download, File, Folder } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Status, bytes } from "../../components/workspace";
import { LoadingPlaceholder } from "../../components/Skeleton";
import type { Workspace } from "../workspaces/shared";
import { useLibrary, volumeSize, type AgentVolume } from "./library";
import { useDockerServers, type LibraryTabProps } from "./SandboxTemplates";

const blank: AgentVolume = {
  id: "",
  name: "",
  description: "",
  environmentId: "",
  environment: "",
  limitMb: 5120,
  copyTo: "",
  usedBytes: null,
  copiedAt: null,
  copyError: "",
  lastUsed: null,
  version: 0,
  updatedAt: "",
};

export function Volumes({ workspace, edit, adding, onAdded }: LibraryTabProps) {
  const { list, error, reload } = useLibrary("volumes", workspace.id);
  const [editing, setEditing] = useState<AgentVolume | null>(null),
    [browsing, setBrowsing] = useState<AgentVolume | null>(null);
  const shown = adding ? blank : editing;
  const close = () => {
    setEditing(null);
    onAdded();
  };
  return (
    <>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading volumes…" />
      ) : list.length === 0 ? (
        <Empty title="No Volumes Yet">
          <span className="help-text">
            A volume keeps files between runs, such as a checkout or an agent's
            session.
          </span>
        </Empty>
      ) : (
        <TableWrap label="Volumes">
          <table>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Holds</th>
                <th scope="col">Size</th>
                <th scope="col">Copied To</th>
                <th scope="col">Last Used</th>
                {edit && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {list.map((v) => (
                <tr key={v.id}>
                  <th scope="row" data-label="Name">
                    {v.name}
                    <small className="muted al-sub">
                      {v.environmentId
                        ? "On " + (v.environment || "a server that is gone")
                        : "On the default server"}
                    </small>
                  </th>
                  <td data-label="Holds">{v.description || "—"}</td>
                  <td data-label="Size">{volumeSize(v)}</td>
                  <td data-label="Copied To">
                    {v.copyTo ? (
                      <>
                        Storage: {v.copyTo}, after each run
                        {v.copyError ? (
                          <small className="al-sub">
                            <Status tone="bad">{v.copyError}</Status>
                          </small>
                        ) : (
                          v.copiedAt && (
                            <small className="muted al-sub">
                              Last copied <Ago at={v.copiedAt} />
                            </small>
                          )
                        )}
                      </>
                    ) : (
                      <span className="muted">Not copied</span>
                    )}
                  </td>
                  <td data-label="Last Used">
                    {v.inUse ? (
                      <Status tone="good">In Use</Status>
                    ) : v.lastUsed ? (
                      <Ago at={v.lastUsed} />
                    ) : (
                      <span className="muted">Never</span>
                    )}
                  </td>
                  {edit && (
                    <td data-label="Actions" className="row-actions">
                      <button
                        className="text-button"
                        aria-label={"Browse " + v.name}
                        onClick={() => setBrowsing(v)}
                      >
                        Browse
                      </button>
                      <button
                        className="text-button"
                        aria-label={"Edit " + v.name}
                        onClick={() => setEditing(v)}
                      >
                        Edit
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <p className="muted">
        One run uses a volume at a time; the next one waits. A run's artifacts
        folder is copied to object storage when it ends.
      </p>
      {browsing && (
        <VolumeBrowser volume={browsing} onClose={() => setBrowsing(null)} />
      )}
      {shown && (
        <VolumeForm
          key={shown.id}
          workspace={workspace}
          volume={shown}
          onClose={close}
          onSaved={() => {
            close();
            void reload();
          }}
        />
      )}
    </>
  );
}

type Entry = { name: string; dir: boolean; size: number; modified: string };

function VolumeBrowser({
  volume,
  onClose,
}: {
  volume: AgentVolume;
  onClose: () => void;
}) {
  const [path, setPath] = useState(""),
    [list, setList] = useState<Entry[] | null>(null),
    [error, setError] = useState("");
  const base = `/agent-library/volumes/${volume.id}`;
  const load = useCallback(() => {
    setList(null);
    setError("");
    api<{ entries: Entry[] }>(`${base}/files?path=${encodeURIComponent(path)}`)
      .then((r) => setList(r.entries))
      .catch((e) => setError(message(e)));
  }, [base, path]);
  useEffect(load, [load]);
  const crumbs = path.split("/").filter(Boolean);
  const join = (name: string) => (path ? path + "/" : "") + name;
  return (
    <Modal title={"Files in " + volume.name} onClose={onClose} wide>
      <nav aria-label="Folder" className="cn-folders">
        <button className="text-button" onClick={() => setPath("")}>
          {volume.name}
        </button>
        {crumbs.map((c, i) => (
          <span key={i}>
            <ChevronRight size={14} aria-hidden="true" />
            <button
              className="text-button"
              onClick={() => setPath(crumbs.slice(0, i + 1).join("/"))}
            >
              {c}
            </button>
          </span>
        ))}
      </nav>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Opening the volume…" />
      ) : list.length === 0 ? (
        <Empty title={path ? "This Folder Is Empty" : "Nothing Here Yet"}>
          <span className="help-text">
            Runs that use the volume put files here.
          </span>
        </Empty>
      ) : (
        <ul className="al-files">
          {list.map((e) => (
            <li key={e.name}>
              {e.dir ? (
                <>
                  <Folder size={16} aria-hidden="true" />
                  <button
                    className="text-button"
                    onClick={() => setPath(join(e.name))}
                  >
                    {e.name}
                  </button>
                </>
              ) : (
                <>
                  <File size={16} aria-hidden="true" />
                  <span className="al-file">{e.name}</span>
                  <span className="muted">{bytes(e.size)}</span>
                  <a
                    href={`/api${base}/file?path=${encodeURIComponent(join(e.name))}`}
                    download={e.name}
                    aria-label={"Download " + e.name}
                    title="Download"
                  >
                    <Download size={16} aria-hidden="true" />
                  </a>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
    </Modal>
  );
}

function VolumeForm({
  workspace,
  volume,
  onClose,
  onSaved,
}: {
  workspace: Workspace;
  volume: AgentVolume;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [v, setV] = useState(volume),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [deleting, setDeleting] = useState(false);
  const servers = useDockerServers();
  const set = (patch: Partial<AgentVolume>) => setV({ ...v, ...patch });
  const send = (request: Promise<unknown>) => {
    setBusy(true);
    request
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  if (deleting)
    return (
      <Modal title={"Delete " + volume.name + "?"} onClose={onClose}>
        <ErrorBox error={error} />
        <p>
          Its files are deleted from the server for good. Copies in the
          workspace's storage stay.
        </p>
        {error && (
          <p className="muted">
            If the server is gone, forget the volume here; its files stay on the
            server.
          </p>
        )}
        <div className="form-actions">
          <button onClick={() => setDeleting(false)}>Cancel</button>
          {error && (
            <button
              disabled={busy}
              onClick={() =>
                send(
                  api(`/agent-library/volumes/${volume.id}?force=1`, "DELETE"),
                )
              }
            >
              Forget It
            </button>
          )}
          <button
            className="danger"
            disabled={busy}
            onClick={() =>
              send(api("/agent-library/volumes/" + volume.id, "DELETE"))
            }
          >
            {busy ? "Deleting…" : "Delete Volume"}
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal title={volume.id ? "Edit Volume" : "New Volume"} onClose={onClose}>
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          const body = {
            name: v.name.trim(),
            description: v.description,
            environmentId: v.environmentId,
            limitMb: v.limitMb,
            copyTo: v.copyTo,
          };
          send(
            v.id
              ? api("/agent-library/volumes/" + v.id, "PUT", {
                  ...body,
                  version: v.version,
                })
              : api("/agent-library/volumes", "POST", {
                  ...body,
                  workspaceId: workspace.id,
                }),
          );
        }}
      >
        <ErrorBox error={error} />
        <Field
          label="Name"
          hint={
            volume.id
              ? "Scripts and Flows name it, so it stays."
              : "Lower case letters, digits, dots, dashes and underscores."
          }
          keepHint
        >
          <input
            value={v.name}
            required
            maxLength={63}
            disabled={!!volume.id}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field label="Holds">
          <input
            value={v.description}
            maxLength={300}
            placeholder="Agent memory and a Git checkout"
            onChange={(e) => set({ description: e.target.value })}
          />
        </Field>
        <Field
          label="Server"
          hint="The files live on this server; runs that use the volume go there."
        >
          <select
            value={v.environmentId}
            disabled={!!volume.id}
            onChange={(e) => set({ environmentId: e.target.value })}
          >
            <option value="">Default Docker Server</option>
            {v.environmentId &&
              !servers.some((s) => s.id === v.environmentId) && (
                <option value={v.environmentId}>
                  {v.environment || "A Server That Is Gone"}
                </option>
              )}
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Limit (MB)"
          hint="A run does not start while the volume holds more than this. 0 is no limit."
        >
          <input
            type="number"
            min={0}
            value={v.limitMb}
            onChange={(e) => set({ limitMb: Number(e.target.value) || 0 })}
          />
        </Field>
        <Field
          label="Copy To"
          hint="A folder of the workspace's storage that gets the files after each run; empty copies nothing."
        >
          <input
            value={v.copyTo}
            placeholder="agent-files"
            onChange={(e) => set({ copyTo: e.target.value })}
          />
        </Field>
        <div className="form-actions">
          {volume.id && (
            <button
              type="button"
              className="danger"
              onClick={() => {
                setError("");
                setDeleting(true);
              }}
            >
              Delete Volume…
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !v.name.trim()}>
            {busy ? "Saving…" : "Save Volume"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
