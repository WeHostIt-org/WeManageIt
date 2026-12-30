package tenant

// Provider is a tenant's own identity provider as the sign-in code needs it.
// The tenancy module stores it, apart from the platform's providers, so no
// query for those can ever return one of these.
type Provider struct {
	ID          string
	Tenant      ID
	Name        string
	Kind        string // oidc or saml
	Issuer      string
	ClientID    string
	Sealed      string
	Enabled     bool
	Version     int
	GroupsClaim string
	TrustMFA    bool
	// Private allows addresses on private networks, which platform staff
	// decide; they are refused otherwise.
	Private bool
	// Egress are the only hosts it may be at; empty is all.
	Egress []string
}

// Person is who a tenant's provider says signed in.
type Person struct {
	Subject string
	// Email is lower case; empty when the provider gives none or says it is
	// not verified.
	Email       string
	DisplayName string
	// NewID and Username are for an account made for this person.
	NewID, Username string
	// Groups are read only when GroupsKnown.
	Groups      []string
	GroupsKnown bool
	// Invitation is the digest of the tenant invitation being accepted.
	Invitation string
	// Connect is the signed-in member connecting their own account.
	Connect string
	Address string
}
