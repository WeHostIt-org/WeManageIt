package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

// Code-only deployment: a cluster, or some of its namespaces, deploys from
// Git. GitOps deployments and Helm releases whose chart comes from a Git
// repository keep working; forms that create or change applications,
// Services, Ingresses and claims, Helm charts from chart repositories, and
// kubectl writes are refused. The YAML editor, the organisation's own
// templates and manifests from URLs can each be allowed. ConfigMaps and
// Secrets stay editable, since they hold settings and credentials that do
// not belong in Git; restarting, scaling and removing stay possible.

// CodeOnly are a cluster's code-only deployment settings.
type CodeOnly struct {
	Enabled bool `json:"enabled"`
	// Namespaces limits it; empty covers the whole cluster.
	Namespaces []string `json:"namespaces"`
	// Admins holds cluster administrators to it too.
	Admins bool `json:"admins"`
	// Editor keeps the YAML editor; Templates allows the organisation's
	// own (custom) templates; URLs allows applying manifests from URLs.
	Editor    bool `json:"editor"`
	Templates bool `json:"templates"`
	URLs      bool `json:"urls"`
}

var gitOnlyWords = map[string]string{
	"form":     "forms cannot create or change applications, Services, Ingresses or claims there",
	"editor":   "the YAML editor is switched off there",
	"url":      "manifests from URLs are not allowed there",
	"helm":     "Helm charts must come from a Git repository there",
	"template": "templates cannot deploy there",
	"custom":   "only the organisation's own templates can deploy there",
	"kubectl":  "kubectl cannot create or change objects there",
}

// gitOnly refuses a way of deploying to a namespace ("" for cluster-scoped
// objects) when the cluster deploys from Git only.
func (a Access) gitOnly(via, ns string) error {
	c := a.Settings.CodeOnly
	if !c.Enabled || a.Can(VerbManage, "") && !c.Admins {
		return nil
	}
	if len(c.Namespaces) > 0 && !slices.Contains(c.Namespaces, ns) {
		return nil
	}
	switch via {
	case "editor":
		if c.Editor {
			return nil
		}
	case "url":
		if c.URLs {
			return nil
		}
	case "template", "custom":
		if c.Templates && via == "custom" {
			return nil
		}
		if c.Templates {
			via = "custom"
		}
	}
	where := "This cluster deploys"
	if ns != "" {
		where = "Namespace " + ns + " deploys"
	}
	return fmt.Errorf("%s from Git only: %s. Use a GitOps deployment, or a Helm release from a Git repository", where, gitOnlyWords[via])
}

// gitOnlyObjects checks every object's namespace.
func (a Access) gitOnlyObjects(via string, objects []map[string]any) error {
	for _, o := range objects {
		if err := a.gitOnly(via, objectNamespace(o)); err != nil {
			return err
		}
	}
	return nil
}

// gitOnlyRoute guards a handler for a namespace in the path.
func (m *Module) gitOnlyRoute(via string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := m.AccessFor(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
		if err := a.gitOnly(via, r.PathValue("ns")); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		h(w, r)
	}
}

// TemplateGate lets the templates module ask whether a person may deploy a
// template (source builtin, community or custom) to a namespace.
func (m *Module) TemplateGate(ctx context.Context, environmentID, namespace string, u platform.User, source string) error {
	a := m.AccessFor(ctx, u, environmentID)
	via := "template"
	if source == "custom" {
		via = "custom"
	}
	return a.gitOnly(via, namespace)
}

func validateCodeOnly(s *ClusterSettings) error {
	if len(s.CodeOnly.Namespaces) > 500 {
		return errors.New("Too many namespaces")
	}
	for _, ns := range s.CodeOnly.Namespaces {
		if !dnsLabel.MatchString(ns) {
			return errors.New("Invalid namespace " + ns)
		}
	}
	if s.CodeOnly.Namespaces == nil {
		s.CodeOnly.Namespaces = []string{}
	}
	return nil
}

// publicOnly refuses connections to loopback, private and link-local
// addresses, so manifest URLs cannot reach Core's own network.
func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return errors.New("manifest URLs must be on the public internet")
	}
	return nil
}

// fetchManifest reads a manifest from an https URL, up to 1 MiB.
func (m *Module) fetchManifest(ctx context.Context, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New("Give the manifest's https URL")
	}
	client := m.ManifestHTTP
	if client == nil {
		dialer := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second, Control: publicOnly})
		client = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DialContext: dialer.DialContext, Proxy: nil, TLSHandshakeTimeout: 10 * time.Second},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != "https" || len(via) > 3 {
					return errors.New("redirects must stay on https, at most 3")
				}
				return nil
			}}
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Could not read %s: %v", u.Host, err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("%s answered %s", u.Host, res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil {
		return "", err
	}
	if len(body) > 1<<20 {
		return "", errors.New("Manifests are at most 1 MiB")
	}
	return strings.ToValidUTF8(string(body), ""), nil
}
