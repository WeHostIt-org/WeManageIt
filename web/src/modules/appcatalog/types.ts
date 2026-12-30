// What the app catalog's API answers (internal/modules/appcatalog,
// docs/APP-CATALOG.md).
import type { Review } from "../../lib/review";

export type Card = {
  source: string;
  catalog: string;
  id: string;
  name: string;
  version: string;
  summary: string;
  icon: string;
  licence: string;
  maintainer: string;
  signed: boolean;
  warnings: number;
  installed: number;
  categories: string[];
};
export type Format = {
  id: string;
  name: string;
  main: string;
  compose: string;
};
export type Listing = { apps: Card[]; categories: string[]; formats: Format[] };

export type Variable = {
  name: string;
  label: string;
  description: string;
  type: string;
  default: string;
  required: boolean;
  options: { value: string; label: string }[] | null;
  generate: number;
  advanced: boolean;
};
export type Manifest = {
  id: string;
  name: string;
  version: string;
  summary: string;
  description: string;
  icon: string;
  categories: string[];
  licence: string;
  maintainer: string;
  links: { website: string; source: string; docs: string };
  variables: Variable[];
  web?: { service: string; port: number; portVariable: string };
  resources: { memoryMb: number; cpus: number; diskGb: number };
  backup: { volumes: string[] | null; dumps: { service: string }[] | null };
  sso?: {
    protocol: string;
    note: string;
    redirectUris: string[];
    fills?: {
      enabled: string;
      issuer: string;
      discovery: string;
      clientId: string;
      clientSecret: string;
    };
  };
  /** database is the app's own database, which a shared server can replace.
   * unused are the settings only that database takes. */
  database?: { engine: string; unused: string[] };
  notes: string;
};
export type Risk = {
  id: string;
  code: string;
  service: string;
  level: string;
  detail: string;
  /** items lists all of what the risk covers, such as every label. */
  items?: string[] | null;
};
/** Reviewed names what a review was made of. It goes back with the request
 * that confirms it, which is refused when the app changed since. */
export type Reviewed = { manifest: string; plan: string };
/** Plan is the review of an install or an update. */
export type Plan = Review & {
  risks: (Risk & { accepted: boolean })[];
  reviewed: Reviewed;
};
export type Inspection = {
  services: string[];
  images: { service: string; image: string; pinned: boolean }[];
  ports: {
    service: string;
    published: number;
    target: number;
    protocol: string;
  }[];
  volumes: string[];
  risks: Risk[];
};
export type AppDetail = Card & {
  manifest: Manifest;
  inspection: Inspection;
  origin: string;
  sha256: string;
  text: string;
};

export type Options = {
  address: string;
  domain: {
    mode: "none" | "router" | "labels";
    host: string;
    router: string;
    network: string;
    entryPoint: string;
    certResolver: string;
  };
  monitor: { enabled: boolean; alerters: string[] };
  backup: { repositoryId: string; schedule: string; timezone: string };
  tile: boolean;
  limits: boolean;
  /** sso registers the app with an identity provider; "" leaves it out. */
  sso: { provider: string };
  /** database is the installed database server the app shares; "" is a
   * database of its own. */
  database: { install: string; host: string; name: string; network: string };
};
type Connected = { id: string; name: string; label: string };
export type Wiring = {
  routers: Connected[];
  /** providers are identity providers that can register an app. */
  providers: Connected[];
  /** databases are installed database servers apps can share. */
  databases: { id: string; name: string; engine: string; app: string }[];
  address: string;
  monitors: boolean;
  backups: boolean;
};

export type Step = {
  key: string;
  label: string;
  state: string;
  detail: string;
  ref: string;
  at: string;
};
export type Installation = {
  id: string;
  source: string;
  app: string;
  appName: string;
  icon: string;
  environmentId: string;
  server: string;
  name: string;
  state: string;
  message: string;
  version: string;
  latest: string;
  url: string;
  tile: boolean;
  health: {
    state: string;
    detail: string;
    running: number;
    containers: number;
  };
  steps: Step[];
  jobId: string;
  execution: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
};
export type InstallationDetail = Installation & {
  stackId: string;
  notes: string;
  values: Record<string, string>;
  secrets: string[];
  options: Options;
  manifest: Manifest;
  inspection: Inspection;
  signOn: {
    provider: string;
    issuer: string;
    discovery: string;
    clientId: string;
  } | null;
  drift: { step: string; label: string; detail: string; repairable: boolean }[];
  nextNotes: { version: string; text: string; breaking: boolean }[];
};

