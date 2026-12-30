// What the Supply Chain page reads (internal/modules/supplychain).
import { formatDate } from "../../lib/datetime";

export type Signer = {
  kind: "key" | "identity";
  root: string;
  name: string;
  subject?: string;
  issuer?: string;
  repository?: string;
  signedAt?: string;
};

export type Attestation = {
  type: string;
  signer: Signer;
  builder?: string;
  repository?: string;
  commit?: string;
};

export type CheckState = "verified" | "unverified" | "unsigned" | "unknown";

export type Check = {
  repository: string;
  digest: string;
  state: CheckState;
  signers: Signer[];
  attestations: Attestation[];
  problems: string[];
  checkedAt: string;
};

export type SBOMDocument = {
  id: string;
  sbomId: string;
  repository: string;
  digest: string;
  stackId: string;
  stack: string;
  format: string;
  components: number;
  createdAt: string;
  createdBy: string;
};

export type Base = {
  name: string;
  outdated: boolean;
  error: string;
  system: string;
  ends: string;
  retired: boolean;
  proposalId: string;
  proposal: string;
};

export type Image = {
  reference: string;
  digest: string;
  servers: string[];
  uses: string[];
  check: Check | null;
  sbomId: string;
  documents: SBOMDocument[];
  base: Base;
};

export type Release = { system: string; ends: string };

export type Settings = {
  publicHosts: string[];
  recheckHours: number;
  allowLicences: string[];
  denyLicences: string[];
  releases: Release[];
  // What happens to an image no rule covers.
  otherImages: "allow" | "warn" | "block";
  // What agents do about containers that start outside a deployment from
  // images the rules do not accept.
  starts: StartsMode;
  // The largest component list taken in, and how many a person or key may
  // hand in per hour.
  sbomLimitMib: number;
  sbomPerHour: number;
  version: number;
};

export type StartsMode = "allow" | "warn" | "stop";

export type RefusedImage = {
  imageId: string;
  references: string[];
  outcome: Decision["outcome"];
  reasons: string[];
};
export type AllowedImage = {
  environmentId: string;
  imageId: string;
  reference: string;
  reason: string;
  createdAt: string;
  createdBy: string;
};
export type StartServer = {
  environmentId: string;
  name: string;
  watching: boolean;
  sentAt: string | null;
  error: string;
  images: RefusedImage[];
  allowed: AllowedImage[];
};
export type Starts = { mode: StartsMode; servers: StartServer[] };

/** startsText is what happens to such a container. */
export function startsText(mode: StartsMode): string {
  return {
    allow: "Containers that start outside a deployment are not checked.",
    warn: "A container from an image the rules do not accept is reported and keeps running.",
    stop: "A container from an image the rules do not accept is stopped, also while WeManageIt cannot be reached.",
  }[mode];
}

export type Overview = {
  settings: Settings;
  images: number;
  verified: number;
  unverified: number;
  unsigned: number;
  withSbom: number;
  bases: number;
  denied: number;
  unlisted: number;
  roots: number;
  rules: number;
  statements: number;
};

export type Root = {
  id: string;
  kind: "key" | "authority";
  name: string;
  content: string;
  logs: string;
  fingerprint: string;
  version: number;
  createdAt: string;
  createdBy: string;
};

export type RuleSigner = { root: string; subject: string; issuer: string };

export type Rule = {
  id: string;
  name: string;
  enabled: boolean;
  mode: "warn" | "block";
  images: string[];
  environmentIds: string[];
  signers: RuleSigner[];
  // A rule from before signers were required: it warns only until it names
  // them.
  needsSigners?: boolean;
  repositories: string[];
};

export type Decision = {
  id: string;
  at: string;
  environment: string;
  subject: string;
  outcome: "passed" | "warned" | "blocked";
  reasons: string[];
};

export type Verdict =
  "allowed" | "excepted" | "unlisted" | "unknown" | "denied";

export type LicenceReport = {
  counts: Record<Verdict, number>;
  rows: {
    name: string;
    version: string;
    purl: string;
    licences: string[];
    verdict: Verdict;
    until: string | null;
    servers: number;
    uses: string[];
  }[];
  more: number;
};

export type LicenceException = {
  id: string;
  component: string;
  licence: string;
  reason: string;
  expiresAt: string;
  expired: boolean;
  createdAt: string;
  createdBy: string;
};

export type VEX = {
  id: string;
  vulnerability: string;
  product: string;
  package: string;
  status: VEXStatus;
  justification: string;
  detail: string;
  author: string;
  statedAt: string;
  expiresAt: string;
  createdAt: string;
  createdBy: string;
  current: boolean;
  applied: number;
  pending: number;
  // The author may not make statements any more, so it suppresses nothing.
  lapsed?: boolean;
};

export type VEXStatus =
  "not_affected" | "affected" | "fixed" | "under_investigation";

export type Component = {
  name: string;
  version: string;
  ecosystem: string;
  purl: string;
  licenses: string[];
  servers: number;
  stacks: number;
  uses: {
    serverId: string;
    serverName: string;
    kind: string;
    resource: string;
    stack?: string;
  }[];
};

