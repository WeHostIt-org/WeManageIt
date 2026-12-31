// The tenant view's pages, in the groups of its sidebar. A page is one
// section (internal/tenancy/sections.go); what the server says a person does
// not see is left out, and so is a group with nothing left in it.
export type TenantPage = { id: string; label: string };
export type TenantGroup = { label: string; pages: TenantPage[] };

const g = (label: string, ...pages: [string, string][]): TenantGroup => ({
  label,
  pages: pages.map(([id, label]) => ({ id, label })),
});

export const tenantGroups: TenantGroup[] = [
  g(
    "Home",
    ["overview", "Overview"],
    ["welcome", "Welcome"],
    ["notifications", "Notifications"],
  ),
  g(
    "Infrastructure",
    ["servers", "Servers"],
    ["stacks", "Stacks"],
    ["network", "Network"],
    ["secrets", "Secrets"],
    ["flows", "Flows"],
    ["plugins", "Plugins"],
  ),
  g(
    "Observe",
    ["metrics", "Metrics"],
    ["logs", "Logs"],
    ["web-analytics", "Web Analytics"],
    ["advertising", "Advertising"],
    ["errors", "Errors"],
    ["oncall", "On-Call"],
    ["status-page", "Status Page"],
  ),
  g(
    "Knowledge",
    ["docs", "Docs"],
    ["runbooks", "Runbooks"],
    ["knowledge", "AI Knowledge"],
  ),
  g(
    "People & Access",
    ["members", "Members"],
    ["invitations", "Invitations"],
    ["roles", "Roles"],
    ["groups", "Groups"],
    ["sign-in", "Sign-In"],
    ["policy", "Security Policy"],
    ["api-keys", "API Keys"],
    ["activity", "Activity"],
    ["account", "Your Account"],
  ),
  g(
    "Settings",
    ["customers", "Customers"],
    ["usage", "Usage"],
    ["billing", "Billing"],
    ["branding", "Branding"],
    ["domains", "Domains"],
    ["email", "Email"],
    ["sections", "Sections"],
    ["chatops", "ChatOps"],
  ),
];

/** The section that shows a page, where it is not the page's own. */
const shownBy: Record<string, string> = { metrics: "logs" };
/** Pages every member has whatever the sections say. */
const always = new Set(["overview", "welcome", "account"]);

/** The tabs of the On-Call page, with the address of each: the platform's
 * own pages have the same, so links in notifications work in both. */
export const onCallTabs = [
  { id: "overview", label: "Overview", hash: "#Incidents%20overview" },
  { id: "incidents", label: "Incidents", hash: "#Incidents" },
  { id: "schedules", label: "Schedules", hash: "#On-call" },
  { id: "escalation", label: "Escalation", hash: "#Escalation%20policies" },
  { id: "you", label: "You", hash: "#My%20on-call" },
  { id: "reports", label: "Reports", hash: "#Incident%20reports" },
  { id: "setup", label: "Set Up", hash: "#Incident%20settings" },
];

/** onCallTab is the tab an address opens. */
export const onCallTab = (hash: string) =>
  hash.startsWith("#incident/")
    ? "incidents"
    : (onCallTabs.find((t) => t.hash === hash.split("?")[0])?.id ?? "overview");

/** The pages whose own views have an address. */
const addresses: [RegExp, string][] = [
  [/^#Errors(\?|$)/, "errors"],
  [/^#docs\//, "docs"],
  [
    /^#(incident\/|Incidents|On-call|My%20on-call|Escalation%20policies|Incident%20(settings|reports))/,
    "oncall",
  ],
  [/^#Flows(\?|$)/, "flows"],
  [/^#(Runbooks|runbook\/|runbook-run\/)/, "runbooks"],
];

/** pageAt is the page an address opens, as links in notifications and in
 * the pages themselves have them. */
export const pageAt = (hash: string) =>
  // Every page also has a plain address, #tenant/ and its name.
  /^#tenant\/([a-z-]+)(\?|$)/.exec(hash)?.[1] ??
  addresses.find(([at]) => at.test(hash))?.[1];

/** visibleGroups keeps the pages a person sees. */
export function visibleGroups(
  sections: string[] | undefined,
  support: boolean,
): TenantGroup[] {
  const shown = new Set(sections ?? []);
  return tenantGroups
    .map((group) => ({
      ...group,
      pages: group.pages.filter((p) =>
        p.id === "account"
          ? !support
          : always.has(p.id) || shown.has("tenant/" + (shownBy[p.id] ?? p.id)),
      ),
    }))
    .filter((group) => group.pages.length > 0);
}
