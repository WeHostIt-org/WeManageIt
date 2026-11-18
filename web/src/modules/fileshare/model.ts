// File Sharing (docs/FILE-SHARING.md): the shapes of /api/file-shares and
// pure helpers, without React or network dependencies, so model.test.ts
// runs them in Node.

export type Level = "read" | "upload" | "write" | "manage";
export type Source = "folder" | "mount" | "volume" | "remote";

export type Share = {
  id: string;
  name: string;
  slug: string;
  description: string;
  source: Source;
  environmentId?: string;
  server?: string;
  path: string;
  mountIdentity?: string;
  volume?: string;
  connection?: string;
  readOnly: boolean;
  allowSystem: boolean;
  quotaBytes: number | null;
  usedBytes: number;
  usedAt: string | null;
  maxFileBytes: number | null;
  protocols: string[];
  showHidden: boolean;
  anonymous: { protocols: string[]; upload: boolean };
  state: "active" | "archived";
  mountChanged: boolean;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  version: number;
  hostManagement: boolean;
  allowChanges: boolean;
  writable: boolean;
  writesUnavailable?: string;
  grants: number;
  links: number;
  manage: boolean;
  level?: Level;
};

export type ShareInput = {
  name: string;
  slug: string;
  description: string;
  source?: Source;
  environmentId?: string;
  path?: string;
  volume?: string;
  readOnly: boolean;
  allowSystem?: boolean;
  quotaBytes: number | null;
  maxFileBytes: number | null;
  protocols: string[];
  showHidden: boolean;
  anonymous?: { protocols: string[]; upload: boolean };
  version?: number;
};

export type Grant = {
  id: string;
  shareId: string;
  principal: "user" | "group" | "directory-group";
  userId?: string;
  groupId?: string;
  providerId?: string;
  directoryGroup?: string;
  level: Level;
  expiresAt: string | null;
  allowCidrs: string[];
  protocols: string[];
  note: string;
  createdBy: string;
  createdAt: string;
  name: string;
  detail: string;
  kind: string;
  members: number;
};

export type Principal = {
  principal: "user" | "group" | "directory-group";
  id: string;
  name: string;
  detail: string;
  kind: string;
};

export type Mount = {
  path: string;
  device: string;
  fsType: string;
  identity: string;
};
export type Volume = { name: string; driver: string; mountpoint: string };
export type Sources = {
  hostManagement: boolean;
  allowChanges: boolean;
  mounts: Mount[];
  volumes: Volume[];
  problems: string[];
};

export type Transfer = {
  id: number;
  at: string;
  shareId: string;
  userId?: string;
  linkId?: string;
  who: string;
  protocol: string;
  action: string;
  path: string;
  bytes: number;
  outcome: string;
  address: string;
  session: string;
  detail?: string;
};

export type Summary = {
  shares: number;
  archived: number;
  onServers: number;
  volumes: number;
  gateway: number;
  people: number;
  shareUsers: number;
  users: number;
  links: number;
  linksExpiringSoon: number;
  bytes24h: number;
  files24h: number;
  refused24h: number;
};

export const levels: { id: Level; label: string; detail: string }[] = [
  { id: "read", label: "Read", detail: "List and download" },
  {
    id: "upload",
    label: "Upload Only",
    detail: "Upload new files; sees only their own uploads",
  },
  {
    id: "write",
    label: "Read And Write",
    detail: "Also replace, rename, make folders, delete",
  },
  {
    id: "manage",
    label: "Manage",
    detail: "Also make links and grant others",
  },
];

export const levelLabel = (l: string) =>
  levels.find((x) => x.id === l)?.label ?? l;

export const sourceLabels: Record<Source, string> = {
  folder: "Folder",
  mount: "Disk Or Mount",
  volume: "Docker Volume",
  remote: "Gateway",
};

// The protocols a share can allow, in the order the mockups list them.
// Only Web works in this version; the others arrive with their servers.
export const protocols: { id: string; label: string }[] = [
  { id: "web", label: "Web" },
  { id: "sftp", label: "SFTP" },
  { id: "scp", label: "SCP" },
  { id: "webdav", label: "WebDAV" },
  { id: "ftps", label: "FTPS" },
];
export const protocolLabel = (p: string) =>
  protocols.find((x) => x.id === p)?.label ?? p.toUpperCase();
export const protocolList = (list: string[]) =>
  list.length ? list.map(protocolLabel).join(", ") : "Any";

/** slugOf proposes a share's slug from its name: lowercase letters, digits
 * and dashes, at most 63. */
