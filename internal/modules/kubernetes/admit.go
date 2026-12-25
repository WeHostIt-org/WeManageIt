package kubernetes

import (
	buf "bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	urlpath "path"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/netguard"
)

// refused is a write that a readiness rule or a deploy policy holds back.
type refused struct{ error }

func (r *refused) Unwrap() error { return r.error }

// writeStatus is the HTTP status for a write that failed: held back here,
// or refused by the cluster.
func writeStatus(err error) int {
	var r *refused
	if errors.As(err, &r) {
		return http.StatusConflict
	}
	return http.StatusBadGateway
}

// admit asks whether objects may be deployed, right before they are.
func (m *Module) admit(ctx context.Context, env string, objects []map[string]any, out io.Writer) error {
	if m.Admit == nil {
		return nil
	}
	if out == nil {
		out = io.Discard
	}
	if err := m.Admit(ctx, env, objects, out); err != nil {
		return &refused{err}
	}
	return nil
}

// checkWrite is checkObjects for a write that follows at once and does not
// go through ApplyObjects.
func (m *Module) checkWrite(ctx context.Context, env string, a Access, objects []map[string]any) error {
	if err := m.checkObjects(ctx, env, a, objects); err != nil {
		return err
	}
	return m.admit(ctx, env, objects, nil)
}

// Addresses of what runs or opens ports, with the subresources that change
// a pod itself.
var deployPath = regexp.MustCompile(`^(/apis?/.+/(pods|deployments|statefulsets|daemonsets|replicasets|replicationcontrollers|jobs|cronjobs|services)/[^/]+)(/(ephemeralcontainers|resize))?$`)

var pathKinds = map[string]string{"pods": "Pod", "deployments": "Deployment", "statefulsets": "StatefulSet", "daemonsets": "DaemonSet", "replicasets": "ReplicaSet",
	"replicationcontrollers": "ReplicationController", "jobs": "Job", "cronjobs": "CronJob", "services": "Service"}

// pathKind is the kind an address of the API holds, or "".
func pathKind(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if k := pathKinds[parts[i]]; k != "" {
			return k
		}
	}
	return ""
}

// checkPatch holds a patch sent through the proxy to the same rules as a
// whole object. Only the cluster knows what a patch makes of an object, so
// it is asked first, with a dry run as the person. A patch that leaves what
// runs as it is (scaling, a restart, an annotation) is not a deployment.
// done is set when the cluster refused the dry run and w has its answer.
func (m *Module) checkPatch(w http.ResponseWriter, e environments.Environment, c *environments.TLSCredentials, r *http.Request, path string, header http.Header) (done bool, err error) {
	ctx := r.Context()
	at := deployPath.FindStringSubmatch(urlpath.Clean(path))
	if r.Method != http.MethodPatch || at == nil || m.Admit == nil || r.Body == nil || r.URL.Query().Get("dryRun") == "All" ||
		strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/apply-patch") {
		return false, nil
	}
	if m.Gated != nil && !m.Gated(ctx) {
		return false, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, proxyLimit+1))
	if err != nil || len(body) > proxyLimit {
		return false, errors.New("The patch could not be read")
	}
	r.Body = io.NopCloser(buf.NewReader(body))
	cfg, err := TLSConfig(c)
	if err != nil {
		return false, err
	}
	client := &http.Client{Timeout: 30 * time.Second, Transport: netguard.Transport(&http.Transport{TLSClientConfig: cfg, Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ask := func(method, path string, body io.Reader) (int, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(e.Endpoint, "/")+path, body)
		if err != nil {
			return 0, nil, err
		}
		for k, v := range header {
			req.Header[k] = v
		}
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		}
		if c != nil && c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		res, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(io.LimitReader(res.Body, proxyLimit))
		return res.StatusCode, b, err
	}
	unknown := errors.New("The patch could not be checked against the deploy policies and readiness rules: the cluster gave no answer")
	query := r.URL.Query()
	query.Set("dryRun", "All")
	status, answer, err := ask(http.MethodPatch, at[0]+"?"+query.Encode(), buf.NewReader(body))
	if err != nil {
		return false, unknown
	}
	if status >= 300 {
		secureProxyResponse(w.Header())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(answer)
		return true, nil
	}
	var before, after map[string]any
	if json.Unmarshal(answer, &after) != nil || after == nil {
		return false, unknown
	}
	if status, answer, err = ask(http.MethodGet, at[1], nil); err != nil {
		return false, unknown
	}
	if status < 300 && json.Unmarshal(answer, &before) == nil && runs(before) == runs(after) {
		return false, nil
	}
	// Someone who may patch but not read is checked as if all of it changed.
	return false, m.admit(ctx, e.ID, []map[string]any{after}, nil)
}

// runs is the part of an object that says what it runs.
func runs(o map[string]any) string {
	meta, spec, _ := deploypolicy.PodTemplate(o)
	own, _ := o["metadata"].(map[string]any)
	parts := []any{own["labels"], meta["labels"], spec}
	if spec == nil {
		parts = append(parts, o["spec"])
	}
	b, _ := json.Marshal(parts)
	return string(b)
}

// Workloads are the objects of a list that run something, as kind,
// namespace and name.
func Workloads(objects []map[string]any) [][3]string {
	out := [][3]string{}
	for _, o := range objects {
		if _, spec, _ := deploypolicy.PodTemplate(deploypolicy.Plain(o)); spec == nil {
			continue
		}
		_, kind, ns, name := identity(o)
		if ns == "" {
			ns = "default"
		}
		out = append(out, [3]string{kind, ns, name})
	}
	return out
}
