package ai

import "strings"

// The permission tree's registry: the product's own workspaces (the
// categories) and pages, named by the same keys Sections and Quick Access
// use (workspace and workspace/page, from web/src/lib/workspaces.ts).
// TestCatalogMatchesWeb fails when a page is added to the web without
// being added here, so every new page joins the tree in the same change,
// off by default like everything else.

// Node is a category, page or tab of the tree.
type Node struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// categories are the workspaces.
var categories = []Node{
	{"dashboard", "Dashboard"},
	{"overview", "Overview"},
	{"infrastructure", "Infrastructure"},
	{"automation", "Automation"},
	{"backup-recovery", "Backup & recovery"},
	{"security-access", "Security & access"},
	{"integrations", "Integrations"},
	{"websites", "Websites"},
	{"web-views", "Web views"},
	{"file-sharing", "File sharing"},
	{"status", "Status"},
	{"incidents", "Incidents"},
	{"notifications", "Notifications"},
	{"observe", "Observe"},
	{"remote-access", "Remote access"},
	{"docs", "Docs"},
	{"ai", "Artificial intelligence"},
	{"iac", "Infrastructure as code"},
}

// pages are every workspace's pages.
var pages = []Node{
	{"dashboard/dashboard", "Dashboard"},
	{"dashboard/manage-dashboards", "Manage dashboards"},
	{"overview/overview", "Overview"},
	{"overview/search", "Search"},
	{"overview/resources", "Resources"},
	{"overview/activity", "Activity"},
	{"overview/service-logs", "Service logs"},
	{"overview/alerts", "Alerts"},
	{"overview/cost", "Cost"},
	{"infrastructure/infrastructure-overview", "Infrastructure overview"},
	{"infrastructure/inventory", "Inventory"},
	{"infrastructure/service-map", "Service map"},
	{"infrastructure/hardware", "Hardware"},
	{"infrastructure/environments", "Environments"},
	{"infrastructure/fleets", "Fleets"},
	{"infrastructure/app-templates", "App templates"},
	{"infrastructure/kubernetes", "Kubernetes"},
	{"infrastructure/docker-swarm", "Docker Swarm"},
	{"infrastructure/servers", "Servers"},
	{"infrastructure/hosts", "Hosts"},
	{"infrastructure/proxmox", "Proxmox"},
	{"infrastructure/cloud", "Cloud"},
	{"infrastructure/databases", "Databases"},
	{"infrastructure/monitoring", "Monitoring"},
	{"infrastructure/containers", "Containers"},
	{"infrastructure/images", "Images"},
	{"infrastructure/networks", "Networks"},
	{"infrastructure/volumes", "Volumes"},
	{"infrastructure/image-updates", "Image updates"},
	{"infrastructure/azure-containers", "Azure containers"},
	{"infrastructure/compose-stacks", "Compose stacks"},
	{"infrastructure/terminals", "Terminals"},
	{"automation/executions", "Executions"},
	{"automation/checkouts", "Checkouts"},
	{"automation/image-builds", "Image builds"},
	{"automation/build-runners", "Build runners"},
	{"automation/resource-syncs", "Resource syncs"},
	{"automation/gitops-automation", "GitOps automation"},
	{"automation/procedures", "Procedures"},
	{"automation/runbooks", "Runbooks"},
	{"automation/change-calendar", "Change calendar"},
	{"automation/actions", "Actions"},
	{"automation/flows", "Flows"},
	{"automation/apps", "Apps"},
	{"automation/connections", "Connections"},
	{"automation/storage", "Storage"},
	{"automation/data-tables", "Data tables"},
	{"automation/pipelines", "Pipelines"},
	{"automation/dependencies", "Dependencies"},
	{"automation/schedules", "Schedules"},
	{"automation/approvals", "Approvals"},
	{"automation/http-routes", "HTTP routes"},
	{"automation/triggers", "Triggers"},
	{"automation/workers", "Workers"},
	{"automation/versions", "Versions"},
	{"automation/changes-promotion", "Changes & promotion"},
	{"automation/delivery-settings", "Delivery settings"},
	{"automation/workspace-home", "Workspace home"},
	{"automation/folders", "Folders"},
	{"automation/trash", "Trash"},
	{"automation/workspace-settings", "Workspace settings"},
	{"backup-recovery/backups", "Backups"},
	{"backup-recovery/recovery", "Recovery"},
	{"backup-recovery/recovery-objectives", "Recovery objectives"},
	{"backup-recovery/recovery-plans", "Recovery plans"},
	{"security-access/security", "Security"},
	{"security-access/vulnerabilities", "Vulnerabilities"},
	{"security-access/software", "Software"},
	{"security-access/compliance", "Compliance"},
	{"security-access/fail2ban", "Fail2ban"},
	{"security-access/tenants", "Tenants"},
	{"security-access/firewall", "Firewall"},
	{"security-access/detections", "Detections"},
	{"security-access/file-integrity", "File Integrity"},
	{"security-access/cases", "Cases"},
	{"security-access/assessments", "Assessments"},
	{"security-access/hunt", "Hunt"},
	{"security-access/secret-scanning", "Secret Scanning"},
	{"security-access/security-reports", "Security Reports"},
	{"security-access/crowdsec", "CrowdSec"},
	{"security-access/intrusion-protection", "Intrusion protection"},
	{"security-access/identity-access", "Identity & access"},
	{"integrations/marketplace", "Marketplace"},
	{"integrations/plugin", "Plugin"},
	{"integrations/api", "API"},
	{"integrations/registries", "Registries"},
	{"integrations/git-repositories", "Git repositories"},
	{"integrations/git-webhooks", "Git webhooks"},
	{"integrations/shared-configuration", "Shared configuration"},
	{"integrations/import", "Import"},
	{"websites/sites", "Sites"},
	{"websites/content", "Content"},
	{"websites/assets", "Assets"},
	{"websites/code", "Code"},
	{"websites/preview", "Preview"},
	{"websites/onboarding-report", "Onboarding report"},
	{"websites/changes", "Changes"},
	{"websites/releases", "Releases"},
	{"file-sharing/shares", "Shares"},
	{"file-sharing/share-users", "Share Users"},
	{"file-sharing/protocols", "Protocols"},
	{"file-sharing/file-connections", "File Connections"},
	{"web-views/boards", "Boards"},
	{"web-views/web-apps", "Web apps"},
	{"web-views/embed-policy", "Embed policy"},
	{"status/status-overview", "Status overview"},
	{"status/monitors", "Monitors"},
	{"status/status-pages", "Status pages"},
	{"status/status-page-incidents", "Status page incidents"},
	{"status/maintenance", "Maintenance"},
	{"status/docker-sockets", "Docker sockets"},
	{"status/vantage-points", "Vantage points"},
	{"status/status-settings", "Status settings"},
	{"status/uptime-import", "Uptime import"},
	{"incidents/incidents-overview", "Incidents overview"},
	{"incidents/incidents", "Incidents"},
	{"incidents/on-call", "On-call"},
	{"incidents/escalation-policies", "Escalation policies"},
	{"incidents/incident-rules", "Incident rules"},
	{"incidents/inbound-integrations", "Inbound integrations"},
	{"incidents/incident-reports", "Incident reports"},
	{"incidents/my-on-call", "My on-call"},
	{"incidents/incident-settings", "Incident settings"},
	{"notifications/notifications-overview", "Notifications overview"},
	{"notifications/notification-events", "Notification events"},
	{"notifications/sources", "Sources"},
	{"notifications/routes", "Routes"},
	{"notifications/event-types", "Event types"},
	{"notifications/templates", "Templates"},
	{"notifications/my-notifications", "My notifications"},
	{"notifications/channels", "Channels"},
	{"notifications/subscribers", "Subscribers"},
	{"notifications/deliveries", "Deliveries"},
	{"notifications/notification-add-ons", "Notification add-ons"},
	{"notifications/notification-settings", "Notification settings"},
	{"observe/explore", "Explore"},
	{"observe/metrics-browser", "Metrics browser"},
	{"observe/logs-browser", "Logs browser"},
	{"observe/traces", "Traces"},
	{"observe/profiles", "Profiles"},
	{"observe/query-library", "Query Library"},
	{"observe/alert-rules", "Alert rules"},
	{"observe/silences", "Silences"},
	{"observe/notification-policies", "Notification policies"},
	{"observe/slos", "SLOs"},
	{"observe/data-sources", "Data sources"},
	{"observe/ingestion", "Ingestion"},
	{"observe/telemetry-storage", "Telemetry storage"},
	{"observe/correlations", "Correlations"},
	{"observe/snapshots", "Snapshots"},
	{"observe/grafana-migration", "Grafana migration"},
	{"remote-access/remote-connections", "Remote connections"},
	{"remote-access/remote-sessions", "Remote sessions"},
	{"remote-access/session-recordings", "Session recordings"},
	{"remote-access/access-requests", "Access requests"},
	{"remote-access/access-policies", "Access policies"},
	{"remote-access/access-reviews", "Access reviews"},
	{"docs/spaces", "Spaces"},
	{"docs/docs-search", "Docs search"},
	{"docs/docs-trash", "Docs trash"},
	{"docs/docs-settings", "Docs settings"},
	{"ai/ai-overview", "AI overview"},
	{"ai/my-ai", "My AI"},
	{"ai/ai-assistant", "AI assistant"},
	{"ai/connect-a-client", "Connect a client"},
	{"ai/ai-tools-and-access", "AI tools and access"},
	{"ai/ai-providers", "AI providers"},
	{"ai/ai-permissions", "AI permissions"},
	{"ai/ai-policy", "AI policy"},
	{"ai/ai-usage", "AI usage"},
	{"ai/ai-evaluations", "AI evaluations"},
	{"iac/iac-overview", "IaC overview"},
	{"iac/iac-projects", "IaC projects"},
	{"iac/iac-runs", "IaC runs"},
	{"iac/iac-runners", "IaC runners"},
	{"overview/infrastructure-overview", "Infrastructure overview"},
	{"overview/notifications-overview", "Notifications overview"},
	{"overview/ai-overview", "AI overview"},
	{"overview/iac-overview", "IaC overview"},
}

