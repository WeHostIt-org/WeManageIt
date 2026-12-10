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
};
export const actionLabel = (a: string) => actionLabels[a] ?? a;

/** inviteLink is an invitation's full address on this instance. */
export const inviteLink = (path: string) => location.origin + path;
