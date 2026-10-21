package server

import (
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/uptime"
)

// socketProxy is a fake socket proxy with a path allow-list (as the setup
// snippet configures) in front of a Docker with two containers. With allowPost the proxy passes writes, and Docker
// answers 404 for the probe's container. It records what it receives.
type socketProxy struct {
	mu        sync.Mutex
	seen      []string
	allowPost bool
}

func (p *socketProxy) requests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.seen...)
}

func (p *socketProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.seen = append(p.seen, r.Method+" "+r.URL.RequestURI())
	allowPost := p.allowPost
	p.mu.Unlock()
	if r.Method != http.MethodGet {
		if allowPost {
			http.Error(w, `{"message":"No such container"}`, 404)
		} else {
			http.Error(w, "Forbidden", 403)
		}
		return
	}
	switch r.URL.Path {
	case "/_ping":
		io.WriteString(w, "OK")
	case "/version":
		io.WriteString(w, `{"Version":"27.3.1","ApiVersion":"1.47"}`)
	case "/containers/json":
		io.WriteString(w, `[{"Id":"aaa","Names":["/web"],"Image":"nginx:1.27","State":"running","Status":"Up 2 hours (healthy)"},
 {"Id":"bbb","Names":["/worker"],"Image":"busybox","State":"exited","Status":"Exited (2) 1 minute ago"}]`)
	case "/containers/web/json":
		io.WriteString(w, `{"State":{"Status":"running","Health":{"Status":"healthy"}},"RestartCount":0}`)
	case "/containers/worker/json":
		io.WriteString(w, `{"State":{"Status":"exited","ExitCode":2},"RestartCount":3}`)
	default:
		if strings.HasPrefix(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/json") {
			http.Error(w, `{"message":"No such container"}`, 404)
			return
		}
		http.Error(w, "Forbidden", 403)
	}
}

