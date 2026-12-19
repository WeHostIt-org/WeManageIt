package proxmox

// Node agents (PX5 review): the provisioning settings map "<cluster>/<node>"
// to the Server whose agent runs on that node. Before any root command,
// nodeRun checks that the agent's host is that node: its host name, the
// fingerprint of the node's own certificate (/etc/pve/local/pve-ssl.pem)
// against the one Proxmox reports for the node, and its machine ID, pinned
// the first time it is seen. A check that passed holds for ten minutes.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

const nodeIdentitySchema = `CREATE TABLE IF NOT EXISTS proxmox_node_identity(integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 node text NOT NULL,server_id text NOT NULL,machine_id text NOT NULL,checked_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(integration_id,node));`

const identityScript = `hostname -s; cat /etc/machine-id; openssl x509 -in /etc/pve/local/pve-ssl.pem -noout -fingerprint -sha256 2>/dev/null | cut -d= -f2`

var (
	machineID  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	sha256Text = regexp.MustCompile(`^([0-9A-Fa-f]{2}:){31}[0-9A-Fa-f]{2}$`)
)

func nodeKey(cluster, node string) string { return cluster + "/" + node }

// nodeServer is the Server whose agent runs on a cluster's node.
func (m *Module) nodeServer(set ProvisionSettings, cluster, node string) string {
	return set.NodeServers[nodeKey(cluster, node)]
}

// migrateNodeServers rewrites settings keyed by node name alone: a node
// name only one cluster has moves to that cluster; one that several or no
// clusters have is dropped, so nothing runs as root until it is mapped
// again. It says whether anything changed.
func (m *Module) migrateNodeServers(ctx context.Context, s *ProvisionSettings) bool {
	legacy := map[string]string{}
	for k, v := range s.NodeServers {
		if !strings.Contains(k, "/") {
			legacy[k] = v
		}
	}
	if len(legacy) == 0 {
		return false
	}
	owners := map[string][]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text FROM proxmox_integrations`); err == nil {
		ids := []string{}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			if inv, err := m.Inventory(ctx, id); err == nil {
				for _, n := range inv.Nodes {
					owners[n.Name] = append(owners[n.Name], id)
				}
			}
		}
	}
	for node, server := range legacy {
		delete(s.NodeServers, node)
		if list := owners[node]; len(list) == 1 {
			if _, taken := s.NodeServers[nodeKey(list[0], node)]; !taken {
				s.NodeServers[nodeKey(list[0], node)] = server
			}
		}
	}
	return true
}

type identityCache struct {
	mu sync.Mutex
	ok map[string]time.Time
}

var verified = identityCache{ok: map[string]time.Time{}}

// nodeOf finds the one cluster node a Server is mapped to.
func (m *Module) nodeOf(ctx context.Context, server string) (cluster, node string, err error) {
	set, err := m.provisionSettings(ctx)
	if err != nil {
		return "", "", err
	}
	found := 0
	for k, v := range set.NodeServers {
		if v == server {
			cluster, node, _ = strings.Cut(k, "/")
			found++
		}
	}
	switch found {
	case 0:
		return "", "", errors.New("This Server is not mapped to a Proxmox node")
	case 1:
		return cluster, node, nil
	}
	return "", "", errors.New("This Server is mapped to more than one Proxmox node; map each node to its own Server")
}

// verifyNode checks that server's agent runs on the cluster's node.
func (m *Module) verifyNode(ctx context.Context, cluster, node, server string) error {
	key := cluster + "/" + node + "/" + server
	verified.mu.Lock()
	at, ok := verified.ok[key]
	verified.mu.Unlock()
	if ok && time.Since(at) < 10*time.Minute {
		return nil
	}
	exit, out, err := m.HostRun(ctx, server, identityScript, 30)
	if err != nil || exit != 0 {
		return fmt.Errorf("Could not check that the agent runs on %s", node)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return fmt.Errorf("Could not check that the agent runs on %s", node)
	}
	host, mid, fp := strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), ""
	if len(lines) > 2 {
		fp = strings.ToUpper(strings.TrimSpace(lines[2]))
	}
	if !strings.EqualFold(host, node) {
		return fmt.Errorf("The agent mapped to %s runs on %s: nothing was run", node, clean(host, 64))
	}
	if !machineID.MatchString(mid) {
		return fmt.Errorf("The agent mapped to %s gave no machine ID: nothing was run", node)
	}
	// The node's own certificate, as Proxmox reports it, when it does.
	if c, _, cerr := m.Connect(ctx, cluster); cerr == nil {
		var certs []struct {
			Filename    string `json:"filename"`
			Fingerprint string `json:"fingerprint"`
		}
		if c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/certificates/info", &certs) == nil {
			for _, ct := range certs {
				if ct.Filename == "pve-ssl.pem" && sha256Text.MatchString(ct.Fingerprint) && (fp == "" || !strings.EqualFold(ct.Fingerprint, fp)) {
					return fmt.Errorf("The agent mapped to %s does not hold that node's certificate: nothing was run", node)
				}
			}
		}
	}
	// The machine ID is pinned the first time; a different one later means
	// another host.
	var pinned, pinnedServer string
	_ = m.DB.QueryRow(ctx, `SELECT machine_id,server_id FROM proxmox_node_identity WHERE integration_id::text=$1 AND node=$2`, cluster, node).Scan(&pinned, &pinnedServer)
	if pinned != "" && pinned != mid {
		return fmt.Errorf("The agent mapped to %s runs on another machine than before: nothing was run. If the node was reinstalled, clear its identity under Administration, Nodes", node)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_node_identity(integration_id,node,server_id,machine_id,checked_at) VALUES($1,$2,$3,$4,now())
 ON CONFLICT (integration_id,node) DO UPDATE SET server_id=EXCLUDED.server_id,checked_at=now()`, cluster, node, server, mid); err != nil {
		return errors.New("Could not record the node's identity")
	}
	verified.mu.Lock()
	verified.ok[key] = time.Now()
	verified.mu.Unlock()
	return nil
}

