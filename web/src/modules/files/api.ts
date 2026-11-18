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

type Upload = { id: string; path: string; size: number; received: number };
const piece = 8 << 20;
const pause = (ms: number) => new Promise((done) => setTimeout(done, ms));

/** uploadFile uploads a file. Over the agent it is sent in 8 MiB pieces
 * through the server's file channel, with no size limit: a piece that
 * fails is sent again, and starting the same upload again (as the same
 * user, within a day) continues where it stopped. Agents that predate the
 * channel, and SFTP, take the file in one piece (64 MiB). create refuses
 * to replace a file (409). */
export async function uploadFile(
  r: Route,
  path: string,
  file: File,
  o: { create?: boolean; signal?: AbortSignal } = {},
) {
  if (r.kind !== "agent") return writeFile(r, path, file, o);
  let up: Upload;
  try {
    up = await api<Upload>(base(r) + "/uploads", "POST", {
      path,
      size: file.size,
      create: !!o.create,
    });
  } catch (e) {
    if ((e as { status?: number }).status === 501)
      return writeFile(r, path, file, o);
    throw e;
  }
  const at = base(r) + "/uploads/" + encodeURIComponent(up.id);
  // Cancelled, or given up on: remove the part from the server now rather
  // than leaving it for a day. Best effort; the server sweeps it anyway.
  const abandon = (e: unknown) => {
    api(at, "DELETE").catch(() => undefined);
    throw e;
  };
  let received = up.received,
    failures = 0;
  while (received < file.size) {
    if (o.signal?.aborted) abandon(o.signal.reason);
    try {
      const next = await api<Upload>(
        `${at}?offset=${received}`,
        "PATCH",
        file.slice(received, received + piece),
      );
      received = next.received;
      failures = 0;
    } catch (e) {
      const err = e as { status?: number; body?: { received?: number } };
      if (err.status === 409 && typeof err.body?.received === "number") {
        received = err.body.received;
        continue;
      }
      // A network drop or a server error: send the piece again, a few times.
      if ((err.status === undefined || err.status >= 500) && ++failures <= 3) {
        await pause(1000 * failures);
        continue;
      }
      abandon(e);
    }
  }
  return api<{ entry: HostEntry | null }>(at + "/commit", "POST", {});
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

/** downloadURL is a file's download: over the agent through its file
 * channel (any size; 8 MiB on agents that predate it), over SFTP up to
 * 64 MiB. */
export const downloadURL = (r: Route, path: string) =>
  "/api" + base(r) + "/download" + q(path);

/** fileBlob reads a file for download into memory. */
export async function fileBlob(r: Route, path: string): Promise<Blob> {
  const response = await fetch(downloadURL(r, path), {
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

/** saveLink lets the browser download a file itself, streaming it to
 * disk, for files too large to hold in memory. */
export function saveLink(url: string, name: string) {
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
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
