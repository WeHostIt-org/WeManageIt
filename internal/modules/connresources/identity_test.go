package connresources

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestPresign checks the signing against AWS's published example of a
// presigned request (Amazon S3 API reference, Authenticating Requests:
// Using Query Parameters).
func TestPresign(t *testing.T) {
	got := presign("GET", "examplebucket.s3.amazonaws.com", "/test.txt", url.Values{}, "us-east-1", "s3", "AKIAIOSFODNN7EXAMPLE",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "UNSIGNED-PAYLOAD", 86400, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	if !strings.HasSuffix(got, "X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404") {
		t.Fatalf("presigned %s", got)
	}
}

func TestRDSToken(t *testing.T) {
	at := time.Date(2026, 10, 21, 9, 30, 0, 0, time.UTC)
	token, err := RDSToken("db.cluster.eu-west-1.rds.amazonaws.com:5432", "app", "eu-west-1", "AKIDEXAMPLE", "secret", "", at)
	if err != nil {
		t.Fatal(err)
	}
	want := "db.cluster.eu-west-1.rds.amazonaws.com:5432/?Action=connect&DBUser=app&X-Amz-Algorithm=AWS4-HMAC-SHA256" +
		"&X-Amz-Credential=AKIDEXAMPLE%2F20261021%2Feu-west-1%2Frds-db%2Faws4_request&X-Amz-Date=20261021T093000Z&X-Amz-Expires=900&X-Amz-SignedHeaders=host&X-Amz-Signature="
	if !strings.HasPrefix(token, want) || !regexp.MustCompile(`X-Amz-Signature=[0-9a-f]{64}$`).MatchString(token) {
		t.Fatalf("token %s", token)
	}
	again, _ := RDSToken("db.cluster.eu-west-1.rds.amazonaws.com:5432", "app", "eu-west-1", "AKIDEXAMPLE", "secret", "", at)
	other, _ := RDSToken("db.cluster.eu-west-1.rds.amazonaws.com:5432", "app", "eu-west-1", "AKIDEXAMPLE", "other", "", at)
	if again != token || other == token {
		t.Fatal("the signature depends on the request and the secret only")
	}
	withSession, _ := RDSToken("db:5432", "app", "eu-west-1", "AKID", "secret", "session/token", at)
	if !strings.Contains(withSession, "&X-Amz-Expires=900&X-Amz-Security-Token=session%2Ftoken&X-Amz-SignedHeaders=host") {
		t.Fatalf("session token %s", withSession)
	}
	if _, err = RDSToken("db:5432", "", "eu-west-1", "AKID", "secret", "", at); err == nil {
		t.Fatal("a user is required")
	}
}

func TestCloudIdentityConnections(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.URL.Path != "/tenant-1/oauth2/v2.0/token" || r.Form.Get("client_secret") != "app-secret" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "token-for-" + strings.TrimSuffix(strings.TrimPrefix(r.Form.Get("scope"), "https://"), "/.default")})
	}))
	defer srv.Close()
	m := &Module{BackendClient: srv.Client()}
	ctx := context.Background()
	entra := map[string]any{"tenantId": "tenant-1", "clientId": "client-1", "clientSecret": "app-secret", "authorityHost": srv.URL}

	c, err := m.connect(ctx, "postgresql", map[string]any{"host": "pg.postgres.database.azure.com", "user": "app@contoso.com", "dbname": "orders", "auth": "entra-id", "identity": entra})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(c.DSN)
	pw, _ := u.User.Password()
	if pw != "token-for-ossrdbms-aad.database.windows.net" || u.Query().Get("sslmode") != "require" || c.Token != "" {
		t.Fatalf("postgresql %s", c.DSN)
	}
	c, err = m.connect(ctx, "mssql", map[string]any{"host": "sql.database.windows.net", "user": "app", "password": "ignored", "database": "orders", "auth": "entra-id", "identity": entra})
	if err != nil || c.Token != "token-for-database.windows.net" || strings.Contains(c.DSN, "ignored") {
		t.Fatalf("mssql %+v %v", c, err)
	}
	c, err = m.connect(ctx, "mysql", map[string]any{"host": "db.rds.amazonaws.com", "user": "app", "database": "orders", "auth": "aws-iam",
		"identity": map[string]any{"region": "eu-west-1", "accessKeyId": "AKID", "secretAccessKey": "secret"}})
	if err != nil || !strings.Contains(c.DSN, "tls=true") || !strings.Contains(c.DSN, "allowCleartextPasswords=true") || !strings.Contains(c.DSN, "Action%3Dconnect") && !strings.Contains(c.DSN, "Action=connect") {
		t.Fatalf("mysql %s %v", c.DSN, err)
	}
	if _, err = m.connect(ctx, "mssql", map[string]any{"host": "s", "user": "u", "auth": "aws-iam"}); err == nil {
		t.Fatal("SQL Server does not take AWS IAM")
	}
	if _, err = m.connect(ctx, "postgresql", map[string]any{"host": "s", "user": "u", "auth": "entra-id"}); err == nil || !strings.Contains(err.Error(), "Identity") {
		t.Fatalf("missing identity %v", err)
	}
	bad := map[string]any{"tenantId": "tenant-1", "clientId": "client-1", "clientSecret": "wrong", "authorityHost": srv.URL}
	if _, err = m.connect(ctx, "postgresql", map[string]any{"host": "s", "user": "u", "auth": "entra-id", "identity": bad}); err == nil || !strings.Contains(err.Error(), "Entra ID") {
		t.Fatalf("refused sign-in %v", err)
	}
	// The secret goes out over https only, and into Core's own network only
	// if that is allowed.
	real := &Module{}
	for _, x := range []struct {
		host  string
		allow bool
		want  string
	}{{"http://login.example.com", false, "https"}, {"http://login.example.com", true, "https"}, {srv.URL, false, "Allow Private Addresses"}, {srv.URL, true, "could not reach"}, {"https://169.254.169.254", true, "metadata"}} {
		id := map[string]any{"tenantId": "tenant-1", "clientId": "client-1", "clientSecret": "app-secret", "authorityHost": x.host, "allowPrivate": x.allow}
		if _, err = real.connect(ctx, "postgresql", map[string]any{"host": "s", "user": "u", "auth": "entra-id", "identity": id}); err == nil || !strings.Contains(err.Error(), x.want) || strings.Contains(err.Error(), "app-secret") {
			t.Errorf("%s %v: %v", x.host, x.allow, err)
		}
	}
	if c, err = m.connect(ctx, "postgresql", map[string]any{"host": "s", "user": "u", "password": "pw", "dbname": "d"}); err != nil || !strings.Contains(c.DSN, "u:pw@") {
		t.Fatalf("password %s %v", c.DSN, err)
	}
}
