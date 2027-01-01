// Types of the context WeManageIt gives plugin handlers, up to plugin API 6.
// `wmi plugin init` writes this file next to the handlers; see
// docs/PLUGINS.md. A handler is `export async function name(args, ctx)`.

export interface Caller {
  id: string;
  username: string;
  role: "admin" | "operator" | "viewer";
  /** API 6: the caller's address, on page calls. */
  ip?: string;
}

export interface StoredItem<T = unknown> {
  key: string;
  value: T;
  version: number;
}

export interface Alert {
  key: string;
  type: string;
  title: string;
  message?: string;
  level?: "info" | "warning" | "critical";
  environmentId?: string;
  /** API 6: the server it is about, by ID or by an identifier Core resolves. */
  resource?: { environmentId?: string; identifier?: string };
  /** API 6: the plugin's own asset, and the asset that probably caused it. */
  asset?: { type: string; id: string };
  cause?: { type: string; id: string };
  /** API 6: a scope of the connection, and up to 32 labels. */
  scope?: string;
  labels?: Record<string, string>;
}

export interface LogLine {
  t?: string;
  level?: "trace" | "debug" | "info" | "warn" | "error" | "fatal";
  body: string;
  /** Not plugin, connection or wmi_*: WeManageIt sets those. */
  labels?: Record<string, string>;
}

export interface MetricSample {
  name: string;
  type?: "gauge" | "counter";
  value: number;
  t?: string;
  labels?: Record<string, string>;
}

export interface Context<Connection = Record<string, unknown>> {
  /** The connection's values; fields Core holds (connection.auth) are left out. */
  connection: Connection;
  handler: string;
  /** The WeManageIt operations the manifest declares, as the caller. */
  wmi: Record<string, (params?: Record<string, unknown>, body?: unknown) => Promise<unknown>> & {
    logs?: { write(lines: LogLine[]): Promise<{ written: number }> };
    metrics?: { write(samples: MetricSample[]): Promise<{ written: number }> };
  };
  // API 3
  connectionId: string;
  caller: Caller | null;
  store: {
    get<T = unknown>(key: string): Promise<StoredItem<T> | null>;
    put(key: string, value: unknown, o?: { version?: number }): Promise<{ version: number }>;
    delete(key: string, o?: { version?: number }): Promise<void>;
    list(prefix?: string, o?: { after?: string; limit?: number }): Promise<StoredItem[]>;
  };
  secrets: {
    get(name: string): Promise<string>;
    put(name: string, value: string): Promise<void>;
    delete(name: string): Promise<void>;
  };
  log(...a: unknown[]): void;
  hookUrl(id: string): string;
  webhookUrl(id: string): string;
  alerts: {
    raise(a: Alert): Promise<void>;
    resolve(key: string, message?: string): Promise<void>;
    /** API 6: someone acknowledged the alert in the service. */
    acknowledge(key: string, o?: { actor?: string; message?: string }): Promise<void>;
    unacknowledge(key: string, o?: { actor?: string; message?: string }): Promise<void>;
  };
  audit(e: { action: string; target?: string; outcome?: string; actor?: string; details?: unknown }): Promise<void>;
  /** API 12: in a guarded action's run, whether its person also holds another of the plugin's declared rights. */
  rights: { holds(right: string): Promise<boolean> };
  // API 6
  /** The connection's scope the call is for. */
  scope: { id: string; name: string; workspace?: string } | null;
  /** The workspace the call is for, with the caller's role there. */
  workspace: { id: string; role: string } | null;
  // API 24
  /** The tenant the call is for; null on the platform. Its store and secrets are the tenant's own, and ctx.wmi acts as the caller inside the tenant. */
  tenant: { id: string; slug: string; name: string; role: string } | null;
  /** What a Core feature that manages the connection told the plugin. */
  connectionMeta: Record<string, string>;
  logs: { write(lines: LogLine[]): Promise<{ written: number }> };
  metrics: { write(samples: MetricSample[]): Promise<{ written: number }> };
  session: { baseUrl(host: string): Promise<string> };
  // API 17
  /** Host servers.read (API 27): how the Servers chosen for this connection under Quiet Times are doing, at most 50. For an administrator calling, or a schedule, poll or job. */
  servers: { state(): Promise<ServerState[]> };
  /** Host backups.read: backup coverage of the servers named (every server when none, at most 200). */
  backups: {
    state(servers?: string[]): Promise<BackupCoverage>;
    /** API 24: the containers that run the plugin's own apps (contributes.apps), each with its volumes. */
    apps(): Promise<AppBackup[]>;
  };
  // API 20
  /** Host files: the folders connection.folders declares, on the server the connection chose. */
  files: {
    /** The files with the folder's extensions; links are left out. */
    list(folder: string): Promise<{ name: string; size: number; modified: string }[]>;
    /** A file as text, or null when it is not there. No name for a one-file folder. */
    read(folder: string, name?: string): Promise<{ content: string; sha256: string } | null>;
    /**
     * Replaces the file whole, or creates it, in a guarded action only.
     * expect is the sha256 last read; without it the file must not exist.
     * backup keeps the replaced content beside it as <name>.wmi-backup.
     */
    write(
      folder: string,
      name: string,
      content: string,
      o?: { expect?: string; mode?: "0600" | "0640" | "0644"; backup?: boolean },
    ): Promise<{ sha256: string }>;
  };
}