// TestStatusDockerHosts covers Docker socket hosts: administrators only,
// write-only certificates, Test connection against a read-only proxy and
// one that passes writes, container monitors through the allowlisted
// client, Settings → Encryption, and deleting.
func TestStatusDockerHosts(t *testing.T) {
	f := newInfraFixture(t, "dockerhosts", nil)
	viewer := f.user("dh-viewer", "viewer")
	operator := f.user("dh-operator", "operator")

	plainProxy := &socketProxy{}
	plain := httptest.NewServer(plainProxy)
	defer plain.Close()
	tlsProxy := &socketProxy{}
	secure := httptest.NewTLSServer(tlsProxy)
	defer secure.Close()
	cert := secure.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	plainURL := "tcp://" + strings.TrimPrefix(plain.URL, "http://")

	// Administrators only.
	for _, c := range []*http.Client{viewer, operator} {
		f.call(c, "GET", "/api/uptime/docker-hosts", nil, 403)
		f.call(c, "POST", "/api/uptime/docker-hosts", map[string]any{"name": "x", "url": plainURL}, 403)
	}

	// Validation.
	for _, bad := range []map[string]any{
		{"name": "", "url": plainURL},
		{"name": "x", "url": "unix:///var/run/docker.sock"},
		{"name": "x", "url": "http://10.0.0.5:2375"},
		{"name": "x", "url": plainURL + "/v1.45"},
		{"name": "x", "url": plainURL, "ca": certPEM},
		{"name": "x", "url": secure.URL, "certificate": certPEM},
		{"name": "x", "url": secure.URL, "ca": "not a certificate"},
	} {
		f.call(f.admin, "POST", "/api/uptime/docker-hosts", bad, 400)
	}

	// A plain host on a private address.
	var nas uptime.DockerHost
	f.decode(f.call(f.admin, "POST", "/api/uptime/docker-hosts", map[string]any{"name": "NAS", "url": plainURL}, 200), &nas)
	if nas.ID == "" || nas.Public || nas.Plain || nas.Check != nil || nas.HasCA {
		t.Fatalf("created %+v", nas)
	}
	f.call(f.admin, "POST", "/api/uptime/docker-hosts", map[string]any{"name": "NAS", "url": plainURL}, 409)

	// A TLS host with a client certificate: the PEM never comes back.
	raw := f.call(f.admin, "POST", "/api/uptime/docker-hosts", map[string]any{"name": "Customer", "url": strings.Replace(secure.URL, "https://", "https://", 1),
		"certificate": certPEM, "key": keyPEM, "ca": certPEM}, 200)
	var customer uptime.DockerHost
	f.decode(raw, &customer)
	if strings.Contains(string(raw), "BEGIN") || !customer.HasCertificate || !customer.HasKey || !customer.HasCA || customer.Plain {
		t.Fatalf("TLS host %s", raw)
	}
	// Saving without them keeps them; the version guards edits.
	raw = f.call(f.admin, "PUT", "/api/uptime/docker-hosts/"+customer.ID, map[string]any{"name": "Customer A", "url": secure.URL, "version": customer.Version}, 200)
	f.decode(raw, &customer)
	if strings.Contains(string(raw), "BEGIN") || !customer.HasCertificate || !customer.HasKey || !customer.HasCA || customer.Name != "Customer A" {
		t.Fatalf("after save %s", raw)
	}
	f.call(f.admin, "PUT", "/api/uptime/docker-hosts/"+customer.ID, map[string]any{"name": "Customer A", "url": secure.URL, "version": customer.Version - 1}, 409)
	list := f.call(f.admin, "GET", "/api/uptime/docker-hosts", nil, 200)
	if strings.Contains(string(list), "BEGIN") || !strings.Contains(string(list), "Customer A") {
		t.Fatalf("list %s", list)
	}

	// Test connection over TLS with the stored certificates.
	var check uptime.DockerCheck
	f.decode(f.call(f.admin, "POST", "/api/uptime/docker-hosts/"+customer.ID+"/test", nil, 200), &check)
	if !check.OK || check.APIVersion != "1.47" || check.Containers != 2 || len(check.Steps) != 10 {
		t.Fatalf("TLS test %+v", check)
	}
	for _, s := range check.Steps {
		if s.State != uptime.StepGood {
			t.Errorf("TLS step %+v", s)
		}
	}
	f.call(viewer, "POST", "/api/uptime/docker-hosts/"+customer.ID+"/test", nil, 403)

	// The plain proxy lets writes through: the write probe is red.
	plainProxy.mu.Lock()
	plainProxy.allowPost = true
	plainProxy.mu.Unlock()
	f.decode(f.call(f.admin, "POST", "/api/uptime/docker-hosts/"+nas.ID+"/test", nil, 200), &check)
	if check.OK {
		t.Fatalf("a proxy passing writes passed: %+v", check)
	}
	for _, s := range check.Steps {
		switch s.ID {
		case "write":
			if s.State != uptime.StepBad || s.Message != "This proxy allows writes; set POST=0." {
				t.Errorf("write probe %+v", s)
			}
		case "transport":
			if s.State != uptime.StepWarning {
				t.Errorf("private tcp:// %+v", s)
			}
		default:
			if s.State != uptime.StepGood {
				t.Errorf("step %+v", s)
			}
		}
	}
	var hosts []uptime.DockerHost
	f.decode(f.call(f.admin, "GET", "/api/uptime/docker-hosts", nil, 200), &hosts)
	for _, h := range hosts {
		if h.ID == nas.ID && (h.CheckedAt == nil || h.Check == nil || h.Check.OK) {
			t.Fatalf("stored result %+v", h)
		}
	}
	plainProxy.mu.Lock()
	plainProxy.allowPost = false
	plainProxy.mu.Unlock()

	// The picker's container list.
	var containers []uptime.DockerContainer
	f.decode(f.call(f.admin, "GET", "/api/uptime/docker-hosts/"+nas.ID+"/containers", nil, 200), &containers)
	if len(containers) != 2 || containers[0].Name != "web" || containers[0].Image != "nginx:1.27" {
		t.Fatalf("containers %+v", containers)
	}

	// Container monitors read the host through the allowlist.
	before := len(plainProxy.requests())
	var web, worker uptimeMonitor
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "NAS web", "type": "docker",
		"resource": map[string]any{"dockerHostId": nas.ID, "name": "web", "label": "web on NAS"}}, 200), &web)
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "NAS worker", "type": "docker",
		"resource": map[string]any{"dockerHostId": nas.ID, "name": "worker"}}, 200), &worker)
	f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "x", "type": "docker",
		"resource": map[string]any{"dockerHostId": "00000000-0000-0000-0000-000000000000", "name": "web"}}, 400)
	f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "x", "type": "docker",
		"resource": map[string]any{"dockerHostId": nas.ID, "environmentId": nas.ID, "name": "web"}}, 400)
	for _, c := range []struct {
		id, status, message string
	}{{web.ID, "up", "running, healthy"}, {worker.ID, "down", "exited (code 2)"}} {
		if err := f.app.Uptime.CheckOnce(f.ctx, c.id); err != nil {
			t.Fatal(err)
		}
		var m uptimeMonitor
		f.decode(f.call(f.admin, "GET", "/api/uptime/monitors/"+c.id, nil, 200), &m)
		if m.State.Status != c.status || m.State.Message != c.message {
			t.Errorf("monitor %s: %+v", c.id, m.State)
		}
	}
	for _, r := range plainProxy.requests()[before:] {
		if r != "GET /containers/json?all=1" && r != "GET /containers/web/json" && r != "GET /containers/worker/json" {
			t.Errorf("the monitor sent %s", r)
		}
	}
	// A host in use cannot be deleted.
	f.call(f.admin, "DELETE", "/api/uptime/docker-hosts/"+nas.ID, nil, 409)

	// Plain tcp:// to a public address is a plain path on Settings →
	// Encryption.
	var public uptime.DockerHost
	f.decode(f.call(f.admin, "POST", "/api/uptime/docker-hosts", map[string]any{"name": "Remote", "url": "tcp://203.0.113.5:2375"}, 200), &public)
	if !public.Public || !public.Plain {
		t.Fatalf("public host %+v", public)
	}
	var report struct {
		Checks []struct {
			ID, State string
			Items     []string
		}
	}
	f.decode(f.call(f.admin, "GET", "/api/security/encryption", nil, 200), &report)
	found := false
	for _, c := range report.Checks {
		if c.ID == "docker-sockets" {
			found = true
			if c.State != "plain" || len(c.Items) != 1 || c.Items[0] != "Remote" {
				t.Errorf("encryption row %+v", c)
			}
		}
	}
	if !found {
		t.Error("no Docker sockets row on Settings → Encryption")
	}

	// Clearing the CA, then deleting.
	f.decode(f.call(f.admin, "PUT", "/api/uptime/docker-hosts/"+customer.ID, map[string]any{"name": "Customer A", "url": secure.URL, "version": customer.Version, "clear": []string{"ca"}}, 200), &customer)
	if customer.HasCA || !customer.HasCertificate {
		t.Fatalf("after clearing the CA %+v", customer)
	}
	f.call(operator, "DELETE", "/api/uptime/docker-hosts/"+public.ID, nil, 403)
	f.call(f.admin, "DELETE", "/api/uptime/docker-hosts/"+public.ID, nil, 200)
	f.call(f.admin, "POST", "/api/uptime/monitors/bulk", map[string]any{"action": "delete", "ids": []string{web.ID, worker.ID}}, 200)
	f.call(f.admin, "DELETE", "/api/uptime/docker-hosts/"+nas.ID, nil, 200)
	f.call(f.admin, "DELETE", "/api/uptime/docker-hosts/"+nas.ID, nil, 404)

	// Every change is audited, without the certificates.
	audit := f.call(f.admin, "GET", "/api/audit", nil, 200)
	for _, a := range []string{"uptime.docker-host.save", "uptime.docker-host.test", "uptime.docker-host.delete"} {
		if !strings.Contains(string(audit), a) {
			t.Errorf("no %s in the audit log", a)
		}
	}
	if strings.Contains(string(audit), "PRIVATE KEY") || strings.Contains(string(audit), "BEGIN CERTIFICATE") {
		t.Error("certificates in the audit log")
	}
}