export function slugOf(name: string) {
  return name
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63)
    .replace(/-+$/, "");
}

export const validSlug = (s: string) =>
  /^[a-z0-9][a-z0-9-]{0,62}$/.test(s) && !s.endsWith("-");

const units: Record<string, number> = {
  b: 1,
  k: 1e3,
  kb: 1e3,
  m: 1e6,
  mb: 1e6,
  g: 1e9,
  gb: 1e9,
  t: 1e12,
  tb: 1e12,
  kib: 2 ** 10,
  mib: 2 ** 20,
  gib: 2 ** 30,
  tib: 2 ** 40,
};

/** parseSize reads a size such as "500 GB", "20GiB" or "1048576": null for
 * empty (no limit), NaN for something it cannot read. */
export function parseSize(input: string): number | null {
  const s = input.trim().toLowerCase().replace(/,/g, "");
  if (!s) return null;
  const m = /^(\d+(?:\.\d+)?)\s*([a-z]*)$/.exec(s);
  if (!m) return NaN;
  const unit = m[2] || "b";
  if (!(unit in units)) return NaN;
  const n = Math.round(parseFloat(m[1]) * units[unit]);
  return n > 0 ? n : NaN;
}

/** sizeText writes a size back in the units people type (decimal). */
export function sizeText(n: number | null) {
  if (n === null) return "";
  for (const [u, f] of [
    ["TB", 1e12],
    ["GB", 1e9],
    ["MB", 1e6],
    ["KB", 1e3],
  ] as const)
    if (n >= f && n % (f / 100) === 0) return `${+(n / f).toFixed(2)} ${u}`;
  return String(n);
}

/** usagePercent is the share of the quota used, 0–100, or null with no
 * quota. */
export function usagePercent(s: Pick<Share, "usedBytes" | "quotaBytes">) {
  if (!s.quotaBytes) return null;
  return Math.min(100, Math.round((s.usedBytes / s.quotaBytes) * 100));
}

export type Tone = "good" | "warn" | "bad" | "neutral";

/** shareState is a share's state as the Shares list shows it. */
export function shareState(s: Share): { tone: Tone; text: string } {
  if (s.state === "archived") return { tone: "neutral", text: "Archived" };
  if (s.mountChanged) return { tone: "bad", text: "Mount Changed" };
  if (s.source !== "remote" && !s.hostManagement)
    return { tone: "bad", text: "Host Management Off" };
  const pct = usagePercent(s);
  if (pct !== null && pct >= 90) return { tone: "warn", text: `Quota ${pct}%` };
  if (s.source === "volume")
    return { tone: "warn", text: "Read Only On This Server" };
  return { tone: "good", text: "Available" };
}

/** addressProblem checks a comma-separated list of addresses or CIDR
 * ranges; "" when it reads. */
export function addressProblem(list: string) {
  for (const raw of splitList(list)) {
    const [addr, bits, extra] = raw.split("/");
    const v4 = /^(\d{1,3})(\.\d{1,3}){3}$/.test(addr);
    const v6 = addr.includes(":") && /^[0-9a-f:.]+$/i.test(addr);
    if (extra !== undefined || (!v4 && !v6))
      return `${raw} is not an address or network (such as 10.0.0.0/8)`;
    if (v4 && addr.split(".").some((o) => +o > 255))
      return `${raw} is not an IPv4 address`;
    if (bits !== undefined) {
      const max = v4 ? 32 : 128;
      if (!/^\d+$/.test(bits) || +bits > max)
        return `${raw} has a prefix length above ${max}`;
    }
  }
  return "";
}

export const splitList = (s: string) =>
  s
    .split(/[,\s]+/)
    .map((x) => x.trim())
    .filter(Boolean);

/** expiryText shows a grant's expiry: Never, or the day. */
export function expiryText(at: string | null) {
  if (!at) return "Never";
  return new Date(at).toLocaleDateString(undefined, {
    day: "numeric",
    month: "short",
    year: "numeric",
  });
}

/** soon reports an expiry within 7 days (and not past). */
export function soon(at: string | null, now = Date.now()) {
  if (!at) return false;
  const t = new Date(at).getTime();
  return t > now && t - now < 7 * 86400_000;
}

/** outcomeTone colours an Activity outcome. */
export function outcomeTone(outcome: string): Tone {
  if (outcome === "success") return "good";
  if (outcome.startsWith("refused") || outcome.startsWith("failed"))
    return "bad";
  return "warn";
}

/** outcomeText words an Activity outcome: "refused: level is Read" reads
 * "Refused · level is Read". */
