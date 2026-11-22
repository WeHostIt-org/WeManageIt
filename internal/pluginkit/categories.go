package pluginkit

import "regexp"

// Category is one of the Marketplace's shelves: its id in plugin.json, its
// label, a one-line definition and the rail heading it is listed under.
// Core serves the list with the Marketplace (GET /api/marketplace), so the
// web takes labels, definitions and headings from here.
type Category struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Definition string `json:"definition"`
	// Group is the rail's heading; "" for Other, listed last.
	Group string `json:"group"`
	// Deprecated categories are still accepted; the web shows them under
	// Replacement.
	Deprecated  bool   `json:"deprecated,omitempty"`
	Replacement string `json:"replacement,omitempty"`
}

// Rail headings, in the order the Marketplace lists them.
const (
	GroupInfrastructure = "Infrastructure"
	GroupSecurity       = "Security"
	GroupCommunication  = "Communication"
	GroupBusiness       = "Business and Data"
)

// CategoryList is every category this Core knows, in the Marketplace's
// order: by heading, then as listed.
var CategoryList = []Category{
	{ID: "cloud", Label: "Cloud", Definition: "Public cloud and hosting providers and their managed services.", Group: GroupInfrastructure},
	{ID: "storage", Label: "Storage", Definition: "Object, block, file and backup storage, and file sync services.", Group: GroupInfrastructure},
	{ID: "dns", Label: "DNS & Networking", Definition: "DNS, CDNs, VPN and mesh networks, tunnels, routers and load balancers.", Group: GroupInfrastructure},
	{ID: "monitoring", Label: "Monitoring", Definition: "Metrics, logs, errors, uptime and product analytics.", Group: GroupInfrastructure},
	{ID: "devops", Label: "DevOps", Definition: "Source control, CI/CD, package registries, deploy platforms and engineering issue trackers.", Group: GroupInfrastructure},
	{ID: "security", Label: "Security", Definition: "SIEM, threat intelligence, incident response, certificates and secret vaults.", Group: GroupSecurity},
	{ID: "identity", Label: "Identity", Definition: "Identity providers, SSO, directories and remote access gateways.", Group: GroupSecurity},
	{ID: "access", Label: "Identity", Definition: "Remote access gateways; use identity instead.", Group: GroupSecurity, Deprecated: true, Replacement: "identity"},
	{ID: "notifications", Label: "Notifications", Definition: "Team chat, community forums and event sources for Notifications.", Group: GroupCommunication},
	{ID: "mail", Label: "Mail", Definition: "Mail servers, mailboxes and transactional email sending.", Group: GroupCommunication},
	{ID: "support", Label: "Support Desk", Definition: "Help desks, ITSM, tickets and customer conversations.", Group: GroupCommunication},
	{ID: "events", Label: "Meetings & Scheduling", Definition: "Booking pages, meetings, webinars and event ticketing.", Group: GroupCommunication},
	{ID: "billing", Label: "Billing", Definition: "Payments, subscriptions, invoicing and accounting.", Group: GroupBusiness},
	{ID: "crm", Label: "CRM & Business", Definition: "Customer records, sales pipelines, and business systems (HR, recruiting, ERP).", Group: GroupBusiness},
	{ID: "marketing", Label: "Marketing", Definition: "Email campaigns, audiences, lead finding, social posting and link tracking.", Group: GroupBusiness},
	{ID: "commerce", Label: "Commerce", Definition: "Online shops, orders, delivery and shipping.", Group: GroupBusiness},
	{ID: "forms", Label: "Forms", Definition: "Forms, surveys and their submissions.", Group: GroupBusiness},
	{ID: "productivity", Label: "Productivity", Definition: "Tasks, projects, docs, office suites, design and time tracking.", Group: GroupBusiness},
	{ID: "content", Label: "Content", Definition: "Headless and classic CMSs and website builders.", Group: GroupBusiness},
	{ID: "data", Label: "Data", Definition: "Hosted databases, spreadsheet-style databases, BI queries and no-code app data.", Group: GroupBusiness},
	{ID: "utilities", Label: "Utilities", Definition: "Small single-purpose APIs: documents and images, translation, lookups, media, personal and smart home.", Group: GroupBusiness},
	{ID: "other", Label: "Other", Definition: "Plugins no other category fits."},
}

// Categories are the ids of CategoryList.
var Categories = func() []string {
	out := make([]string, len(CategoryList))
	for i, c := range CategoryList {
		out[i] = c.ID
	}
	return out
}()

// newCategories need the api they name: earlier Cores refuse them. A
// category this Core does not list at all (a newer Core's) is accepted
// at any api and shown as other.
var newCategories = map[string]int{"billing": 4, "support": 4, "cloud": 6, "security": 6, "access": 6,
	"marketing": 9, "crm": 9, "productivity": 9, "data": 9, "devops": 9, "forms": 9, "events": 9, "content": 9, "commerce": 9, "utilities": 9}

// categoryPattern is what a category id looks like, known or not.
var categoryPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

// CategoryOf is the category a plugin is shelved under: its own when this
// Core knows it, other for one it does not (a newer Core's).
func CategoryOf(id string) string {
	if contains(Categories, id) {
		return id
	}
	return "other"
}

// MaxKeywords and MaxKeywordLength bound a manifest's keywords.
const (
	MaxKeywords      = 10
	MaxKeywordLength = 32
)

// keywordPattern is one keyword: lowercase letters and digits, with
// spaces, dots, hyphens, plus signs and ampersands inside.
var keywordPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9 .&+-]*[a-z0-9+])?$`)

// keywordProblems checks keywords: API 9, since earlier Cores refuse a
// manifest with a field they do not know; up to MaxKeywords, each unique,
// lowercase and up to MaxKeywordLength characters.
func (m *Manifest) keywordProblems(bad func(string, ...any)) {
	if len(m.Keywords) == 0 {
		return
	}
	if m.API < 9 {
		bad("keywords need api 9")
	}
	if len(m.Keywords) > MaxKeywords {
		bad("keywords: up to %d", MaxKeywords)
	}
	seen := map[string]bool{}
	for _, k := range m.Keywords {
		if len(k) > MaxKeywordLength || !keywordPattern.MatchString(k) || seen[k] {
			bad("keyword %q: unique, lowercase letters and digits (spaces, . - + & inside), up to %d characters", k, MaxKeywordLength)
		}
		seen[k] = true
	}
}
