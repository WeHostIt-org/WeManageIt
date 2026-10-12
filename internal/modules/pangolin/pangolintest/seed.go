package pangolintest

// SeedDemo adds a small organization: two sites, a domain, roles, HTTP and
// raw TCP resources with targets, and a private resource.
func (s *Server) SeedDemo() {
	s.Lock()
	defer s.Unlock()
	s.Sites = append(s.Sites,
		&Site{SiteID: 1, NiceID: "home-lab", Name: "Home lab", Type: "newt", Online: true, Address: "100.89.128.4/30", NewtVersion: "1.5.0", Status: "approved", Org: "acme"},
		&Site{SiteID: 2, NiceID: "edge-vps", Name: "Edge VPS", Type: "newt", Online: false, Address: "100.89.128.8/30", NewtVersion: "1.4.2", Status: "approved", Org: "acme"},
	)
	s.Domains = append(s.Domains, &Domain{DomainID: "dom-example", BaseDomain: "example.com", Verified: true, Type: "wildcard", Org: "acme"},
		&Domain{DomainID: "dom-pending", BaseDomain: "pending.example.net", Verified: false, Type: "ns", Org: "acme"})
	s.RoleList = append(s.RoleList, &Role{RoleID: 1, Name: "Admin", IsAdmin: true, Org: "acme"}, &Role{RoleID: 2, Name: "Member", Org: "acme"}, &Role{RoleID: 3, Name: "Operators", Org: "acme"})
	shop, sso := s.ID(), true
	s.Resources = append(s.Resources, &Resource{ResourceID: shop, NiceID: "shop", Name: "Shop", Mode: "http", FullDomain: ptr("shop.example.com"), DomainID: ptr("dom-example"), Subdomain: ptr("shop"),
		SSL: true, SSO: sso, Enabled: true, Health: ptr("healthy"), Org: "acme", Roles: []int{2}})
	s.Targets = append(s.Targets, &Target{TargetID: s.ID(), ResourceID: shop, SiteID: 1, IP: "web", Port: 80, Mode: "http", Method: ptr("http"), Enabled: true, HealthStatus: "healthy"})
	db := s.ID()
	s.Resources = append(s.Resources, &Resource{ResourceID: db, NiceID: "postgres", Name: "Postgres", Mode: "tcp", ProxyPort: ptr(5432), Enabled: true, Org: "acme"})
	s.Targets = append(s.Targets, &Target{TargetID: s.ID(), ResourceID: db, SiteID: 1, IP: "shop-db-1", Port: 5432, Mode: "tcp", Enabled: true, HealthStatus: "unknown"})
	s.Private = append(s.Private, &PrivateResource{SiteResourceID: s.ID(), SiteID: 1, NiceID: "lab-network", Name: "Lab network", Mode: "cidr", Destination: "10.20.0.0/24", TCPPortRangeString: "*", UDPPortRangeString: "*", Enabled: true, Org: "acme"})
}

func ptr[T any](v T) *T { return &v }