export function outcomeText(outcome: string) {
  if (outcome === "success") return "Done";
  const [head, ...rest] = outcome.split(":");
  const word = head.charAt(0).toUpperCase() + head.slice(1);
  return rest.length ? `${word} · ${rest.join(":").trim()}` : word;
}

export const actionLabels: Record<string, string> = {
  upload: "Upload",
  download: "Download",
  zip: "Download As Zip",
  mkdir: "New Folder",
  rename: "Rename",
  delete: "Delete",
  signin: "Sign-In",
};
export const actionLabel = (a: string) =>
  actionLabels[a] ?? a.charAt(0).toUpperCase() + a.slice(1);

// Share Users (phase F3).

export type ShareUser = {
  id: string;
  username: string;
  displayName: string;
  email: string;
  source: "local" | "ldap" | "sso";
  providerId: string;
  provider: string;
  directoryName: string;
  state: "active" | "suspended" | "expired" | "pending";
  statusReason: string;
  expiresAt: string | null;
  selfService: boolean;
  sponsor: string;
  note: string;
  hasPassword: boolean;
  twoFactor: boolean;
  fileAccessPassword: boolean;
  sshKeys: number;
  shares: string[];
  lastUsed: string | null;
  lastProtocol: string;
  createdAt: string;
};

export type SignInProvider = {
  id: string;
  name: string;
  kind: string;
  shareUsers: boolean;
};

export type Secret = {
  id: string;
  kind: "password" | "ssh-key";
  name: string;
  keyType: string;
  fingerprint: string;
  expiresAt: string | null;
  lastUsed: string | null;
  lastIp: string;
  lastVia: string;
  createdAt: string;
  createdBy: string;
  state: "active" | "expired" | "revoked";
};

/** signsInWith words how a Share User signs in: "SSO · Google". */
export function signsInWith(u: ShareUser) {
  if (u.source === "ldap") return `LDAP · ${u.provider || "Directory"}`;
  if (u.source === "sso") return `SSO · ${u.provider || "Provider"}`;
  if (!u.hasPassword) return "SSH keys only";
  return u.twoFactor ? "Local password · two-factor" : "Local password";
}

/** protocolSecrets words what a Share User's file programs sign in with. */
export function protocolSecrets(u: ShareUser) {
  const parts: string[] = [];
  if (u.fileAccessPassword) parts.push("File access password");
  if (u.sshKeys)
    parts.push(u.sshKeys === 1 ? "1 SSH key" : `${u.sshKeys} SSH keys`);
  if (parts.length) return parts.join(", ");
  if (u.source === "ldap") return "Directory password (live)";
  if (u.source === "local" && u.hasPassword && !u.twoFactor)
    return "Account password";
  return "None";
}

/** shareUserState is a Share User's state and tone for the list. */
export function shareUserState(u: ShareUser): { tone: Tone; text: string } {
  switch (u.state) {
    case "active":
      return { tone: "good", text: "Active" };
    case "expired":
      return { tone: "neutral", text: "Suspended (Expired)" };
    case "pending":
      return { tone: "warn", text: "Pending" };
  }
  return {
    tone: "neutral",
    text: u.statusReason === "Expired" ? "Suspended (Expired)" : "Suspended",
  };
}

/** lastUsedText words a last use: "14 Nov · SFTP". */
export function lastUsedText(at: string | null, via: string) {
  if (!at) return "Never";
  const day = new Date(at).toLocaleDateString(undefined, {
    day: "numeric",
    month: "short",
  });
  return via ? `${day} · ${protocolLabel(via)}` : day;
}

/** keyProblem checks a pasted public key before it is sent. */
export function keyProblem(text: string) {
  const t = text.trim();
  if (!t) return "";
  if (t.includes("PRIVATE KEY"))
    return "That is a private key: paste the public key (the .pub file).";
  if (
    !/^(ssh-ed25519|ecdsa-sha2-nistp(256|384|521)|ssh-rsa|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/=]+( .*)?$/.test(
      t,
    )
  )
    return "Paste one public key, such as the contents of ~/.ssh/id_ed25519.pub.";
  return "";
}

// Protocols (File Sharing → Protocols).
export type HostKey = {
  algorithm: string;
  fingerprint: string;
  knownHosts: string;
  until?: string | null;
};
export type ProtocolOptions = {
  scp: boolean;
  rsaKey: boolean;
  maxConnections: number;
  maxPerAddress: number;
  idleMinutes: number;
};
export type FileProtocol = {
  protocol: string;
  enabled: boolean;
  listen: string;
  options: ProtocolOptions;
  hostKey?: HostKey;
  oldHostKey?: HostKey;
  rsaHostKey?: HostKey;
  state: {
    listening: boolean;
    address: string;
    sessions: number;
    error: string;
    role: string;
  };
  available: boolean;
  updatedAt: string;
  version: number;
};
export type FilePage = {
  path: string;
  hostname: string;
  state: string;
  title: string;
  helpText: string;
};

