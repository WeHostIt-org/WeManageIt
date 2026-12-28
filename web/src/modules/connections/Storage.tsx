// Storage browses a workspace's object storage: the S3, Azure Blob or
// Google Cloud Storage resource a workspace admin chose, with folders by
// "/" in keys, uploads, downloads and each file's history (which run or
// person wrote it, how often it was read). Files stream through Core; the
// bucket's credentials never reach the browser.
import { useEffect, useMemo, useRef, useState } from "react";
import {
  ChevronRight,
  Download,
  FileText,
  Folder,
  HardDriveUpload,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Facts, Panel, Status, bytes } from "../../components/workspace";
import { WorkspaceTitle } from "../workspaces/WorkspaceHome";
import type { Workspace } from "../workspaces/shared";
import type { ConnectionResource } from "./Connections";
import "./connections.css";
import { HelpTip } from "../../components/HelpTip";

type Config = {
  configured: boolean;
  resourceId: string;
  resource: string;
  type: string;
  prefix: string;
  configuredBy: string;
  configuredAt: string | null;
  error?: string;
};
type StoredObject = {
  key: string;
  size: number;
  contentType: string;
  modified: string;
  writtenBy: string;
  writtenJob: string | null;
  writtenAt: string | null;
  reads: number;
};
const storageTypes = ["s3", "azure_blob", "gcs"];
const typeLabel: Record<string, string> = {
  s3: "S3",
  azure_blob: "Azure Blob",
  gcs: "Google Cloud Storage",
};
const rank = (role: string) =>
  ({ viewer: 1, operator: 2, developer: 3, admin: 4, owner: 5 })[role] ?? 0;

function Configure({
  workspace,
  config,
  onSaved,
  onClose,
}: {
  workspace: Workspace;
  config: Config;
  onSaved: (c: Config) => void;
  onClose: () => void;
}) {
  const [resources, setResources] = useState<ConnectionResource[]>([]),
    [resourceId, setResourceId] = useState(config.resourceId),
    [prefix, setPrefix] = useState(config.prefix),
    [error, setError] = useState("");
  useEffect(() => {
    api<ConnectionResource[]>(
      `/connection-resources?workspaceId=${workspace.id}`,
    )
      .then((l) =>
        setResources(
          l.filter((r) => storageTypes.includes(r.type) && r.access !== "read"),
        ),
      )
      .catch((e) => setError(message(e)));
  }, [workspace.id]);
  return (
    <Modal title="Workspace Storage" onClose={onClose}>
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          api<Config>(`/workspaces/${workspace.id}/storage`, "PUT", {
            resourceId,
            prefix,
          })
            .then(onSaved)
            .catch((e) => setError(message(e)));
        }}
      >
        <ErrorBox error={error} />
        <HelpTip doc="connections" className="muted small">
          Files are stored in a bucket of one of this workspace's resources,
          used as you.
        </HelpTip>
        <Field label="Resource">
          <select
            value={resourceId}
            required
            onChange={(e) => setResourceId(e.target.value)}
          >
            <option value="">Choose a bucket or container</option>
            {resources.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name} · {typeLabel[r.type]}
              </option>
            ))}
          </select>
        </Field>
        {resources.length === 0 && (
          <p className="muted small">
            Add an S3, Azure Blob Storage or Google Cloud Storage resource under
            Connections first.
          </p>
        )}
        <Field
          label="Prefix"
          hint="Optional folder, such as automation/platform."
        >
          <input
            value={prefix}
            maxLength={200}
            onChange={(e) => setPrefix(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={!resourceId}>
            Use This Storage
          </button>
        </div>
      </form>
    </Modal>
  );
}

