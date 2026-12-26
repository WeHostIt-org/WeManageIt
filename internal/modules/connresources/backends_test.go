package connresources

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVaultBackend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/auth/approle/login":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			if in["role_id"] != "role-1" || in["secret_id"] != "secret-id-1" {
				w.WriteHeader(403)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"auth": map[string]any{"client_token": "approle-token"}})
		case r.URL.Path == "/v1/kv/data/apps/db":
			if tok := r.Header.Get("X-Vault-Token"); tok != "root-token" && tok != "approle-token" || r.Header.Get("X-Vault-Namespace") != "team" {
				w.WriteHeader(403)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": map[string]any{"value": "pw-1", "port": 5432}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	m := &Module{BackendClient: srv.Client()}
	ctx := context.Background()
	c := BackendConfig{Address: srv.URL, Namespace: "team", Mount: "kv"}
	if v, err := m.vault(ctx, c, "root-token", "apps/db"); err != nil || v != "pw-1" {
		t.Fatalf("token %q %v", v, err)
	}
	if v, err := m.vault(ctx, c, "root-token", "apps/db#port"); err != nil || v != "5432" {
		t.Fatalf("field %q %v", v, err)
	}
	if _, err := m.vault(ctx, c, "root-token", "apps/db#missing"); err == nil {
		t.Fatal("missing field")
	}
	if _, err := m.vault(ctx, c, "root-token", "apps/none"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing secret %v", err)
	}
	c.RoleID = "role-1"
	if v, err := m.vault(ctx, c, "secret-id-1", "apps/db"); err != nil || v != "pw-1" {
		t.Fatalf("approle %q %v", v, err)
	}
	if _, err := m.vault(ctx, c, "wrong", "apps/db"); err == nil || !strings.Contains(err.Error(), "AppRole") {
		t.Fatalf("bad approle %v", err)
	}
}

func TestAzureBackend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tenant-1/oauth2/v2.0/token":
			r.ParseForm()
			if r.Form.Get("client_id") != "client-1" || r.Form.Get("client_secret") != "client-secret" || r.Form.Get("scope") != "https://vault.azure.net/.default" {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"access_token": "kv-token"})
		case "/secrets/db-password":
			if r.Header.Get("Authorization") != "Bearer kv-token" || r.URL.Query().Get("api-version") == "" {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"value": "azure-pw"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	m := &Module{BackendClient: srv.Client()}
	c := BackendConfig{VaultURL: srv.URL, TenantID: "tenant-1", ClientID: "client-1", AuthorityHost: srv.URL}
	if v, err := m.azure(context.Background(), c, "client-secret", "db-password"); err != nil || v != "azure-pw" {
		t.Fatalf("azure %q %v", v, err)
	}
	if _, err := m.azure(context.Background(), c, "wrong", "db-password"); err == nil || !strings.Contains(err.Error(), "Entra ID") {
		t.Fatalf("bad credentials %v", err)
	}
	if _, err := m.azure(context.Background(), c, "client-secret", "../x"); err == nil {
		t.Fatal("invalid name")
	}
}

func TestAWSBackend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		auth := r.Header.Get("Authorization")
		if r.Header.Get("X-Amz-Target") != "secretsmanager.GetSecretValue" || !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") ||
			!strings.Contains(auth, "/eu-west-1/secretsmanager/aws4_request") {
			w.WriteHeader(403)
			return
		}
		var in map[string]string
		json.Unmarshal(body, &in)
		if in["SecretId"] != "prod/db" {
			w.WriteHeader(400)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"SecretString": `{"password":"aws-pw","user":"app"}`})
	}))
	defer srv.Close()
	m := &Module{BackendClient: srv.Client()}
	c := BackendConfig{Region: "eu-west-1", AccessKeyID: "AKIDEXAMPLE", Endpoint: srv.URL}
	if v, err := m.aws(context.Background(), c, "secret", "prod/db#password"); err != nil || v != "aws-pw" {
		t.Fatalf("field %q %v", v, err)
	}
	if v, err := m.aws(context.Background(), c, "secret", "prod/db"); err != nil || !strings.Contains(v, "aws-pw") {
		t.Fatalf("whole %q %v", v, err)
	}
	if _, err := m.aws(context.Background(), c, "secret", "other"); err == nil {
		t.Fatal("unknown secret")
	}
}

func TestSecretReferences(t *testing.T) {
	for ref, ok := range map[string]bool{"$secret:vault/apps/db#password": true, "$secret:vault": false, "$secret:Bad/x": false, "$secret:aws/": false} {
		if _, _, got := splitSecret(ref); got != ok {
			t.Fatalf("%s: %v", ref, got)
		}
	}
	if err := checkReference("$secret:vault/x", nil, func(string, string) bool { return false }); err == nil {
		t.Fatal("a backend that does not serve the workspace is refused")
	}
	in := BackendInput{Kind: "vault", Config: BackendConfig{Address: "https://vault.example"}}
	if err := in.check(); err != nil || in.Config.Mount != "secret" {
		t.Fatalf("vault defaults %v %+v", err, in.Config)
	}
	for _, bad := range []BackendInput{{Kind: "vault"}, {Kind: "azure", Config: BackendConfig{VaultURL: "https://kv.example"}}, {Kind: "aws", Config: BackendConfig{Region: "nowhere"}}, {Kind: "gcp"}} {
		if bad.check() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
