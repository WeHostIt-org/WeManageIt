// Types and pure helpers of CrowdSec hub and configuration management
// (internal/modules/crowdsec/manage.go and backups.go), used by Manage.tsx.

export type HubEntry = {
  kind: string;
  name: string;
  description?: string;
  installed: boolean;
  localVersion?: string;
  latestVersion?: string;
  upToDate: boolean;
  tainted?: boolean;
  local?: boolean;
};

export type ConfigFile = {
  path: string;
  class: string;
  content?: string;
  masked?: number;
  own?: boolean;
  error?: string;
};

export type Health = {
  running: boolean;
  lapi: "ok" | "failed" | "unknown";
  capi: "ok" | "failed" | "unknown";
  bouncers: { name: string; lastPull?: string }[];
  message?: string;
  at: string;
};

export type CrowdSecConfig = {
  state: string;
  message?: string;
  mode?: string;
  version?: string;
  stateHash: string;
  /** engine is where CrowdSec runs: host, or container:<id>. */
  engine?: string;
  /** recovered says what the agent put back from a change left unfinished;
   * applying that a change is still running there. */
  recovered?: string;
  applying?: boolean;
  catalog: HubEntry[];
  files: ConfigFile[];
  fileHashes: Record<string, string>;
  appsec: { listening: string[]; rules: number; configs: number };
  remediation: {
    profilesCaptcha: boolean;
    bouncers: {
      name: string;
      type?: string;
      captcha: string;
      appsec?: boolean;
    }[];
  };
  health: Health;
  truncated?: boolean;
};

export type Hold = {
  kind: string;
  name: string;
  reason: string;
  heldBy: string;
  heldAt: string;
  expiresAt: string;
};

export type Finding = { level: "info" | "warning" | "critical"; text: string };

export type ConfigView = {
  config: CrowdSecConfig;
  holds: Hold[];
  findings: Finding[];
};

export type HubOp = {
  action: "install" | "upgrade" | "remove";
  kind: string;
  name: string;
};

export type DiffLine = { op: " " | "+" | "-"; text: string };

export type Plan = {
  id: string;
  serverId: string;
  serverName: string;
  kind: "hub" | "template" | "restore";
  label: string;
  hash: string;
  items: {
    action: string;
    kind: string;
    name: string;
    description?: string;
    version?: string;
    tainted?: boolean;
    dependency?: boolean;
    note?: string;
  }[];
  files: {
    path: string;
    change: "add" | "change" | "remove" | "keep";
    sensitive?: boolean;
    diff?: DiffLine[];
  }[];
  effects: string[];
  warnings: string[];
  tainted: string[];
  reload: string;
  database: boolean;
  /** Bouncers and machines a database restore brings back with their old
   * keys, and whether the plan removes them again. */
  returning: string[];
  removeReturning: boolean;
  backupId?: string;
  /** databaseTarget is the PostgreSQL database a restore writes into;
   * allowSuperuser that it runs even when CrowdSec's role is a superuser. */
  databaseTarget?: string;
  allowSuperuser?: boolean;
  engine: string;
  state: string;
  expiresAt: string;
  approval: boolean;
  changeKind: string;
};

export type Backup = {
  id: string;
  reason: "scheduled" | "manual" | "before-change";
  files: number;
  size: number;
  includes: {
    database?: boolean;
    databaseNote?: string;
    lists?: string[];
    hub?: number;
  };
  manifest: {
    path: string;
    class: string;
    size: number;
    sensitive?: boolean;
  }[];
  note: string;
  createdBy: string;
  createdAt: string;
  /** external is the copy in a Backup Repository. */
  external?: "copied" | "only" | "failed" | "missing";
  externalError?: string;
};

/** externalText says where a backup's copy is. */
export function externalText(b: Backup): string {
  return b.external === "missing"
    ? "Its copy is missing from the Backup Repository"
    : b.external === "only"
      ? "Kept only in the Backup Repository"
      : b.external === "copied"
        ? "Copied to the Backup Repository"
        : b.external === "failed"
          ? "Not copied to the Backup Repository"
          : "";
}

/** notificationName is the name of a WeManageIt notification file, or "". */
export function notificationName(path: string): string {
  const m = /^notifications\/wmi-([a-z0-9][a-z0-9-]{0,39})\.yaml$/.exec(path);
  return m ? m[1] : "";
}

