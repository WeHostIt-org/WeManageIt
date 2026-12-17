import { api } from "../../lib/api";

/** A Remote Access catalogue entry (internal/modules/remote). It names its
 * Credential, never a secret. */
export type RemoteConnection = {
  id: string;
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
  favourite: boolean;
  // jump says whether the server's agent allows jumps to hosts behind it
  // (unknown: an agent older than jumps).
  jump?: JumpState;
  launchable: boolean;
  reason?: string;
};
export type Protocol = "ssh" | "sftp" | "rdp" | "vnc" | "telnet";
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
};
export type ConnectAccess = {
  id: string;
  scope: "connection" | "folder";
  scopeId: string;
  scopeName: string;
  principal: string;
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
];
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

/** The link that opens the page with a connection launched, for a new
 * browser tab. */
export const launchHash = (id: string) =>
  "#Remote%20connections?connection=" + encodeURIComponent(id) + "&open=1";

/** The connection and whether to launch it, from the page's link. */
export function linkedConnection(hash: string) {
  const q = new URLSearchParams(hash.split("?")[1] ?? "");
  return { id: q.get("connection") ?? "", open: q.get("open") === "1" };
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
