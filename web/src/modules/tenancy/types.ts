// Shapes of the tenancy API (internal/tenancy, docs/TENANTS.md).

export type TenantRole = "owner" | "admin" | "operator" | "billing" | "viewer";
export const tenantRoles: TenantRole[] = [
  "owner",
  "admin",
  "operator",
  "billing",
  "viewer",
];
export const roleLabels: Record<string, string> = {
  owner: "Tenant Owner",
  admin: "Tenant Admin",
  operator: "Operator",
  billing: "Billing",
  viewer: "Viewer",
  platform: "Platform Staff",
};
export const roleLabel = (r: string) => roleLabels[r] ?? r;

export type SupportGrant = { id: string; expiresAt: string; reason: string };

/** TenantAccess is a tenant a person may act in, and their role there. */
export type TenantAccess = {
  id: number;
  slug: string;
  name: string;
  status: TenantStatus;
  role: string;
  support?: SupportGrant;
};

export type TenantStatus = "active" | "suspended" | "pending" | "archived";

export type TenancyMe = {
  current: TenantAccess | null;
  choosing: boolean;
  staff: boolean;
  tenants: TenantAccess[];
  enabled: boolean;
  /** Set on a tenant's own domain: only that tenant is offered. */
  domain?: boolean;
};

export type TenantUsage = {
  members: number;
  pendingInvitations: number;
  openSupport: number;
  activeSessions: number;
};

export type TenantRecord = {
  id: number;
  slug: string;
  name: string;
  status: TenantStatus;
  statusReason: string;
  statusChangedAt?: string;
  statusChangedBy: string;
  ownerContact: string;
  externalRef: string;
  archivedAt?: string;
  retainUntil?: string;
  version: number;
  createdAt: string;
  updatedAt: string;
  createdBy: string;
  usage: TenantUsage;
};

export type TenantMember = {
  userId: string;
  username: string;
  displayName: string;
  email: string;
  role: TenantRole;
  mfa: boolean;
  addedBy: string;
  addedAt: string;
  removedAt?: string;
  removedBy?: string;
};

export type TenantInvitation = {
  id: string;
  role: TenantRole;
  note: string;
  createdBy: string;
  createdAt: string;
  expiresAt: string;
  state: "open" | "accepted" | "revoked" | "expired";
  acceptedBy: string;
};

export type NewInvitation = TenantInvitation & { token: string; path: string };

export type TenantEvent = {
  id: number;
  at: string;
  actor: string;
  action: string;
  resource: string;
  outcome: string;
  details?: Record<string, unknown>;
};

export type TenantPolicy = {
  mfaRequired: boolean;
  sessionHours: number;
  ipAllow: string[];
  version: number;
};

export type TenancySettings = {
  enabled: boolean;
  appRoleReady: boolean;
  appRoleProblem: string;
  version: number;
};

export type TenantView = {
  tenant: TenantAccess;
  members: number;
  statusReason: string;
  policy: TenantPolicy;
  /** The sections of the tenant view this person sees. */
  sections: TenantSectionKey[];
  /** The tenant's branding, left out when the platform withheld it. */
  brand?: TenantBrand;
};

/** TenantBrand is a tenant's branding (internal/tenancy/brand.go). */
export type TenantBrand = {
  accentLight: string;
  accentDark: string;
  signInText: string;
  logo: boolean;
  icon: boolean;
  version: number;
  updatedAt?: string;
  updatedBy?: string;
};

/** TenantDomain is one of a tenant's own domains (domains.go). */
export type TenantDomain = {
  id: string;
  domain: string;
  status: "pending" | "verified" | "removed";
  recordName: string;
  recordValue: string;
  createdAt: string;
  createdBy: string;
  checkedAt?: string;
  checkError: string;
  verifiedAt?: string;
  removedAt?: string;
  removedBy?: string;
  /** Why the domain maps only once the platform approves it (stage 8). */
  needsApproval?: string;
  approvedAt?: string;
  approvedBy?: string;
  /** When the daily check of a verified domain's record started failing. */
  failingSince?: string;
};

/** DomainBrand is what a tenant domain's sign-in page shows. */
export type DomainBrand = {
  name?: string;
  slug?: string;
  brand?: TenantBrand;
};

export type OnboardingStep = {
  key: string;
  label: string;
  section: string;
  done: boolean;
};
export type Onboarding = {
  steps: OnboardingStep[];
  dismissed: boolean;
  done: boolean;
};

/** The tenant view's sections (internal/tenancy/sections.go), in the order
 * its tabs show them. */