// listenerText says how a protocol's listener is doing, as the Protocols
// page's heading shows it.
export function listenerText(p: FileProtocol): { tone: Tone; text: string } {
  if (!p.enabled) return { tone: "neutral", text: "Off" };
  if (p.state.error) return { tone: "bad", text: p.state.error };
  if (!p.state.listening) return { tone: "warn", text: "Starting…" };
  const sessions = `${p.state.sessions} Session${p.state.sessions === 1 ? "" : "s"}`;
  const port = p.state.address.replace(/^.*:/, ":");
  if (p.state.role === "standby")
    return {
      tone: "good",
      text: `Listening On ${port} · Forwarding To The Active Core`,
    };
  return { tone: "good", text: `Listening On ${port} · ${sessions}` };
}

// listenProblem checks a listen address as the server does.
export function listenProblem(s: string) {
  const m = /^(\[[0-9a-fA-F:.]+\]|[0-9.]*):(\d+)$/.exec(s.trim());
  if (!m) return "Use host:port or :port, such as :2222";
  const port = Number(m[2]);
  if (port < 1 || port > 65535) return "The port must be from 1 to 65535";
  return "";
}

// webdavText says how WebDAV is doing, as its panel's heading shows it.
export function webdavText(p: FileProtocol): { tone: Tone; text: string } {
  if (!p.enabled) return { tone: "neutral", text: "Off" };
  if (p.state.error) return { tone: "bad", text: p.state.error };
  return { tone: "good", text: "Serving /dav/ On Core’s HTTPS Address" };
}

// Links and anonymous access (phase F5).

export type LinkState = "active" | "expired" | "revoked" | "limit" | "locked";
export type Link = {
  id: string;
  shareId: string;
  kind: "files" | "dropbox";
  path: string;
  target: "folder" | "file";
  allowUpload: boolean;
  protected: boolean;
  expiresAt: string;
  maxDownloads: number | null;
  downloads: number;
  uploads: number;
  maxUploadBytes: number | null;
  notify: boolean;
  label: string;
  message: string;
  hint: string;
  createdBy: string;
  createdByName: string;
  createdAt: string;
  revokedAt: string | null;
  lockedUntil?: string | null;
  state: LinkState;
};
export type LinkInput = {
  kind: "files" | "dropbox";
  path: string;
  allowUpload: boolean;
  password: string;
  expiresAt: string;
  maxDownloads: number | null;
  maxUploadBytes: number | null;
  notify: boolean;
  label: string;
  message: string;
};
export type LinkCreated = { link: Link; token: string; url: string };

// LinkInfo is what /s/{token}/info tells a visitor.
export type LinkInfo = {
  label: string;
  kind: "files" | "dropbox";
  target: "folder" | "file";
  name: string;
  sharedBy: string;
  expiresAt: string;
  protected: boolean;
  unlocked: boolean;
  allowUpload: boolean;
  maxUploadBytes: number | null;
  downloadsLeft: number | null;
  message: string;
  title: string;
  state: LinkState | "unavailable";
  size: number;
};

export type FileSettings = {
  anonConnMbps: number;
  anonShareMbps: number;
  anonSessions: number;
  anonActive: number;
  updatedAt: string;
};

// The protocols a share may open to the username "anonymous", read-only.
export const anonymousProtocols = ["sftp", "scp", "webdav"];

/** linkState words a link's state and colours it. */
export function linkState(state: string): { tone: Tone; text: string } {
  switch (state) {
    case "active":
      return { tone: "good", text: "Active" };
    case "expired":
      return { tone: "neutral", text: "Expired" };
    case "revoked":
      return { tone: "neutral", text: "Revoked" };
    case "limit":
      return { tone: "neutral", text: "Limit Reached" };
    case "locked":
      return { tone: "bad", text: "Locked" };
  }
  return { tone: "neutral", text: "Unavailable" };
}

/** linkKind words what a link offers, as the Links table shows it. */
export function linkKind(l: Pick<Link, "kind" | "target" | "allowUpload">) {
  if (l.kind === "dropbox") return "Drop Box";
  if (l.target === "file") return "Files (One File)";
  return l.allowUpload ? "Files + Upload" : "Files";
}

/** linkProtection says whether a password guards a link, and its upload
 * size limit. */
