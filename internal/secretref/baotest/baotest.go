// Package baotest is a fake OpenBao HTTP API for tests: seal status,
// init, unseal, health, mounts, auth methods, audit devices, policies,
// AppRole, token create (with an ID), lookup, renew and revoke-self, KV
// version 2 data and metadata, lent database accounts, transit, and raft
// snapshots. It answers like OpenBao for what Core
// uses and keeps everything in memory.
package baotest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Bao is the fake server's state.
type Bao struct {
	*httptest.Server
	mu          sync.Mutex
	initialized bool
	sealed      bool
	keys        []string
	threshold   int
	given       []string
	root        string
	// Tokens are valid tokens and their policies.
	Tokens map[string][]string
	// Secrets are KV version 2 secrets by <mount>/<path>.
	Secrets  map[string]map[string]any
	versions map[string]int
	Mounts   []string
	Auth     []string
	Audit    []string
	Policies map[string]string
	roleID   string
	secretID string
	// Requests counts requests by path, such as "kv:secret/web/db".
	Requests map[string]int
	// TokenTTL is what lookup-self says a token has left; 0 is for ever.
	// Renewals counts renew-self.
	TokenTTL time.Duration
	Renewals int
	// Roles are database roles, <mount>/<role>; Leases the accounts lent
	// and not revoked, by lease ID.
	Roles  []string
	Leases map[string]string
	// Children lets a token make tokens below it, which its policy must
	// allow; under is whose each lease is. LoseLease lends an account and
	// then breaks, so nobody hears of it.
	Children  bool
	LoseLease bool
	under     map[string]string
	// LeaseTTL is how long an account lasts; an hour when 0.
	LeaseTTL time.Duration
	// Transit is the newest version of each transit key, <mount>/<key>.
	Transit map[string]int
	// Down makes every request fail with 500 (a broken server).
	Down bool
	// Lose carries out the next write of a secret and breaks before it
	// answers.
	Lose bool
}

// New starts a fake that is not initialised.
func New() *Bao {
	b := &Bao{sealed: true, Tokens: map[string][]string{}, Secrets: map[string]map[string]any{}, versions: map[string]int{}, Policies: map[string]string{}, Requests: map[string]int{}, Leases: map[string]string{}, under: map[string]string{}, Transit: map[string]int{}}
	b.Server = httptest.NewServer(http.HandlerFunc(b.serve))
	return b
}

// NewReady starts a fake that is initialised and unsealed, with KV at
// secret/ and token as a token that may do anything.
func NewReady(token string) *Bao {
	b := New()
	b.initialized, b.sealed, b.threshold = true, false, 1
	b.Mounts = []string{"secret"}
	b.Tokens[token] = []string{"root"}
	return b
}

// Put writes a secret directly.
func (b *Bao) Put(location string, data map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Secrets[location] = data
	b.versions[location]++
}

// Seal seals the fake, as a restart does.
func (b *Bao) Seal() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sealed, b.given = true, nil
}

// Sealed reports whether the fake is sealed.
func (b *Bao) Sealed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sealed
}

// RootRevoked reports whether the root token from init was revoked.
func (b *Bao) RootRevoked() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.Tokens[b.root]
	return b.root != "" && !ok
}

// Count is how many requests reached a key of Requests.
func (b *Bao) Count(key string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Requests[key]
}

// Transport sends requests for any address to the fake, so a client made
// for https://<address>:<port> reaches it.
func (b *Bao) Transport() http.RoundTripper {
	target, _ := url.Parse(b.URL)
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})
}

// Client is an HTTP client using Transport.
func (b *Bao) Client() *http.Client {
	return &http.Client{Transport: b.Transport(), Timeout: 10 * time.Second}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func random() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func errorsOf(msg ...string) map[string][]string { return map[string][]string{"errors": msg} }

func code(r *http.Request, name string, def int) int {
	if n, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
		return n
	}
	return def
}

