package server

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	nfsc "github.com/willscott/go-nfs-client/nfs"
	"github.com/willscott/go-nfs-client/nfs/rpc"

	"wemanageit/internal/agent"
	"wemanageit/internal/fileconnector"
	"wemanageit/internal/modules/fileshare"
)

// TestNFSConnector covers F10 end to end with a real agent and a real NFS
// client (go-nfs-client): the API's checks (private addresses, client
// networks, shares that allow NFS, identity, SMB refused, step-up,
// admin only), an agent without -file-connector (Agent Option Missing),
// then an agent with it: the connector listens, a client mounts and reads
// a presented share through Core with the identity's grants (Activity
// protocol nfs), sees only presented shares, cannot write, and loses the
// share when the grant goes; turning it off stops the listener.
func TestNFSConnector(t *testing.T) {
	fileconnector.TestingAllowLoopback(true)
	fileshare.TestingAllowLoopback(true)
	defer fileconnector.TestingAllowLoopback(false)
	defer fileshare.TestingAllowLoopback(false)
	f := newFileChannelFixture(t, func(c *agent.Config) { c.FileConnector = []string{"nfs"} })
	for _, d := range []string{"docs", "secret"} {
		os.MkdirAll(filepath.Join(f.root, "srv", d), 0o755)
		os.WriteFile(filepath.Join(f.root, "srv", d, d+".txt"), []byte(strings.Repeat(d+" ", 50000)), 0o644)
	}
	var docs, secret, webOnly struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Docs", "slug": "docs", "source": "folder", "environmentId": f.server, "path": "/srv/docs", "protocols": []string{"web", "nfs"}}, 201), &docs)
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Secret", "slug": "secret", "source": "folder", "environmentId": f.server, "path": "/srv/secret", "protocols": []string{"web", "nfs"}}, 201), &secret)
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Web Only", "slug": "web-only", "source": "folder", "environmentId": f.server, "path": "/srv/docs", "protocols": []string{"web"}}, 201), &webOnly)
	identity, viewer := f.person("render-nfs", "viewer")
	var grant struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares/"+docs.ID+"/grants", map[string]any{"principal": "user", "userId": identity, "level": "write"}, 201), &grant)
	f.call("POST", "/api/file-shares/"+secret.ID+"/grants", map[string]any{"principal": "user", "userId": identity, "level": "read"}, 201)

	// What the agent says about itself.
	var info fileshare.ConnectorServer
	json.Unmarshal(f.call("GET", "/api/file-connectors/servers/"+f.server, nil, 200), &info)
	if len(info.Protocols) != 1 || info.Protocols[0] != "nfs" || info.Problem != "" {
		t.Fatalf("server info %+v", info)
	}
	viewer.call("GET", "/api/file-connectors", nil, 403)
	viewer.call("POST", "/api/file-connectors", map[string]any{}, 403)

	port := sftpPort(t)
	listen := "127.0.0.1:" + strconv.Itoa(port)
	base := map[string]any{"environmentId": f.server, "protocol": "nfs", "listen": []string{listen}, "allowCidrs": []string{"127.0.0.0/8"},
		"shares": []string{docs.ID}, "identityId": identity, "enabled": true}
	with := func(k string, v any) map[string]any {
		out := map[string]any{}
		for key, val := range base {
			out[key] = val
		}
		out[k] = v
		return out
	}
	for _, bad := range []map[string]any{
		with("protocol", "smb"),
		with("listen", []string{"0.0.0.0:2049"}),
		with("listen", []string{"8.8.8.8:2049"}),
		with("allowCidrs", []string{}),
		with("allowCidrs", []string{"0.0.0.0/0"}),
		with("allowCidrs", []string{"100.64.0.0/10"}),
		with("shares", []string{webOnly.ID}),
		with("identityId", ""),
		with("shares", []string{}),
	} {
		f.call("POST", "/api/file-connectors", bad, 400)
	}
	var conn fileshare.FileConnector
	json.Unmarshal(f.call("POST", "/api/file-connectors", base, 201), &conn)
	if conn.State != "starting" || len(conn.Shares) != 1 || conn.Shares[0].Elsewhere || conn.Options.UID != 65534 {
		t.Fatalf("created %+v", conn)
	}
	f.call("POST", "/api/file-connectors", base, 409)
	f.app.FileShare.StartConnectors(f.ctx)
	state := func() fileshare.FileConnector {
		var c fileshare.FileConnector
		json.Unmarshal(f.call("GET", "/api/file-connectors/"+conn.ID, nil, 200), &c)
		return c
	}
	waitUntil(t, 30*time.Second, "connector listening", func() bool { return state().State == "listening" })

	// The client binds a random local port, which Windows may reserve.
	var c *rpc.Client
	var err error
	for i := 0; i < 20; i++ {
		if c, err = rpc.DialTCP("tcp", listen, false); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var mounter nfsc.Mount
	mounter.Client = c
	target, err := mounter.Mount("/", rpc.AuthNull)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := target.ReadDirPlus("/")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != "." && e.Name() != ".." {
			names = append(names, e.Name())
		}
	}
	if strings.Join(names, ",") != "docs" {
		t.Fatalf("root lists %v (only presented shares)", names)
	}
	file, err := target.Open("/docs/docs.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil || len(data) != 250000 {
		t.Fatalf("read %d %v", len(data), err)
	}
	if _, err := target.Create("/docs/new.txt", 0o644); err == nil {
		t.Fatal("a write grant wrote over NFS (connectors are read-only)")
	}
	if _, _, err := target.Lookup("/secret/secret.txt"); err == nil {
		t.Fatal("a share not presented was reached")
	}
	if _, _, err := target.Lookup("/docs/../secret/secret.txt"); err == nil {
		t.Fatal("escaped the share")
	}
	if _, err := os.Stat(filepath.Join(f.root, "srv", "docs", "new.txt")); err == nil {
		t.Fatal("file created")
	}
	waitUntil(t, 20*time.Second, "Activity for nfs", func() bool {
		var n int
		f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM file_transfers WHERE protocol='nfs' AND action='download' AND share_id::text=$1`, docs.ID).Scan(&n)
		return n >= 1
	})

	// Losing the grant ends the session: the agent stops listening.
	f.call("DELETE", "/api/file-shares/"+docs.ID+"/grants/"+grant.ID, nil, 200)
	waitUntil(t, 90*time.Second, "connector dropped after the grant went", func() bool {
		_, _, err := target.Lookup("/docs/docs.txt", false)
		return err != nil
	})

	// Turning it off.
	cur := state()
	off := with("enabled", false)
	off["version"] = cur.Version
	json.Unmarshal(f.call("PUT", "/api/file-connectors/"+conn.ID, off, 200), &conn)
	waitUntil(t, 30*time.Second, "connector off", func() bool { return state().State == "off" })
	var audits int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fileshare.connector.create','fileshare.connector.update')`).Scan(&audits)
	if audits != 2 {
		t.Fatalf("audits %d", audits)
	}
}

// TestNFSConnectorOptionMissing: an agent started without -file-connector
// never listens, and the connector says why.
func TestNFSConnectorOptionMissing(t *testing.T) {
	fileshare.TestingAllowLoopback(true)
	defer fileshare.TestingAllowLoopback(false)
	f := newFileChannelFixture(t)
	os.MkdirAll(filepath.Join(f.root, "srv", "docs"), 0o755)
	var docs struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Docs", "slug": "docs", "source": "folder", "environmentId": f.server, "path": "/srv/docs", "protocols": []string{"nfs"}}, 201), &docs)
	identity, _ := f.person("render-nfs", "viewer")
	var info fileshare.ConnectorServer
	json.Unmarshal(f.call("GET", "/api/file-connectors/servers/"+f.server, nil, 200), &info)
	if len(info.Protocols) != 0 || len(info.Interfaces) == 0 {
		t.Fatalf("server info %+v", info)
	}
	listen := "127.0.0.1:" + strconv.Itoa(sftpPort(t))
	var conn fileshare.FileConnector
	json.Unmarshal(f.call("POST", "/api/file-connectors", map[string]any{"environmentId": f.server, "protocol": "nfs", "listen": []string{listen},
		"allowCidrs": []string{"127.0.0.1/32"}, "shares": []string{docs.ID}, "identityId": identity, "enabled": true}, 201), &conn)
	f.app.FileShare.StartConnectors(f.ctx)
	waitUntil(t, 30*time.Second, "option missing", func() bool {
		var c fileshare.FileConnector
		json.Unmarshal(f.call("GET", "/api/file-connectors/"+conn.ID, nil, 200), &c)
		return c.State == "option-missing"
	})
}
