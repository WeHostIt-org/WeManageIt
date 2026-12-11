package registries

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// fakeRegistry implements the registry v2 token handshake, catalog
// pagination and tag listing for user "robot" with password "s3cret".
func fakeRegistry(t *testing.T, catalog bool) (*httptest.Server, string, *[]string) {
	scopes := &[]string{}
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			user, pass, ok := r.BasicAuth()
			anonymous := !ok && r.URL.Query().Get("scope") == "repository:public/app:pull"
			if !anonymous && (!ok || user != "robot" || pass != "s3cret") {
				w.WriteHeader(401)
				return
			}
			*scopes = append(*scopes, r.URL.Query().Get("scope"))
			fmt.Fprintf(w, `{"token":"tok-%s"}`, r.URL.Query().Get("service"))
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok-fake" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="fake"`)
			w.WriteHeader(401)
			return
		}
		switch {
		case r.URL.Path == "/v2/":
			fmt.Fprint(w, `{}`)
		case r.URL.Path == "/v2/_catalog" && catalog:
			if r.URL.Query().Get("last") == "" {
				w.Header().Set("Link", `</v2/_catalog?last=team%2Fapp&n=1000>; rel="next"`)
				fmt.Fprint(w, `{"repositories":["team/app"]}`)
			} else {
				fmt.Fprint(w, `{"repositories":["team/db"]}`)
			}
		case r.URL.Path == "/v2/team/app/manifests/1.0" || r.URL.Path == "/v2/public/app/manifests/latest":
			if r.Method != "HEAD" || !strings.Contains(r.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json") {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Docker-Content-Digest", "sha256:"+strings.Repeat("d", 64))
		case r.URL.Path == "/v2/team/app/tags/list":
			fmt.Fprint(w, `{"name":"team/app","tags":["1.0","latest"]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	return srv, ca, scopes
}

func TestRegistries(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "registries_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{4}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, vault); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	envModule := &environments.Module{DB: db, Vault: vault}
	envModule.Register(mux)
	call := func(method, path string, body any, role string, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{Username: "tester", Role: role}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	object := func(b []byte) map[string]any {
		var out map[string]any
		json.Unmarshal(b, &out)
		return out
	}
	// Connecting a local engine socket over the API needs a super
	// administrator; the engines are never contacted here.
	localEngine := func(name string) string {
		t.Helper()
		e, err := envModule.Create(ctx, environments.Input{Name: name, Endpoint: "unix:///var/run/docker.sock"})
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	envA, envB := localEngine("a"), localEngine("b")

	srv, ca, scopes := fakeRegistry(t, true)
	address := strings.TrimPrefix(srv.URL, "https://")

	// Validation and access.
	for _, role := range []string{"viewer", "operator"} {
		call("GET", "/api/registries", nil, role, 403)
		call("POST", "/api/registries", map[string]any{}, role, 403)
	}
	bad := []map[string]any{
		{"name": "x", "provider": "nope", "address": "r.example", "username": "u", "secret": "p"},
		{"name": "", "provider": "custom", "address": "r.example", "username": "u", "secret": "p"},
		{"name": "x", "provider": "azure", "address": "r.example", "username": "u", "secret": "p"},
		{"name": "x", "provider": "ecr", "address": "r.example", "username": "u", "secret": "p"},
		{"name": "x", "provider": "custom", "address": "r.example/path", "username": "u", "secret": "p"},
		{"name": "x", "provider": "custom", "address": "r.example", "username": "", "secret": "p"},
		{"name": "x", "provider": "custom", "address": "r.example", "username": "u"},
		{"name": "x", "provider": "custom", "address": "r.example", "username": "u", "secret": "p", "secretFile": "/etc/hostname"},
		{"name": "x", "provider": "custom", "address": "r.example", "username": "u", "secretFile": "relative/file"},
		{"name": "x", "provider": "custom", "address": "r.example", "username": "u", "secretFile": filepath.Join(t.TempDir(), "missing")},
		{"name": "x", "provider": "custom", "address": "r.example", "username": "u", "secret": "p", "environmentIds": []string{"00000000-0000-4000-8000-000000000000"}},
	}
	for _, in := range bad {
		call("POST", "/api/registries", in, "admin", 400)
	}

	// A global registry, with the address normalised from user input.
	global := object(call("POST", "/api/registries", map[string]any{"name": "Private", "provider": "custom", "address": "https://" + strings.ToUpper(address) + "/", "username": "robot", "secret": "s3cret", "ca": ca}, "admin", 200))
	if global["address"] != address || global["hasSecret"] != true || global["hasCA"] != true || len(global["environmentIds"].([]any)) != 0 {
		t.Fatalf("saved %v", global)
	}
	listed := call("GET", "/api/registries", nil, "admin", 200)
	if bytes.Contains(listed, []byte("s3cret")) || bytes.Contains(listed, []byte("BEGIN CERTIFICATE")) {
		t.Fatal("secret material returned")
	}
	// Scopes: one global and one per-environment registry per address may coexist.
	call("POST", "/api/registries", map[string]any{"name": "Duplicate", "provider": "custom", "address": address, "username": "u", "secret": "p"}, "admin", 409)
	specific := object(call("POST", "/api/registries", map[string]any{"name": "Private B", "provider": "custom", "address": address, "username": "robot-b", "secret": "b-pass", "environmentIds": []string{envB}}, "admin", 200))
	call("POST", "/api/registries", map[string]any{"name": "Private B2", "provider": "custom", "address": address, "username": "u", "secret": "p", "environmentIds": []string{envA, envB}}, "admin", 409)
	call("POST", "/api/registries", map[string]any{"name": "Private", "provider": "custom", "address": "other.example", "username": "u", "secret": "p"}, "admin", 409)

	decode := func(header string) map[string]string {
		b, err := base64.URLEncoding.DecodeString(header)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]string
		json.Unmarshal(b, &out)
		return out
	}
	image := address + "/team/app:1.0"
	header, name, err := m.EngineAuth(ctx, envA, image)
	if auth := decode(header); err != nil || name != "Private" || auth["username"] != "robot" || auth["password"] != "s3cret" || auth["serveraddress"] != address {
		t.Fatalf("environment A: %v %s %v", auth, name, err)
	}
	header, name, _ = m.EngineAuth(ctx, envB, image)
	if auth := decode(header); name != "Private B" || auth["password"] != "b-pass" {
		t.Fatalf("environment-specific registry must win: %v %s", auth, name)
	}
	if header, _, err = m.EngineAuth(ctx, envA, "ghcr.io/team/app"); header != "" || err != nil {
		t.Fatalf("unrelated host: %q %v", header, err)
	}

	// Docker Hub: images without a host, the Docker Hub server address, and file secrets.
	tokenFile := filepath.Join(t.TempDir(), "hub-token")
	os.WriteFile(tokenFile, []byte("hub-token-value\n"), 0600)
	hub := object(call("POST", "/api/registries", map[string]any{"name": "Docker Hub", "provider": "dockerhub", "address": "", "username": "hubuser", "secretFile": tokenFile}, "admin", 200))
	if hub["address"] != "docker.io" || hub["hasSecret"] != false || hub["secretFile"] != tokenFile {
		t.Fatalf("hub %v", hub)
	}
	header, _, _ = m.EngineAuth(ctx, envA, "nginx:alpine")
	if auth := decode(header); auth["password"] != "hub-token-value" || auth["serveraddress"] != "https://index.docker.io/v1/" {
		t.Fatalf("hub auth %v", auth)
	}
	for _, img := range []string{"library/nginx", "index.docker.io/library/nginx", "docker.io/team/app"} {
		if header, _, _ = m.EngineAuth(ctx, envA, img); header == "" {
			t.Fatalf("%s did not match Docker Hub", img)
		}
	}
	config, err := m.DockerConfig(ctx, envB)
	var parsed struct {
		Auths map[string]struct{ Auth string }
	}
	if err != nil || json.Unmarshal(config, &parsed) != nil || len(parsed.Auths) != 2 {
		t.Fatalf("config %s %v", config, err)
	}
	if got, _ := base64.StdEncoding.DecodeString(parsed.Auths[address].Auth); string(got) != "robot-b:b-pass" {
		t.Fatalf("config for environment B uses %q", got)
	}
	if got, _ := base64.StdEncoding.DecodeString(parsed.Auths["https://index.docker.io/v1/"].Auth); string(got) != "hubuser:hub-token-value" {
		t.Fatalf("config Docker Hub entry %q", got)
	}
	if config, _ = m.DockerConfig(ctx, "00000000-0000-4000-8000-000000000000"); !bytes.Contains(config, []byte(address)) {
		t.Fatal("global registries apply to every environment")
	}
	// Work done for a tenant never receives the platform's credentials, not
	// even global ones (TN5 part three).
	tctx := tenant.With(ctx, 7)
	if header, name, err := m.EngineAuth(tctx, envA, "nginx:alpine"); header != "" || name != "" || err != nil {
		t.Fatalf("a tenant's pull resolved the platform's registry %q: %v", name, err)
	}
	if config, err := m.DockerConfig(tctx, envB); config != nil || err != nil {
		t.Fatalf("a tenant's Compose run received registry credentials: %v", err)
	}
	os.Remove(tokenFile)
	if _, _, err = m.EngineAuth(ctx, envA, "nginx"); err == nil || !strings.Contains(err.Error(), "secret file") {
		t.Fatalf("unreadable secret file: %v", err)
	}

	// Updates are versioned; omitting the secret keeps it, a file replaces it.
	id := global["id"].(string)
	call("PUT", "/api/registries/"+id, map[string]any{"name": "Private", "provider": "custom", "address": address, "username": "robot", "version": 9}, "admin", 409)
	updated := object(call("PUT", "/api/registries/"+id, map[string]any{"name": "Private renamed", "provider": "custom", "address": address, "username": "robot", "version": 1}, "admin", 200))
	if updated["version"] != float64(2) || updated["hasSecret"] != true || updated["hasCA"] != true {
		t.Fatalf("update %v", updated)
	}

	// Connection test, browsing with pagination, and tags.
	call("POST", "/api/registries/"+id+"/test", nil, "admin", 200)
	repos := object(call("GET", "/api/registries/"+id+"/repositories", nil, "admin", 200))
	if fmt.Sprint(repos["repositories"]) != "[team/app team/db]" || repos["browsable"] != true {
		t.Fatalf("repositories %v", repos)
	}
	tags := object(call("GET", "/api/registries/"+id+"/tags?repository=team/app", nil, "admin", 200))
	if fmt.Sprint(tags["tags"]) != "[1.0 latest]" || tags["image"] != address+"/team/app" {
		t.Fatalf("tags %v", tags)
	}
	call("GET", "/api/registries/"+id+"/tags?repository=../etc", nil, "admin", 400)
	if msg := string(call("GET", "/api/registries/"+id+"/tags?repository=team/missing", nil, "admin", 502)); !strings.Contains(msg, "no such repository") {
		t.Fatal(msg)
	}
	if strings.Join(*scopes, ",") != ",registry:catalog:*,repository:team/app:pull,repository:team/missing:pull" {
		t.Fatalf("token scopes %v", *scopes)
	}
	wrong := object(call("PUT", "/api/registries/"+specific["id"].(string), map[string]any{"name": "Private B", "provider": "custom", "address": address, "username": "robot", "secret": "wrong", "ca": ca, "environmentIds": []string{envB}, "version": 1}, "admin", 200))
	if msg := string(call("POST", "/api/registries/"+wrong["id"].(string)+"/test", nil, "admin", 502)); !strings.Contains(msg, "rejected the user name or token") {
		t.Fatal(msg)
	}

	// Hosted registries without a catalog ask for a repository name instead.
	other, otherCA, _ := fakeRegistry(t, false)
	gl := object(call("POST", "/api/registries", map[string]any{"name": "GitLab", "provider": "gitlab", "address": strings.TrimPrefix(other.URL, "https://"), "username": "robot", "secret": "s3cret", "ca": otherCA}, "admin", 200))
	if repos = object(call("GET", "/api/registries/"+gl["id"].(string)+"/repositories", nil, "admin", 200)); repos["browsable"] != false || !strings.Contains(repos["message"].(string), "Enter a repository") {
		t.Fatalf("no catalog: %v", repos)
	}

	// Docker Hub lists the account's repositories through its own API.
	os.WriteFile(tokenFile, []byte("hub-token-value"), 0600)
	hubAPI := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/users/login":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			if in["username"] != "hubuser" || in["password"] != "hub-token-value" {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"token":"jwt"}`)
		case r.URL.Path == "/v2/repositories/hubuser/" && r.Header.Get("Authorization") == "Bearer jwt":
			if r.URL.Query().Get("page") == "" {
				fmt.Fprintf(w, `{"next":"%s/v2/repositories/hubuser/?page=2","results":[{"name":"api","namespace":"hubuser"}]}`, "https://"+r.Host)
			} else {
				fmt.Fprint(w, `{"next":null,"results":[{"name":"web","namespace":"hubuser"}]}`)
			}
		default:
			w.WriteHeader(404)
		}
	}))
	defer hubAPI.Close()
	m.HubURL = hubAPI.URL
	m.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	if repos = object(call("GET", "/api/registries/"+hub["id"].(string)+"/repositories", nil, "admin", 200)); fmt.Sprint(repos["repositories"]) != "[hubuser/api hubuser/web]" {
		t.Fatalf("hub repositories %v", repos)
	}

	// Digests for update checks: stored credentials, or anonymous access when no registry matches.
	digest := "sha256:" + strings.Repeat("d", 64)
	if got, err := m.RemoteDigest(ctx, envA, address+"/team/app:1.0"); err != nil || got != digest {
		t.Fatalf("remote digest %q %v", got, err)
	}
	if _, err := m.RemoteDigest(ctx, envA, address+"/team/app:9.9"); err == nil || !strings.Contains(err.Error(), "no such repository or tag") {
		t.Fatalf("missing tag: %v", err)
	}
	// Tags for fix candidates, with the same credentials; a digest is ignored.
	if tags, err := m.RemoteTags(ctx, envA, address+"/team/app:1.0@"+digest); err != nil || !slices.Equal(tags, []string{"1.0", "latest"}) {
		t.Fatalf("remote tags %q %v", tags, err)
	}
	public, _, _ := fakeRegistry(t, false)
	publicHost := strings.TrimPrefix(public.URL, "https://")
	if got, err := m.RemoteDigest(ctx, envA, publicHost+"/public/app"); err != nil || got != digest {
		t.Fatalf("anonymous digest %q %v", got, err)
	}
	if _, err := m.RemoteDigest(ctx, envA, publicHost+"/team/app:1.0"); err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("private image without credentials: %v", err)
	}

	// Amazon ECR: the access key is exchanged for a registry password when used.
	var targets []string
	ecrAPI := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIATEST/") || !strings.Contains(r.Header.Get("Authorization"), "/eu-west-1/ecr/aws4_request") {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"__type":"UnrecognizedClientException","message":"bad signature"}`)
			return
		}
		target := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "AmazonEC2ContainerRegistry_V20150921.")
		targets = append(targets, target)
		if target == "GetAuthorizationToken" {
			fmt.Fprintf(w, `{"authorizationData":[{"authorizationToken":"%s"}]}`, base64.StdEncoding.EncodeToString([]byte("AWS:ecr-password")))
			return
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "nextToken") {
			fmt.Fprint(w, `{"repositories":[{"repositoryName":"team/worker"}]}`)
		} else {
			fmt.Fprint(w, `{"repositories":[{"repositoryName":"team/api"}],"nextToken":"page-2"}`)
		}
	}))
	defer ecrAPI.Close()
	m.ECREndpoint = func(region string) string { return ecrAPI.URL + "/" }
	ecr := object(call("POST", "/api/registries", map[string]any{"name": "ECR", "provider": "ecr", "address": "123456789012.dkr.ecr.eu-west-1.amazonaws.com", "username": "AKIATEST", "secret": "aws-secret"}, "admin", 200))
	header, _, err = m.EngineAuth(ctx, envA, "123456789012.dkr.ecr.eu-west-1.amazonaws.com/team/api:1")
	if auth := decode(header); err != nil || auth["username"] != "AWS" || auth["password"] != "ecr-password" {
		t.Fatalf("ecr auth %v %v", auth, err)
	}
	if repos = object(call("GET", "/api/registries/"+ecr["id"].(string)+"/repositories", nil, "admin", 200)); fmt.Sprint(repos["repositories"]) != "[team/api team/worker]" {
		t.Fatalf("ecr repositories %v", repos)
	}
	if strings.Join(targets, ",") != "GetAuthorizationToken,GetAuthorizationToken,DescribeRepositories,DescribeRepositories" {
		t.Fatalf("ECR calls %v", targets)
	}

	// Deleting is versioned and audited.
	call("DELETE", "/api/registries/"+id, map[string]int{"version": 1}, "admin", 409)
	call("DELETE", "/api/registries/"+id, map[string]int{"version": 2}, "admin", 200)
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action IN ('registry.create','registry.update','registry.delete','registry.test')`).Scan(&audits)
	if audits < 8 {
		t.Fatalf("audit events %d", audits)
	}
}

// TestGroupScope checks precedence: an environment's own registry, then
// one limited to a group it belongs to, then a global one.
func TestGroupScope(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "registries_groups_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{4}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	own, member, other, group := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	m.Groups = func(_ context.Context, env string) ([]string, error) {
		if env == own || env == member {
			return []string{group}, nil
		}
		return []string{}, nil
	}
	for _, r := range []struct {
		user         string
		envs, groups []string
	}{{"global", nil, nil}, {"grouped", nil, []string{group}}, {"own", []string{own}, nil}} {
		if r.envs == nil {
			r.envs = []string{}
		}
		if r.groups == nil {
			r.groups = []string{}
		}
		if _, err = db.Exec(ctx, `INSERT INTO registries(id,name,provider,address,username,secret,environment_ids,group_ids,updated_by) VALUES($1,$2,'custom','registry.example.org',$2,$3,$4,$5,'test')`,
			platform.ID(), r.user, vault.Seal("secret"), r.envs, r.groups); err != nil {
			t.Fatal(err)
		}
	}
	for env, want := range map[string]string{own: "own", member: "grouped", other: "global"} {
		header, name, err := m.EngineAuth(ctx, env, "registry.example.org/app:1")
		if err != nil || name != want || header == "" {
			t.Errorf("%s: %q %v, want %s", env, name, err, want)
		}
		config, err := m.DockerConfig(ctx, env)
		if err != nil || !bytes.Contains(config, []byte(base64.StdEncoding.EncodeToString([]byte(want+":secret")))) {
			t.Errorf("config for %s: %s %v", want, config, err)
		}
	}
	if !overlapsScope(nil, []string{"a"}, nil, []string{"a", "b"}) || overlapsScope([]string{"e"}, nil, nil, []string{"a"}) || !overlapsScope(nil, nil, nil, nil) || overlapsScope(nil, nil, []string{"e"}, nil) {
		t.Error("overlapsScope")
	}
}