// tabs are tabs and sections of pages that rules may name on their own
// (workspace/page/tab), with the tab IDs the pages use. Pages add theirs
// as they need rules finer than the page.
var tabs = []Node{
	{"infrastructure/cloud/overview", "Overview"},
	{"infrastructure/cloud/providers", "Providers"},
	{"infrastructure/cloud/servers", "Servers"},
	{"infrastructure/cloud/pools", "Pools"},
	{"infrastructure/cloud/activity", "Activity"},
	{"infrastructure/cloud/housekeeping", "Housekeeping"},
	{"infrastructure/cloud/catalog", "Catalog"},
	{"infrastructure/cloud/settings", "Settings"},
	{"ai/ai-usage/workspace", "Workspace"},
	{"ai/ai-usage/people", "People"},
}

// tabsOf lists a page's registered tabs.
func tabsOf(page string) []Node {
	out := []Node{}
	for _, t := range tabs {
		if strings.HasPrefix(t.Key, page+"/") {
			out = append(out, t)
		}
	}
	return out
}

// nodeIndex finds a node by its key.
var nodeIndex = func() map[string]Node {
	out := map[string]Node{}
	for _, list := range [][]Node{categories, pages, tabs} {
		for _, n := range list {
			out[n.Key] = n
		}
	}
	return out
}()
