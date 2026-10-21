package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// The operator reconciles WeManageIt custom resources: each names a Core,
// the Secret holding an administrator API key for it, and the instance
// configuration (the spec of a configuration document). It applies the
// configuration through Core's API whenever the resource changes, and
// again every resync interval to undo drift, and reports the outcome in
// the resource's status. It talks to Kubernetes over plain REST with its
// service account, so it needs no client library.

const (
	crdGroup   = "wemanageit.io"
	crdVersion = "v1"
	crdPlural  = "wemanageits"
)

// resource is a WeManageIt custom resource.
type resource struct {
	Metadata struct {
		Name       string `json:"name"`
		Namespace  string `json:"namespace"`
		Generation int64  `json:"generation"`
	} `json:"metadata"`
	Spec struct {
		Core struct {
			URL string `json:"url"`
			// APIKeySecretRef names the Secret and key with an
			// administrator API key.
			APIKeySecretRef struct {
				Name string `json:"name"`
				Key  string `json:"key"`
			} `json:"apiKeySecretRef"`
			// CASecretRef optionally names Core's certificate authority.
			CASecretRef *struct {
				Name string `json:"name"`
				Key  string `json:"key"`
			} `json:"caSecretRef,omitempty"`
		} `json:"core"`
		Prune  bool           `json:"prune"`
		Config map[string]any `json:"config"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration int64  `json:"observedGeneration"`
		LastApplied        string `json:"lastApplied"`
	} `json:"status"`
}

// kube reaches the Kubernetes API with a bearer token.
type kube struct {
	base   string
	token  string
	client *http.Client
}

// inCluster uses the pod's service account.
func inCluster(getenv func(string) string) (*kube, string, error) {
	const dir = "/var/run/secrets/kubernetes.io/serviceaccount/"
	host, port := getenv("KUBERNETES_SERVICE_HOST"), getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return nil, "", errors.New("not running in Kubernetes: give --kube-url and --kube-token-file")
	}
	token, err := os.ReadFile(dir + "token")
	if err != nil {
		return nil, "", err
	}
	ca, err := os.ReadFile(dir + "ca.crt")
	if err != nil {
		return nil, "", err
	}
	ns, _ := os.ReadFile(dir + "namespace")
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	return &kube{base: "https://" + strings.Trim(host, "[]") + ":" + port, token: strings.TrimSpace(string(token)),
		client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}}, strings.TrimSpace(string(ns)), nil
}

func (k *kube) do(ctx context.Context, method, path, contentType string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+k.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := k.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("Kubernetes answered %d to %s %s: %s", res.StatusCode, method, path, strings.TrimSpace(string(data)))
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (k *kube) secret(ctx context.Context, ns, name, key string) (string, error) {
	var s struct {
		Data map[string]string `json:"data"`
	}
	if err := k.do(ctx, "GET", "/api/v1/namespaces/"+url.PathEscape(ns)+"/secrets/"+url.PathEscape(name), "", nil, &s); err != nil {
		return "", err
	}
	v, ok := s.Data[key]
	if !ok {
		return "", fmt.Errorf("Secret %s has no key %s", name, key)
	}
	b, err := base64.StdEncoding.DecodeString(v)
	return strings.TrimSpace(string(b)), err
}

// operator reconciles WeManageIt resources until ctx ends (or once).
func (c *CLI) operator(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("operator", flag.ContinueOnError)
	namespace := fs.String("namespace", "", "the namespace to watch (default: the operator's own; * for all)")
	interval := fs.Duration("interval", 30*time.Second, "how often to look for changed resources")
	resync := fs.Duration("resync", 10*time.Minute, "how often to apply unchanged resources again, undoing drift")
	once := fs.Bool("once", false, "reconcile every resource once and exit")
	kubeURL := fs.String("kube-url", "", "the Kubernetes API address, outside a cluster")
	kubeToken := fs.String("kube-token-file", "", "a file with a bearer token for the Kubernetes API, outside a cluster")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var k *kube
	ns := *namespace
	if *kubeURL != "" {
		token, err := os.ReadFile(*kubeToken)
		if err != nil {
			return err
		}
		k = &kube{base: strings.TrimRight(*kubeURL, "/"), token: strings.TrimSpace(string(token)), client: &http.Client{Timeout: 30 * time.Second}}
	} else {
		var own string
		var err error
		if k, own, err = inCluster(c.Getenv); err != nil {
			return err
		}
		if ns == "" {
			ns = own
		}
	}
	applied := map[string]time.Time{}
	for {
		if err := c.reconcileAll(ctx, k, ns, *resync, applied); err != nil {
			fmt.Fprintln(c.Stderr, "wmi operator:", err)
			if *once {
				return err
			}
		}
		if *once {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(*interval):
		}
	}
}

func (c *CLI) reconcileAll(ctx context.Context, k *kube, ns string, resync time.Duration, applied map[string]time.Time) error {
	path := "/apis/" + crdGroup + "/" + crdVersion + "/" + crdPlural
	if ns != "" && ns != "*" {
		path = "/apis/" + crdGroup + "/" + crdVersion + "/namespaces/" + url.PathEscape(ns) + "/" + crdPlural
	}
	var list struct {
		Items []resource `json:"items"`
	}
	lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err := k.do(lctx, "GET", path, "", nil, &list)
	cancel()
	if err != nil {
		return err
	}
	var failed []string
	for _, r := range list.Items {
		id := r.Metadata.Namespace + "/" + r.Metadata.Name
		changed := r.Status.ObservedGeneration != r.Metadata.Generation
		// The status says when it was last applied, so a restarted
		// operator does not apply everything again at once.
		last := applied[id]
		if last.IsZero() {
			last, _ = time.Parse(time.RFC3339, r.Status.LastApplied)
		}
		if !changed && time.Since(last) < resync {
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		msg, err := c.reconcile(rctx, k, r)
		cancel()
		status := map[string]any{"observedGeneration": r.Metadata.Generation, "lastApplied": time.Now().UTC().Format(time.RFC3339)}
		cond := map[string]any{"type": "Applied", "status": "True", "reason": "Applied", "message": msg, "lastTransitionTime": time.Now().UTC().Format(time.RFC3339)}
		if err != nil {
			cond["status"], cond["reason"], cond["message"] = "False", "ApplyFailed", err.Error()
			status["lastApplied"] = r.Status.LastApplied
			failed = append(failed, id+": "+err.Error())
		} else {
			applied[id] = time.Now()
		}
		status["conditions"] = []any{cond}
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		serr := k.do(sctx, "PATCH", "/apis/"+crdGroup+"/"+crdVersion+"/namespaces/"+url.PathEscape(r.Metadata.Namespace)+"/"+crdPlural+"/"+url.PathEscape(r.Metadata.Name)+"/status",
			"application/merge-patch+json", map[string]any{"status": status}, nil)
		cancel()
		if serr != nil {
			failed = append(failed, id+": status: "+serr.Error())
		}
		if err == nil {
			fmt.Fprintf(c.Stdout, "%s: %s\n", id, msg)
		}
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "; "))
	}
	return nil
}

// reconcile applies one resource's configuration to its Core.
func (c *CLI) reconcile(ctx context.Context, k *kube, r resource) (string, error) {
	ref := r.Spec.Core.APIKeySecretRef
	if r.Spec.Core.URL == "" || ref.Name == "" || ref.Key == "" {
		return "", errors.New("spec.core needs url and apiKeySecretRef (name and key)")
	}
	key, err := k.secret(ctx, r.Metadata.Namespace, ref.Name, ref.Key)
	if err != nil {
		return "", err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if ca := r.Spec.Core.CASecretRef; ca != nil {
		pem, err := k.secret(ctx, r.Metadata.Namespace, ca.Name, ca.Key)
		if err != nil {
			return "", err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(pem)) {
			return "", errors.New("the CA secret holds no PEM certificate")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	doc, _ := json.Marshal(map[string]any{"apiVersion": "wemanageit.io/v1", "kind": "Instance", "spec": r.Spec.Config})
	// The document is YAML; JSON is YAML.
	body, _ := json.Marshal(map[string]any{"document": string(doc), "prune": r.Spec.Prune})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(r.Spec.Core.URL, "/")+"/api/instance/config/apply", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("User-Agent", "wmi-operator")
	res, err := (&http.Client{Transport: transport, Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var p instancePlan
	data, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if json.Unmarshal(data, &p) != nil || p.Changes == nil {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = http.StatusText(res.StatusCode)
		}
		return "", fmt.Errorf("Core answered %d: %s", res.StatusCode, e.Error)
	}
	if len(p.Problems) > 0 {
		return "", errors.New("the configuration has problems: " + strings.Join(p.Problems, "; "))
	}
	var refused []string
	for _, ch := range p.Changes {
		if ch.Error != "" {
			what := ch.Section
			if ch.Name != "" {
				what = "worker group " + ch.Name
			}
			refused = append(refused, what+": "+ch.Error)
		}
	}
	if len(refused) > 0 {
		return "", errors.New("Core refused " + strings.Join(refused, "; "))
	}
	n := pending(p)
	if n == 0 {
		return "Core already matches the configuration", nil
	}
	return fmt.Sprintf("applied %d change%s", n, plural(n)), nil
}
