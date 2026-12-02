// The File Share page's API (/files-api/…) and its uploads.
import { requestIdOf } from "../lib/api";

export type Caps = {
  list: boolean;
  download: boolean;
  create: boolean;
  modify: boolean;
  manage: boolean;
  ownOnly: boolean;
};
export type PortalShare = {
  slug: string;
  name: string;
  description: string;
  level: string;
  caps: Caps;
  expires: string | null;
  usedBytes: number;
  quotaBytes: number | null;
  protocols: string[];
  unavailable?: string;
  uploadedToday: number;
};
export type Me = {
  user: { id: string; username: string; displayName: string; kind: string };
  shares: PortalShare[];
  title: string;
  helpText: string;
  manage: boolean;
  // connect says how each file program reaches this server (phase F4).
  connect?: Connect[];
};
// Connect is one file program on My Access: where it listens and what to
// compare on first connect. available false says why in note.
export type Connect = {
  protocol: string;
  label: string;
  available: boolean;
  host: string;
  port: number;
  url: string;
  fingerprint: string;
  command: string;
  note: string;
};
export type Entry = {
  name: string;
  type: "file" | "directory" | "symlink" | "other";
  size: number;
  modified: string;
};
export type Listing = { path: string; entries: Entry[]; share: PortalShare };

export class Failure extends Error {
  /** requestId names the refused request, when Core sent one. */
  requestId?: string;
  constructor(
    message: string,
    readonly status: number,
    readonly body: Record<string, unknown>,
    headers?: { get(name: string): string | null },
  ) {
    super(message);
    if (headers) this.requestId = requestIdOf(body, headers);
  }
}

export async function call<T>(
  path: string,
  method = "GET",
  body?: unknown,
  root = "/files-api",
): Promise<T> {
  const raw = body instanceof Blob;
  const r = await fetch(root + path, {
    method,
    credentials: "same-origin",
    headers: {
      "Content-Type": raw ? "application/octet-stream" : "application/json",
      "X-WMI-Request": "1",
    },
    body: body === undefined ? undefined : raw ? body : JSON.stringify(body),
  });
  const data = await r.json().catch(() => ({
    error: `The server returned an unreadable response (HTTP ${r.status})`,
  }));
  if (!r.ok)
    throw new Failure(
      (data as { error?: string }).error || "Request failed",
      r.status,
      data,
      r.headers,
    );
  return data as T;
}

export const shareURL = (slug: string, op: string, path: string) =>
  `/files-api/shares/${encodeURIComponent(slug)}/${op}?path=${encodeURIComponent(path)}`;

const piece = 8 << 20;
const pause = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** upload sends a file to a share in 8 MiB pieces, resuming after a
 * dropped connection; replace replaces an existing file (409 otherwise). */
export async function upload(
  slug: string,
  path: string,
  file: File,
  o: {
    replace?: boolean;
    signal?: AbortSignal;
    progress?: (sent: number) => void;
  } = {},
) {
  return send(
    "/files-api",
    `/shares/${encodeURIComponent(slug)}/uploads`,
    { path, size: file.size, replace: !!o.replace },
    file,
    o,
    {},
    true,
  );
}

/** linkUpload sends a file through a public link (/s/<token>/uploads) the
 * same way; name is who uploaded it, as they typed it. A link names a
 * file that exists "name (2)" itself, and cannot cancel an upload on the
 * server: an unfinished one is resumed when the same file is sent again. */
export function linkUpload(
  token: string,
  path: string,
  file: File,
  o: {
    name?: string;
    signal?: AbortSignal;
    progress?: (sent: number) => void;
  } = {},
) {
  return send(
    "/s/" + encodeURIComponent(token),
    "/uploads",
    { path, size: file.size },
    file,
    o,
    o.name ? { name: o.name } : {},
    false,
  );
}

async function send(
  root: string,
  start: string,
  body: Record<string, unknown>,
  file: File,
  o: { signal?: AbortSignal; progress?: (sent: number) => void },
  commit: Record<string, unknown>,
  cancellable: boolean,
) {
  let up = await call<{ id: string; received: number }>(
    start,
    "POST",
    body,
    root,
  );
  const at = "/uploads/" + encodeURIComponent(up.id);
  const drop = async () => {
    if (cancellable) await call(at, "DELETE", undefined, root).catch(() => 0);
  };
  let received = up.received,
    failures = 0;
  o.progress?.(received);
  while (received < file.size) {
    if (o.signal?.aborted) {
      await drop();
      throw new Failure("Cancelled", 0, {});
    }
    try {
      up = await call(
        `${at}?offset=${received}`,
        "PATCH",
        file.slice(received, received + piece),
        root,
      );
      received = up.received;
      failures = 0;
      o.progress?.(received);
    } catch (e) {
      const f = e as Failure;
      if (f.status === 409 && typeof f.body?.received === "number") {
        received = f.body.received as number;
        continue;
      }
      if ((!f.status || f.status >= 500) && ++failures <= 3) {
        await pause(1000 * failures);
        continue;
      }
      await drop();
      throw e;
    }
  }
  return call<Entry>(at + "/commit", "POST", commit, root);
}

/** keepBoth names a copy beside an existing file: "a.txt" → "a (1).txt". */
export function keepBoth(name: string, taken: Set<string>) {
  const dot = name.lastIndexOf(".");
  const stem = dot > 0 ? name.slice(0, dot) : name,
    ext = dot > 0 ? name.slice(dot) : "";
  for (let i = 1; ; i++) {
    const next = `${stem} (${i})${ext}`;
    if (!taken.has(next)) return next;
  }
}

/** route reads /files/<slug>/<path…> from the address. */
export function route(pathname = location.pathname) {
  const rest = pathname.replace(/^\/files\/?/, "");
  if (!rest) return { slug: "", path: "/" };
  const [slug, ...parts] = rest.split("/");
  let path = "/" + parts.filter(Boolean).join("/");
  try {
    path = decodeURIComponent(path);
  } catch {
    /* A malformed address opens the share's top folder. */
    path = "/";
  }
  return { slug: decodeURIComponent(slug), path };
}

export const routeURL = (slug: string, path = "/") =>
  slug
    ? "/files/" +
      encodeURIComponent(slug) +
      "/" +
      path.split("/").filter(Boolean).map(encodeURIComponent).join("/") +
      (path === "/" ? "" : "/")
    : "/files/";
