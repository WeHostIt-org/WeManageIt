import { api } from "../../lib/api";

/** A Remote Access catalogue entry (internal/modules/remote). It names its
 * Credential, never a secret. */
export type RemoteConnection = {
  id: string;
  rdpSecurity?: RDPSecurity;
  certificate?: CertificateCheck;
  fingerprints?: string[];
  /** The host's MAC address for Wake-on-LAN, when it has one. */
  wakeMac?: string;
  source: "inventory" | "saved";
  name: string;
  folderId?: string;
  protocol: Protocol;
  environmentId: string;
  environment: string;
  host?: string;
  port: number;
  login?: string;
  workspace?: string;
  credential?: string;
  credentialName?: string;
  tags: string[];
  description?: string;
  // recording "required": every session of it is recorded, whatever the
  // recording settings say.
  recording?: "required";
  favourite: boolean;
  // jump says whether the server's agent allows jumps to hosts behind it
  // (unknown: an agent older than jumps).
  jump?: JumpState;
  /** Whether the server's agent is connected now, and when it last was.
   * Absent when not known. It says nothing of a host behind the server. */
  online?: boolean;
  lastSeen?: string;
  launchable: boolean;
  reason?: string;
  /** open: may be opened now; request: needs an approved access request;
   * closed: accessNote says why (hours, protocol). */
  access?: "open" | "request" | "closed";
  accessNote?: string;
  canRequest?: boolean;
  canBreakGlass?: boolean;
  /** When the access request that lets the person in ends. */
  grantUntil?: string;
  breakGlassActive?: boolean;
};
export type AccessRight = "connect" | "watch";
export type Protocol = "ssh" | "sftp" | "rdp" | "vnc" | "telnet" | "tcp";
export type JumpState = "allowed" | "off" | "unknown";

/** jumpNote explains why a server cannot reach hosts behind it, or is
 * empty when its agent allows jumps. */
export function jumpNote(server: string, jump: JumpState | undefined) {
  if (jump === "allowed") return "";
  if (jump === "off")
    return `${server}'s agent does not allow jumps. Turn on Jump Connections in Change Agent Options for ${server}.`;
  return `${server}'s agent does not say whether it allows jumps, as it is older than this version. Upgrade it, then turn on Jump Connections in Change Agent Options.`;
}
export type RemoteFolder = {
  id: string;
  name: string;
  parentId?: string;
  automatic?: boolean;
};
export type Catalogue = {
  folders: RemoteFolder[];
  connections: RemoteConnection[];
  manage: boolean;
};
export type ConnectionInput = {
  name: string;
  folderId: string;
  protocol: Protocol;
  environmentId: string;
  host: string;
  port: number;
  login: string;
  workspace: string;
  credential: string;
  tags: string[];
  description: string;
  recording: "" | "required";
  /** RDP only: NLA or TLS, and how the desktop's certificate is checked. */
  rdpSecurity?: RDPSecurity | "";
  certificate?: CertificateCheck | "";
  fingerprints?: string[];
  /** The host's MAC address for Wake-on-LAN, or empty. */
  wakeMac?: string;
};
export type RDPSecurity = "nla" | "tls";
export type CertificateCheck = "verify" | "pin" | "tofu" | "ignore";
export type ConnectAccess = {
  id: string;
  scope: "connection" | "folder";
  scopeId: string;
  scopeName: string;
  principal: string;
  // right: connect launches connections; watch watches their sessions and
  // replays their recordings.
  right: AccessRight;
  name: string;
  createdBy: string;
  createdAt: string;
};

export const protocols: { id: Protocol; label: string; port: number }[] = [
  { id: "ssh", label: "SSH", port: 22 },
  { id: "sftp", label: "SFTP", port: 22 },
  { id: "rdp", label: "RDP", port: 3389 },
  { id: "vnc", label: "VNC", port: 5900 },
  { id: "telnet", label: "Telnet", port: 23 },
  { id: "tcp", label: "Port Forward", port: 0 },
];

/** service says what a connection opens instead of a terminal or desktop:
 * an SFTP file browser, or a port forward (docs/REMOTE-ACCESS.md). */
export const service = (p: Protocol) =>
  p === "sftp" ? "files" : p === "tcp" ? "forward" : "";

/** forwardCommand is the CLI command that carries a port forward to a
 * local port: a browser cannot listen for a program to connect to. */
export const forwardCommand = (c: { name: string; port: number }) =>
  `wmi remote forward ${/^[A-Za-z0-9_.-]+$/.test(c.name) ? c.name : JSON.stringify(c.name)} --listen 127.0.0.1:${c.port >= 1024 ? c.port : 10000 + c.port}`;
export const protocolLabel = (p: Protocol) =>
  protocols.find((x) => x.id === p)?.label ?? p.toUpperCase();

/** The automatic folder of every agent-managed Server's connection. */
export const serversFolder = "servers";