export type Registration = {
  kind: "bouncer" | "machine";
  name: string;
  lastSeen: string;
  present: boolean;
};

export type Template = {
  kind:
    | "acquisition-file"
    | "acquisition-journald"
    | "acquisition-docker"
    | "acquisition-remove"
    | "notification-http"
    | "notification-slack"
    | "notification-remove";
  name: string;
  type?: string;
  paths?: string[];
  unit?: string;
  containers?: string[];
  /** secretValue and headerValue name secret Shared Values (notifications). */
  secretValue?: string;
  headerValue?: string;
};

/** sharedName is a Shared Value's name. */
export const sharedName = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/;

/** isNotification says whether a template writes a notification. */
export function isNotification(kind: Template["kind"]): boolean {
  return kind.startsWith("notification-");
}

/** kindText names a hub kind in words. */
export function kindText(kind: string): string {
  return (
    (
      {
        collections: "Collection",
        parsers: "Parser",
        scenarios: "Scenario",
        postoverflows: "Postoverflow",
        contexts: "Context",
        "appsec-configs": "AppSec Config",
        "appsec-rules": "AppSec Rule",
      } as Record<string, string>
    )[kind] ?? kind
  );
}

/** hubState says an item's state in words. */
export function hubState(x: HubEntry, held: boolean): string {
  if (x.local) return "Local";
  if (!x.installed) return "Not installed";
  const parts = [x.upToDate ? "Up to date" : "Update available"];
  if (x.tainted) parts.push("Changed locally");
  if (held) parts.push("Held");
  return parts.join(" · ");
}

/** hubActions are the actions a person may plan for an item. */
export function hubActions(x: HubEntry, held: boolean): HubOp["action"][] {
  if (x.local || !x.name.includes("/")) return [];
  if (!x.installed) return ["install"];
  const out: HubOp["action"][] = [];
  if (!x.upToDate && !held) out.push("upgrade");
  out.push("remove");
  return out;
}

/** filterCatalog narrows the catalog by kind, state and text. */
export function filterCatalog(
  list: HubEntry[],
  kind: string,
  show: "all" | "installed" | "updates",
  q: string,
): HubEntry[] {
  const text = q.trim().toLowerCase();
  return list.filter(
    (x) =>
      (!kind || x.kind === kind) &&
      (show === "all" ||
        (show === "installed" && x.installed) ||
        (show === "updates" && x.installed && !x.upToDate)) &&
      (!text ||
        x.name.toLowerCase().includes(text) ||
        (x.description ?? "").toLowerCase().includes(text)),
  );
}

/** changeText names a planned file change. */
export function changeText(change: string): string {
  return (
    (
      {
        add: "Added",
        change: "Changed",
        remove: "Removed",
        keep: "Kept",
      } as Record<string, string>
    )[change] ?? change
  );
}

/** reasonText names why a backup was taken. */
export function reasonText(reason: Backup["reason"]): string {
  return reason === "before-change"
    ? "Before a change"
    : reason === "manual"
      ? "On demand"
      : "Scheduled";
}

/** templateValid checks a template before it is sent; Core checks again. */
export function templateValid(t: Template): boolean {
  if (!/^[a-z0-9][a-z0-9-]{0,39}$/.test(t.name)) return false;
  if (t.kind === "acquisition-remove" || t.kind === "notification-remove")
    return true;
  if (t.kind === "notification-http" || t.kind === "notification-slack")
    return (
      sharedName.test(t.secretValue ?? "") &&
      (!t.headerValue ||
        (t.kind === "notification-http" && sharedName.test(t.headerValue)))
    );
  if (!/^[a-z0-9][a-z0-9_-]{0,31}$/.test(t.type ?? "")) return false;
  switch (t.kind) {
    case "acquisition-file":
      return (
        !!t.paths?.length &&
        t.paths.every(
          (p) =>
            p.startsWith("/var/log/") &&
            !p.split("/").includes("..") &&
            /^[A-Za-z0-9_./*@+-]+$/.test(p),
        )
      );
    case "acquisition-journald":
      return /^[A-Za-z0-9][A-Za-z0-9@_.:-]{0,127}$/.test(t.unit ?? "");
    case "acquisition-docker":
      return (
        !!t.containers?.length &&
        t.containers.every((c) => /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/.test(c))
      );
  }
  return false;
}

/** sizeText shows a byte count. */
export function sizeText(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / 1024 / 1024).toFixed(1)} MiB`;
}
