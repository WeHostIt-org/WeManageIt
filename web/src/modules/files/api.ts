// The Files Manager's API: one shape for both routes to a server's files,
// the agent (/environments/{id}/host/files…) and SFTP through an SSH Server
// (/ssh-servers/{id}/files…). See docs/HOSTS.md.
import {
  api,
  ChangeRefused,
  type HostEntry,
  type HostFile,
  type HostListing,
} from "../../lib/api";
import { base64Bytes } from "./paths";

export type Route =
  { kind: "agent"; environment: string } | { kind: "sftp"; server: string };

export type FileText = HostFile & { sha256: string };
export type FileSettings = {
  hostManagement: boolean;
  allowChanges: boolean;
  updatedBy: string;
};
export type SSHServer = {
  id: string;
  name: string;
  host: string;
  port: number;
  workspace: string;
  credential: string;
  credentialName: string;
  startPath: string;
  environment: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
};
export type SSHServerInput = {
  name: string;
  host: string;
  port: number;
  workspace: string;
  credential: string;
  startPath: string;
  environment: string;
};
export type Change =
  | { action: "mkdir"; path: string; mode?: string }
  | { action: "rename"; path: string; target: string; overwrite?: boolean }
  | { action: "delete"; path: string; recursive?: boolean }
  | { action: "chmod"; path: string; mode: string };

export const sameRoute = (a: Route, b: Route) =>
  a.kind === b.kind &&
  (a.kind === "agent"
    ? a.environment === (b as typeof a).environment
    : a.server === (b as typeof a).server);

const base = (r: Route) =>
  r.kind === "agent"
    ? `/environments/${encodeURIComponent(r.environment)}/host/files`
    : `/ssh-servers/${encodeURIComponent(r.server)}/files`;
const q = (path: string) => "?path=" + encodeURIComponent(path);

export const listFolder = (r: Route, path: string) =>
  api<HostListing>(base(r) + q(path));
export const readFile = (r: Route, path: string) =>
  api<FileText>(base(r) + "/content" + q(path));

/** writeFile uploads or saves a file. create refuses to replace one that
 * exists, expect refuses a save when the file changed since it was read;
 * both are answered with 409. */
export function writeFile(
  r: Route,
  path: string,
  content: Blob,
  o: { create?: boolean; expect?: string } = {},
) {
  let url = base(r) + "/content" + q(path);
  if (o.create) url += "&create=1";
  if (o.expect) url += "&expect=" + encodeURIComponent(o.expect);
  return api<{ entry: HostEntry | null }>(url, "PUT", content);
}

export const changeFile = (r: Route, c: Change) =>
  api<{ entry: HostEntry | null }>(base(r) + "/change", "POST", c);

/** Allow File Changes, for the agent route only. */
export const fileSettings = (environment: string) =>
  api<FileSettings>(
    `/environments/${encodeURIComponent(environment)}/host/files/settings`,
  );
/** Turning changes on asks to confirm it's you; api() handles that. */
export const setFileChanges = (environment: string, allowChanges: boolean) =>
  api<FileSettings>(
    `/environments/${encodeURIComponent(environment)}/host/files/settings`,
    "PUT",
    { allowChanges },
  );

/** fileBlob reads a file for download: base64 content over the agent
 * (8 MiB), the raw stream over SFTP (64 MiB). */
export async function fileBlob(r: Route, path: string): Promise<Blob> {
  if (r.kind === "agent") {
    const file = await readFile(r, path);
    return new Blob([base64Bytes(file.content)], {
      type: "application/octet-stream",
    });
  }
  const response = await fetch("/api" + base(r) + "/download" + q(path), {
    credentials: "same-origin",
  });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    if (response.status === 401)
      window.dispatchEvent(new Event("session-expired"));
    throw Object.assign(
      new Error(data.error || `Download failed (HTTP ${response.status})`),
      { status: response.status, body: data },
    );
  }
  return response.blob();
}

/** save hands a blob to the browser as a download. */
export function save(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** conflict reports a 409 from Core itself (the file exists, or changed),
 * not a freeze window asking for approval. */
export const conflict = (e: unknown) =>
  !(e instanceof ChangeRefused) &&
  (e as { status?: number } | null)?.status === 409;

export const listSSHServers = (environment?: string) =>
  api<SSHServer[]>(
    "/ssh-servers" +
      (environment ? "?environment=" + encodeURIComponent(environment) : ""),
  );
export const getSSHServer = (id: string) =>
  api<SSHServer>("/ssh-servers/" + encodeURIComponent(id));
export const saveSSHServer = (input: SSHServerInput, id?: string) =>
  id
    ? api<SSHServer>("/ssh-servers/" + encodeURIComponent(id), "PUT", input)
    : api<SSHServer>("/ssh-servers", "POST", input);
export const removeSSHServer = (id: string) =>
  api("/ssh-servers/" + encodeURIComponent(id), "DELETE");

export type Credential = { id: string; name: string; type: string };
/** sshCredentials are a workspace's connection resources of type ssh. */
export const sshCredentials = (workspace: string) =>
  api<Credential[]>(
    "/connection-resources?workspaceId=" + encodeURIComponent(workspace),
  ).then((list) => list.filter((c) => c.type === "ssh"));