/** How a Server is doing (API 27, host servers.read). `at` is null without figures of the last 10 minutes; cpu is in percent, the rest in bytes. */
export interface ServerState {
  id: string;
  name: string;
  at: string | null;
  cpu: number;
  memoryUsed: number;
  memoryTotal: number;
  diskUsed: number;
  diskTotal: number;
  /** Open warnings and critical alerts about the Server itself, at most 10. */
  alerts: { level: "warning" | "critical"; title: string; since: string }[];
  backup: { status: string; lastCopy: string | null; lastVerified: string | null } | null;
  /** The quiet time of this connection that is on. */
  quiet: { title: string; until: string } | null;
}

/** Backup coverage (API 17, host backups.read), trimmed for plugins: no
 * mount points, images, uncovered paths or agent errors. Kept five minutes. */
export interface BackupCoverage {
  servers: {
    id: string;
    name: string;
    /** "inventory-unavailable" when its containers could not be listed. */
    error?: "inventory-unavailable";
    resources: {
      kind: "host" | "volume" | "container";
      name: string;
      status: "protected" | "unverified" | "stale" | "unprotected" | "stateless";
      /** "" when protected. */
      reason: "" | "no-policy" | "never-copied" | "copy-stale" | "not-restore-tested" | "no-data" | "mount-not-covered";
      policies: string[];
      lastCopy: string | null;
      lastVerified: string | null;
    }[];
  }[];
  totals: Record<string, number>;
  staleHours: number;
  verifyDays: number;
}

type CoveredState = BackupCoverage["servers"][number]["resources"][number];

/** A container that runs one of the plugin's apps, as protected as its weakest mount, and its named volumes (API 24). */
export interface AppBackup extends CoveredState {
  app: string;
  server: { id: string; name: string };
  volumes: CoveredState[];
}

/** What an assets collection returns (contributes.assets). */
export interface AssetsPage {
  assets: { type: string; id: string; name: string; facts?: Record<string, string | number | boolean>; identifiers?: Record<string, string | string[]> }[];
  relations?: { from: { type?: string; id?: string; identifier?: string }; to: { type?: string; id?: string; identifier?: string }; relation: string; detail?: Record<string, unknown> }[];
  removed?: { type: string; id: string }[];
  complete: boolean;
  cursor?: string;
}

/** What a provisioner returns (contributes.provisioners): to Core only. */
export interface Provisioned {
  endpoint?: string; region?: string; bucket?: string; prefix?: string; pathStyle?: boolean; immutability?: string;
  host?: string; port?: number; path?: string; username?: string; hostKey?: string;
  credentials: { accessKeyId?: string; secretAccessKey?: string; password?: string; privateKey?: string };
}

/** What an import provider's scan returns (contributes.imports). */
export interface ImportScan {
  items: { key: string; kind: string; name: string; status?: string; detail?: string; notes?: string[]; body: unknown; refs?: string[] }[];
  notes?: string[];
  report?: string;
}

/** What a site route's apply handler gets (contributes.siteRoute, API 17): to Core only. */
export interface SiteRouteInput { key: string; host: string; target: string; /** API 24, with purge. */ cache?: boolean; /** API 24, with protect. */ protect?: boolean }

/** What a site route's apply handler returns: id goes back to remove, note is shown. */
export interface SiteRouteMade { id: string; note?: string }

/** What a site route's remove handler gets. */
export interface SiteRouteRemoval { key: string; host: string; id: string }

/** What a leases handler returns (contributes.network, API 22): the addresses in use now. */
export interface NetworkLeases { leases: { address: string; mac?: string; name?: string }[] }

/** What a records handler returns (contributes.network): the DNS zones it keeps, with whole names. */
export interface NetworkRecords { zones: { id: string; name: string; records: { id: string; type: string; name: string; content: string; ttl: number }[] }[] }

/** What a network apply handler gets: an empty from adds a record, otherwise it changes the record only while it still holds from. */
export interface NetworkChanges { key: string; changes: { zone: string; id: string; type: string; name: string; from: string; to: string; ttl: number }[] }

/** What a network apply handler returns, in the order of the changes. */
export interface NetworkChanged { results: { ok: boolean; error?: string }[] }

