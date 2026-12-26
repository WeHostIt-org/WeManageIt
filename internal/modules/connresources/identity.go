package connresources

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/secretref"
)

// Cloud database identities: a database resource's authentication can be
// a password, AWS IAM (PostgreSQL and MySQL on RDS or Aurora) or Entra ID
// (Azure Database for PostgreSQL and MySQL, Azure SQL and SQL Server).
// With IAM the password is an RDS authentication token, a presigned
// Signature Version 4 "connect" request valid for 15 minutes; with Entra
// ID it is an access token from the client credentials of an entra_id
// resource. Both are made for each connection and hidden in run output.
// The identity field names the aws or entra_id resource ($res:name).

// Authentications are what database resources sign in with.
var Authentications = []string{"password", "aws-iam", "entra-id", "dynamic"}

// Connection is how to open a database: a connection string, and for SQL
// Server signed in with Entra ID, the access token to pass to its driver.
type Connection struct {
	DSN   string
	Token string
}

// entraScopes are the token audiences of Azure's database services.
var entraScopes = map[string]string{
	"postgresql": "https://ossrdbms-aad.database.windows.net/.default",
	"mysql":      "https://ossrdbms-aad.database.windows.net/.default",
	"mssql":      "https://database.windows.net/.default",
}

// identity is the resolved identity resource of a database resource.
func identity(v map[string]any, want string) (map[string]any, error) {
	id, ok := v["identity"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("Choose the %s resource to sign in with in Identity ($res:name)", want)
	}
	return id, nil
}

// Open is a resolved database resource's connection, with its cloud
// identity's token when it uses one.
func (m *Module) Open(ctx context.Context, kind string, v map[string]any) (Connection, error) {
	return m.connect(ctx, kind, v)
}

// connect opens a database resource: its connection string, with a token
// in place of the password when it signs in with a cloud identity.
func (m *Module) connect(ctx context.Context, kind string, v map[string]any) (Connection, error) {
	auth := text(v, "auth")
	if auth == "" || auth == "password" {
		dsn, err := DSN(kind, v)
		return Connection{DSN: dsn}, err
	}
	with := map[string]any{}
	for k, x := range v {
		with[k] = x
	}
	switch auth {
	case "aws-iam":
		if kind != "postgresql" && kind != "mysql" {
			return Connection{}, errors.New("AWS IAM authentication is for PostgreSQL and MySQL on RDS or Aurora")
		}
		id, err := identity(v, "aws")
		if err != nil {
			return Connection{}, err
		}
		token, err := RDSToken(hostPort(v, map[string]string{"postgresql": "5432", "mysql": "3306"}[kind]), text(v, "user"),
			text(id, "region"), text(id, "accessKeyId"), text(id, "secretAccessKey"), text(id, "sessionToken"), time.Now())
		if err != nil {
			return Connection{}, err
		}
		with["password"] = token
		// RDS accepts IAM tokens only over TLS.
		if kind == "postgresql" {
			if mode := text(v, "sslmode"); mode == "" || mode == "disable" || mode == "prefer" {
				with["sslmode"] = "require"
			}
		} else {
			with["tls"], with["cleartext"] = true, true
		}
	case "entra-id":
		id, err := identity(v, "entra_id")
		if err != nil {
			return Connection{}, err
		}
		token, err := m.EntraToken(ctx, id["allowPrivate"] == true, text(id, "authorityHost"), text(id, "tenantId"), text(id, "clientId"), text(id, "clientSecret"), entraScopes[kind])
		if err != nil {
			return Connection{}, err
		}
		if kind == "mssql" {
			delete(with, "password")
			dsn, err := DSN(kind, with)
			return Connection{DSN: dsn, Token: token}, err
		}
		with["password"] = token
		if kind == "postgresql" && (text(v, "sslmode") == "" || text(v, "sslmode") == "disable" || text(v, "sslmode") == "prefer") {
			with["sslmode"] = "require"
		}
		if kind == "mysql" {
			with["tls"], with["cleartext"] = true, true
		}
	default:
		return Connection{}, errors.New("Authentication is password, aws-iam or entra-id")
	}
	dsn, err := DSN(kind, with)
	return Connection{DSN: dsn}, err
}

