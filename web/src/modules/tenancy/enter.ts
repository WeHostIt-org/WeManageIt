// Small tenancy helpers the sign-in page and the app shell share, kept
// apart from the tenant pages so the sign-in bundle stays small.
import { api } from "../../lib/api";
import type { TenancyMe } from "./types";

/** loadTenancy reads the person's tenancy; null where Core has none (an
 * older Core, or a refusal), which the app treats as the platform. */
export async function loadTenancy(): Promise<TenancyMe | null> {
  try {
    return await api<TenancyMe>("/tenancy/me");
  } catch {
    return null;
  }
}

/** tenantFromPath is the slug of a tenant's sign-in address, /t/<slug>. */
export function tenantFromPath(path = location.pathname) {
  const m = /^\/t\/([a-z][a-z0-9-]{1,38}[a-z0-9])\/?$/.exec(path);
  return m ? m[1] : "";
}

/** enterTenant makes the browser session act in a tenant (a slug, or
 * "platform"), then reloads so every page starts fresh in it. */
export async function enterTenant(slug: string) {
  await api("/tenancy/switch", "POST", { tenant: slug });
  location.replace("/");
}

// A tenant invitation link (?tenant-invite=) opened before signing in is
// kept for this tab, so it can be joined once the person signs in.
const pendingKey = "wmi-tenant-invite";
export const invitationFromURL = () =>
  new URLSearchParams(location.search).get("tenant-invite") ?? "";
export function keepInvitation(token: string) {
  try {
    if (token) sessionStorage.setItem(pendingKey, token);
    else sessionStorage.removeItem(pendingKey);
  } catch {
    // Storage may be off; the person opens the link again after signing in.
  }
}
export function pendingInvitation() {
  try {
    return sessionStorage.getItem(pendingKey) ?? "";
  } catch {
    return "";
  }
}

export type TenantOffer = {
  tenant: string;
  slug: string;
  role: string;
  roleName?: string;
  note: string;
  expiresAt: string;
  /** The tenant's own identity provider, when it can accept with it. */
  provider?: string;
};
