package auth

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// providerCache keeps each OpenID provider's discovery document and key
// set (oidc.Provider caches its keys) per provider version, issuer and CA,
// so sign-ins and back-channel logouts do not fetch them every time. An
// entry lasts an hour; saving the provider gives it a new version.
type providerCache struct {
	mu      sync.Mutex
	entries map[string]cachedProvider
}

type cachedProvider struct {
	provider *oidc.Provider
	client   *http.Client
	at       time.Time
}

const providerCacheLife = time.Hour

func providerCacheKey(p Provider, s providerSecret) string {
	return fmt.Sprintf("%s|%d|%s|%s", p.ID, p.Version, p.Issuer, digest(s.CA))
}

// oidcProvider returns the cached provider and its HTTPS client, or
// discovers it.
func (m *Module) oidcProvider(ctx context.Context, p Provider, s providerSecret) (*oidc.Provider, *http.Client, error) {
	key := providerCacheKey(p, s)
	m.oidcCache.mu.Lock()
	if e, ok := m.oidcCache.entries[key]; ok && time.Since(e.at) < providerCacheLife {
		m.oidcCache.mu.Unlock()
		return e.provider, e.client, nil
	}
	m.oidcCache.mu.Unlock()
	client, err := providerClient(s)
	if err != nil {
		return nil, nil, err
	}
	// Discovery runs with the request's deadline; the provider keeps
	// only the client for later key fetches.
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), p.Issuer)
	if err != nil {
		client.CloseIdleConnections()
		return nil, nil, err
	}
	m.oidcCache.mu.Lock()
	defer m.oidcCache.mu.Unlock()
	if m.oidcCache.entries == nil {
		m.oidcCache.entries = map[string]cachedProvider{}
	}
	// Drop other versions of this provider and anything expired.
	for k, e := range m.oidcCache.entries {
		if time.Since(e.at) >= providerCacheLife || (len(k) > len(p.ID) && k[:len(p.ID)+1] == p.ID+"|") {
			e.client.CloseIdleConnections()
			delete(m.oidcCache.entries, k)
		}
	}
	m.oidcCache.entries[key] = cachedProvider{provider: provider, client: client, at: time.Now()}
	return provider, client, nil
}