// RDSToken makes an RDS IAM authentication token: the presigned URL of a
// "connect" request for the user, valid for 15 minutes, without its
// scheme.
func RDSToken(endpoint, user, region, accessKey, secretKey, sessionToken string, now time.Time) (string, error) {
	if region == "" || accessKey == "" || secretKey == "" {
		return "", errors.New("The aws resource needs a region, an access key ID and a secret access key")
	}
	if user == "" {
		return "", errors.New("Give the database user to sign in as")
	}
	q := url.Values{"Action": {"connect"}, "DBUser": {user}}
	if sessionToken != "" {
		q.Set("X-Amz-Security-Token", sessionToken)
	}
	return endpoint + "/?" + presign("GET", endpoint, "/", q, region, "rds-db", accessKey, secretKey, hexSHA256(""), 900, now), nil
}

// presign signs a request in its query string (Signature Version 4) and
// returns the query, signature last.
func presign(method, host, path string, q url.Values, region, service, accessKey, secretKey, payload string, expires int, now time.Time) string {
	stamp := now.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	scope := day + "/" + region + "/" + service + "/aws4_request"
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", accessKey+"/"+scope)
	q.Set("X-Amz-Date", stamp)
	q.Set("X-Amz-Expires", fmt.Sprint(expires))
	q.Set("X-Amz-SignedHeaders", "host")
	canonicalQuery := canonical(q)
	request := strings.Join([]string{method, path, canonicalQuery, "host:" + host + "\n", "host", payload}, "\n")
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hexSHA256(request)
	key := mac([]byte("AWS4"+secretKey), day)
	key = mac(key, region)
	key = mac(key, service)
	key = mac(key, "aws4_request")
	return canonicalQuery + "&X-Amz-Signature=" + hex.EncodeToString(mac(key, toSign))
}

func canonical(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, escape(k)+"="+escape(q.Get(k)))
	}
	return strings.Join(parts, "&")
}

func escape(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func hexSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

// checkEntra checks where an entra_id resource sends its client secret.
// Core signs in there itself, so only an administrator lets that be a
// private address, and only for the authority host they saw.
func checkEntra(admin bool, v, previous map[string]any) error {
	host, _ := v["authorityHost"].(string)
	if !isReference(host) {
		if err := checkCloudURL("The authority host", host, false); err != nil {
			return err
		}
	}
	if v["allowPrivate"] != true {
		return nil
	}
	if isReference(host) {
		return errors.New("Allow Private Addresses needs the authority host itself, not a reference to it")
	}
	was, _ := previous["authorityHost"].(string)
	if !admin && (previous["allowPrivate"] != true || was != host) {
		return errors.New("Only an administrator allows private addresses, and again when the authority host changes")
	}
	return nil
}

// EntraToken gets an access token for scope with an app's client
// credentials, which it sends over https only. allowPrivate is for an
// authority that an administrator allowed in a private network.
func (m *Module) EntraToken(ctx context.Context, allowPrivate bool, authority, tenant, client, secret, scope string) (string, error) {
	if tenant == "" || client == "" || secret == "" {
		return "", errors.New("The entra_id resource needs a tenant ID, a client ID and a client secret")
	}
	authority = strings.TrimRight(authority, "/")
	if authority == "" {
		authority = "https://login.microsoftonline.com"
	}
	if err := checkCloudURL("The authority host", authority, true); err != nil {
		return "", fmt.Errorf("Entra ID sign-in failed: %w", err)
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {client}, "client_secret": {secret}, "scope": {scope}}
	req, err := http.NewRequestWithContext(ctx, "POST", authority+"/"+url.PathEscape(tenant)+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("The authority host is not a valid URL")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var token struct {
		AccessToken string `json:"access_token"`
	}
	hc := m.BackendClient
	if hc == nil {
		hc = secretref.CloudHTTP(allowPrivate)
	}
	if err := m.sendVia(hc, req, &token); err != nil {
		return "", fmt.Errorf("Entra ID sign-in failed: %w", err)
	}
	if token.AccessToken == "" {
		return "", errors.New("Entra ID returned no access token")
	}
	return token.AccessToken, nil
}