export const tenantSectionKeys = [
  "tenant/overview",
  "tenant/servers",
  "tenant/stacks",
  "tenant/secrets",
  "tenant/logs",
  "tenant/web-analytics",
  "tenant/errors",
  "tenant/network",
  "tenant/notifications",
  "tenant/members",
  "tenant/invitations",
  "tenant/activity",
  "tenant/policy",
  "tenant/sections",
  "tenant/usage",
  "tenant/billing",
  "tenant/branding",
  "tenant/domains",
  "tenant/chatops",
  "tenant/api-keys",
  "tenant/account",
] as const;
export type TenantSectionKey = (typeof tenantSectionKeys)[number];

export type TenantSection = {
  key: TenantSectionKey;
  label: string;
  managers: boolean;
  fixed: boolean;
};

/** TenantSections is the Sections tab of the tenant view. */
export type TenantSections = {
  catalog: TenantSection[];
  visible: TenantSectionKey[];
  roles: Partial<Record<"operator" | "billing" | "viewer", string[]>>;
};

/** PlatformSections is a tenant's sections as platform staff set them. */
export type PlatformSections = {
  catalog: TenantSection[];
  withheld: string[];
};

export const statusLabels: Record<TenantStatus, string> = {
  active: "Active",
  suspended: "Suspended",
  pending: "Pending",
  archived: "Archived",
};
export const statusTone = (s: TenantStatus) =>
  s === "active" ? "good" : s === "suspended" ? "warn" : "neutral";

/** Activity names, as people read them. */
export const actionLabels: Record<string, string> = {
  "tenancy.tenant.create": "Tenant created",
  "tenancy.tenant.update": "Tenant details changed",
  "tenancy.tenant.suspend": "Tenant suspended",
  "tenancy.tenant.resume": "Tenant resumed",
  "tenancy.tenant.archive": "Tenant archived",
  "tenancy.tenant.export": "Tenant exported",
  "tenancy.member.add": "Member added",
  "tenancy.member.role": "Member's role changed",
  "tenancy.member.remove": "Member removed",
  "tenancy.invitation.create": "Invitation created",
  "tenancy.invitation.revoke": "Invitation revoked",
  "tenancy.invitation.accept": "Invitation accepted",
  "tenancy.policy.update": "Security policy changed",
  "tenancy.support.start": "Support access started",
  "tenancy.support.enter": "Support access entered",
  "tenancy.support.end": "Support access ended",
  "tenancy.sections.update": "Sections changed",
  "tenancy.sections.withhold": "Sections withheld by the platform",
  "tenancy.branding.update": "Branding changed",
  "tenancy.branding.upload": "Logo or icon uploaded",
  "tenancy.branding.remove": "Logo or icon removed",
  "tenancy.domain.add": "Domain added",
  "tenancy.domain.verify": "Domain verification tried",
  "tenancy.domain.remove": "Domain removed",
  "tenancy.onboarding.update": "Getting started list changed",
  "tenancy.billing.settings": "Billing settings changed",
  "tenancy.billing.secret": "Billing signing secret made",
  "tenancy.billing.link": "Billing link changed",
  "tenancy.billing.signal": "Billing status reported",
  "tenancy.billing.override": "Billing overridden",
  "tenancy.billing.suspend": "Suspended for billing",
};
export const actionLabel = (a: string) => actionLabels[a] ?? a;

/** inviteLink is an invitation's full address on this instance. */
export const inviteLink = (path: string) => location.origin + path;

/** Limit is one kind's limits (internal/tenancy/quota.go): soft warns,
 * hard refuses; null is none. */
export type Limit = { soft: number | null; hard: number | null };
export type Limits = Record<string, Limit>;

/** QuotaKind is a metered quantity, as the usage overview lists it. */
export type QuotaKind = {
  key: string;
  label: string;
  unit: "count" | "bytes" | "tokens" | "requests" | "millicpus";
  period: "" | "month" | "minute";
  enforced: boolean;
  /** perServer caps a tenant's containers on each offered server; it is
   * counted on the server, so usage pages do not show it. */
  perServer?: boolean;
};

/** Meter is one kind's use against its limits. */
export type Meter = {
  kind: string;
  label: string;
  unit: QuotaKind["unit"];
  period: QuotaKind["period"];
  enforced: boolean;
  used: number;
  soft: number | null;
  hard: number | null;
  state: "ok" | "near" | "at" | "over";
};

