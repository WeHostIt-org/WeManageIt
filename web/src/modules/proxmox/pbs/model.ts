// Proxmox Backup Server, built into the Proxmox area: the shapes the page
// reads and the rules it shows them by. Core's operations keep the retired
// plugin's names (internal/modules/proxmox/pbshandlers.go).
import type { Tone } from "../../../components/workspace";

export type PBSServer = {
  id: string;
  name: string;
  url: string;
  tokenId: string;
  fingerprint: string;
  allowChanges: boolean;
  clusterId: string;
  viaServer: string;
  clusterStore: string;
  clusterNs: string;
  hasSecret: boolean;
  carriedFrom: "" | "plugin" | "core";
  carriedAt: string | null;
  version: number;
  checkedAt: string | null;
  checkError: string;
  polledAt: string | null;
  pollError: string;
  webhook: boolean;
  webhookAt: string | null;
  webhookEvents: number;
  webhookRejected: number;
};

export type PBSInput = {
  name: string;
  url: string;
  tokenId: string;
  tokenSecret: string;
  fingerprint: string;
  allowChanges: boolean;
  clusterId: string;
  viaServer: string;
  clusterStore: string;
  clusterNs: string;
  version?: number;
};

export type PBSHandler = {
  name: string;
  label: string;
  write: boolean;
  confirm?: string;
  dryRun?: string;
  recent?: boolean;
};

export type PBSMigration = {
  pluginInstalled: boolean;
  pluginConnections: number;
  legacyServers: number;
  waiting: number;
  servers: number;
  fromPlugin: number;
  fromCore: number;
};

export type PBSEvent = {
  id: string;
  source: string;
  type: string;
  label: string;
  key: string;
  title: string;
  message: string;
  resolve: boolean;
  outcome: string;
  at: string;
};

export type Row = Record<string, unknown>;

/** A file an operation hands over, as text or base64. */
export type PBSFile = {
  name: string;
  type: string;
  text?: string;
  base64?: string;
};

/** What an operation answers, by its shape. */
export type CallResult =
  | Row[]
  | (Row & {
      message?: string;
      text?: string;
      file?: PBSFile;
      secret?: { label: string; value: string };
    });

export const emptyInput = (): PBSInput => ({
  name: "",
  url: "",
  tokenId: "",
  tokenSecret: "",
  fingerprint: "",
  allowChanges: false,
  clusterId: "",
  viaServer: "",
  clusterStore: "",
  clusterNs: "",
});

export const inputOf = (s: PBSServer): PBSInput => ({
  name: s.name,
  url: s.url,
  tokenId: s.tokenId,
  tokenSecret: "",
  fingerprint: s.fingerprint,
  allowChanges: s.allowChanges,
  clusterId: s.clusterId,
  viaServer: s.viaServer,
  clusterStore: s.clusterStore ?? "",
  clusterNs: s.clusterNs ?? "",
  version: s.version,
});

/** inputProblem is what is wrong with a server's settings before saving,
 * as the server checks it too. was is the server as saved, when editing:
 * a new address, agent or fingerprint needs the token's secret again. */
export function inputProblem(
  i: PBSInput,
  adding: boolean,
  was?: PBSServer,
): string {
  if (!i.name.trim()) return "Enter a name.";
  if (!/^https:\/\/[^/\s]+\/?$/.test(i.url.trim()))
    return "Enter the server's HTTPS address without a path, such as https://pbs.example.org:8007.";
  if (
    !/^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+![A-Za-z0-9._-]+$/.test(i.tokenId.trim())
  )
    return "Enter the API token ID as user@realm!name.";
  if (adding && !i.tokenSecret) return "Enter the token's secret.";
  const f = i.fingerprint.replace(/:/g, "").trim();
  if (f && !/^[0-9a-fA-F]{64}$/.test(f))
    return "Enter the certificate's SHA-256 fingerprint, 64 hexadecimal digits.";
  if (f && i.viaServer)
    return "A pinned fingerprint cannot be checked through a Server's agent: clear the fingerprint or reach the server directly.";
  if (i.clusterNs.trim() && !i.clusterStore.trim())
    return "Name the datastore the namespace is in.";
  if (
    was &&
    !i.tokenSecret &&
    (i.url.trim().replace(/\/$/, "") !== was.url ||
      i.viaServer !== was.viaServer ||
      f.toLowerCase() !== was.fingerprint)
  )
    return "The address, the Server it is reached through or the fingerprint changed: enter the token's secret again.";
  return "";
}

