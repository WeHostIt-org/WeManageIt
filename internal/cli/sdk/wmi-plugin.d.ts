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
  // API 6
  /** The connection's scope the call is for. */
  scope: { id: string; name: string; workspace?: string } | null;
  /** The workspace the call is for, with the caller's role there. */
  workspace: { id: string; role: string } | null;
  /** What a Core feature that manages the connection told the plugin. */
  connectionMeta: Record<string, string>;
  logs: { write(lines: LogLine[]): Promise<{ written: number }> };
  metrics: { write(samples: MetricSample[]): Promise<{ written: number }> };
  session: { baseUrl(host: string): Promise<string> };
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
