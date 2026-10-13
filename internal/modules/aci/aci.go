// Package aci manages Azure Container Instances: connections authenticate as
// a service principal (client credentials, secret stored encrypted) to an
// Azure subscription, and container groups are listed, created, started,
// stopped, restarted and deleted through the Azure Resource Manager REST
// API, with container logs.
package aci

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"wemanageit/internal/platform"
)

// APIVersion is the Microsoft.ContainerInstance API version used.
const APIVersion = "2023-05-01"

// Connection is an Azure subscription reached as a service principal.
type Connection struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	TenantID       string `json:"tenantId"`
	ClientID       string `json:"clientId"`
	SubscriptionID string `json:"subscriptionId"`
	// ResourceGroup and Location are the defaults for new container groups.
	ResourceGroup string `json:"resourceGroup"`
	Location      string `json:"location"`
	// ClientSecret is write-only; empty keeps the saved one.
	ClientSecret string    `json:"clientSecret,omitempty"`
	HasSecret    bool      `json:"hasSecret"`
	Version      int       `json:"version"`
	UpdatedAt    time.Time `json:"updatedAt"`
	UpdatedBy    string    `json:"updatedBy"`
}

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// LoginURL and ManagementURL are replaced in tests.
	LoginURL      string
	ManagementURL string
	Client        *http.Client
}

const schema = `CREATE TABLE aci_connections(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,tenant_id text NOT NULL,client_id text NOT NULL,
 client_secret text NOT NULL,subscription_id text NOT NULL,resource_group text NOT NULL DEFAULT '',location text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL);`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.aci.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='aci' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('aci',1);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, LoginURL: "https://login.microsoftonline.com", ManagementURL: "https://management.azure.com"}, tx.Commit(ctx)
}

var (
	guid          = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	resourceGroup = regexp.MustCompile(`^[-\w._()]{1,89}[-\w_()]$`)
	location      = regexp.MustCompile(`^[a-z0-9]{2,40}$`)
)

const columns = `id,name,tenant_id,client_id,subscription_id,resource_group,location,client_secret<>'',version,updated_at,updated_by FROM aci_connections`

func scan(row pgx.Row) (Connection, error) {
	var c Connection
	err := row.Scan(&c.ID, &c.Name, &c.TenantID, &c.ClientID, &c.SubscriptionID, &c.ResourceGroup, &c.Location, &c.HasSecret, &c.Version, &c.UpdatedAt, &c.UpdatedBy)
	return c, err
}

// client is an authenticated Resource Manager client for one connection.
type client struct {
	http         *http.Client
	base         string
	subscription string
}

func (m *Module) connect(ctx context.Context, id string) (Connection, *client, error) {
	var sealed string
	c, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+` WHERE id::text=$1`, id))
	if err != nil {
		return c, nil, errors.New("Azure connection not found")
	}
	if err = m.DB.QueryRow(ctx, `SELECT client_secret FROM aci_connections WHERE id=$1`, c.ID).Scan(&sealed); err != nil {
		return c, nil, err
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		return c, nil, errors.New("Could not decrypt the client secret")
	}
	base := m.Client
	if base == nil {
		base = &http.Client{Timeout: 60 * time.Second}
	}
	cfg := clientcredentials.Config{ClientID: c.ClientID, ClientSecret: secret,
		TokenURL: strings.TrimRight(m.LoginURL, "/") + "/" + url.PathEscape(c.TenantID) + "/oauth2/v2.0/token",
		Scopes:   []string{"https://management.azure.com/.default"}}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, base)
	hc := cfg.Client(ctx)
	hc.Timeout = base.Timeout
	return c, &client{http: hc, base: strings.TrimRight(m.ManagementURL, "/"), subscription: c.SubscriptionID}, nil
}

// armError is a Resource Manager error response.
type armError struct {
	Status        int
	Code, Message string
}

func (e *armError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("Azure answered %d", e.Status)
	}
	return "Azure " + e.Code + ": " + e.Message
}

// call sends one Resource Manager request for path (below the
// subscription) and decodes the JSON answer into out.
func (c *client) call(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/subscriptions/"+url.PathEscape(c.subscription)+path+sep+"api-version="+APIVersion, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		var re *url.Error
		if errors.As(err, &re) && strings.Contains(re.Error(), "oauth2") {
			return fmt.Errorf("Azure sign-in failed; check the tenant, client ID and secret: %w", err)
		}
		return fmt.Errorf("Cannot reach Azure: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return &armError{Status: res.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}
