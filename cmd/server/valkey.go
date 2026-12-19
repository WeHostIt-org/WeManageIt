package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform/valkey"
)

// valkeyOptions reads where Valkey is from the environment (docs/CACHE.md):
//
//	VALKEY_URL            valkey://[user:password@]host:port[/db], or valkeys:// (redis:// and rediss:// too) for TLS
//	VALKEY_ADDR           host:port (instead of VALKEY_URL)
//	VALKEY_USERNAME       an ACL user, when not the default user
//	VALKEY_PASSWORD_FILE  a file holding the password (default /run/secrets/valkey_password when it exists)
//	VALKEY_PASSWORD       the password itself, when there is no file
//	VALKEY_DB             the database number (0)
//	VALKEY_TLS            on to connect with TLS, verified against the system's authorities
//	VALKEY_TLS_CA_FILE    an authority to verify the server with instead
//	VALKEY_TLS_SERVER_NAME the name to verify, when not the address's host
//
// Core requires Valkey: without VALKEY_URL or VALKEY_ADDR it refuses to start.
func valkeyOptions() (valkey.Options, error) {
	var o valkey.Options
	useTLS := strings.EqualFold(os.Getenv("VALKEY_TLS"), "on") || strings.EqualFold(os.Getenv("VALKEY_TLS"), "true")
	if raw := os.Getenv("VALKEY_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil {
			return o, errors.New("VALKEY_URL is not a valid URL")
		}
		switch u.Scheme {
		case "valkey", "redis":
		case "valkeys", "rediss":
			useTLS = true
		default:
			return o, errors.New("VALKEY_URL must start with valkey://, valkeys://, redis:// or rediss://")
		}
		o.Address = u.Host
		if u.Port() == "" {
			o.Address = net.JoinHostPort(u.Hostname(), "6379")
		}
		if u.User != nil {
			o.Username = u.User.Username()
			o.Password, _ = u.User.Password()
			if _, set := u.User.Password(); !set {
				// valkey://password@host: the password alone.
				o.Username, o.Password = "", u.User.Username()
			}
		}
		if db := strings.Trim(u.Path, "/"); db != "" {
			n, err := strconv.Atoi(db)
			if err != nil || n < 0 || n > 15 {
				return o, errors.New("VALKEY_URL's database must be a number from 0 to 15")
			}
			o.Database = n
		}
	} else {
		o.Address = os.Getenv("VALKEY_ADDR")
	}
	if o.Address == "" {
		return o, errors.New("Core requires Valkey from this version on. Set VALKEY_ADDR (host:port) and VALKEY_PASSWORD_FILE or VALKEY_PASSWORD, or VALKEY_URL; see docs/CACHE.md and docs/UPGRADES.md")
	}
	if host, port, err := net.SplitHostPort(o.Address); err != nil || host == "" || port == "" {
		return o, fmt.Errorf("VALKEY_ADDR must be host:port, such as valkey:6379")
	}
	if u := os.Getenv("VALKEY_USERNAME"); u != "" {
		o.Username = u
	}
	file := os.Getenv("VALKEY_PASSWORD_FILE")
	if file == "" && os.Getenv("VALKEY_PASSWORD") == "" && o.Password == "" {
		if _, err := os.Stat("/run/secrets/valkey_password"); err == nil {
			file = "/run/secrets/valkey_password"
		}
	}
	switch {
	case file != "":
		b, err := os.ReadFile(file)
		if err != nil {
			return o, fmt.Errorf("Core cannot read VALKEY_PASSWORD_FILE %s: %w", file, err)
		}
		o.Password = strings.TrimSpace(string(b))
	case os.Getenv("VALKEY_PASSWORD") != "":
		o.Password = os.Getenv("VALKEY_PASSWORD")
	}
	if raw := os.Getenv("VALKEY_DB"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 15 {
			return o, errors.New("VALKEY_DB must be a number from 0 to 15")
		}
		o.Database = n
	}
	if useTLS {
		cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: os.Getenv("VALKEY_TLS_SERVER_NAME")}
		if ca := os.Getenv("VALKEY_TLS_CA_FILE"); ca != "" {
			pem, err := os.ReadFile(ca)
			if err != nil {
				return o, fmt.Errorf("Core cannot read VALKEY_TLS_CA_FILE %s: %w", ca, err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return o, fmt.Errorf("VALKEY_TLS_CA_FILE %s holds no certificate", ca)
			}
			cfg.RootCAs = pool
		}
		o.TLS = cfg
	} else if os.Getenv("VALKEY_TLS_CA_FILE") != "" {
		return o, errors.New("VALKEY_TLS_CA_FILE is set but VALKEY_TLS is not on")
	}
	if o.Password == "" {
		slog.Warn("Valkey: no password is set (VALKEY_PASSWORD_FILE or VALKEY_PASSWORD). Anyone who reaches it can read Core's sealed cache and its change signals; give it a password.")
	}
	return o, nil
}

