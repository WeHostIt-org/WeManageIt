// Types for the Marketplace and installed plugins, mirroring
// internal/pluginkit and internal/modules/plugins.

export type Field = {
  id: string;
  label: string;
  type:
    | "text"
    | "url"
    | "secret"
    | "number"
    | "select"
    | "textarea"
    | "boolean"
    | "email"
    | "agent";
  required?: boolean;
  hint?: string;
  placeholder?: string;
  options?: { value: string; label: string }[];
  default?: unknown;
};

export type Column = {
  key: string;
  label: string;
  format?:
    "text" | "mono" | "number" | "bytes" | "date" | "status" | "bool" | "list";
  tones?: Record<string, "good" | "warn" | "bad" | "neutral">;
};

export type Action = {
  label: string;
  handler: string;
  fields?: Field[];
  args?: Record<string, unknown>;
  bind?: Record<string, string>;
  when?: Record<string, string>;
  confirm?: string;
  danger?: boolean;
};

export type View = {
  type: "table" | "facts" | "form";
  title?: string;
  source?: string;
  args?: Record<string, unknown>;
  filters?: Field[];
  columns?: Column[];
  key?: string;
  search?: boolean;
  toolbar?: Action[];
  actions?: Action[];
  empty?: string;
  items?: Column[];
  fields?: Field[];
  handler?: string;
  submit?: string;
  help?: string;
};

export type Manifest = {
  id: string;
  name: string;
  version: string;
  publisher: string;
  summary: string;
  description?: string;
  category: string;
  license: string;
  homepage?: string;
  api: number;
  connection: { fields: Field[] | null; test?: string };
  egress: string[] | null;
  permissions?: { operations?: string[] | null } | null;
  page?: {
    title: string;
    tabs: { id: string; label: string; sections: View[] }[];
  } | null;
  handlers: Record<
    string,
    { file: string; export: string; mode: "read" | "write"; label?: string }
  >;
};

// Operation is a WeManageIt API operation a plugin asks to call. Access is
// "unavailable" when this WeManageIt does not offer it to plugins.
export type Operation = {
  name: string;
  method: string;
  path: string;
  title: string;
  access: string;
};

export type Tier = "official" | "community" | "private" | "local";

export type Offer = {
  manifest: Manifest;
  digest: string;
  tier: Tier;
  source: string;
  sourceName: string;
  size: number;
  operations: Operation[] | null;
};

export type Installed = {
  id: string;
  version: string;
  tier: Tier;
  source: string;
  sourceName: string;
  manifest: Manifest;
  digest: string;
  sha256: string;
  installedBy: string;
  installedAt: string;
  updatedAt: string;
  configured: boolean;
  values: Record<string, string>;
  saved: string[];
  testedAt: string | null;
  testOk: boolean | null;
  testError: string;
  revision: number;
  operations: Operation[] | null;
};

export type Catalog = {
  id: string;
  name: string;
  url: string;
  publicKey: string;
  tier: Tier;
  official: boolean;
  tokenSaved: boolean;
  tokenType: string;
  fetchedAt: string | null;
  error: string;
  plugins: number;
};

export type Market = {
  offers: Offer[];
  installed: Installed[];
  catalogs: Catalog[];
  notes: string[];
};

export type Upload = {
  id: string;
  source: string;
  manifest: Manifest;
  digest: string;
  sha256: string;
  size: number;
  operations: Operation[] | null;
};

export type Job = { id: string; state: string; output?: string; label: string };

export const categories = [
  { id: "mail", label: "Mail" },
  { id: "dns", label: "DNS & networking" },
  { id: "monitoring", label: "Monitoring" },
  { id: "storage", label: "Storage" },
  { id: "notifications", label: "Notifications" },
  { id: "identity", label: "Identity" },
  { id: "other", label: "Other" },
] as const;

export const tiers: { id: Tier; label: string; detail: string }[] = [
  {
    id: "official",
    label: "Official",
    detail: "Published and signed by WeHostIt in its official catalog.",
  },
  {
    id: "private",
    label: "Private catalog",
    detail: "From a signed catalog your organization runs.",
  },
  {
    id: "community",
    label: "Community",
    detail: "From a signed catalog you added; not reviewed by WeHostIt.",
  },
  {
    id: "local",
    label: "Uploaded",
    detail: "Installed from a bundle file an administrator uploaded.",
  },
];

export const tierLabel = (t: Tier) => tiers.find((x) => x.id === t)?.label ?? t;
export const categoryLabel = (c: string) =>
  categories.find((x) => x.id === c)?.label ?? "Other";

export const writes = (m: Manifest) =>
  Object.values(m.handlers).filter((h) => h.mode === "write").length;

// lands names where a plugin shows up in WeManageIt.
export const lands = (m: Manifest) =>
  m.page ? `Integrations › ${m.page.title}` : "Its handlers only";

// adds summarizes what a plugin contributes.
export function adds(m: Manifest) {
  const parts: string[] = [];
  if (m.page)
    parts.push(
      `${m.page.tabs.length} tab${m.page.tabs.length === 1 ? "" : "s"}`,
    );
  const w = writes(m);
  if (w) parts.push(`${w} action${w === 1 ? "" : "s"}`);
  return parts;
}

// reaches describes the hosts a plugin's handlers may reach, noting those
// reached through a server's agent.
export function reaches(m: Manifest, values?: Record<string, string>) {
  const fields = m.connection.fields ?? [];
  const label = (id: string) => fields.find((x) => x.id === id)?.label ?? id;
  return (m.egress ?? []).map((e) => {
    const [target, via] = e.split(" via ");
    let host = target;
    if (target.startsWith("{")) {
      const id = target.slice(1, -1);
      host = `the ${label(id)} you enter in setup`;
      const v = values?.[id];
      if (v) {
        try {
          host = new URL(v).host;
        } catch {
          /* keep the description */
        }
      }
    }
    if (!via) return host;
    return `${host}, through the server chosen as ${label(via.slice(1, -1))}`;
  });
}

// relays says whether a plugin may reach hosts through an agent.
export const relays = (m: Manifest) =>
  (m.egress ?? []).some((e) => e.includes(" via "));

// monogram is a plugin's tile until catalogs carry icons.
export function monogram(name: string) {
  const words = name.split(/\s+/).filter(Boolean);
  return (
    words.length > 1 ? words[0][0] + words[1][0] : name.slice(0, 2)
  ).toUpperCase();
}

export function compareVersions(a: string, b: string) {
  const pa = a.split(".").map(Number),
    pb = b.split(".").map(Number);
  for (let i = 0; i < 3; i++) {
    if ((pa[i] ?? 0) !== (pb[i] ?? 0))
      return (pa[i] ?? 0) < (pb[i] ?? 0) ? -1 : 1;
  }
  return 0;
}

// pluginsChanged tells the shell to reload installed plugins' pages.
export const pluginsChanged = () =>
  window.dispatchEvent(new Event("wmi-plugins-changed"));