export const loadCatalogue = () => api<Catalogue>("/remote/connections");
export const saveConnection = (input: ConnectionInput, id?: string) =>
  id
    ? api<RemoteConnection>(
        "/remote/connections/" + encodeURIComponent(id),
        "PUT",
        input,
      )
    : api<RemoteConnection>("/remote/connections", "POST", input);
export const removeConnection = (id: string) =>
  api("/remote/connections/" + encodeURIComponent(id), "DELETE");
/** wakeConnection sends a Wake-on-LAN packet for the connection's host
 * through its server's agent, and answers where it went. */
export const wakeConnection = (id: string) =>
  api<{ sent: string[] }>(
    "/remote/connections/" + encodeURIComponent(id) + "/wake",
    "POST",
  );
export const setFavourite = (id: string, on: boolean) =>
  api(
    "/remote/connections/" + encodeURIComponent(id) + "/favourite",
    on ? "PUT" : "DELETE",
  );
export const saveFolder = (
  input: { name: string; parentId: string },
  id?: string,
) =>
  id
    ? api<RemoteFolder>(
        "/remote/folders/" + encodeURIComponent(id),
        "PUT",
        input,
      )
    : api<RemoteFolder>("/remote/folders", "POST", input);
export const removeFolder = (id: string) =>
  api("/remote/folders/" + encodeURIComponent(id), "DELETE");
export const loadAccess = () => api<ConnectAccess[]>("/remote/access");
export const grantAccess = (input: {
  scope: string;
  scopeId: string;
  principal: string;
  right: AccessRight;
}) => api<{ id: string }>("/remote/access", "POST", input);
export const revokeAccess = (id: string) =>
  api("/remote/access/" + encodeURIComponent(id), "DELETE");

/** The terminal request that launches a connection: a Server terminal on
 * its own server, so the Terminal permission there is checked too. */
export const launchRequest = (c: RemoteConnection) => ({
  connectionId: c.id,
  environmentId: c.environmentId,
  target: "server" as const,
});

/** Where a connection goes, in words. */
export function targetText(c: RemoteConnection) {
  if (!c.host)
    return c.login ? `${c.login} on ${c.environment}` : c.environment;
  const port = protocols.find((p) => p.id === c.protocol)?.port;
  return `${c.host}${c.port !== port ? ":" + c.port : ""} via ${c.environment}`;
}

/** The folder ids at and below a folder, for filtering by folder. */
export function folderAndBelow(folders: RemoteFolder[], id: string) {
  const out = new Set([id]);
  let grew = true;
  while (grew) {
    grew = false;
    for (const f of folders)
      if (f.parentId && out.has(f.parentId) && !out.has(f.id)) {
        out.add(f.id);
        grew = true;
      }
  }
  return out;
}

/** The folders as a tree in display order, each with its depth. */
export function folderTree(folders: RemoteFolder[]) {
  const out: { folder: RemoteFolder; depth: number }[] = [];
  const known = new Set(folders.map((f) => f.id));
  const walk = (parent: string | undefined, depth: number) => {
    for (const f of folders)
      if (
        (f.parentId && known.has(f.parentId) ? f.parentId : undefined) ===
        parent
      ) {
        if (out.some((o) => o.folder.id === f.id) || depth > 8) continue;
        out.push({ folder: f, depth });
        walk(f.id, depth + 1);
      }
  };
  walk(undefined, 0);
  return out;
}

export type View = "all" | "favourites" | string;

/** filterConnections applies the view (all, favourites or a folder), the
 * search text (name, server, host, tags, protocol) and a tag. */