// Set changes the fake's state while it serves.
func (b *Bao) Set(change func(b *Bao)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change(b)
}

// more answers what Core does beyond KV version 2: its own token, lent
// database accounts and transit. A ciphertext says which key and version
// made it.
func (b *Bao) more(w http.ResponseWriter, r *http.Request, path string, str func(string) string) bool {
	mount, rest, _ := strings.Cut(path, "/")
	kind, name, _ := strings.Cut(rest, "/")
	switch {
	case path == "auth/token/lookup-self":
		data := map[string]any{"ttl": int(b.TokenTTL.Seconds()), "creation_ttl": int(b.TokenTTL.Seconds()) * 4, "renewable": b.TokenTTL > 0, "expire_time": nil}
		if b.TokenTTL > 0 {
			data["expire_time"] = time.Now().Add(b.TokenTTL).Format(time.RFC3339)
		}
		reply(w, 200, map[string]any{"data": data})
	case path == "auth/token/create" && b.Children:
		id := "s.child-" + random()
		b.Tokens[id] = b.Tokens[r.Header.Get("X-Vault-Token")]
		reply(w, 200, map[string]any{"auth": map[string]any{"client_token": id}})
	case path == "auth/token/create":
		reply(w, 403, errorsOf("1 error occurred:\n\t* permission denied"))
	case path == "auth/token/renew-self":
		b.Renewals++
		reply(w, 200, map[string]any{"auth": map[string]any{}})
	case kind == "creds" && slices.Contains(b.Roles, mount+"/"+name):
		id, ttl := path+"/"+random(), b.LeaseTTL
		if ttl == 0 {
			ttl = time.Hour
		}
		user := "v-" + random()[:8]
		b.Leases[id], b.under[id] = user, r.Header.Get("X-Vault-Token")
		if b.LoseLease {
			b.Down = true
			reply(w, 502, errorsOf("gateway"))
			return true
		}
		b.Requests["creds:"+mount+"/"+name]++
		reply(w, 200, map[string]any{"lease_id": id, "lease_duration": int(ttl.Seconds()), "renewable": true, "data": map[string]string{"username": user, "password": "lent-" + random()}})
	case path == "sys/leases/renew" || path == "sys/leases/revoke":
		id := str("lease_id")
		if _, ok := b.Leases[id]; !ok {
			reply(w, 400, errorsOf("lease not found"))
			return true
		}
		if path == "sys/leases/revoke" {
			delete(b.Leases, id)
			reply(w, 204, nil)
			return true
		}
		b.Requests["renew"]++
		reply(w, 200, map[string]any{"lease_id": id, "lease_duration": 3600})
	case b.Transit[mount+"/"+strings.TrimSuffix(name, "/rotate")] > 0:
		key := mount + "/" + strings.TrimSuffix(name, "/rotate")
		version := "vault:v" + strconv.Itoa(b.Transit[key]) + ":"
		inner := func() (string, bool) {
			parts := strings.SplitN(str("ciphertext"), ":", 3)
			if len(parts) != 3 {
				return "", false
			}
			return strings.CutPrefix(parts[2], key+"~")
		}
		switch kind {
		case "keys":
			b.Transit[key]++
			reply(w, 204, nil)
		case "encrypt":
			reply(w, 200, map[string]any{"data": map[string]string{"ciphertext": version + key + "~" + str("plaintext")}})
		case "decrypt", "rewrap":
			text, ok := inner()
			if !ok {
				reply(w, 400, errorsOf("invalid ciphertext"))
				return true
			}
			if kind == "decrypt" {
				reply(w, 200, map[string]any{"data": map[string]string{"plaintext": text}})
			} else {
				reply(w, 200, map[string]any{"data": map[string]string{"ciphertext": version + key + "~" + text}})
			}
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (b *Bao) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.Down {
		reply(w, 500, errorsOf("internal error"))
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	if b.Lose && r.Method == "POST" && strings.Contains(path, "/data/") {
		b.Lose = false
		unheard := w
		w = httptest.NewRecorder()
		defer func() { reply(unheard, 502, errorsOf("gateway")) }()
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	str := func(k string) string { s, _ := body[k].(string); return s }
	switch {
	case path == "sys/seal-status":
		reply(w, 200, map[string]any{"type": "shamir", "initialized": b.initialized, "sealed": b.sealed, "t": b.threshold, "n": len(b.keys), "progress": len(b.given), "version": "2.7.2"})
		return
	case path == "sys/init" && (r.Method == "POST" || r.Method == "PUT"):
		if b.initialized {
			reply(w, 400, errorsOf("Vault is already initialized"))
			return
		}
		n, _ := body["secret_shares"].(float64)
		t, _ := body["secret_threshold"].(float64)
		b.keys = nil
		for range int(n) {
			b.keys = append(b.keys, random()+random())
		}
		b.threshold, b.initialized, b.root = int(t), true, "s."+random()
		b.Tokens[b.root] = []string{"root"}
		reply(w, 200, map[string]any{"keys": b.keys, "keys_base64": b.keys, "root_token": b.root})
		return
	case path == "sys/unseal":
		key := str("key")
		if !slices.Contains(b.keys, key) {
			reply(w, 400, errorsOf("Unseal failed, invalid key"))
			return
		}
		if b.sealed && !slices.Contains(b.given, key) {
			b.given = append(b.given, key)
		}
		if len(b.given) >= b.threshold {
			b.sealed, b.given = false, nil
		}
		reply(w, 200, map[string]any{"sealed": b.sealed, "t": b.threshold, "n": len(b.keys), "progress": len(b.given), "initialized": true})
		return
	case path == "sys/health":
		switch {
		case !b.initialized:
			reply(w, code(r, "uninitcode", 501), map[string]any{"initialized": false, "sealed": true})
		case b.sealed:
			reply(w, code(r, "sealedcode", 503), map[string]any{"initialized": true, "sealed": true, "version": "2.7.2"})
		default:
			reply(w, 200, map[string]any{"initialized": true, "sealed": false, "version": "2.7.2"})
		}
		return
	}
	if b.sealed {
		reply(w, 503, errorsOf("Vault is sealed"))
		return
	}
	if path == "auth/approle/login" {
		if str("role_id") != b.roleID || str("secret_id") != b.secretID || b.roleID == "" {
			reply(w, 400, errorsOf("invalid role or secret ID"))
			return
		}
		token := "s." + random()
		b.Tokens[token] = []string{"wmi-core"}
		reply(w, 200, map[string]any{"auth": map[string]any{"client_token": token, "lease_duration": 3600, "policies": []string{"wmi-core"}}})
		return
	}
	token := r.Header.Get("X-Vault-Token")
	policies, ok := b.Tokens[token]
	if !ok {
		reply(w, 403, errorsOf("permission denied"))
		return
	}
	root := slices.Contains(policies, "root")
	deny := func() { reply(w, 403, errorsOf("1 error occurred:\n\t* permission denied")) }
	switch {
	case strings.HasPrefix(path, "sys/mounts/"):
		if !root {
			deny()
			return
		}
		b.Mounts = append(b.Mounts, strings.TrimPrefix(path, "sys/mounts/"))
		reply(w, 204, nil)
	case strings.HasPrefix(path, "sys/auth/"):
		if !root {
			deny()
			return
		}
		b.Auth = append(b.Auth, strings.TrimPrefix(path, "sys/auth/"))
		reply(w, 204, nil)
	case strings.HasPrefix(path, "sys/audit/"):
		if !root {
			deny()
			return
		}
		b.Audit = append(b.Audit, strings.TrimPrefix(path, "sys/audit/"))
		reply(w, 204, nil)
	case strings.HasPrefix(path, "sys/policies/acl/"):
		if !root {
			deny()
			return
		}
		b.Policies[strings.TrimPrefix(path, "sys/policies/acl/")] = str("policy")
		reply(w, 204, nil)
	case path == "auth/approle/role/wmi-core":
		if !root {
			deny()
			return
		}
		b.roleID = random()
		reply(w, 204, nil)
	case path == "auth/approle/role/wmi-core/role-id":
		reply(w, 200, map[string]any{"data": map[string]string{"role_id": b.roleID}})
	case path == "auth/approle/role/wmi-core/secret-id":
		if !root {
			deny()
			return
		}
		b.secretID = random()
		reply(w, 200, map[string]any{"data": map[string]string{"secret_id": b.secretID, "secret_id_accessor": random()}})
	case path == "auth/token/create-orphan":
		if !root {
			deny()
			return
		}
		id := str("id")
		if id == "" {
			id = "s." + random()
		}
		var list []string
		for _, p := range body["policies"].([]any) {
			list = append(list, p.(string))
		}
		b.Tokens[id] = list
		reply(w, 200, map[string]any{"auth": map[string]any{"client_token": id}})
	case path == "auth/token/revoke-self":
		delete(b.Tokens, token)
		for id, t := range b.under {
			if t == token {
				delete(b.Leases, id)
				delete(b.under, id)
			}
		}
		reply(w, 204, nil)
	case path == "sys/storage/raft/snapshot":
		if !root && !slices.Contains(policies, "wmi-snapshot") {
			deny()
			return
		}
		w.Write([]byte("snapshot"))
	case b.more(w, r, path, str):
	default:
		mount, rest, _ := strings.Cut(path, "/")
		if !slices.Contains(b.Mounts, mount) {
			reply(w, 404, errorsOf("no handler for route"))
			return
		}
		kind, location, _ := strings.Cut(rest, "/")
		location = mount + "/" + strings.Trim(location, "/")
		switch {
		case kind == "data" && r.Method == "GET":
			b.Requests["kv:"+location]++
			data, ok := b.Secrets[location]
			if !ok {
				reply(w, 404, map[string]any{"errors": []string{}})
				return
			}
			reply(w, 200, map[string]any{"data": map[string]any{"data": data, "metadata": map[string]any{"version": b.versions[location], "created_time": "2026-10-30T12:00:00Z"}}})
		case kind == "data" && (r.Method == "POST" || r.Method == "PUT"):
			if !root && !slices.Contains(policies, "wmi-core") {
				deny()
				return
			}
			if opts, ok := body["options"].(map[string]any); ok && opts["cas"] != nil {
				// Like the real one, a deleted secret keeps its version.
				if opts["cas"] != float64(b.versions[location]) {
					reply(w, 400, errorsOf("check-and-set parameter did not match the current version"))
					return
				}
			}
			data, _ := body["data"].(map[string]any)
			b.Secrets[location] = data
			b.versions[location]++
			reply(w, 200, map[string]any{"data": map[string]any{"version": b.versions[location], "created_time": "2026-11-01T10:00:00Z"}})
		case kind == "data" && r.Method == "DELETE":
			delete(b.Secrets, location)
			reply(w, 204, nil)
		case kind == "metadata" && (r.Method == "LIST" || r.URL.Query().Get("list") == "true"):
			prefix := strings.TrimSuffix(location, "/") + "/"
			if location == mount+"/" || location == mount {
				prefix = mount + "/"
			}
			seen := []string{}
			for k := range b.Secrets {
				if rest, ok := strings.CutPrefix(k, prefix); ok {
					name, _, nested := strings.Cut(rest, "/")
					if nested {
						name += "/"
					}
					if !slices.Contains(seen, name) {
						seen = append(seen, name)
					}
				}
			}
			if len(seen) == 0 {
				reply(w, 404, map[string]any{"errors": []string{}})
				return
			}
			slices.Sort(seen)
			reply(w, 200, map[string]any{"data": map[string]any{"keys": seen}})
		default:
			reply(w, 404, errorsOf("unsupported path "+path))
		}
	}
}