export function linkProtection(
  l: Pick<Link, "protected" | "maxUploadBytes" | "kind" | "allowUpload">,
) {
  const out = l.protected ? "Password" : "None";
  return l.maxUploadBytes && (l.kind === "dropbox" || l.allowUpload)
    ? `${out} · ${sizeText(l.maxUploadBytes)} per upload`
    : out;
}

/** linkUse counts a link's use: "3 of 10" downloads, and uploads when it
 * takes them. */
export function linkUse(
  l: Pick<
    Link,
    "kind" | "downloads" | "maxDownloads" | "uploads" | "allowUpload"
  >,
) {
  const uploads = l.uploads === 1 ? "1 upload" : `${l.uploads} uploads`;
  if (l.kind === "dropbox") return uploads;
  const downloads =
    l.maxDownloads !== null
      ? `${l.downloads} of ${l.maxDownloads}`
      : String(l.downloads);
  return l.allowUpload ? `${downloads} · ${uploads}` : downloads;
}

/** linkHint is how a link's address is recognised without its token. */
export const linkHint = (hint: string) => `…/s/…${hint}`;

const dayInput = (d: Date) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

/** defaultLinkExpiry is the New Link dialog's expiry: 7 days from now, as
 * a date input's value. */
export const defaultLinkExpiry = (now = new Date()) =>
  dayInput(new Date(now.getTime() + 7 * 86400_000));

/** latestLinkExpiry is the furthest day a link may last to: 365 days. */
export const latestLinkExpiry = (now = new Date()) =>
  dayInput(new Date(now.getTime() + 365 * 86400_000));

/** linkExpiryAt turns a chosen day into the end of that day, RFC 3339,
 * kept within 365 days of now. */
export function linkExpiryAt(day: string, now = new Date()) {
  const end = new Date(day + "T23:59:59").getTime();
  return new Date(Math.min(end, now.getTime() + 365 * 86400_000)).toISOString();
}

/** linkProblem checks the New Link dialog before it is sent; "" when it
 * reads. */
export function linkProblem(
  o: {
    path: string;
    expires: string;
    password: string;
    maxDownloads: string;
    maxUploadBytes: number | null;
  },
  now = new Date(),
) {
  if (!o.path.startsWith("/"))
    return "Enter the folder or file as a path in the share, such as /2026/10.";
  if (!o.expires) return "Choose when the link expires.";
  const at = new Date(o.expires + "T23:59:59").getTime();
  if (Number.isNaN(at) || at <= now.getTime())
    return "The expiry must be in the future.";
  if (o.expires > latestLinkExpiry(now))
    return "A link can last at most 365 days.";
  const bytes = new TextEncoder().encode(o.password).length;
  if (o.password && (bytes < 8 || bytes > 72))
    return "A link password is 8 to 72 characters.";
  if (o.maxDownloads.trim()) {
    const n = Number(o.maxDownloads);
    if (!Number.isInteger(n) || n < 1 || n > 1_000_000)
      return "The download limit is a whole number from 1 to 1,000,000.";
  }
  if (Number.isNaN(o.maxUploadBytes))
    return "Write the upload size limit as a number with a unit, such as 2 GB.";
  return "";
}

/** anonymousText says over which protocols a share is open anonymously. */
export function anonymousText(protocols: string[]) {
  return protocols.length
    ? `Read over ${protocols.map(protocolLabel).join(", ")}`
    : "Off";
}

/** mbpsText words a bandwidth limit; 0 is no limit. */
export const mbpsText = (n: number) => (n > 0 ? `${n} Mbit/s` : "No Limit");

/** limitProblem checks an anonymous limit field: a whole number from 0
 * to max; "" when it reads. */
export function limitProblem(value: string, max: number) {
  const n = Number(value);
  return value.trim() !== "" && Number.isInteger(n) && n >= 0 && n <= max
    ? ""
    : `Enter a whole number from 0 (no limit) to ${max}.`;
}

/** downloadsLeftText words a link's remaining downloads for its visitor. */
export function downloadsLeftText(left: number | null) {
  if (left === null) return "";
  return left === 1 ? "1 download left" : `${left} downloads left`;
}

/** attemptsText words a wrong link password and what is left. */
export function attemptsText(left: number) {
  return `That password is not right. ${left} ${left === 1 ? "attempt" : "attempts"} left before this link is locked for 15 minutes.`;
}

/** linkPageTitle is a link page's document title: "<label> · <title>". */
export const linkPageTitle = (label: string, title: string) =>
  [label, title || "File Share"].filter(Boolean).join(" · ");
