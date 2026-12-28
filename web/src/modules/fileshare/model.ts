// File Sharing (docs/FILE-SHARING.md): the shapes of /api/file-shares and
// pure helpers, without React or network dependencies, so model.test.ts
// runs them in Node.

import { dateTimePrefs, formatDate, formatTime } from "../../lib/datetime";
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
  connectionId?: string;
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
  connectionId?: string;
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

// sharesEmpty words the Shares list with no rows: its title names the
// chosen state, and archived says whether to offer the archived shares
// (their count is unknown to people who cannot read the summary).
export function sharesEmpty(
  state: string,
  filtered: boolean,
  archivedCount?: number,
) {
  return {
    title: filtered
      ? "No Share Matches"
      : state === "active"
        ? "No Active Shares"
        : state === "archived"
          ? "No Archived Shares"
          : "No Shares Yet",
    archived: state === "active" && !filtered && archivedCount !== 0,
  };
}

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
    label: "Read and Write",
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
  mount: "Disk or Mount",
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
    return { tone: "warn", text: "Read Only on This Server" };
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
  return formatDate(at, {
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
  zip: "Download as Zip",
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
  const day = formatDate(at, {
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
  // FTPS only.
  implicitListen?: string;
  passiveStart?: number;
  passiveEnd?: number;
  passiveHost?: string;
  allowPlain?: boolean;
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
  state: "none" | "pending" | "verified" | "failed";
  // The TXT record's name and value that prove the hostname; a public
  // proof value, not a secret.
  record?: string;
  token?: string;
  sameSite: boolean;
  check?: { txt: boolean; routing: boolean; error?: string; at: string };
  verifiedAt?: string;
  certificate?: {
    mode: string;
    state: string;
    error?: string;
    notAfter?: string;
  };
  title: string;
  helpText: string;
};

// pageHostText is the File Share hostname's status line on the Protocols
// page; null when there is no hostname. date formats a moment.
export function pageHostText(
  p: FilePage,
  date: (at: string) => string,
): { tone: Tone; text: string } | null {
  switch (p.state) {
    case "pending":
      return { tone: "warn", text: "Pending Verification" };
    case "failed":
      return { tone: "bad", text: "Verification Failed" };
    case "verified": {
      const c = p.certificate;
      const weak = c?.state === "failed" || c?.state === "unavailable";
      return {
        tone: weak ? "warn" : "good",
        text: "Verified" + (c ? " · " + certificateText(c, date) : ""),
      };
    }
    default:
      return null;
  }
}

function certificateText(
  c: NonNullable<FilePage["certificate"]>,
  date: (at: string) => string,
) {
  if (c.notAfter && (c.state === "valid" || c.state === "internal"))
    return `certificate valid until ${date(c.notAfter)}`;
  switch (c.state) {
    case "waiting":
      return "certificate pending";
    case "proxy":
      return "certificate from the proxy";
    case "unavailable":
      return "no certificate";
    default:
      return `certificate ${c.state}`;
  }
}

// sameSiteProblem says whether a save failed because the hostname is on
// the same site as Core, which the administrator may confirm.
export function sameSiteProblem(error: string) {
  return /same site as Core/i.test(error);
}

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
      text: `Listening on ${port} · Forwarding to the Active Core`,
    };
  return { tone: "good", text: `Listening on ${port} · ${sessions}` };
}

// listenProblem checks a listen address as the server does.
export function listenProblem(s: string) {
  const m = /^(\[[0-9a-fA-F:.]+\]|[0-9.]*):(\d+)$/.exec(s.trim());
  if (!m) return "Use host:port or :port, such as :2222";
  const port = Number(m[2]);
  if (port < 1 || port > 65535) return "The port must be from 1 to 65535";
  return "";
}

// ftpsText says how FTPS is doing. FTPS runs on the active Core only: a
// standby does not listen.
export function ftpsText(p: FileProtocol): { tone: Tone; text: string } {
  if (p.enabled && p.state.role === "standby")
    return { tone: "neutral", text: "Served by the Active Core" };
  return listenerText(p);
}

// passivePorts reads FTPS's passive port range, "50000–50099" (a hyphen or
// an en dash), as the server checks it: ports 1024 to 65535, at most 1000.
export function passivePorts(s: string): {
  start: number;
  end: number;
  problem: string;
} {
  const m = /^\s*(\d+)\s*[-–]\s*(\d+)\s*$/.exec(s);
  if (!m)
    return { start: 0, end: 0, problem: "Use a range, such as 50000–50099" };
  const start = Number(m[1]);
  const end = Number(m[2]);
  let problem = "";
  if (start < 1024 || end > 65535)
    problem = "Passive ports must be from 1024 to 65535";
  else if (start > end)
    problem = "The first passive port must not be above the last";
  else if (end - start + 1 > 1000) problem = "Use at most 1000 passive ports";
  return { start, end, problem };
}

// passiveRange words a passive port range for its field.
export const passiveRange = (start?: number, end?: number) =>
  `${start ?? 50000}–${end ?? 50099}`;

// ipv4Problem checks FTPS's passive address: empty, or an IPv4 address.
export function ipv4Problem(s: string) {
  const t = s.trim();
  if (!t) return "";
  const parts = t.split(".");
  if (
    parts.length !== 4 ||
    parts.some((x) => !/^\d{1,3}$/.test(x) || Number(x) > 255)
  )
    return "The passive address must be an IPv4 address";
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

// File Connections (phase F6): servers WeManageIt reaches as a client.

export type ConnectionProtocol = "sftp" | "ftps" | "webdav";
export type ConnectionOptions = {
  tls?: "explicit" | "implicit" | "";
  pinCertificate?: boolean;
  certificate?: string;
};
export type FileConnection = {
  id: string;
  name: string;
  protocol: ConnectionProtocol;
  host: string;
  port: number;
  basePath: string;
  workspaceId: string;
  credentialId: string;
  credentialName: string;
  viaEnvironmentId?: string;
  options: ConnectionOptions;
  adminSaved: boolean;
  savedBy: string;
  createdAt: string;
  updatedAt: string;
  version: number;
  lastCheck: string | null;
  lastResult: string;
  lastOk: boolean;
  usedBy: string[] | null;
  source: "connection" | "ssh-server";
};
export type FileConnectionInput = {
  name: string;
  protocol: ConnectionProtocol;
  host: string;
  port: number;
  basePath: string;
  workspaceId: string;
  credentialId: string;
  options: ConnectionOptions;
  version?: number;
};
export type ConnectionTest = {
  ok: boolean;
  message: string;
  entries: number;
  seconds: number;
};
export type RemoteEntry = {
  name: string;
  type: string;
  size: number;
  modified: string;
};
export type RemoteListing = { path: string; entries: RemoteEntry[] | null };

/** connectionProtocolLabel names a connection's protocol as the File
 * Connections table shows it: "FTPS (explicit)". */
export function connectionProtocolLabel(
  c: Pick<FileConnection, "protocol" | "options">,
) {
  if (c.protocol === "sftp") return "SFTP";
  if (c.protocol === "webdav") return "WebDAV";
  if (c.protocol === "ftps")
    return `FTPS (${c.options?.tls === "implicit" ? "implicit" : "explicit"})`;
  return String(c.protocol).toUpperCase();
}

/** defaultPort is a protocol's usual port: 22, 21 (990 with implicit
 * TLS), 443. */
export function defaultPort(protocol: ConnectionProtocol, tls?: string) {
  if (protocol === "sftp") return 22;
  if (protocol === "ftps") return tls === "implicit" ? 990 : 21;
  return 443;
}

/** credentialType is the Credential type a protocol signs in with. */
export const credentialType = (protocol: ConnectionProtocol) =>
  protocol === "sftp" ? "ssh" : "basic_auth";

const hostText = (h: string) => (h.includes(":") ? `[${h}]` : h);

/** connectionAddress words where a connection goes: WebDAV as its HTTPS
 * address, the others as host:port with the base folder beneath. */
export function connectionAddress(
  c: Pick<FileConnection, "protocol" | "host" | "port" | "basePath">,
): { address: string; folder: string } {
  const base = c.basePath && c.basePath !== "/" ? c.basePath : "";
  if (c.protocol === "webdav") {
    const port = c.port && c.port !== 443 ? `:${c.port}` : "";
    return { address: `https://${hostText(c.host)}${port}${base}`, folder: "" };
  }
  return { address: `${hostText(c.host)}:${c.port}`, folder: base };
}

/** savedByText says who saved a connection, or where an SSH Server is
 * managed. */
export function savedByText(
  c: Pick<FileConnection, "source" | "adminSaved" | "savedBy">,
) {
  if (c.source === "ssh-server") return "From Infrastructure → SSH Servers";
  if (c.adminSaved || !c.savedBy) return "Saved by an administrator";
  return `Saved by ${c.savedBy}`;
}

/** credentialText words a connection's Credential and what it signs in
 * with: "cdn-dav (password, pinned certificate)". */
export function credentialText(
  c: Pick<FileConnection, "protocol" | "credentialName" | "options">,
) {
  if (!c.credentialName) return "None";
  const parts = [c.protocol === "sftp" ? "ssh" : "password"];
  if (c.protocol !== "sftp" && c.options?.pinCertificate)
    parts.push("pinned certificate");
  return `${c.credentialName} (${parts.join(", ")})`;
}

/** usedByText lists the shares that use a connection. */
export function usedByText(usedBy: string[] | null) {
  return usedBy?.length
    ? usedBy.map((n) => `Share “${n}”`).join(" · ")
    : "Not Used";
}

/** checkTime words when a check ran: the time today, else the day. */
export function checkTime(at: string, now = new Date()) {
  const d = new Date(at);
  return d.toDateString() === now.toDateString()
    ? formatTime(d, { hour: "2-digit", minute: "2-digit" })
    : formatDate(d, { day: "numeric", month: "short" });
}

/** lastCheckText is a connection's last check as the table shows it,
 * with the server's message as its title. */
export function lastCheckText(
  c: Pick<FileConnection, "lastCheck" | "lastOk" | "lastResult">,
  now = new Date(),
): { tone: Tone; text: string; title: string } {
  if (!c.lastCheck) return { tone: "neutral", text: "Not Checked", title: "" };
  const at = checkTime(c.lastCheck, now);
  if (c.lastOk)
    return { tone: "good", text: `OK · ${at}`, title: c.lastResult };
  const word = /certificate/i.test(c.lastResult)
    ? "Certificate Changed"
    : /host key/i.test(c.lastResult)
      ? "Host Key Changed"
      : "Failed";
  return { tone: "bad", text: `${word} · ${at}`, title: c.lastResult };
}

/** testText words a connection test's result. */
export function testText(t: ConnectionTest) {
  if (!t.ok) return t.message || "Failed";
  const n = t.entries === 1 ? "1 entry" : `${t.entries} entries`;
  return `Connected · ${n} · ${t.seconds.toFixed(1)} s`;
}

/** connectionProblem checks the connection dialog before it is sent;
 * "" when it reads. */
export function connectionProblem(o: {
  name: string;
  host: string;
  port: string;
  basePath: string;
  credentialId: string;
}) {
  if (!o.name.trim()) return "Enter a name.";
  const h = o.host.trim();
  if (!h) return "Enter the host.";
  if (/[\s/]/.test(h) || /^[a-z]+:\/\//i.test(h))
    return "Enter only the host name or address, without a scheme or path.";
  const port = Number(o.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535)
    return "The port must be from 1 to 65535.";
  if (o.basePath.trim() && !o.basePath.trim().startsWith("/"))
    return "The base folder is an absolute path, such as /outbound.";
  if (!o.credentialId) return "Choose a Credential.";
  return "";
}

/** folderCrumbs splits a path into its folders, each with its own path. */
export function folderCrumbs(path: string) {
  const out = [{ label: "/", path: "/" }];
  let at = "";
  for (const part of path.split("/").filter(Boolean)) {
    at += "/" + part;
    out.push({ label: part, path: at });
  }
  return out;
}

/** joinRemote joins a folder and a name in a connection's paths. */
export const joinRemote = (folder: string, name: string) =>
  (folder.endsWith("/") ? folder : folder + "/") + name;

// Transfer Jobs (docs/FILE-SHARING.md): a job is saved as a Flow with one
// File Transfer node and its schedule, after the approved mockup
// (docs/design/file-sharing/transfer-job.html).

export type TransferMode = "copy" | "move" | "sync";
export type TransferEndKind = "share" | "connection";
export type TransferEnd = {
  kind: TransferEndKind;
  id: string;
  path: string;
  /** The share's or File Connection's name; empty when it is gone. */
  name: string;
};
export type TransferOptions = {
  include: string[];
  exclude: string[];
  newerThanDays: number;
  largerThan: number;
  overwrite: "ifNewer" | "never" | "always";
  verify: "sha256" | "size";
  mirrorDeletions: boolean;
};
export type ScheduleKind =
  "manual" | "minutes" | "hours" | "daily" | "weekly" | "cron";
export type TransferSchedule = {
  kind: ScheduleKind;
  every?: number;
  /** HH:MM, for daily and weekly. */
  time?: string;
  weekdays?: string[];
  expression?: string;
  timezone?: string;
};
export type TransferRun = {
  runId: string;
  state: string;
  startedAt: string;
  finishedAt: string | null;
  actor: string;
  copied: number;
  bytes: number;
  skipped: number;
  moved: number;
  trashed: number;
  failed: number;
  firstFailure?: string;
};
export type TransferJob = {
  id: string;
  name: string;
  workspaceId: string;
  flowId: string;
  editedInFlowBuilder: boolean;
  flowMissing?: boolean;
  mode: TransferMode;
  source: TransferEnd;
  target: TransferEnd;
  options: TransferOptions;
  schedule: TransferSchedule;
  alerters: string[] | null;
  ownerId: string;
  owner: string;
  createdAt: string;
  updatedAt: string;
  version: number;
  nextRun: string | null;
  runs: TransferRun[] | null;
};
export type TransferJobInput = {
  name: string;
  workspaceId: string;
  mode: TransferMode;
  source: Omit<TransferEnd, "name">;
  target: Omit<TransferEnd, "name">;
  options: TransferOptions;
  schedule: TransferSchedule;
  alerters: string[];
  version?: number;
};
export type TransferAction = { path: string; action: string; bytes: number };
export type TransferResult = {
  dryRun: boolean;
  copied: number;
  bytes: number;
  skipped: number;
  moved: number;
  trashed: number;
  failed: number;
  failures: { path: string; error: string }[] | null;
  actions?: TransferAction[] | null;
};

export const transferModes: {
  id: TransferMode;
  label: string;
  detail: string;
}[] = [
  { id: "copy", label: "Copy", detail: "Source stays as it is" },
  {
    id: "move",
    label: "Move",
    detail: "Source files are removed after a verified copy",
  },
  { id: "sync", label: "Sync", detail: "Make the target match the source" },
];
export const modeLabel = (m: string) =>
  transferModes.find((x) => x.id === m)?.label ?? m;

export const weekdays: [string, string, string][] = [
  ["mon", "Mon", "Monday"],
  ["tue", "Tue", "Tuesday"],
  ["wed", "Wed", "Wednesday"],
  ["thu", "Thu", "Thursday"],
  ["fri", "Fri", "Friday"],
  ["sat", "Sat", "Saturday"],
  ["sun", "Sun", "Sunday"],
];
const months = "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec".split(" ");

/** scheduleText words a job's schedule as the Transfer Jobs table shows
 * it: "Daily 06:00", "Every 30 minutes", "Weekly, Sunday 02:00". */
export function scheduleText(s: TransferSchedule) {
  const zone = s.timezone && s.timezone !== "UTC" ? ` ${s.timezone}` : "";
  switch (s.kind) {
    case "manual":
      return "Only When Run";
    case "minutes":
      return s.every === 1 ? "Every minute" : `Every ${s.every} minutes`;
    case "hours":
      return s.every === 1 ? "Every hour" : `Every ${s.every} hours`;
    case "daily":
      return `Daily ${s.time}${zone}`;
    case "weekly": {
      const one = s.weekdays?.length === 1;
      const days = weekdays
        .filter(([id]) => s.weekdays?.includes(id))
        .map(([, short, long]) => (one ? long : short));
      return `Weekly, ${days.join(", ")} ${s.time}${zone}`;
    }
    case "cron":
      return `Cron ${s.expression}${zone}`;
  }
  return String(s.kind);
}

const pad = (n: number) => String(n).padStart(2, "0");
// clock is 24-hour unless the person chose a 12-hour clock.
const clock = (d: Date) =>
  formatTime(d, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate());

/** whenText words a run's time near now: "14:30" today, "Tomorrow 06:00",
 * "Yesterday 06:00", "Sun 02:00" within a week, else "18 Nov 02:00". */
export function whenText(at: string | Date, now = new Date()) {
  const d = new Date(at);
  const days = Math.round((day(d).getTime() - day(now).getTime()) / 864e5);
  const t = clock(d);
  if (days === 0) return t;
  if (days === 1) return `Tomorrow ${t}`;
  if (days === -1) return `Yesterday ${t}`;
  if (Math.abs(days) < 7) return `${weekdays[(d.getDay() + 6) % 7][1]} ${t}`;
  if (dateTimePrefs().dateFormat !== "auto")
    return `${formatDate(d, { day: "numeric", month: "short" })} ${t}`;
  return `${d.getDate()} ${months[d.getMonth()]} ${t}`;
}

/** countText writes a count with thousands separators: "1,204". */
export const countText = (n: number) =>
  String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ",");

/** filesText counts files: "1 file", "1,204 files". */
export const filesText = (n: number) =>
  n === 1 ? "1 file" : `${countText(n)} files`;

/** transferBytes writes bytes in decimal units: "318 MB", "1.5 GB". */
export function transferBytes(n: number) {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1000 && i < units.length - 1) {
    n /= 1000;
    i++;
  }
  const v = n >= 10 || i === 0 ? Math.round(n) : +n.toFixed(1);
  return `${v} ${units[i]}`;
}

/** durationText words how long a run took: "45 s", "3 min 12 s". */
export function durationText(from: string, to: string | null) {
  if (!to) return "";
  const s = Math.max(0, Math.round((Date.parse(to) - Date.parse(from)) / 1e3));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

/** runText is a run's state as the Last Run column shows it:
 * "Done · 42 files · 318 MB", or "Failed · <first failure>". */
export function runText(r: TransferRun | undefined): {
  tone: Tone;
  text: string;
  title: string;
} {
  if (!r) return { tone: "neutral", text: "Never Run", title: "" };
  switch (r.state) {
    case "pending":
      return { tone: "neutral", text: "Queued", title: "" };
    case "running":
      return { tone: "neutral", text: "Running", title: "" };
    case "cancelled":
      return { tone: "warn", text: "Cancelled", title: "" };
    case "failed":
      return {
        tone: "bad",
        text: r.firstFailure ? `Failed · ${r.firstFailure}` : "Failed",
        title: r.firstFailure ?? "",
      };
  }
  const parts = ["Done"];
  if (r.copied || !r.failed) parts.push(filesText(r.copied));
  if (r.bytes) parts.push(transferBytes(r.bytes));
  if (r.failed)
    return {
      tone: "warn",
      text: [...parts, `${countText(r.failed)} failed`].join(" · "),
      title: r.firstFailure ?? "",
    };
  return { tone: "good", text: parts.join(" · "), title: "" };
}

/** runsLabel describes the Recent Runs dots for screen readers. */
export function runsLabel(runs: TransferRun[]) {
  const ok = runs.filter((r) => r.state === "succeeded").length;
  const bad = runs.filter((r) => r.state === "failed").length;
  const n = runs.length === 1 ? "Last run" : `Last ${runs.length} runs`;
  return `${n}: ${ok} succeeded, ${bad} failed`;
}

export const transferActionLabels: Record<string, string> = {
  copy: "Copy",
  replace: "Replace",
  move: "Move",
  trash: "Move to Trash",
};
export const transferActionLabel = (a: string) => transferActionLabels[a] ?? a;

/** splitPatterns reads a comma-separated pattern list: "*.pdf, *.xml". */
export const splitPatterns = (s: string) =>
  s
    .split(",")
    .map((p) => p.trim())
    .filter(Boolean);

/** flowLink opens a job's Flow in the Flow Builder. */
export const flowLink = (flowId: string) =>
  "#Flows?flow=" + encodeURIComponent(flowId);
/** flowRunsLink lists a job's Flow runs on the Executions page. */
export const flowRunsLink = (flowId: string) =>
  "#Executions?q=" + encodeURIComponent("resource:flow:" + flowId);

/** JobForm is the Transfer Job page's form, as typed. */
export type JobForm = {
  name: string;
  workspaceId: string;
  mode: TransferMode;
  sourceKind: TransferEndKind;
  sourceId: string;
  sourcePath: string;
  targetKind: TransferEndKind;
  targetId: string;
  targetPath: string;
  include: string;
  exclude: string;
  newerThan: string;
  /** Kept as saved: the form has no field for it. */
  largerThan: number;
  overwrite: TransferOptions["overwrite"];
  verify: TransferOptions["verify"];
  mirrorDeletions: boolean;
  runs: ScheduleKind;
  every: string;
  /** The time and its zone, as written: "06:00 Europe/London". */
  at: string;
  weekdays: string[];
  expression: string;
  timezone: string;
  alert: boolean;
  alerters: string[];
};

/** jobForm fills the form from a saved job, or with a new job's defaults
 * in the browser's time zone. */
export function jobForm(j: TransferJob | undefined, zone: string): JobForm {
  const s = j?.schedule;
  const tz = s?.timezone || zone || "UTC";
  return {
    name: j?.name ?? "",
    workspaceId: j?.workspaceId ?? "",
    mode: j?.mode ?? "copy",
    sourceKind: j?.source.kind ?? "connection",
    sourceId: j?.source.id ?? "",
    sourcePath: j?.source.path ?? "/",
    targetKind: j?.target.kind ?? "share",
    targetId: j?.target.id ?? "",
    targetPath: j?.target.path ?? "/",
    include: (j?.options.include ?? []).join(", "),
    exclude: (j?.options.exclude ?? []).join(", "),
    newerThan: j?.options.newerThanDays ? String(j.options.newerThanDays) : "",
    largerThan: j?.options.largerThan ?? 0,
    overwrite: j?.options.overwrite || "ifNewer",
    verify: j?.options.verify || "sha256",
    mirrorDeletions: j?.options.mirrorDeletions ?? false,
    runs: s?.kind ?? "daily",
    every: String(s?.every || (s?.kind === "hours" ? 1 : 30)),
    at: `${s?.time || "06:00"} ${tz}`,
    weekdays: s?.weekdays?.length ? s.weekdays : ["mon"],
    expression: s?.expression ?? "",
    timezone: tz,
    alert: !!j?.alerters?.length,
    alerters: j?.alerters ?? [],
  };
}

/** parseAt reads "06:00 Europe/London" (the zone is optional) into a time
 * and a zone; null when the time does not read. */
export function parseAt(text: string, zone: string) {
  const m = /^\s*([01]?\d|2[0-3]):([0-5]\d)(?:\s+(\S+))?\s*$/.exec(text);
  if (!m) return null;
  return { time: `${pad(Number(m[1]))}:${m[2]}`, timezone: m[3] || zone };
}

/** jobInput checks the form and makes the request body, or says what to
 * fix. */
export function jobInput(
  f: JobForm,
  version?: number,
): { input: TransferJobInput; problem?: undefined } | { problem: string } {
  const name = f.name.trim();
  if (!name) return { problem: "Enter a name." };
  if (name.length > 70)
    return { problem: "The name is at most 70 characters." };
  if (!f.workspaceId) return { problem: "Choose a workspace." };
  if (!f.sourceId) return { problem: "Choose the source." };
  if (!f.targetId) return { problem: "Choose the target." };
  for (const p of [f.sourcePath, f.targetPath])
    if (p.trim() && !p.trim().startsWith("/"))
      return { problem: "A folder is an absolute path, such as /outbound." };
  const newer = /^\s*(\d*)\s*(days?)?\s*$/i.exec(f.newerThan);
  const days = newer ? Number(newer[1] || 0) : NaN;
  if (!Number.isInteger(days) || days > 3650)
    return { problem: "Only Files Newer Than is 0 to 3650 days." };
  let schedule: TransferSchedule;
  switch (f.runs) {
    case "manual":
      schedule = { kind: "manual", timezone: f.timezone };
      break;
    case "minutes":
    case "hours": {
      const every = Number(f.every);
      const max = f.runs === "minutes" ? 59 : 23;
      if (!Number.isInteger(every) || every < 1 || every > max)
        return {
          problem: `Every N ${f.runs === "minutes" ? "Minutes" : "Hours"} is 1 to ${max}.`,
        };
      schedule = { kind: f.runs, every, timezone: f.timezone };
      break;
    }
    case "daily":
    case "weekly": {
      const at = parseAt(f.at, f.timezone);
      if (!at)
        return {
          problem: "Give the time as HH:MM, then a time zone if needed.",
        };
      if (f.runs === "weekly" && !f.weekdays.length)
        return { problem: "Choose the days to run on." };
      schedule = {
        kind: f.runs,
        time: at.time,
        timezone: at.timezone,
        ...(f.runs === "weekly" ? { weekdays: f.weekdays } : {}),
      };
      break;
    }
    case "cron":
      if (!f.expression.trim())
        return { problem: "Give a cron expression, such as 0 2 * * *." };
      schedule = {
        kind: "cron",
        expression: f.expression.trim(),
        timezone: f.timezone,
      };
      break;
    default:
      return { problem: "Choose when the job runs." };
  }
  if (f.alert && !f.alerters.length)
    return { problem: "Choose the Alerters to alert, or No Alert." };
  return {
    input: {
      name,
      workspaceId: f.workspaceId,
      mode: f.mode,
      source: {
        kind: f.sourceKind,
        id: f.sourceId,
        path: f.sourcePath.trim() || "/",
      },
      target: {
        kind: f.targetKind,
        id: f.targetId,
        path: f.targetPath.trim() || "/",
      },
      options: {
        include: splitPatterns(f.include),
        exclude: splitPatterns(f.exclude),
        newerThanDays: days,
        largerThan: f.largerThan,
        overwrite: f.overwrite,
        verify: f.verify,
        mirrorDeletions: f.mode === "sync" && f.mirrorDeletions,
      },
      schedule,
      alerters: f.alert ? f.alerters : [],
      ...(version !== undefined ? { version } : {}),
    },
  };
}

// LAN connectors (docs/FILE-SHARING.md §8): a server on the customer's
// network presents chosen shares to that network over NFS.

export type ConnectorState =
  | "off"
  | "starting"
  | "listening"
  | "option-missing"
  | "agent-too-old"
  | "port-in-use"
  | "offline"
  | "error";

export type ConnectorShare = {
  id: string;
  name: string;
  slug: string;
  server: string;
  elsewhere: boolean;
};

export type FileConnector = {
  id: string;
  environmentId: string;
  server: string;
  protocol: string;
  listen: string[];
  allowCidrs: string[];
  shares: ConnectorShare[];
  identityId: string;
  identity: string;
  enabled: boolean;
  options: { uid: number; gid: number };
  state: ConnectorState;
  stateDetail: string;
  seenAt?: string;
  version: number;
};

export type ConnectorInterface = {
  name: string;
  address: string;
  private: boolean;
};

export type ConnectorServer = {
  protocols: string[];
  interfaces: ConnectorInterface[];
  problem?: string;
};

/** connectorProtocolLabel names a connector's protocol as the table does. */
export const connectorProtocolLabel = (p: string) =>
  p === "nfs" ? "NFS v3" : p === "smb" ? "SMB 3.1.1" : p.toUpperCase();

/** connectorStateText says how a connector is doing: the status, and a
 * line under it. code is a command to show in the line, after its text. */
export function connectorStateText(
  c: Pick<FileConnector, "state" | "stateDetail" | "protocol">,
): {
  tone: Tone;
  text: string;
  sub: string;
  code: string;
} {
  const detail = c.stateDetail?.trim() ?? "";
  const out = (tone: Tone, text: string, sub = detail, code = "") => ({
    tone,
    text,
    sub,
    code,
  });
  switch (c.state) {
    case "listening":
      return out("good", "Listening");
    case "starting":
      return out("neutral", "Starting");
    case "off":
      return out("neutral", "Off");
    case "option-missing":
      return out(
        "warn",
        "Agent Option Missing",
        "Reinstall with",
        `--file-connector ${c.protocol || "nfs"}`,
      );
    case "agent-too-old":
      return out("warn", "Agent Too Old", detail || "Upgrade the agent");
    case "port-in-use":
      return out("bad", "Port in Use");
    case "offline":
      return out("warn", "Offline");
    default:
      return out("bad", "Error");
  }
}

/** listenHost is the address of a listen entry, without its port:
 * "10.0.0.5:2049" and "[fd00::1]:2049" read 10.0.0.5 and fd00::1. */
export function listenHost(l: string) {
  const s = l.trim();
  const v6 = /^\[([^\]]+)\](?::\d+)?$/.exec(s);
  if (v6) return v6[1];
  const v4 = /^([0-9.]+):\d+$/.exec(s);
  return v4 ? v4[1] : s;
}

/** listenLabel shows a connector's listen addresses, comma-separated. */
export const listenLabel = (list: string[]) => list.join(", ");

/** cidrList reads the Clients Allowed field: networks separated by commas
 * or spaces, without repeats. */
export function cidrList(s: string) {
  return [...new Set(splitList(s))];
}

/** connectorOptionText says what a server's agent allows connectors to
 * serve, as the Server choice shows it. */
export function connectorOptionText(info: ConnectorServer | null) {
  if (!info) return "checking…";
  if (info.problem) return info.problem;
  return `connector option: ${info.protocols.length ? info.protocols.join(", ") : "none"}`;
}

/** elsewhereLines says, for each share living on another server, that its
 * traffic passes through the connector's server. */
export function elsewhereLines(c: Pick<FileConnector, "server" | "shares">) {
  return c.shares
    .filter((s) => s.elsewhere)
    .map(
      (s) =>
        `${s.name} lives on ${s.server || "Core"}: its traffic passes through ${c.server}`,
    );
}

/** connectorProblem checks the Add Connector form as the server does; ""
 * when it can be saved. */
export function connectorProblem(f: {
  environmentId: string;
  listen: string[];
  allowCidrs: string;
  shares: string[];
  identityId: string;
  enabled: boolean;
}) {
  if (!f.environmentId) return "Choose a server.";
  if (f.listen.length === 0) return "Choose at least one address to listen on.";
  if (f.listen.length > 8) return "Choose at most 8 addresses to listen on.";
  const cidrs = cidrList(f.allowCidrs);
  if (cidrs.length === 0)
    return "Clients Allowed is required: the private networks NFS clients connect from.";
  const bad = addressProblem(f.allowCidrs);
  if (bad) return bad;
  if (f.enabled && (f.shares.length === 0 || !f.identityId))
    return "A connector that is turned on needs at least one share and an identity.";
  return "";
}