// valkeyCacheOptions reads an optional separate Valkey for the performance
// layer's cached answers and live state (docs/PERFORMANCE.md), which may
// evict them (allkeys-lru), from the environment:
//
//	VALKEY_CACHE_URL            valkey://[user:password@]host:port[/db], or valkeys:// (rediss://) for TLS
//	VALKEY_CACHE_PASSWORD_FILE  a file holding the password, when the URL has none
//	VALKEY_CACHE_TLS_CA_FILE    an authority to verify it with instead of the system's
//
// It returns nil when VALKEY_CACHE_URL is not set: the cache then shares
// Core's Valkey. A cache instance must have a password, since what it holds
// decides what pages show.
func valkeyCacheOptions() (*valkey.Options, error) {
	raw := os.Getenv("VALKEY_CACHE_URL")
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("VALKEY_CACHE_URL is not a valid URL")
	}
	var o valkey.Options
	useTLS := false
	switch u.Scheme {
	case "valkey", "redis":
	case "valkeys", "rediss":
		useTLS = true
	default:
		return nil, errors.New("VALKEY_CACHE_URL must start with valkey://, valkeys://, redis:// or rediss://")
	}
	o.Address = u.Host
	if u.Port() == "" {
		o.Address = net.JoinHostPort(u.Hostname(), "6379")
	}
	if host, port, err := net.SplitHostPort(o.Address); err != nil || host == "" || port == "" {
		return nil, errors.New("VALKEY_CACHE_URL must name host:port")
	}
	if u.User != nil {
		o.Username = u.User.Username()
		o.Password, _ = u.User.Password()
		if _, set := u.User.Password(); !set {
			o.Username, o.Password = "", u.User.Username()
		}
	}
	if db := strings.Trim(u.Path, "/"); db != "" {
		n, err := strconv.Atoi(db)
		if err != nil || n < 0 || n > 15 {
			return nil, errors.New("VALKEY_CACHE_URL's database must be a number from 0 to 15")
		}
		o.Database = n
	}
	if file := os.Getenv("VALKEY_CACHE_PASSWORD_FILE"); file != "" && o.Password == "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("Core cannot read VALKEY_CACHE_PASSWORD_FILE %s: %w", file, err)
		}
		o.Password = strings.TrimSpace(string(b))
	}
	if o.Password == "" {
		return nil, errors.New("The cache Valkey in VALKEY_CACHE_URL needs a password: put it in the URL or in VALKEY_CACHE_PASSWORD_FILE")
	}
	if ca := os.Getenv("VALKEY_CACHE_TLS_CA_FILE"); ca != "" {
		if !useTLS {
			return nil, errors.New("VALKEY_CACHE_TLS_CA_FILE is set but VALKEY_CACHE_URL does not use valkeys://")
		}
		pem, err := os.ReadFile(ca)
		if err != nil {
			return nil, fmt.Errorf("Core cannot read VALKEY_CACHE_TLS_CA_FILE %s: %w", ca, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("VALKEY_CACHE_TLS_CA_FILE %s holds no certificate", ca)
		}
		o.TLS = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
	} else if useTLS {
		o.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return &o, nil
}

// connectValkey checks that Valkey answers, retrying for up to wait (it
// may be starting beside Core).
func connectValkey(o valkey.Options, wait time.Duration) error {
	c := valkey.New(o)
	defer c.Close()
	deadline := time.Now().Add(wait)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := c.Do(ctx, "PING")
		cancel()
		if err == nil {
			return nil
		}
		var refused valkey.Error
		if errors.As(err, &refused) || time.Now().After(deadline) {
			return fmt.Errorf("Core could not use Valkey at %s: %w", o.Address, err)
		}
		time.Sleep(2 * time.Second)
	}
}