export function filterConnections(
  cat: Catalogue,
  view: View,
  query: string,
  tag: string,
) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const inFolder =
    view !== "all" && view !== "favourites"
      ? folderAndBelow(cat.folders, view)
      : null;
  return cat.connections.filter((c) => {
    if (view === "favourites" && !c.favourite) return false;
    if (inFolder && !inFolder.has(c.folderId ?? "")) return false;
    if (tag && !c.tags.includes(tag)) return false;
    const text = [
      c.name,
      c.environment,
      c.host ?? "",
      c.login ?? "",
      protocolLabel(c.protocol),
      ...c.tags,
    ]
      .join(" ")
      .toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

/** Every tag in use, sorted. */
export const allTags = (cat: Catalogue) =>
  [...new Set(cat.connections.flatMap((c) => c.tags))].sort((a, b) =>
    a.localeCompare(b),
  );

/** The link that opens the page with a connection to launch, for a new
 * browser tab. Without a handoff token from handOff, the page asks first. */
export const launchHash = (id: string, handoff = "") =>
  "#Remote%20connections?connection=" +
  encodeURIComponent(id) +
  "&open=1" +
  (handoff ? "&handoff=" + encodeURIComponent(handoff) : "");

/** The connection, whether to launch it and its handoff token, from the
 * page's link. */
export function linkedConnection(hash: string) {
  const q = new URLSearchParams(hash.split("?")[1] ?? "");
  return {
    id: q.get("connection") ?? "",
    open: q.get("open") === "1",
    handoff: q.get("handoff") ?? "",
  };
}

type HandoffStore = Pick<Storage, "getItem" | "setItem" | "removeItem"> & {
  readonly length: number;
  key(index: number): string | null;
};

const handoffPrefix = "wmi.remote.handoff.";
const handoffLife = 60_000;

/** handOff lets the tab Open in New Tab opens launch a connection without
 * asking: a single-use token, kept in this origin's storage for a minute.
 * A link from anywhere else has no token, so its page asks first. */
export function handOff(
  id: string,
  store: HandoffStore = localStorage,
  now = Date.now(),
) {
  for (let i = store.length - 1; i >= 0; i--) {
    const key = store.key(i);
    if (!key?.startsWith(handoffPrefix)) continue;
    try {
      if (now - JSON.parse(store.getItem(key) ?? "").at < handoffLife) continue;
    } catch {
      // Unreadable: removed below.
    }
    store.removeItem(key);
  }
  // getRandomValues also works where randomUUID does not (plain HTTP).
  const hex = [...crypto.getRandomValues(new Uint8Array(16))]
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
  const token = `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
  store.setItem(handoffPrefix + token, JSON.stringify({ id, at: now }));
  return token;
}

/** takeHandoff uses up a handoff token: true only once, for the
 * connection it was made for, within a minute. */
export function takeHandoff(
  token: string,
  id: string,
  store: HandoffStore = localStorage,
  now = Date.now(),
) {
  if (!/^[0-9a-f-]{36}$/.test(token)) return false;
  const key = handoffPrefix + token;
  const raw = store.getItem(key);
  store.removeItem(key);
  try {
    const v = JSON.parse(raw ?? "");
    return v.id === id && now - v.at >= 0 && now - v.at < handoffLife;
  } catch {
    return false;
  }
}

/** Tags typed as a comma-separated list. */
export const parseTags = (s: string) =>
  [
    ...new Set(
      s
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean),
    ),
  ].slice(0, 20);

/** A folder of an SFTP files session (internal/modules/remote, files.go). */
export type FileEntry = {
  name: string;
  path: string;
  dir: boolean;
  link?: boolean;
  size: number;
  mode: string;
  modified: string;
};
export type FileListing = {
  path: string;
  entries: FileEntry[];
  truncated?: boolean;
  transfer: boolean;
  limitMb: number;
  blocked: string[];
  scanned: boolean;
  readOnly: boolean;
};

const files = (terminal: string) =>
  "/remote/files/" + encodeURIComponent(terminal);
export const listFiles = (terminal: string, path = "") =>
  api<FileListing>(
    files(terminal) + (path ? "?path=" + encodeURIComponent(path) : ""),
  );
/** downloadHref is the file's download link: Core audits and, when a
 * policy asks, scans it first. */
export const downloadHref = (terminal: string, path: string) =>
  "/api" + files(terminal) + "/download?path=" + encodeURIComponent(path);
export const uploadFile = (
  terminal: string,
  path: string,
  file: Blob,
  overwrite = false,
) =>
  api<{ path: string; bytes: number; sha256: string }>(
    files(terminal) +
      "/upload?path=" +
      encodeURIComponent(path) +
      (overwrite ? "&overwrite=true" : ""),
    "PUT",
    file,
  );
export const makeFolder = (terminal: string, path: string) =>
  api(files(terminal) + "/folders", "POST", { path });

/** oddName reports a name ending in a dot or a space or holding a ":",
 * which hosts read differently: Core refuses to transfer it. */
export function oddName(name: string) {
  const base = name.slice(name.lastIndexOf("/") + 1);
  return base.includes(":") || /[. ]$/.test(base);
}

/** blockedName says whether a file name has an extension the policies
 * block, read as Core reads it (Core checks again): in lower case, cut at
 * a ":", without trailing dots and spaces, every part after a dot. */
export function blockedName(name: string, blocked: string[]) {
  let base = name.slice(name.lastIndexOf("/") + 1);
  const colon = base.indexOf(":");
  if (colon >= 0) base = base.slice(0, colon);
  base = base.replace(/[. ]+$/, "").toLowerCase();
  for (let i = base.indexOf("."); i >= 0; i = base.indexOf(".", i + 1)) {
    const ext = base.slice(i + 1);
    if (ext && blocked.includes(ext)) return true;
  }
  return false;
}

/** parentPath is the folder above a path ("/" stays "/"). */
export function parentPath(path: string) {
  const trimmed = path.replace(/\/+$/, "");
  const i = trimmed.lastIndexOf("/");
  if (i <= 0) return "/";
  return trimmed.slice(0, i);
}

/** joinPath puts a name in a folder. */
export const joinPath = (folder: string, name: string) =>
  (folder.endsWith("/") ? folder : folder + "/") + name;
