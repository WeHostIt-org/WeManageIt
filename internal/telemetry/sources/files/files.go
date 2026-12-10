// Package files holds the data sources that read a whole file: CSV and
// SQLite. The file comes from an address (fetched through the guarded
// client) or from a File Sharing share (read through the grants of the
// account that added the data source, and recorded in the share's
// Activity). Files are kept for a while (a minute by default) so a
// dashboard does not fetch them on every refresh.
package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

// Limits.
const (
	MaxBytes        = 64 << 20
	DefaultCacheTTL = time.Minute
	MaxCacheTTL     = time.Hour
)

// locationFields are the settings both kinds share.
func locationFields(what string) []sources.SettingField {
	return []sources.SettingField{
		{Name: "location", Label: "Location", Type: "select", Options: []string{"url", "share"}, Help: "url reads the " + what + " at the address above; share reads it from a File Sharing share."},
		{Name: "share", Label: "Share", Type: "string", Help: "The share's short name (slug). The account that adds this data source needs a grant on the share that allows downloads; every read is recorded in the share's Activity."},
		{Name: "path", Label: "Path in the share", Type: "string", Help: "Such as /reports/sales." + map[string]string{"CSV file": "csv", "SQLite database": "db"}[what]},
		{Name: "cacheSeconds", Label: "Keep for (seconds)", Type: "number", Help: "How long a read file is reused before it is read again. 60 by default, at most 3600."},
	}
}

// file reads a source's file, from its cache while fresh.
type file struct {
	cfg  sources.Config
	deps sources.Deps

	mu   sync.Mutex
	at   time.Time
	data []byte
	ttl  time.Duration
}

func newFile(cfg sources.Config, deps sources.Deps) (*file, error) {
	f := &file{cfg: cfg, deps: deps, ttl: DefaultCacheTTL}
	if n, ok := cfg.Settings["cacheSeconds"].(float64); ok {
		f.ttl = time.Duration(n) * time.Second
		if f.ttl > MaxCacheTTL {
			f.ttl = MaxCacheTTL
		}
	}
	switch cfg.Setting("location") {
	case "", "url":
		if cfg.URL == "" {
			return nil, errors.New("enter the file's address, or choose a share")
		}
		if err := guard.ValidURL(cfg.URL); err != nil {
			return nil, fmt.Errorf("url: %v", err)
		}
	case "share":
		if strings.TrimSpace(cfg.Setting("share")) == "" || strings.TrimSpace(cfg.Setting("path")) == "" {
			return nil, errors.New("choose a share and the file's path in it")
		}
	default:
		return nil, fmt.Errorf("location must be url or share, not %q", cfg.Setting("location"))
	}
	return f, nil
}

// read returns the file's bytes.
func (f *file) read(ctx context.Context) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.data != nil && f.ttl > 0 && time.Since(f.at) < f.ttl {
		return f.data, nil
	}
	var b []byte
	var err error
	if f.cfg.Setting("location") == "share" {
		if f.deps.Files == nil {
			return nil, errors.New("File Sharing is not available on this instance")
		}
		b, err = f.deps.Files(ctx, strings.TrimSpace(f.cfg.Setting("share")), strings.TrimSpace(f.cfg.Setting("path")), MaxBytes)
	} else {
		b, err = f.fetch(ctx)
	}
	if err != nil {
		return nil, err
	}
	f.data, f.at = b, time.Now()
	return b, nil
}

func (f *file) fetch(ctx context.Context) ([]byte, error) {
	c := sourceutil.NewClient(f.cfg, f.deps)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(f.cfg.URL), nil)
	if err != nil {
		return nil, sources.Error(err)
	}
	sourceutil.ApplyAuth(req, f.cfg)
	resp, err := f.deps.Do(ctx, f.cfg, req, sourceutil.Timeout(f.cfg))
	if err != nil {
		return nil, c.Scrub(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("the address answered %s", resp.Status)
	}
	if resp.ContentLength > MaxBytes {
		return nil, fmt.Errorf("the file is larger than %d MiB", MaxBytes>>20)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	if err != nil {
		return nil, c.Scrub(err)
	}
	if len(b) > MaxBytes {
		return nil, fmt.Errorf("the file is larger than %d MiB", MaxBytes>>20)
	}
	return b, nil
}