export const verdictLabels: Record<Verdict, string> = {
  denied: "Denied",
  unlisted: "Not Listed",
  unknown: "No Licence Named",
  excepted: "Excepted",
  allowed: "Allowed",
};
export const verdictTones: Record<Verdict, string> = {
  denied: "bad",
  unlisted: "warn",
  unknown: "neutral",
  excepted: "neutral",
  allowed: "good",
};

export const vexLabels: Record<VEXStatus, string> = {
  not_affected: "Not Affected",
  affected: "Affected",
  fixed: "Fixed",
  under_investigation: "Under Investigation",
};
export const vexTones: Record<VEXStatus, string> = {
  not_affected: "good",
  affected: "bad",
  fixed: "good",
  under_investigation: "warn",
};
export const justifications: [string, string][] = [
  ["component_not_present", "The component is not in the image"],
  ["vulnerable_code_not_present", "The vulnerable code is not in the image"],
  ["vulnerable_code_not_in_execute_path", "The vulnerable code never runs"],
  [
    "vulnerable_code_cannot_be_controlled_by_adversary",
    "An attacker cannot reach the vulnerable code",
  ],
  ["inline_mitigations_already_exist", "It is already mitigated"],
];

/** signature says what is known of who signed an image. An image nobody
 * checked is never called unsigned, and never fine. */
export function signature(i: Pick<Image, "check" | "digest">): {
  label: string;
  tone: string;
  detail: string;
} {
  const c = i.check;
  if (!c)
    return {
      label: "Not Checked",
      tone: "neutral",
      detail: i.digest ? "" : "Not pulled from a registry",
    };
  switch (c.state) {
    case "verified":
      return {
        label: "Signed",
        tone: "good",
        detail: [...new Set(c.signers.map((s) => s.name))].join(", "),
      };
    case "unverified":
      return {
        label: "Not Trusted",
        tone: "bad",
        detail: c.problems[0] ?? "",
      };
    case "unsigned":
      return { label: "Unsigned", tone: "warn", detail: "" };
  }
  return { label: "Not Checked", tone: "neutral", detail: "" };
}

export const signerText = (s: Signer) => s.subject || s.name;

/** builtFrom is the repository an image's trusted provenance names. */
export function builtFrom(c: Check | null) {
  if (!c) return "";
  return (
    c.attestations.find((a) => a.repository)?.repository ??
    c.signers.find((s) => s.repository)?.repository ??
    ""
  );
}

/** base says whether an image's base still gets updates. */
export function baseState(b: Base): { label: string; tone: string } | null {
  if (b.retired) return { label: "No More Updates", tone: "bad" };
  if (b.outdated) return { label: "Newer Build", tone: "warn" };
  if (b.error) return { label: "Not Checked", tone: "neutral" };
  if (b.name || b.ends) return { label: "Current", tone: "good" };
  return null;
}

/** ruleText says what a rule asks for. */
export function ruleText(r: Rule, roots: Root[]) {
  const names = r.signers.map(
    (s) => s.subject || roots.find((x) => x.id === s.root)?.name || "a key",
  );
  const by = names.length ? names.join(" or ") : "any trusted key";
  const from = r.repositories.length
    ? `, built from ${r.repositories.join(" or ")}`
    : "";
  return `Signed by ${by}${from}`;
}

export const outcomeTones: Record<Decision["outcome"], string> = {
  passed: "good",
  warned: "warn",
  blocked: "bad",
};
export const outcomeLabels: Record<Decision["outcome"], string> = {
  passed: "Passed",
  warned: "Warned",
  blocked: "Blocked",
};

/** lines turns a text area into a list. */
export const lines = (text: string) =>
  text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

/** releaseLines and parseReleases write releases one to a line, the date
 * last. */
export const releaseLines = (list: Release[]) =>
  list.map((r) => `${r.system} ${r.ends}`).join("\n");

export function parseReleases(text: string): Release[] | string {
  const out: Release[] = [];
  for (const line of lines(text)) {
    const m = /^(.+?)\s+(\d{4}-\d{2}-\d{2})$/.exec(line);
    if (!m || Number.isNaN(Date.parse(m[2])))
      return `"${line}" needs a release and a date, such as debian 12 2028-06-30.`;
    out.push({ system: m[1], ends: m[2] });
  }
  return out;
}

/** searchPath is the request for what a person typed: a package URL, or a
 * part of a name. */
export function searchPath(text: string, licence: string, offset: number) {
  const q = new URLSearchParams({ limit: "50", offset: String(offset) });
  const t = text.trim();
  if (t) q.set(t.startsWith("pkg:") ? "purl" : "q", t);
  if (licence.trim()) q.set("licence", licence.trim());
  return "/supply-chain/components?" + q;
}

/** shortName is an image without its digest. */
export const shortName = (ref: string) => ref.split("@")[0];

/** dayFrom is a date field's value some days from now. */
export const dayFrom = (days: number, now = new Date()) =>
  new Date(now.getTime() + days * 86_400_000).toISOString().slice(0, 10);

/** day shows a date without a time, which is the same everywhere. */
export const day = (date: string) => formatDate(date + "T00:00:00");

export const formats: Record<string, string> = {
  cyclonedx: "CycloneDX",
  spdx: "SPDX",
};