export type Source = {
  id: string;
  name: string;
  kind: "git" | "url";
  url: string;
  repositoryId: string;
  path: string;
  publicKey: string;
  allowPrivate: boolean;
  enabled: boolean;
  version: number;
  apps: number;
  syncedAt: string | null;
  checkedAt: string | null;
  error: string;
  revision: string;
  /** serial and publishedAt are the index's own; 0 and null without them. */
  serial: number;
  publishedAt: string | null;
  skipped: { id: string; reason: string }[];
};
export type ImportedApp = {
  id: string;
  name: string;
  manifest: string;
  report: { state: string; what: string; detail: string }[] | null;
  problems: { field: string; message: string }[] | null;
};
export type Offer = {
  tenantId: number;
  tenant: string;
  mode: "none" | "official" | "listed";
  apps: string[];
};
export type Offers = {
  default: Offer;
  tenants: Offer[];
  /** allowUnsigned lets tenants install apps nobody signed. */
  allowUnsigned: boolean;
};

export type Tone = "good" | "warn" | "bad" | "neutral";

/** busy says an execution is working on the app. */
export const busy = (i: Pick<Installation, "execution">) =>
  i.execution === "pending" || i.execution === "running";

/** status is an installed app's state in words. A running app says how its
 * containers are. */
export function status(
  i: Pick<Installation, "state" | "health">,
): [Tone, string] {
  switch (i.state) {
    case "installing":
      return ["warn", "Installing"];
    case "updating":
      return ["warn", "Updating"];
    case "removing":
      return ["warn", "Uninstalling"];
    case "failed":
      return ["bad", "Failed"];
  }
  switch (i.health.state) {
    case "healthy":
      return ["good", "Healthy"];
    case "starting":
      return ["warn", "Starting"];
    case "unhealthy":
      return ["bad", "Unhealthy"];
    case "stopped":
      return ["bad", "Stopped"];
  }
  return ["neutral", "Not Known"];
}

const steps: Record<string, [Tone, string]> = {
  done: ["good", "Done"],
  failed: ["bad", "Failed"],
  manual: ["warn", "Do This Yourself"],
  skipped: ["neutral", "Removed"],
};
export const stepStatus = (state: string): [Tone, string] =>
  steps[state] ?? ["neutral", "Waiting"];

/** stackName is a free name for an app: its id, or that with a number. */
export function stackName(id: string, taken: string[]) {
  if (!taken.includes(id)) return id;
  let n = 2;
  while (taken.includes(`${id}-${n}`)) n++;
  return `${id}-${n}`;
}

/** openable is an address a browser may follow: http and https only, never
 * a script. */
export function openable(url: string): string | undefined {
  try {
    const u = new URL(url);
    if (u.protocol === "http:" || u.protocol === "https:") return u.href;
  } catch {
    // Not an address.
  }
  return undefined;
}

export const noOptions = (address = ""): Options => ({
  address,
  domain: {
    mode: "none",
    host: "",
    router: "",
    network: "",
    entryPoint: "",
    certResolver: "",
  },
  monitor: { enabled: false, alerters: [] },
  backup: { repositoryId: "", schedule: "0 3 * * *", timezone: "UTC" },
  tile: true,
  limits: true,
  sso: { provider: "" },
  database: { install: "", host: "", name: "", network: "" },
});

/** registrable says an identity provider can register the app. */
export const registrable = (m: Manifest) =>
  m.sso?.protocol === "oidc" && m.sso.redirectUris.length > 0;

/** askedFor are the settings a person enters: not the ones the identity
 * provider fills in when it registers the app, nor the ones of a database
 * the app does not bring because it shares a server. */
export function askedFor(m: Manifest, provider: string, database: string) {
  const taken = [
    ...(provider ? Object.values(m.sso?.fills ?? {}) : []),
    ...(database ? (m.database?.unused ?? []) : []),
  ];
  return m.variables.filter((v) => !taken.includes(v.name));
}

/** servers are the database servers an app can share. */
export const servers = (m: Manifest, wiring: Wiring | null) =>
  (wiring?.databases ?? []).filter((d) => d.engine === m.database?.engine);
