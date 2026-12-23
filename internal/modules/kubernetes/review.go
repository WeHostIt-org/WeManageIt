package kubernetes

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Version asks a cluster that is not saved for its version.
func (m *Module) Version(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) (string, error) {
	var v struct{ GitVersion string }
	if _, err := m.get(ctx, e, c, "/version", &v); err != nil {
		return "", errors.New("The cluster did not answer with these credentials: " + err.Error())
	}
	return "Kubernetes " + v.GitVersion, nil
}

// reviewImport answers with what importing a kubeconfig context would
// connect. An import is refused when the cluster does not answer, so that
// blocks it here.
func (m *Module) reviewImport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	in, creds, ok := readImport(w, r)
	if !ok {
		return
	}
	out := m.Environments.ReviewConnection(r.Context(), in, func(ctx context.Context) (string, error) {
		return m.Version(ctx, environments.Environment{Endpoint: in.Endpoint, Kind: "kubernetes"}, creds)
	})
	mustAnswer(&out)
	out.Action = "Import Cluster"
	platform.SendReview(w, out)
}

// mustAnswer blocks a review whose endpoint did not answer.
func mustAnswer(out *platform.Review) {
	for i, c := range out.Prerequisites {
		if c.Label == "The endpoint answers" && c.State == platform.CheckWarning {
			out.Prerequisites[i].State = platform.CheckUnmet
			out.Blocked = true
		}
	}
}

// reviewCloud answers with what connecting a managed cluster would do. It
// signs in to the provider and reads the cluster, as the import does, and
// keeps nothing.
func (m *Module) reviewCloud(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CloudImport
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if err := validateCloud(&in.Auth); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	provider := providerNames[in.Auth.Provider]
	_, endpoint, ca, err := m.describe(ctx, "import", in.Auth)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if endpoint == "" {
		platform.Error(w, 502, provider+" did not give the cluster's API address; check the service principal or key may read the cluster's credentials")
		return
	}
	auth := in.Auth
	input := environments.Input{Name: in.Name, Endpoint: endpoint, Tags: in.Tags, Kind: "kubernetes", TLS: &environments.TLSCredentials{CA: ca, Cloud: &auth}}
	if err = environments.Validate(input); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out := m.Environments.ReviewConnection(ctx, input, func(ctx context.Context) (string, error) {
		creds := environments.TLSCredentials{CA: ca}
		if m.Environments.CloudToken != nil {
			token, err := m.Environments.CloudToken(ctx, "import", auth)
			if err != nil {
				return "", err
			}
			creds.Token = token
		}
		return m.Version(ctx, environments.Environment{Endpoint: endpoint, Kind: "kubernetes"}, &creds)
	})
	mustAnswer(&out)
	out.Action = "Connect Cluster"
	out.Fact("Provider", provider)
	out.Fact("Cluster", in.Auth.Cluster)
	out.Uses(provider+" credentials", "Stored", "Sealed in WeManageIt; signs in to "+provider+" for short-lived cluster tokens")
	platform.SendReview(w, out)
}
