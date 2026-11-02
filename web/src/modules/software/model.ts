// The software inventory: packages of the SBOMs vulnerability scans keep,
// per Server and Stack and across the fleet (GET /vulnerabilities/software).

export type Use = {
  serverId: string;
  serverName?: string;
  kind: "host" | "container" | "image" | string;
  resource: string;
  stackId?: string;
  stack?: string;
};

export type Group = {
  name: string;
  version: string;
  ecosystem: string;
  purl: string;
  licenses: string[];
  servers: number;
  stacks: number;
  uses: Use[];
};

export type FleetPage = {
  items: Group[];
  total: number;
  servers: number;
  indexed?: string;
};

export type Artifact = {
  id: string;
  kind: "host" | "image" | "sbom" | string;
  name: string;
  os: string;
  components: number;
  indexed?: string;
  error?: string;
  uses: Use[];
};

export type Package = {
  artifactId: string;
  ref: string;
  name: string;
  version: string;
  ecosystem: string;
  purl: string;
  licenses: string[];
  source?: string;
  layer?: string;
};

export type Inventory = {
  kind: "server" | "stack";
  id: string;
  name: string;
  serverId: string;
  scanned?: string;
  hostError?: string;
  host: "" | "covered" | "failed" | "not-agent" | string;
  artifacts: Artifact[];
  packages: Package[];
  total: number;
  ecosystems: string[];
};

export type Filters = {
  q: string;
  name: string;
  version: string;
  ecosystem: string;
  license: string;
  artifact?: string;
};

export const noFilters: Filters = {
  q: "",
  name: "",
  version: "",
  ecosystem: "",
  license: "",
  artifact: "",
};

/** query is a filter's query string, without empty fields. */
export function query(
  f: Partial<Filters>,
  extra: Record<string, string | number> = {},
) {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries({ ...f, ...extra }))
    if (v !== undefined && String(v).trim()) p.set(k, String(v).trim());
  const s = p.toString();
  return s ? "?" + s : "";
}

/** searchQuery is the Search query that finds what a filter does. */
export function searchQuery(f: Partial<Filters>) {
  const quote = (s: string) => (/[\s:"()]/.test(s) ? JSON.stringify(s) : s);
  const parts = ["in:software"];
  if (f.name?.trim()) parts.push("name:" + quote(f.name.trim()));
  if (f.version?.trim()) parts.push("version:" + quote(f.version.trim()));
  if (f.ecosystem?.trim()) parts.push("ecosystem:" + quote(f.ecosystem.trim()));
  if (f.license?.trim()) parts.push("license:" + quote(f.license.trim()));
  for (const w of (f.q ?? "").trim().split(/\s+/).filter(Boolean))
    parts.push(quote(w));
  return parts.join(" ");
}

const ecosystemLabels: Record<string, string> = {
  deb: "Debian",
  apk: "Alpine",
  rpm: "RPM",
  npm: "npm",
  pypi: "PyPI",
  golang: "Go",
  maven: "Maven",
  gem: "RubyGems",
  cargo: "Cargo",
  nuget: "NuGet",
  composer: "Composer",
  conda: "Conda",
};

/** ecosystemLabel names a package URL type ("deb" is Debian). */
export function ecosystemLabel(e: string) {
  return ecosystemLabels[e] ?? (e || "Other");
}

/** whereLabel says where a package runs: the host, or a container. */
export function whereLabel(u: Use) {
  if (u.kind === "host") return "Host packages";
  if (u.kind === "image") return "Image " + u.resource;
  return u.resource;
}

/** artifactLabel names an SBOM of a Server or Stack. */
export function artifactLabel(a: Artifact) {
  if (a.kind === "host") return "Host packages";
  return a.name;
}

/** hostNote explains a missing host inventory, or is empty. */
export function hostNote(
  inv: Pick<Inventory, "kind" | "host" | "hostError" | "scanned">,
) {
  if (inv.kind !== "server" || !inv.scanned) return "";
  if (inv.host === "not-agent")
    return "Host packages need the WeManageIt agent with host access (-host-root). Image contents are listed.";
  if (inv.host === "failed")
    return (
      "Host packages could not be read at the last scan" +
      (inv.hostError ? ": " + inv.hostError : ".")
    );
  return "";
}

/** liveKeys are the changes a Server's or Stack's software view follows. */
export function liveKeys(serverId: string) {
  return [
    `api:/vulnerabilities/software/servers/${serverId}`,
    "api:/vulnerabilities/software/index",
  ];
}
