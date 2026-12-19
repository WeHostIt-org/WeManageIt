package monitoring

import (
	"bytes"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// perfLayer is a performance layer on a fake Valkey, with the default
// settings.
func perfLayer(t *testing.T) *perfcache.Layer {
	t.Helper()
	srv := valkeytest.Start(t, "secret")
	client := valkey.New(valkey.Options{Address: srv.Addr, Password: "secret", Timeout: time.Second})
	t.Cleanup(func() { client.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{6}, 32))
	settings := perfcache.Defaults()
	return &perfcache.Layer{Prefix: "wmi:monitoring:", Cache: client, Data: client, Seal: vault.SealFor, Open: vault.OpenFor,
		KeyMAC: vault.Derive("perfcache.keys"), Settings: func() perfcache.Settings { return settings }}
}
