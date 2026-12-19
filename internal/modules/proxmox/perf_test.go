package proxmox

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

func perfLayer(t *testing.T) *perfcache.Layer {
	t.Helper()
	srv := valkeytest.Start(t, "secret")
	client := valkey.New(valkey.Options{Address: srv.Addr, Password: "secret", Timeout: time.Second})
	t.Cleanup(func() { client.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{8}, 32))
	settings := perfcache.Defaults()
	return &perfcache.Layer{Prefix: "wmi:proxmox:", Cache: client, Data: client, Seal: vault.SealFor, Open: vault.OpenFor,
		KeyMAC: vault.Derive("perfcache.keys"), Settings: func() perfcache.Settings { return settings }}
}

// TestCachedReadsEndWithTasksAndTokens: a page's read is kept until a task
// on the cluster finishes (whatever tenant the job runs in), and a read
// made with another token never answers.
func TestCachedReadsEndWithTasksAndTokens(t *testing.T) {
	var reads atomic.Int64
	pve := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/tasks/") {
			fmt.Fprint(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
			return
		}
		fmt.Fprintf(w, `{"data":{"n":%d}}`, reads.Add(1))
	}))
	defer pve.Close()
	layer := perfLayer(t)
	client := func(version string) *Client {
		return &Client{base: pve.URL, token: "PVEAPIToken=x=y", http: pve.Client(), id: "7", version: version, cache: layer}
	}
	page := perfcache.Page(tenant.With(context.Background(), 3))
	read := func(c *Client) int {
		var out struct{ N int }
		if err := c.Get(page, "/cluster/resources", &out); err != nil {
			t.Fatal(err)
		}
		return out.N
	}
	c := client("v1")
	if read(c) != 1 || read(c) != 1 {
		t.Fatal("a page's read was not kept")
	}
	// A new token: the answer read with the old one is not served.
	if read(client("v2")) != 2 {
		t.Fatal("an answer read with an earlier token was served")
	}
	// A job (platform context) waits for a task that finishes.
	if err := c.task(context.Background(), "pve1", "UPID:1", time.Minute, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if read(c) != 3 {
		t.Fatal("a finished task did not end the kept answers")
	}
	if perfcache.Defaults().Lifetimes[perfcache.Proxmox] > perfcache.MaxProxmoxLifetime {
		t.Fatal("the default Proxmox lifetime is above its bound")
	}
}
