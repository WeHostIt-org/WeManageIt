// Web views: boards of embedded pages, the web interfaces found on
// servers, and the checks that decide whether a page can be framed.
import { useEffect, useState } from "react";
import { api, message, type Environment } from "../../lib/api";
import { poll } from "../../lib/poll";
import { inBackground } from "../../lib/loading";

export type Sandbox = "standard" | "isolated";
export type Source = {
  environmentId: string;
  container: string;
  via: LinkSource;
};
export type Item = {
  id: string;
  title: string;
  url: string;
  icon: string;
  source?: Source;
  w: number;
  h: number;
  sandbox: Sandbox;
  zoom: number;
  refresh: number;
  blocked?: string;
};
export type Board = {
  id: string;
  name: string;
  layout: "grid" | "tabs";
  items: Item[];
  position: number;
  version: number;
  updatedAt: string;
};
export type LinkSource =
  "port" | "traefik" | "caddy" | "homepage" | "label" | "pangolin";
export type Link = {
  url: string;
  source: LinkSource;
  detail: string;
  port?: number;
  likely: boolean;
  allowed: boolean;
  blocked?: string;
};
export type WebApp = {
  container: string;
  containerId: string;
  name: string;
  image: string;
  state: string;
  status: string;
  health: string;
  project: string;
  service: string;
  urls: Link[];
  unaddressed: number[];
};
export type Discovery = {
  environmentId: string;
  environment: string;
  address: string;
  addressSource: "saved" | "endpoint" | "core" | "";
  apps: WebApp[];
  states: Record<string, { state: string; health: string }>;
  notes: string[];
};
export type Probe = {
  reachable: boolean;
  status: number;
  finalUrl: string;
  title: string;
  icon: string;
  framing: "allowed" | "refused" | "unknown";
  reason: string;
  error?: string;
};
export type Policy = {
  anyUrlRole: "viewer" | "operator" | "admin";
  allowedHosts: string[];
  allowHttp: boolean;
  probe: boolean;
  version: number;
  updatedAt: string;
};

export const sourceLabels: Record<LinkSource, string> = {
  port: "Port",
  traefik: "Traefik",
  caddy: "Caddy",
  homepage: "Homepage",
  label: "Label",
  pangolin: "Pangolin",
};

export const widths: [number, string][] = [
  [3, "Quarter"],
  [4, "Third"],
  [6, "Half"],
  [8, "Two thirds"],
  [12, "Full width"],
];

export const refreshes: [number, string][] = [
  [0, "Never"],
  [30, "Every 30 seconds"],
  [60, "Every minute"],
  [300, "Every 5 minutes"],
  [900, "Every 15 minutes"],
  [3600, "Every hour"],
];

export const newId = () =>
  Math.random().toString(36).slice(2, 10) + Date.now().toString(36).slice(-4);

