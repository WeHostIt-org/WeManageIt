package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/proxmox"
	"wemanageit/internal/platform"
)

// TestProxmoxOnboardWithoutAgent runs a profile on guests that have no
// linked Server: a virtual machine through its QEMU guest agent, a container
// through its node's agent. A Server its profile enrols gets Host Management,
// which the inventory needs to link the two, and the Onboarding tab says when
// it still waits for approval.
func TestProxmoxOnboardWithoutAgent(t *testing.T) {
	f := newIncidentFixture(t)
	f.app.Proxmox.Poll = 1
	var mu sync.Mutex
	answers, exit := false, 0
	ran := []string{}
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret", func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		switch strings.TrimPrefix(r.URL.Path, "/api2/json/nodes/pve1/qemu/100/agent/") {
		case "ping":
			if !answers {
				http.Error(w, `{"data":null,"message":"QEMU guest agent is not running"}`, 500)
				return true
			}
			fmt.Fprint(w, `{"data":{"result":{}}}`)
		case "exec":
			r.ParseForm()
			ran = append(ran, strings.Join(r.PostForm["command"], " "))
			fmt.Fprint(w, `{"data":{"pid":7}}`)
		case "exec-status":
			fmt.Fprintf(w, `{"data":{"exited":1,"exitcode":%d,"out-data":"through the guest agent"}}`, exit)
		default:
			return false
		}
		return true
	})
	sum := sha256.Sum256(pve.Certificate().Raw)
	cluster := idFrom(f.call(f.admin, "POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!ops", "tokenSecret": "pve-secret",
		"fingerprint": hex.EncodeToString(sum[:])}, 200))
	f.call(f.admin, "POST", "/api/proxmox/"+cluster+"/discover", nil, 200)
	var settings struct{ Version int }
	f.decode(f.call(f.admin, "GET", "/api/proxmox-provisioning/settings", nil, 200), &settings)
	f.call(f.admin, "PUT", "/api/proxmox-provisioning/settings", map[string]any{"coreUrl": "https://wmi.example.org", "version": settings.Version}, 200)
	step := idFrom(f.call(f.admin, "POST", "/api/proxmox-provisioning/steps", map[string]any{"name": "motd", "kind": "typed", "runsOn": "guest", "apply": "true", "check": "true"}, 200))
	profile := idFrom(f.call(f.admin, "POST", "/api/proxmox-provisioning/profiles", map[string]any{"name": "base", "steps": []map[string]any{{"step": step}}}, 200))
	guest := "/api/proxmox/" + cluster + "/guests/100"
	bound := func() (n int) {
		f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM proxmox_guest_profiles WHERE vmid=100`).Scan(&n)
		return n
	}

	// Neither agent: the refusal names both, and nothing is recorded.
	if body := string(f.call(f.admin, "POST", guest+"/adopt", map[string]any{"profile": profile}, 409)); !strings.Contains(body, "QEMU guest agent did not answer") {
		t.Fatalf("refusal %s", body)
	}
	mu.Lock()
	answers = true
	mu.Unlock()
	var res struct {
		Output string
		Exit   int
	}
	f.decode(f.call(f.admin, "POST", guest+"/adopt", map[string]any{"profile": profile}, 200), &res)
	if len(ran) != 1 || !strings.HasPrefix(ran[0], "sh -c ") || !strings.Contains(ran[0], "/hooks/proxmox-bootstrap/") || res.Output != "through the guest agent" || bound() != 0 {
		t.Fatalf("checks: ran %q, %+v, bound %d", ran, res, bound())
	}
	// Applying needs the name, and binds the guest only when it succeeds.
	f.call(f.admin, "POST", guest+"/adopt", map[string]any{"profile": profile, "apply": true}, 400)
	mu.Lock()
	exit = 1
	mu.Unlock()
	f.decode(f.call(f.admin, "POST", guest+"/adopt", map[string]any{"profile": profile, "apply": true, "confirm": "web"}, 200), &res)
	if res.Exit != 1 || bound() != 0 {
		t.Fatalf("failed apply: %+v, bound %d", res, bound())
	}
	mu.Lock()
	exit = 0
	mu.Unlock()
	f.call(f.admin, "POST", guest+"/adopt", map[string]any{"profile": profile, "apply": true, "confirm": "web"}, 200)
	if bound() != 1 {
		t.Fatal("the applied profile is not bound")
	}
	f.call(f.operator, "POST", guest+"/adopt", map[string]any{"profile": profile}, 403)

	// A container needs its node mapped to a Server.
	if body := string(f.call(f.admin, "POST", "/api/proxmox/"+cluster+"/guests/101/adopt", map[string]any{"profile": profile}, 409)); !strings.Contains(body, "no Server agent is mapped to node pve2") {
		t.Fatalf("container refusal %s", body)
	}

	f.decode(f.call(f.admin, "GET", "/api/proxmox-provisioning/settings", nil, 200), &settings)
	f.call(f.admin, "PUT", "/api/proxmox-provisioning/settings", map[string]any{"coreUrl": "https://wmi.example.org", "nodeServers": map[string]string{cluster + "/pve2": f.env}, "version": settings.Version}, 200)
	pct := ""
	f.app.Proxmox.HostRun = func(_ context.Context, server, script string, _ int) (int, string, error) {
		if server != f.env {
			t.Errorf("ran on %s", server)
		}
		if strings.HasPrefix(script, "pct exec") {
			pct = script
			return 0, "in the container", nil
		}
		return 0, "pve2\n0123456789abcdef0123456789abcdef\n", nil
	}
	f.decode(f.call(f.admin, "POST", "/api/proxmox/"+cluster+"/guests/101/adopt", map[string]any{"profile": profile}, 200), &res)
	if !strings.HasPrefix(pct, "pct exec 101 -- sh -c ") || res.Output != "in the container" {
		t.Fatalf("container: %q %+v", pct, res)
	}

	// The agent step's key enrols the guest's Server with Host Management
	// on, still waiting for approval.
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `UPDATE auth_settings SET public_url='https://wmi.example.org'`); err != nil {
		t.Fatal(err)
	}
	values, err := f.app.Proxmox.Hooks["wemanageit.agent"].Run(f.ctx, platform.User{Username: "inc-admin", Role: "admin"}, proxmox.GuestVars{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	key := regexp.MustCompile(`WMI_ONBOARDING_KEY='?([A-Za-z0-9_-]{43})`).FindStringSubmatch(values["agent.install"])
	if key == nil {
		t.Fatal("no key in the install command")
	}
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	csr, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, private)
	var identity agentprotocol.Identity
	f.decode(f.call(http.DefaultClient, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: key[1], Name: "web", CSR: base64.StdEncoding.EncodeToString(csr)}, 201), &identity)
	var on, approved bool
	if err := f.app.Proxmox.DB.QueryRow(context.Background(), `SELECT h.enabled,a.approved FROM host_management h JOIN agents a ON a.id=h.environment_id WHERE a.id::text=$1`, identity.ID).Scan(&on, &approved); err != nil || !on || approved {
		t.Fatalf("host management %v, approved %v: %v", on, approved, err)
	}
	note := func() string {
		var o struct{ ServerNote string }
		json.Unmarshal(f.call(f.admin, "GET", guest+"/onboarding", nil, 200), &o)
		return o.ServerNote
	}
	if n := note(); !strings.Contains(n, "waits for approval") {
		t.Fatalf("note %q", n)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE agents SET approved=true WHERE id::text=$1`, identity.ID)
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE host_management SET enabled=false WHERE environment_id::text=$1`, identity.ID)
	if n := note(); !strings.Contains(n, "Host Management off") {
		t.Fatalf("note %q", n)
	}
}
