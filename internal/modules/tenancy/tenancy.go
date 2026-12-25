// Package tenancy serves the Tenants pages, tenant members' own pages,
// tenant invitations and the choice of tenant.
package tenancy

import (
	"net/http"

	core "wemanageit/internal/tenancy"
)

// Register adds the tenancy routes (docs/TENANCY.md); the handlers, the
// gate and the schema are in internal/tenancy. private routes run behind sign-in and
// the gate; public ones are the invitation pages, which nobody is signed in
// for. Every route is in the API catalog (internal/modules/api/spec.go).
func Register(private, public *http.ServeMux, m *core.Module) {
	// Platform staff, in the platform tenant, with tenants.manage (and
	// tenants.support for support access).
	private.HandleFunc("GET /api/tenancy/settings", m.GetSettings)
	private.HandleFunc("PUT /api/tenancy/settings", m.PutSettings)
	private.HandleFunc("GET /api/tenants", m.ListTenants)
	private.HandleFunc("POST /api/tenants", m.CreateTenant)
	private.HandleFunc("GET /api/tenants/{id}", m.GetTenant)
	private.HandleFunc("PUT /api/tenants/{id}", m.UpdateTenant)
	private.HandleFunc("POST /api/tenants/{id}/suspend", m.SuspendTenant)
	private.HandleFunc("POST /api/tenants/{id}/resume", m.ResumeTenant)
	private.HandleFunc("POST /api/tenants/{id}/archive", m.ArchiveTenant)
	private.HandleFunc("GET /api/tenants/{id}/members", m.PlatformMembers)
	private.HandleFunc("POST /api/tenants/{id}/members", m.PlatformAddMember)
	private.HandleFunc("PUT /api/tenants/{id}/members/{user}", m.PlatformSetRole)
	private.HandleFunc("DELETE /api/tenants/{id}/members/{user}", m.PlatformRemoveMember)
	private.HandleFunc("GET /api/tenants/{id}/invitations", m.PlatformInvitations)
	private.HandleFunc("POST /api/tenants/{id}/invitations", m.PlatformInvite)
	private.HandleFunc("DELETE /api/tenants/{id}/invitations/{invitation}", m.PlatformRevoke)
	private.HandleFunc("GET /api/tenants/{id}/activity", m.PlatformActivity)
	private.HandleFunc("GET /api/tenants/{id}/export", m.ExportTenant)
	private.HandleFunc("POST /api/tenants/{id}/support", m.StartSupport)
	private.HandleFunc("GET /api/tenants/{id}/sections", m.GetTenantSections)
	private.HandleFunc("PUT /api/tenants/{id}/sections", m.PutTenantSections)
	// Servers offered to tenants: shared or dedicated (TN5).
	private.HandleFunc("GET /api/tenancy/nodes", m.ListNodes)
	private.HandleFunc("PUT /api/tenancy/nodes/{id}", m.PutNode)
	private.HandleFunc("GET /api/tenancy/nodes/{id}/shares", m.ListShares)
	private.HandleFunc("PUT /api/tenancy/nodes/{id}/shares/{tenant}", m.PutShare)
	// Plans, quotas and usage: platform staff with tenants.quotas.
	private.HandleFunc("GET /api/tenancy/plans", m.ListPlans)
	private.HandleFunc("POST /api/tenancy/plans", m.CreatePlan)
	private.HandleFunc("PUT /api/tenancy/plans/{plan}", m.UpdatePlan)
	private.HandleFunc("GET /api/tenancy/usage", m.GetOverview)
	private.HandleFunc("GET /api/tenancy/usage/daily", m.GetDailyUsage)
	private.HandleFunc("GET /api/tenants/{id}/quota", m.GetQuota)
	private.HandleFunc("PUT /api/tenants/{id}/quota", m.PutQuota)
	// Billing links, the usage export, signals and overrides: platform
	// staff with tenants.billing (TN7).
	private.HandleFunc("GET /api/tenancy/billing", m.GetBillingSettings)
	private.HandleFunc("PUT /api/tenancy/billing", m.PutBillingSettings)
	private.HandleFunc("POST /api/tenancy/billing/secret", m.RotateBillingSecret)
	private.HandleFunc("PUT /api/tenancy/billing/webhook", m.PutBillingWebhook)
	private.HandleFunc("POST /api/tenancy/billing/webhook/secret", m.RotateWebhookSecret)
	private.HandleFunc("GET /api/tenancy/billing/links", m.ListBillingLinks)
	private.HandleFunc("GET /api/tenancy/billing/usage", m.ExportUsage)
	private.HandleFunc("GET /api/tenants/{id}/billing", m.GetTenantBilling)
	private.HandleFunc("PUT /api/tenants/{id}/billing", m.PutTenantBilling)
	private.HandleFunc("POST /api/tenants/{id}/billing/override", m.OverrideBilling)
	// Anyone signed in, in any tenant or while choosing one.
	private.HandleFunc("GET /api/tenancy/me", m.GetMe)
	private.HandleFunc("POST /api/tenancy/switch", m.SwitchTenant)
	private.HandleFunc("POST /api/tenancy/invitations/join", m.JoinInvitation)
	private.HandleFunc("POST /api/tenancy/support/{id}/end", m.EndSupport)
	// A tenant's own Owners and Admins (members read), inside the tenant.
	private.HandleFunc("GET /api/tenant", m.OwnTenant)
	private.HandleFunc("GET /api/tenant/members", m.OwnMembers)
	private.HandleFunc("PUT /api/tenant/members/{user}", m.OwnSetRole)
	private.HandleFunc("DELETE /api/tenant/members/{user}", m.OwnRemoveMember)
	private.HandleFunc("GET /api/tenant/invitations", m.OwnInvitations)
	private.HandleFunc("POST /api/tenant/invitations", m.OwnInvite)
	private.HandleFunc("DELETE /api/tenant/invitations/{invitation}", m.OwnRevoke)
	private.HandleFunc("GET /api/tenant/activity", m.OwnActivity)
	private.HandleFunc("GET /api/tenant/policy", m.GetPolicy)
	private.HandleFunc("PUT /api/tenant/policy", m.PutPolicy)
	private.HandleFunc("GET /api/tenant/sections", m.OwnSections)
	private.HandleFunc("PUT /api/tenant/sections", m.PutOwnSections)
	private.HandleFunc("GET /api/tenant/usage", m.OwnUsage)
	private.HandleFunc("GET /api/tenant/billing", m.GetOwnBilling)
	// The tenant's servers and containers, and their logs and metrics (TN5).
	private.HandleFunc("GET /api/tenant/servers", m.OwnServers)
	private.HandleFunc("GET /api/tenant/servers/{id}/containers", m.OwnServerContainers)
	// Writes on the tenant's own containers and inline Compose Stacks (TN5):
	// Operators and above, through the workload policy.
	private.HandleFunc("POST /api/tenant/servers/{id}/containers", m.CreateContainer)
	private.HandleFunc("POST /api/tenant/servers/{id}/containers/{container}/{action}", m.ContainerAction)
	private.HandleFunc("DELETE /api/tenant/servers/{id}/containers/{container}", m.RemoveContainer)
	private.HandleFunc("GET /api/tenant/stacks", m.OwnStacks)
	private.HandleFunc("GET /api/tenant/apps", m.OwnApps)
	private.HandleFunc("GET /api/tenant/start", m.OwnStartPage)
	private.HandleFunc("PUT /api/tenant/start", m.PutStartPage)
	private.HandleFunc("POST /api/tenant/apps/{source}/{app}/install", m.InstallApp)
	private.HandleFunc("POST /api/tenant/stacks", m.CreateStack)
	private.HandleFunc("GET /api/tenant/stacks/{id}", m.OwnStack)
	private.HandleFunc("PUT /api/tenant/stacks/{id}", m.UpdateStack)
	private.HandleFunc("POST /api/tenant/stacks/{id}/{action}", m.StackAction)
	private.HandleFunc("DELETE /api/tenant/stacks/{id}", m.RemoveStack)
	// The tenant's own secrets: names for every member, changes and reveals
	// for its Owners and Admins.
	private.HandleFunc("GET /api/tenant/secrets", m.OwnSecrets)
	private.HandleFunc("POST /api/tenant/secrets", m.CreateSecret)
	private.HandleFunc("PUT /api/tenant/secrets/{id}", m.UpdateSecret)
	private.HandleFunc("DELETE /api/tenant/secrets/{id}", m.DeleteSecret)
	private.HandleFunc("POST /api/tenant/secrets/{id}/reveal", m.RevealSecret)
	private.HandleFunc("PUT /api/tenant/secret-settings", m.SaveSecretSettings)
	private.HandleFunc("POST /api/tenant/secret-requests/{id}/{action}", m.AnswerSecretRequest)
	private.HandleFunc("GET /api/tenant/logs", m.OwnLogs)
	private.HandleFunc("GET /api/tenant/metrics", m.OwnMetrics)
	// Branding, the tenant's own domains and the getting started list (TN6).
	private.HandleFunc("GET /api/tenant/branding", m.GetBranding)
	private.HandleFunc("PUT /api/tenant/branding", m.PutBranding)
	private.HandleFunc("GET /api/tenant/branding/{asset}", m.GetBrandAsset)
	private.HandleFunc("PUT /api/tenant/branding/{asset}", m.PutBrandAsset)
	private.HandleFunc("DELETE /api/tenant/branding/{asset}", m.DeleteBrandAsset)
	private.HandleFunc("GET /api/tenant/domains", m.OwnDomains)
	private.HandleFunc("POST /api/tenant/domains", m.AddDomain)
	private.HandleFunc("POST /api/tenant/domains/{id}/verify", m.VerifyDomain)
	private.HandleFunc("DELETE /api/tenant/domains/{id}", m.RemoveDomain)
	private.HandleFunc("GET /api/tenant/onboarding", m.GetOnboarding)
	private.HandleFunc("PUT /api/tenant/onboarding", m.PutOnboarding)
	private.HandleFunc("GET /api/tenant/my-onboarding", m.MyOnboarding)
	private.HandleFunc("PUT /api/tenant/my-onboarding", m.PutMyOnboarding)
	private.HandleFunc("DELETE /api/tenant/my-onboarding", m.ResetMyOnboarding)
	private.HandleFunc("PUT /api/tenant/my-onboarding/tours/{id}", m.PutMyTour)
	private.HandleFunc("GET /api/tenant/onboarding-settings", m.OnboardingSettings)
	private.HandleFunc("PUT /api/tenant/onboarding-settings", m.PutOnboardingSettings)
	private.HandleFunc("POST /api/tenant/onboarding-reset", m.ResetOnboarding)
	// Platform staff: a tenant's domains, and taking one down.
	private.HandleFunc("GET /api/tenants/{id}/domains", m.PlatformDomains)
	private.HandleFunc("DELETE /api/tenants/{id}/domains/{domain}", m.PlatformRemoveDomain)
	private.HandleFunc("POST /api/tenants/{id}/domains/{domain}/approve", m.PlatformApproveDomain)
	// Invitation pages: rate limited per address, small bodies only.
	public.HandleFunc("POST /api/tenancy/invitations/offer", m.GetOffer)
	public.HandleFunc("POST /api/tenancy/invitations/accept", m.Accept)
	// A tenant domain's sign-in page reads the tenant's name and branding
	// from the Host; every other host gets nothing (TN6).
	public.HandleFunc("GET /api/tenancy/brand", m.PublicBrand)
	public.HandleFunc("GET /api/tenancy/brand/{asset}", m.PublicBrandAsset)
	// Signed billing signals from an outside billing system (TN7): verified,
	// rate limited and size limited before anything else.
	public.HandleFunc("POST /api/tenancy/billing/signal", m.BillingSignal)
}