/** stateTone colours a job, task, datastore or certificate state. */
export function stateTone(state: unknown): Tone {
  switch (String(state ?? "")) {
    case "ok":
    case "online":
    case "valid":
    case "good":
    case "active":
    case "running":
      return "good";
    case "warnings":
    case "maintenance":
    case "expiring":
    case "warn":
    case "never":
      return "warn";
    case "failed":
    case "error":
    case "expired":
    case "not mounted":
    case "bad":
      return "bad";
    case "":
      return "unknown";
  }
  return "neutral";
}

const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];

/** bytes shows a byte count in binary units. */
export function bytes(v: unknown): string {
  const n = typeof v === "number" ? v : Number(v);
  if (v === null || v === undefined || v === "" || !Number.isFinite(n))
    return "—";
  let x = n,
    i = 0;
  while (Math.abs(x) >= 1024 && i < units.length - 1) {
    x /= 1024;
    i++;
  }
  return `${i ? x.toFixed(1) : x} ${units[i]}`;
}

/** text shows any value Proxmox Backup Server sent as plain text. */
export function text(v: unknown): string {
  if (v === null || v === undefined || v === "") return "—";
  if (Array.isArray(v)) return v.map(text).join(", ");
  if (typeof v === "boolean") return v ? "Yes" : "No";
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

/** confirmFor is what a person types to confirm an operation, or "" when
 * it needs no confirmation (a read, or a dry run). It names the datastore
 * and namespace what it removes is in, and for the API console a change is
 * confirmed as "METHOD path". Core checks the same text. */
export function confirmFor(h: PBSHandler | undefined, args: Row): string {
  if (!h || !h.write) return "";
  if (h.name === "apiConsole") {
    const method = String(args.method ?? "")
      .trim()
      .toUpperCase();
    const path = String(args.path ?? "")
      .trim()
      .replace(/^\/?api2\/json/, "");
    if (method === "" || method === "GET" || path === "") return "";
    return `${method} ${path}`;
  }
  if (!h.confirm) return "";
  if (h.dryRun && args[h.dryRun] !== false) return "";
  const value = String(args[h.confirm] ?? "");
  if (value === "") return "";
  const store = String(args.store ?? "");
  const ns = String(args.ns ?? "").replace(/^\/+|\/+$/g, "");
  if (h.confirm === "store") return ns ? `${store}/${ns}` : store;
  if (h.confirm === "ns" && store) return `${store}/${value}`;
  if (store && ns) return `${value} in ${store}/${ns}`;
  if (store) return `${value} in ${store}`;
  return value;
}

/** rows reads an operation's answer as table rows. */
export const rows = (r: unknown): Row[] =>
  Array.isArray(r) ? (r as Row[]) : [];

/** migrationNote says what waits to be carried over, or "". */
export function migrationNote(m: PBSMigration | null): string {
  if (!m || m.waiting === 0) return "";
  const what = [
    m.pluginConnections && "the Proxmox Backup Server plugin's connections",
    m.legacyServers && "servers saved before the plugin",
  ]
    .filter(Boolean)
    .join(" and ");
  return `${m.waiting} backup server${m.waiting === 1 ? " waits" : "s wait"} to be carried over from ${what}. Nothing is deleted; each keeps its ID.`;
}

/** pluginNote says the plugin can go once everything was carried over. */
export function pluginNote(m: PBSMigration | null): string {
  if (!m || !m.pluginInstalled || m.waiting > 0) return "";
  return "Everything the Proxmox Backup Server plugin had is built in now. Remove the plugin under Integrations, Marketplace when you are ready; its Flows, triggers, alerts and webhook address keep working.";
}

/** download saves a file an operation handed over. */
export function download(f: PBSFile) {
  const blob = f.base64
    ? new Blob([Uint8Array.from(atob(f.base64), (c) => c.charCodeAt(0))], {
        type: f.type,
      })
    : new Blob([f.text ?? ""], { type: f.type });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = f.name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
