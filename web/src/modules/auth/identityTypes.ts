// Shared shapes for Identity & access. They mirror internal/modules/auth.

export type ProviderPolicy = {
  icon: string;
  order: number;
  default: boolean;
  domains: string[] | null;
  tenantClaim: string;
  tenants: string[] | null;
  provisioning: "" | "off" | "invite" | "jit";
  approval: "" | "required" | "none";
  enforceRoles: string[] | null;
  enforceWorkspaces: string[] | null;
  maxRole: string;
  requireMapping: boolean;
  entitlementHours: number;
  secretExpires: string;
  trustMfa: boolean;
  mfaValues: string[] | null;
  phishingResistantValues: string[] | null;
  maxAuthAgeMinutes: number;
  reauthHours: number;
  guests?: boolean;
  /** customers makes new sign-ins customers of the Work service desk. */
  customers?: boolean;
  usernameClaim?: string;
  emailClaim?: string;
  syncProfile?: boolean;
};

export type ClaimInfo = { name: string; type: string; value: string };

/** What a provider's claims would name and give a new account (redacted). */
export type AccountProfile = {
  username: string;
  usernameClaim: string;
  email: string;
  emailClaim: string;
  emailUnverified: boolean;
  displayName: string;
};

export type Rename = {
  userId: string;
  from: string;
  to: string;
  claim: string;
  reason: string;
};
export type RenamePlan = {
  renames: Rename[];
  skipped: Rename[];
  applied: boolean;
};

export type Evaluation = {
  matched: Mapping[];
  role: string;
  workspaces: Record<string, string>;
  denied: boolean;
  capped: boolean;
  problems: string[];
};

export type ProviderTest = {
  at: string;
  by: string;
  version: number;
  staged: boolean;
  ok: boolean;
  error: string;
  subject: string;
  claims: ClaimInfo[] | null;
  groups: string[] | null;
  groupsComplete: boolean;
  tenant: string;
  tenantAllowed: boolean;
  mapping: Evaluation | null;
  account?: AccountProfile | null;
  usernameTaken?: boolean;
};

export type ProviderHealth = {
  lastSuccess: string | null;
  lastFailure: string | null;
  lastError: string;
  test: ProviderTest | null;
};

export type IdentityProvider = {
  id: string;
  name: string;
  kind: string;
  issuer: string;
  clientId: string;
  enabled: boolean;
  version: number;
  hasSecret: boolean;
  hasCA: boolean;
  directory: { groups?: string; nestedGroups?: boolean } & Record<
    string,
    unknown
  >;
  lastSync: string;
  syncError: string;
  policy: ProviderPolicy;
  health: ProviderHealth;
  warnings: string[] | null;
  staged: boolean;
  rollback: boolean;
  /** Whether people can sign up through this provider, and why. */
  signup?: { open: boolean; reason: string };
};

export type Condition = { claim: string; op: string; values: string[] };

export type Mapping = {
  id: string;
  providerId: string;
  provider: string;
  group: string;
  target: string;
  targetName: string;
  effect: "allow" | "deny";
  conditions: Condition[] | null;
  role: string;
  allowAdmin: boolean;
  note: string;
  status: "active" | "pending";
  approvedBy: string;
  createdBy: string;
  createdAt: string;
};

export type Account = {
  id: string;
  username: string;
  role: string;
  status: string;
};

export type WorkspaceRef = { id: string; name: string };

export const kindNames: Record<string, string> = {
  oidc: "OIDC",
  google: "Google",
  github: "GitHub",
  ldap: "LDAP",
  ad: "Active Directory",
  saml: "SAML",
};

export const isDirectory = (kind: string) => kind === "ldap" || kind === "ad";
export const reportsClaims = (kind: string) =>
  kind === "oidc" || kind === "google" || kind === "saml";

// provisioningWords says how a provider admits people it does not know.
export function provisioningWords(p: IdentityProvider) {
  if (isDirectory(p.kind))
    return p.directory.provision
      ? "Directory provisioning"
      : "Linked accounts only";
  if (p.policy.guests) return "Guests";
  // The effective result, after the instance's sign-up mode.
  if (p.signup)
    return p.signup.open
      ? "Self-signup"
      : p.policy.provisioning === "off"
        ? "Existing accounts only"
        : "Invitation only";
  switch (p.policy.provisioning) {
    case "off":
      return "Existing accounts only";
    case "invite":
      return "Invitation only";
    case "jit":
      return "On first sign-in";
  }
  return "Follows direct sign-up";
}

// providerState summarizes health in one status.
export function providerState(p: IdentityProvider): {
  tone: "good" | "warn" | "bad" | "neutral";
  words: string;
} {
  const h = p.health;
  if (!p.enabled) return { tone: "neutral", words: "Disabled" };
  if (
    h.lastFailure &&
    (!h.lastSuccess || new Date(h.lastFailure) > new Date(h.lastSuccess))
  )
    return { tone: "bad", words: "Failing" };
  if (p.syncError) return { tone: "bad", words: "Sync failing" };
  if (!h.lastSuccess && !h.test?.ok) return { tone: "warn", words: "Untested" };
  return { tone: "good", words: "Working" };
}

export const lines = (text: string) =>
  text
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