// nodeRun runs a root script on a Proxmox node through its mapped agent,
// after checking the agent runs on that node.
func (m *Module) nodeRun(ctx context.Context, server, script string, timeout int) (int, string, error) {
	if m.HostRun == nil {
		return 0, "", errors.New("Server agents are not available")
	}
	cluster, node, err := m.nodeOf(ctx, server)
	if err != nil {
		return 0, "", err
	}
	if err := m.verifyNode(ctx, cluster, node, server); err != nil {
		return 0, "", err
	}
	return m.HostRun(ctx, server, script, timeout)
}

// forgetNodeIdentity clears a node's pinned machine ID (after a reinstall).
func (m *Module) forgetNodeIdentity(ctx context.Context, cluster, node string) error {
	verified.mu.Lock()
	for k := range verified.ok {
		if strings.HasPrefix(k, cluster+"/"+node+"/") {
			delete(verified.ok, k)
		}
	}
	verified.mu.Unlock()
	_, err := m.DB.Exec(ctx, `DELETE FROM proxmox_node_identity WHERE integration_id::text=$1 AND node=$2`, cluster, node)
	return err
}

// resetNodeIdentity forgets a node's pinned machine ID, after a reinstall.
func (m *Module) resetNodeIdentity(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	node := r.PathValue("node")
	if !nodeName.MatchString(node) {
		platform.Error(w, 404, "Node not found")
		return
	}
	if !m.guarded(w, r, "proxmox.node.identity", "Forget the identity of "+node, node, in.Confirm, true) {
		return
	}
	err := m.forgetNodeIdentity(r.Context(), r.PathValue("id"), node)
	m.answer(w, r, "proxmox.node.identity_reset", r.PathValue("id")+"/"+node, err, nil, nil)
}