export function hostOf(url: string) {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

// monogram is a page's two-letter stand-in when it has no icon.
export function monogram(title: string) {
  const words = title
    .replace(/https?:\/\//, "")
    .split(/[\s._:/-]+/)
    .filter(Boolean);
  const letters =
    words.length > 1
      ? words[0][0] + words[1][0]
      : (words[0] ?? "?").slice(0, 2);
  return letters.toUpperCase();
}

// asURL reads what someone typed as an address: with a scheme, or a host
// such as grafana.lan:3000, which gets https:// (http:// for IP addresses
// and single-label names, which rarely have certificates).
export function asURL(text: string): string | null {
  const t = text.trim();
  if (!t || /\s/.test(t)) return null;
  const withScheme = /^[a-z][a-z0-9+.-]*:\/\//i.test(t);
  if (withScheme && !/^https?:\/\//i.test(t)) return null;
  const host = t.replace(/^https?:\/\//i, "").split(/[/?#]/)[0];
  const looksLikeHost =
    /^(\[[0-9a-f:.]+\]|[a-z0-9-]+(\.[a-z0-9-]+)*)(:\d{1,5})?$/i.test(host) &&
    (withScheme || host.includes(".") || host.includes(":"));
  if (!looksLikeHost) return null;
  const bare = /^(\d+\.){3}\d+(:\d+)?$/.test(host) || !host.includes(".");
  try {
    return new URL(withScheme ? t : (bare ? "http://" : "https://") + t).href;
  } catch {
    return null;
  }
}

// bareHost is a host name as cookies match it: lower-case, without the
// trailing dot that names the same host.
const bareHost = (h: string) => h.toLowerCase().replace(/\.+$/, "");

// loopback names all reach a WeManageIt served on this machine.
const loopback = (h: string) =>
  h === "localhost" ||
  h.endsWith(".localhost") ||
  /^127\.\d+\.\d+\.\d+$/.test(h) ||
  h === "[::1]";

// ownHost pages are on WeManageIt's own host, whatever their port or
// spelling (case, a trailing dot, another loopback name): cookies do not
// tell ports apart, so they always run isolated and cannot act as the
// person.
export const ownHost = (url: string, here = location.hostname) => {
  try {
    const host = bareHost(new URL(url).hostname);
    const own = bareHost(here);
    return host === own || (loopback(own) && loopback(host));
  } catch {
    return false;
  }
};

// sandboxFor is a framed page's sandbox. Popups keep the sandbox: a page
// cannot open a window free of it.
export function sandboxFor(item: Pick<Item, "url" | "sandbox">) {
  if (item.sandbox === "isolated" || ownHost(item.url))
    return "allow-scripts allow-forms";
  return "allow-scripts allow-same-origin allow-forms allow-popups allow-downloads allow-modals";
}

// Why a page cannot be shown inside WeManageIt, decided before framing.
export type Barrier =
  | { kind: "policy"; reason: string }
  | { kind: "mixed"; reason: string }
  | { kind: "refused"; reason: string };

export function barrier(item: Item, probe?: Probe): Barrier | null {
  if (item.blocked) return { kind: "policy", reason: item.blocked };
  if (location.protocol === "https:" && item.url.startsWith("http:"))
    return {
      kind: "mixed",
      reason:
        "Browsers block http:// pages inside WeManageIt when it is served over https://.",
    };
  if (probe?.framing === "refused")
    return { kind: "refused", reason: probe.reason };
  return null;
}

// Page checks are kept for the browser session, so reopening a board does
// not check every page again.
const probeKey = "wmi.webviews.probes";
const probes: Record<string, Probe> = (() => {
  try {
    return JSON.parse(sessionStorage.getItem(probeKey) || "{}");
  } catch {
    return {};
  }
})();
const pending = new Map<string, Promise<Probe | null>>();
const listeners = new Set<() => void>();

export function cachedProbe(url: string): Probe | undefined {
  return probes[url];
}

export function probe(url: string, force = false): Promise<Probe | null> {
  if (!force && probes[url]) return Promise.resolve(probes[url]);
  const running = pending.get(url);
  if (running && !force) return running;
  const p = api<Probe>("/web-views/probe", "POST", {
    url,
    origin: location.origin,
  })
    .then((result) => {
      // Icons stay with the board item; the session cache keeps the rest.
      probes[url] = { ...result, icon: "" };
      try {
        sessionStorage.setItem(probeKey, JSON.stringify(probes));
      } catch {
        /* Storage full or blocked: checks run again next time. */
      }
      listeners.forEach((l) => l());
      return result;
    })
    .catch(() => null)
    .finally(() => pending.delete(url));
  pending.set(url, p);
  return p;
}

export function useProbe(url: string, enabled: boolean) {
  const [result, setResult] = useState<Probe | undefined>(cachedProbe(url));
  useEffect(() => {
    const update = () => setResult(cachedProbe(url));
    listeners.add(update);
    update();
    if (enabled && !cachedProbe(url)) void probe(url);
    return () => {
      listeners.delete(update);
    };
  }, [url, enabled]);
  return result;
}

// Discovery runs per server, so a server the person cannot read, or one
// that does not answer, is named instead of hiding the rest.
export type ServerScan = {
  environment: Environment;
  discovery?: Discovery;
  error?: string;
};

const list = <T>(v: unknown): T[] => (Array.isArray(v) ? v : []);
const text = (v: unknown) => (typeof v === "string" ? v : "");
const count = (v: unknown, fallback: number) =>
  typeof v === "number" && Number.isFinite(v) ? v : fallback;

// readDiscovery fills in what a server left out or sent as null: servers
// before 1.x sent "urls": null for containers whose web ports wait for the
// server's address, which blanked the whole app.
export function readDiscovery(raw: unknown): Discovery {
  const d = (raw ?? {}) as Partial<Discovery>;
  return {
    environmentId: text(d.environmentId),
    environment: text(d.environment),
    address: text(d.address),
    addressSource: (d.addressSource ?? "") as Discovery["addressSource"],
    notes: list<string>(d.notes),
    states:
      d.states && typeof d.states === "object"
        ? d.states
        : ({} as Discovery["states"]),
    apps: list<Partial<WebApp>>(d.apps).map((a) => ({
      container: text(a.container),
      containerId: text(a.containerId),
      name: text(a.name) || text(a.container),
      image: text(a.image),
      state: text(a.state),
      status: text(a.status),
      health: text(a.health),
      project: text(a.project),
      service: text(a.service),
      urls: list<Partial<Link>>(a.urls)
        .filter((l) => typeof l.url === "string")
        .map((l) => ({
          url: l.url!,
          source: (l.source ?? "label") as LinkSource,
          detail: text(l.detail),
          port: l.port,
          likely: l.likely !== false,
          allowed: l.allowed !== false,
          blocked: l.blocked || undefined,
        })),
      unaddressed: list<number>(a.unaddressed),
    })),
  };
}

// readBoards fills in what a board or page left out, so a board saved by an
// older version still shows.
export function readBoards(raw: unknown): Board[] {
  return list<Partial<Board>>(raw)
    .filter((b) => typeof b.id === "string")
    .map((b) => ({
      id: b.id!,
      name: text(b.name) || "Board",
      layout: b.layout === "tabs" ? "tabs" : "grid",
      position: count(b.position, 0),
      version: count(b.version, 1),
      updatedAt: text(b.updatedAt) || new Date().toISOString(),
      items: list<Partial<Item>>(b.items)
        .filter((i) => typeof i.id === "string" && typeof i.url === "string")
        .map((i) => ({
          id: i.id!,
          url: i.url!,
          title: text(i.title) || hostOf(i.url!),
          icon: text(i.icon),
          source:
            i.source && typeof i.source.environmentId === "string"
              ? i.source
              : undefined,
          w: Math.min(12, Math.max(2, count(i.w, 6))),
          h: Math.min(20, Math.max(3, count(i.h, 8))),
          sandbox: i.sandbox === "isolated" ? "isolated" : "standard",
          zoom: Math.min(100, Math.max(50, count(i.zoom, 100))),
          refresh: count(i.refresh, 0),
          blocked: i.blocked || undefined,
        })),
    }));
}

// readPolicy fills in what the embed policy left out.
export function readPolicy(raw: unknown): Policy {
  const p = (raw ?? {}) as Partial<Policy>;
  return {
    anyUrlRole:
      p.anyUrlRole === "operator" || p.anyUrlRole === "admin"
        ? p.anyUrlRole
        : "viewer",
    allowedHosts: list<string>(p.allowedHosts),
    allowHttp: p.allowHttp !== false,
    probe: p.probe !== false,
    version: count(p.version, 1),
    updatedAt: text(p.updatedAt) || new Date().toISOString(),
  };
}

export async function loadPolicy() {
  return readPolicy(await api<unknown>("/web-views/settings"));
}

export async function loadBoards() {
  return readBoards(await api<unknown>("/web-views/boards"));
}

export async function scan(environment: Environment): Promise<ServerScan> {
  try {
    const discovery = readDiscovery(
      await api<unknown>(
        `/environments/${encodeURIComponent(environment.id)}/web-apps`,
      ),
    );
    return { environment, discovery };
  } catch (e) {
    return { environment, error: message(e) };
  }
}

export function useScans(environments: Environment[], every = 60) {
  const [scans, setScans] = useState<ServerScan[] | null>(null);
  const [tick, setTick] = useState(0);
  const key = environments.map((e) => e.id).join(",");
  useEffect(() => {
    let live = true;
    const docker = environments.filter((e) => e.kind !== "kubernetes");
    // Asking every Server for its web apps can take as long as the slowest
    // Server; it runs in the background, so the top bar does not stay on
    // (a still cyan line with reduced motion) while a board is open.
    void inBackground(() => Promise.all(docker.map(scan))).then(
      (s) => live && setScans(s),
    );
    const stop = every
      ? poll(() => setTick((n) => n + 1), every * 1000)
      : undefined;
    return () => {
      live = false;
      stop?.();
    };
  }, [key, tick, every]);
  return { scans, rescan: () => setTick((n) => n + 1) };
}

export type Tone = "good" | "warn" | "bad" | "neutral" | "unknown";

// containerState describes a container in words with a tone.
export function containerState(app?: WebApp): [Tone, string] {
  if (!app) return ["unknown", "Not found"];
  if (app.state === "running") {
    if (app.health === "unhealthy") return ["bad", "Unhealthy"];
    if (app.health === "starting") return ["warn", "Starting"];
    return ["good", app.health === "healthy" ? "Healthy" : "Running"];
  }
  if (app.state === "paused") return ["warn", "Paused"];
  if (app.state === "restarting") return ["warn", "Restarting"];
  return ["bad", app.state === "created" ? "Created" : "Stopped"];
}

// findApp looks up the container a page came from: undefined while
// servers are being checked or for pages without one.
export function findApp(
  scans: ServerScan[] | null,
  source?: Source,
): WebApp | "missing" | "unreadable" | undefined {
  if (!scans || !source) return undefined;
  const s = scans.find((x) => x.environment.id === source.environmentId);
  if (!s?.discovery) return "unreadable";
  const app = s.discovery.apps.find((a) => a.container === source.container);
  if (app) return app;
  // A stopped container publishes no ports, so it is no longer listed
  // as an app; its state still is.
  const seen = s.discovery.states[source.container];
  return seen
    ? ({
        ...seen,
        container: source.container,
        name: source.container,
      } as WebApp)
    : "missing";
}

export function lastBoard(): string {
  try {
    return localStorage.getItem("wmi.webviews.board") || "";
  } catch {
    return "";
  }
}
export function rememberBoard(id: string) {
  try {
    localStorage.setItem("wmi.webviews.board", id);
  } catch {
    /* Private windows may refuse storage. */
  }
}