export type Plan = {
  id: number;
  name: string;
  description: string;
  limits: Limits;
  archived: boolean;
  version: number;
  tenants: number;
  updatedAt: string;
  updatedBy: string;
};

export type Quota = {
  tenantId: number;
  planId: number | null;
  planName: string;
  overrides: Limits;
  limits: Limits;
  usage: Meter[];
  version: number;
  updatedAt?: string;
  updatedBy: string;
};

export type QuotaSaved = Quota & { below: string[] };

export type Consumer = Meter & {
  tenantId: number;
  slug: string;
  name: string;
  status: TenantStatus;
  plan: string;
};

export type UsageOverview = { kinds: QuotaKind[]; consumers: Consumer[] };

export type OwnUsage = {
  plan: string;
  usage: Meter[];
  history: { day: string; values: Record<string, number> }[];
};

/** A server and how it is offered to tenants (GET /api/tenancy/nodes). */
export type NodeMode = "platform" | "shared" | "dedicated";
export type TenantNode = {
  id: string;
  name: string;
  mode: NodeMode;
  tenantId: number | null;
  tenantName: string;
  tenantSlug: string;
  online: boolean;
  ready: boolean;
  version: number;
  changedAt?: string | null;
  changedBy: string;
};
export type TenantNodeSaved = { node: TenantNode; remaining: string[] };

/** NodeShare is a tenant's share of a shared server
 * (internal/tenancy/shares.go); null is no share of that kind. */
export type NodeShare = {
  tenantId: number;
  tenantName: string;
  containers: number | null;
  memory: number | null;
  milliCpus: number | null;
  disk: number | null;
  version: number;
  changedAt: string | null;
  changedBy: string;
};
export type NodeShares = {
  server: string;
  mode: NodeMode;
  shares: NodeShare[];
};

/** BillingSettings is the billing integration (internal/tenancy/billing.go).
 * The signing secret itself is never returned after it is made. */
export type BillingSettings = {
  signals: boolean;
  autoSuspend: boolean;
  graceDays: number;
  secretSet: boolean;
  secretSetAt?: string;
  previousUntil?: string;
  refused: number;
  lastRefusedAt?: string;
  lastRefusedReason: string;
  endpoint: string;
  /** brakeLimit is how many tenants automatic suspension suspends in any
   * 24 hours at most. */
  brakeLimit: number;
  /** signalSources are the addresses and ranges signals are accepted
   * from; empty accepts any. */
  signalSources: string[];
  webhook: BillingWebhook;
  version: number;
  updatedAt: string;
  updatedBy: string;
};
/** BillingWebhook is the outbound webhook (internal/tenancy/webhooks.go). */
export type BillingWebhook = {
  on: boolean;
  url: string;
  secretSet: boolean;
  secretSetAt?: string;
  pending: number;
  failed: number;
  lastError: string;
  lastDelivered?: string;
};
export type NewBillingSecret = {
  secret: string;
  previousUntil?: string;
  settings: BillingSettings;
};
export type BillingStatus = "none" | "current" | "overdue" | "cancelled";
/** BillingLink is a tenant's link with an outside billing system. */
export type BillingLink = {
  tenantId: number;
  slug: string;
  name: string;
  tenantStatus: TenantStatus;
  linked: boolean;
  link: string;
  customerRef: string;
  subscriptionRef: string;
  status: BillingStatus;
  overdueSince?: string;
  suspendsAt?: string;
  lastSignalAt?: string;
  holdUntil?: string;
  holdReason: string;
  billingSuspended: boolean;
  planId: number | null;
  planName: string;
  version: number;
  updatedAt?: string;
  updatedBy: string;
};
export type BillingSignal = {
  signalId: string;
  status: "" | "current" | "overdue" | "cancelled";
  occurredAt?: string;
  receivedAt: string;
  outcome: "applied" | "unchanged" | "ignored" | "refused";
  detail: string;
};
export type TenantBilling = BillingLink & { signals: BillingSignal[] };
/** OwnBilling is a tenant's billing status as its members read it. */
export type OwnBilling = {
  plan: string;
  status: BillingStatus;
  overdueSince?: string;
  readOnlyFrom?: string;
  suspendedForBilling: boolean;
};
export const billingStatusLabels: Record<BillingStatus, string> = {
  none: "Not Linked",
  current: "Current",
  overdue: "Overdue",
  cancelled: "Cancelled",
};
export const billingStatusTone = (s: BillingStatus) =>
  s === "current"
    ? "good"
    : s === "overdue" || s === "cancelled"
      ? "warn"
      : "neutral";