export default function Storage({ workspace }: { workspace: Workspace }) {
  const [config, setConfig] = useState<Config | null>(null),
    [objects, setObjects] = useState<StoredObject[] | null>(null),
    [next, setNext] = useState(""),
    [folder, setFolder] = useState(""),
    [configuring, setConfiguring] = useState(false),
    [removing, setRemoving] = useState<StoredObject | null>(null),
    [busy, setBusy] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const base = `/workspaces/${workspace.id}/storage`;
  const role = rank(workspace.role);
  async function load(page = "") {
    try {
      const c = await api<Config>(base);
      setConfig(c);
      if (!c.configured || c.error) {
        setObjects([]);
        return;
      }
      const l = await api<{ objects: StoredObject[]; next: string }>(
        `${base}/objects?prefix=${encodeURIComponent(folder)}` +
          (page ? "&page=" + encodeURIComponent(page) : ""),
      );
      setObjects((prev) =>
        page && prev ? [...prev, ...l.objects] : l.objects,
      );
      setNext(l.next);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setObjects(null);
    void load();
  }, [workspace.id, folder]);
  // Keys under the folder, grouped into the next level of folders.
  const rows = useMemo(() => {
    const folders = new Map<string, number>();
    const files: StoredObject[] = [];
    for (const o of objects ?? []) {
      const rest = o.key.slice(folder.length);
      const slash = rest.indexOf("/");
      if (slash >= 0) {
        const name = rest.slice(0, slash + 1);
        folders.set(name, (folders.get(name) ?? 0) + 1);
      } else files.push(o);
    }
    return { folders: [...folders.entries()], files };
  }, [objects, folder]);
  async function upload(list: FileList | null) {
    if (!list?.length) return;
    setNotice("");
    try {
      for (const f of Array.from(list)) {
        setBusy(`Uploading ${f.name}…`);
        const res = await fetch(
          `/api${base}/file?key=${encodeURIComponent(folder + f.name)}`,
          {
            method: "PUT",
            credentials: "same-origin",
            headers: {
              "X-WMI-Request": "1",
              "Content-Type": f.type || "application/octet-stream",
            },
            body: f,
          },
        );
        const out = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(out.error || res.statusText);
      }
      setNotice(`Uploaded ${list.length} file${list.length === 1 ? "" : "s"}.`);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
      if (input.current) input.current.value = "";
    }
  }
  const crumbs = folder.split("/").filter(Boolean);
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Storage"
        description="Large files for runs, Flows and apps, kept in the workspace's bucket and passed on as { s3: key }."
        action={
          config?.configured &&
          !config.error &&
          role >= 2 && (
            <>
              <input
                ref={input}
                type="file"
                multiple
                hidden
                aria-label="Files to upload"
                onChange={(e) => void upload(e.target.files)}
              />
              <button onClick={() => input.current?.click()} disabled={!!busy}>
                <HardDriveUpload size={18} />
                Upload Files
              </button>
            </>
          )
        }
      />
      <ErrorBox error={error} />
      {(notice || busy) && (
        <p className="success" role="status">
          {busy || notice}
        </p>
      )}
      {config && (
        <Panel
          title="Where Files Go"
          className="cn-storage-config"
          action={
            role >= 4 && (
              <button onClick={() => setConfiguring(true)}>
                {config.configured ? "Change" : "Choose Storage"}
              </button>
            )
          }
        >
          {config.configured ? (
            <>
              <Facts
                items={[
                  ["Resource", config.resource],
                  ["Kind", typeLabel[config.type] ?? config.type],
                  [
                    "Prefix",
                    config.prefix ? (
                      <code key="p">{config.prefix}/</code>
                    ) : (
                      "The whole bucket"
                    ),
                  ],
                  [
                    "Chosen by",
                    <span key="c">
                      {config.configuredBy}
                      {config.configuredAt && (
                        <>
                          {" · "}
                          <Ago at={config.configuredAt} />
                        </>
                      )}
                    </span>,
                  ],
                ]}
              />
              {config.error && <Status tone="bad">{config.error}</Status>}
            </>
          ) : (
            <p className="muted">
              {role >= 4
                ? "Choose an S3, Azure Blob Storage or Google Cloud Storage resource for this workspace's files."
                : "A workspace admin chooses where this workspace's files go."}
            </p>
          )}
        </Panel>
      )}
      {config?.configured && !config.error && (
        <Panel title="Files" flush className="cn-storage-files">
          <nav aria-label="Folder" className="cn-folders">
            <button className="text-button" onClick={() => setFolder("")}>
              {config.resource}
            </button>
            {crumbs.map((c, i) => (
              <span key={i}>
                <ChevronRight size={14} aria-hidden="true" />
                <button
                  className="text-button"
                  onClick={() =>
                    setFolder(crumbs.slice(0, i + 1).join("/") + "/")
                  }
                >
                  {c}
                </button>
              </span>
            ))}
          </nav>
          {objects && rows.folders.length === 0 && rows.files.length === 0 ? (
            <Empty
              title={folder ? "This Folder Is Empty" : "No Files Yet"}
              action={
                role >= 2 ? (
                  <button
                    type="button"
                    onClick={() => input.current?.click()}
                    disabled={!!busy}
                  >
                    Upload Files
                  </button>
                ) : undefined
              }
            >
              {role >= 2 ? (
                <HelpTip as="span" doc="connections">
                  Upload files, or write them from a run with
                  wmi.storage.write(key, data).
                </HelpTip>
              ) : (
                "Runs and operators add files here."
              )}
            </Empty>
          ) : (
            <TableWrap className="flush">
              <table aria-label="Files" className="cn-files">
                <thead>
                  <tr>
                    <th>Name</th>
                    <th className="numeric">Size</th>
                    <th>Written By</th>
                    <th className="numeric">Reads</th>
                    <th>Changed</th>
                    <th aria-label="Actions" />
                  </tr>
                </thead>
                <tbody>
                  {rows.folders.map(([name, n]) => (
                    <tr key={name}>
                      <th scope="row">
                        <button
                          className="text-button row-link"
                          onClick={() => setFolder(folder + name)}
                        >
                          <Folder size={16} aria-hidden="true" /> {name}
                        </button>
                      </th>
                      <td colSpan={5} className="muted">
                        {n} file{n === 1 ? "" : "s"}
                      </td>
                    </tr>
                  ))}
                  {rows.files.map((o) => (
                    <tr key={o.key}>
                      <th scope="row">
                        <a
                          className="row-link"
                          href={`/api${base}/file?key=${encodeURIComponent(o.key)}`}
                          download
                        >
                          <FileText size={16} aria-hidden="true" />{" "}
                          {o.key.slice(folder.length)}
                        </a>
                        {o.contentType && (
                          <small className="muted">{o.contentType}</small>
                        )}
                      </th>
                      <td className="numeric">{bytes(o.size)}</td>
                      <td>
                        {o.writtenJob
                          ? `A run by ${o.writtenBy}`
                          : o.writtenBy || "—"}
                      </td>
                      <td className="numeric">{o.reads}</td>
                      <td>{o.modified ? <Ago at={o.modified} /> : "—"}</td>
                      <td>
                        <span className="button-row">
                          <a
                            className="icon-button"
                            aria-label={"Download " + o.key}
                            href={`/api${base}/file?key=${encodeURIComponent(o.key)}`}
                            download
                          >
                            <Download size={16} />
                          </a>
                          {role >= 3 && (
                            <button
                              className="icon-button"
                              aria-label={"Delete " + o.key}
                              onClick={() => setRemoving(o)}
                            >
                              <Trash2 size={16} />
                            </button>
                          )}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {next && (
            <div className="form-actions cn-more">
              <button onClick={() => void load(next)}>Show More</button>
            </div>
          )}
        </Panel>
      )}
      {configuring && config && (
        <Configure
          workspace={workspace}
          config={config}
          onClose={() => setConfiguring(false)}
          onSaved={() => {
            setConfiguring(false);
            setFolder("");
            void load();
          }}
        />
      )}
      {removing && (
        <Modal
          title={`Delete ${removing.key}?`}
          onClose={() => setRemoving(null)}
        >
          <p>
            The file is removed from the bucket for good. Runs that read it will
            fail.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(
                  `${base}/file?key=${encodeURIComponent(removing.key)}`,
                  "DELETE",
                )
                  .then(() => {
                    setRemoving(null);
                    void load();
                  })
                  .catch((e) => {
                    setRemoving(null);
                    setError(message(e));
                  })
              }
            >
              Delete File
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
