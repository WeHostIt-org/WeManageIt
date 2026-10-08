// Official TypeScript client for the WeManageIt API.
import { routes, type Job, type Operations, type Query } from "./generated.js";

export * from "./generated.js";

/** An API request WeManageIt rejected. */
export class WeManageItError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly method: string,
    readonly path: string,
    readonly body: unknown,
  ) {
    super(message);
    this.name = "WeManageItError";
  }
}

export interface ClientOptions {
  /** Core's address, such as https://manage.example.org. */
  url: string;
  /** An API key from Security → API keys. */
  apiKey: string;
  /** A fetch implementation; defaults to the global fetch (Node 18+). */
  fetch?: typeof fetch;
  /** Per-request timeout in milliseconds (default 60000). */
  timeoutMs?: number;
}

export interface WaitOptions {
  /** Give up after this many seconds (default 1800). */
  timeoutSeconds?: number;
  /** Poll interval in milliseconds (default 1000). */
  intervalMs?: number;
}

// The generated operations are added to the class prototype below.
export interface WeManageIt extends Operations {}

/**
 * WeManageIt API client.
 *
 * ```ts
 * const wmi = new WeManageIt({ url: "https://manage.example.org", apiKey });
 * const job = await wmi.queueComposeAction(stackId, "deploy");
 * await wmi.waitForJob(job.id);
 * ```
 */
export class WeManageIt {
  readonly #url: string;
  readonly #key: string;
  readonly #fetch: typeof fetch;
  readonly #timeout: number;

  constructor(options: ClientOptions) {
    const url = new URL(options.url);
    if (url.protocol !== "https:" && url.protocol !== "http:")
      throw new Error("url must be an http or https address");
    if (!options.apiKey) throw new Error("apiKey is required");
    this.#url = url.origin + url.pathname.replace(/\/+$/, "");
    this.#key = options.apiKey;
    this.#fetch = options.fetch ?? globalThis.fetch;
    this.#timeout = options.timeoutMs ?? 60000;
  }

  /** Sends any request to the API. Paths start with /api/. */
  async request<T = unknown>(
    method: string,
    path: string,
    body?: unknown,
    query?: Query,
  ): Promise<T> {
    let target = path;
    const params = Object.entries(query ?? {}).filter(
      ([, v]) => v !== undefined,
    );
    if (params.length)
      target +=
        "?" + new URLSearchParams(params.map(([k, v]) => [k, String(v)]));
    const headers: Record<string, string> = {
      Authorization: "Bearer " + this.#key,
      Accept: "application/json",
    };
    if (method !== "GET") headers["X-WMI-Request"] = "1";
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const response = await this.#fetch(this.#url + target, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(this.#timeout),
    });
    const text = await response.text();
    let data: unknown = text;
    try {
      data = text ? JSON.parse(text) : undefined;
    } catch {
      // Plain text response.
    }
    if (!response.ok) {
      const message =
        (data as { error?: string } | undefined)?.error ||
        response.statusText ||
        `HTTP ${response.status}`;
      throw new WeManageItError(message, response.status, method, path, data);
    }
    return data as T;
  }

  /** Waits for a queued execution to finish and returns its final state. */
  async waitForJob(id: string, options: WaitOptions = {}): Promise<Job> {
    const deadline = Date.now() + (options.timeoutSeconds ?? 1800) * 1000;
    for (;;) {
      const job = await this.request<Job>(
        "GET",
        "/api/jobs/" + encodeURIComponent(id),
      );
      if (job.state !== "pending" && job.state !== "running") return job;
      if (Date.now() > deadline)
        throw new Error(`Timed out waiting for execution ${id}`);
      await new Promise((resolve) =>
        setTimeout(resolve, options.intervalMs ?? 1000),
      );
    }
  }
}

for (const [name, [method, path, params, hasBody]] of Object.entries(routes)) {
  Object.defineProperty(WeManageIt.prototype, name, {
    value(this: WeManageIt, ...values: unknown[]) {
      let target = path;
      for (const param of params)
        target = target.replace(
          `{${param}}`,
          encodeURIComponent(String(values.shift())),
        );
      const body = hasBody ? values.shift() : undefined;
      const query = method === "GET" ? (values.shift() as Query) : undefined;
      return this.request(method, target, body, query);
    },
    writable: true,
    configurable: true,
  });
}