/** What a secret rotator's handlers get (contributes.secretRotators, API 23). value is the token to check, to copy or to end; with is the token to sign in with when one is ended. */
export interface SecretRotatorInput { settings: Record<string, string>; value: string; with?: string }

/** What a secret rotator's create handler returns: the new token. */
export interface SecretRotatorMade { value: string }

/** What a frame section's source returns (API 25): the path of the page to show on the connection's own address, the one Open In opens, and what to say when there is none. */
export interface FrameAnswer { page?: string; open?: string; note?: string }

/** One of the times a quiet times source returns, as a list (contributes.quietTimes, API 26). `now` says it is on whatever the times say. */
export interface QuietTime { id: string; title: string; from: string; to: string; now?: boolean }

/** What a person panel's source gets (contributes.personPanel, API 28): the WeManageIt ID of the person whose page an administrator opened. */
export interface PersonPanelInput { userId: string }

/** What a person panel's source returns. Without blocks nothing shows for that person. */
export interface PersonPanelResult { blocks: unknown[] }

/** What a customer context handler gets (contributes.workCustomer, API 24): who raised a service desk request, never what they wrote beyond its summary. */
export interface WorkCustomerInput { customer: { email: string; name: string; organisation: string }; summary: string; issueKey: string; projectKey: string }

/** What a customer context handler returns: blocks for the agent, and identifiers ("scheme:value") of the inventory assets the request is about. */
export interface WorkCustomerResult { blocks: unknown[]; assets?: string[] }

/** What a sign-on's apply handler gets (contributes.signOn, API 24): to Core only. */
export interface SignOnInput { key: string; name: string; slug: string; url: string; redirectUris: string[] }

/** What a sign-on's apply handler returns: the OpenID Connect client it made. id goes back to remove; discovery is the provider's configuration address when it is not the issuer's own; note is shown. */
export interface SignOnMade { id: string; issuer: string; clientId: string; clientSecret: string; discovery?: string; note?: string }

/** What a sign-on's remove handler gets. id is empty when apply failed. */
export interface SignOnRemoval { key: string; id: string }

// ---- Plugin API 7: nodes (docs/design/plugin-api-7.md) ----

/** Item is what Flow nodes pass along: a JSON object and the input item it came from. */
export interface Item<T = Record<string, unknown>> {
  json: T;
  /** The index of the input item this one came from. */
  pairedItem?: number | { item: number; input?: number };
}

/** NodeInput is what a node handler (mode "node") gets: up to 100 items, each with its parameters resolved. */
export interface NodeInput<P = Record<string, unknown>> {
  items: { json: Record<string, unknown>; parameters: P; index: number }[];
  operation: string;
  node: { type: string; operation: string; name: string };
  execution: { id: string; flow: string };
  /** The node's Credential's or connection's values that are not secret, such as a URL or region. */
  credential: Record<string, unknown>;
  continueOnFail: boolean;
  /** The node's On Error setting (API 17): with "errorOutput" throw, and
   * WeManageIt sends the items down the node's error output. */
  onError?: "" | "stop" | "continue" | "errorOutput";
}

/** NodeContext is ctx for node handlers: API 6's Context. Requests to the Credential's hosts go through Core, which adds the secret. */
export type NodeContext<Connection = Record<string, unknown>> = Context<Connection>;

/** NodeOutput is what a node handler returns: items for its output, or one list per output. */
export type NodeOutput = { items: Item[] } | { outputs: Item[][] };

/** OptionsInput is what an optionsFrom handler gets; it returns OptionsOutput. */
export interface OptionsInput<P = Record<string, unknown>> {
  parameters: P;
  search: string;
  cursor: string;
  credential: Record<string, unknown>;
}
export interface OptionsOutput {
  options: { value: string; label?: string; description?: string }[];
  cursor?: string;
}

/** PollInput is what a poll trigger's handler gets: the state it returned last time, and first on the first poll, whose items do not start a run. */
export interface PollInput<P = Record<string, unknown>, S = unknown> {
  parameters: P;
  state: S | null;
  first: boolean;
  credential: Record<string, unknown>;
}
export interface PollOutput<S = unknown> {
  items: Item[];
  state: S;
}

/** SubscribeInput is what a webhook trigger's subscribe handler gets; what it returns is given back to unsubscribe. */
export interface SubscribeInput<P = Record<string, unknown>> {
  url: string;
  secret: string;
  parameters: P;
  credential: Record<string, unknown>;
}
export interface UnsubscribeInput<P = Record<string, unknown>, S = unknown> {
  url: string;
  subscription: S;
  parameters: P;
  credential: Record<string, unknown>;
}

/** HookInput is what a webhook trigger's handler gets to turn a verified call into items; it returns NodeOutput. */
export interface HookInput<P = Record<string, unknown>> {
  request: { method: string; query: Record<string, unknown>; headers: Record<string, unknown>; body: unknown };
  parameters: P;
  credential: Record<string, unknown>;
}
