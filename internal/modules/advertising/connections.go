package advertising

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// accountsPage is the web page that shows connections, by its name.
const accountsPage = "Advertising connections"

// soon is how long before a sign-in ends people are asked to renew it.
const soon = 7 * 24 * time.Hour

// Connection is someone's sign-in at an ad network, never its tokens.
type Connection struct {
	ID          string     `json:"id"`
	Network     string     `json:"network"`
	Person      string     `json:"person"`
	State       string     `json:"state"`
	Message     string     `json:"message"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	ConnectedBy string     `json:"connectedBy"`
	ConnectedAt time.Time  `json:"connectedAt"`
	ListedAt    *time.Time `json:"listedAt"`
	Accounts    []Account  `json:"accounts"`
}

// Account is an ad account.
type Account struct {
	ID           string `json:"id"`
	ConnectionID string `json:"connectionId"`
	Network      string `json:"network"`
	ExternalID   string `json:"externalId"`
	Name         string `json:"name"`
	Currency     string `json:"currency"`
	Zone         string `json:"zone"`
	Status       string `json:"status"`
	StatusNote   string `json:"statusNote"`
	// Used says whether its campaigns and spend are read.
	Used bool `json:"used"`
	// Listed is false once the network no longer offers it to the sign-in.
	Listed  bool       `json:"listed"`
	ReadAt  *time.Time `json:"readAt"`
	TriedAt *time.Time `json:"triedAt"`
	NextAt  *time.Time `json:"nextAt"`
	Message string     `json:"message"`
	// Level is what the caller may do with it.
	Level string `json:"level"`
	// Grants counts the people and groups given access to it.
	Grants int `json:"grants"`
	// ClientID is the tenant that sees its numbers, 0 for none; only those
	// who manage Advertising are told.
	ClientID int64  `json:"clientId"`
	Client   string `json:"client"`
}

// ConnectionList is every connection with its accounts.
type ConnectionList struct {
	Connections []Connection `json:"connections"`
}

// AccountChoice names the accounts of a connection to use.
type AccountChoice struct {
	Use []string `json:"use"`
}

const accountColumns = `SELECT a.id::text,a.connection_id::text,a.network,a.external_id,a.name,a.currency,a.zone,a.status,a.status_note,a.used,a.listed,a.read_at,a.tried_at,a.next_at,a.message,COALESCE(a.client_id,0),a.client,
 (SELECT count(*) FROM advertising_grants g WHERE g.account_id=a.id) FROM advertising_accounts a `

func (m *Module) accountsWhere(ctx context.Context, where string, args ...any) ([]Account, error) {
	rows, err := m.DB.Query(ctx, accountColumns+where+` ORDER BY array_position(ARRAY['meta','google','tiktok'],a.network),lower(a.name),a.external_id`, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Account, error) {
		var a Account
		return a, row.Scan(&a.ID, &a.ConnectionID, &a.Network, &a.ExternalID, &a.Name, &a.Currency, &a.Zone, &a.Status, &a.StatusNote, &a.Used, &a.Listed,
			&a.ReadAt, &a.TriedAt, &a.NextAt, &a.Message, &a.ClientID, &a.Client, &a.Grants)
	})
	if out == nil {
		out = []Account{}
	}
	return out, err
}

// readable are the accounts in use the request's person may see.
func (m *Module) readable(r *http.Request) ([]Account, error) {
	levels, err := m.levels(r)
	if err != nil {
		return nil, err
	}
	list, err := m.accountsWhere(r.Context(), `WHERE a.used AND a.id::text=ANY($1)`, keysOf(levels))
	for i := range list {
		list[i].Level = levels[list[i].ID]
		if list[i].Level != "admin" {
			list[i].Grants, list[i].ClientID, list[i].Client = 0, 0, ""
		}
	}
	return list, err
}

func (m *Module) listAccounts(w http.ResponseWriter, r *http.Request) {
	list, err := m.readable(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the ad accounts")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) connections(ctx context.Context, where string, args ...any) ([]Connection, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,network,person,state,message,expires_at,connected_by,connected_at,listed_at,refresh<>'' FROM advertising_connections `+where+
		` ORDER BY array_position(ARRAY['meta','google','tiktok'],network),connected_at`, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Connection, error) {
		var c Connection
		var renews bool
		err := row.Scan(&c.ID, &c.Network, &c.Person, &c.State, &c.Message, &c.ExpiresAt, &c.ConnectedBy, &c.ConnectedAt, &c.ListedAt, &renews)
		if renews {
			// Renewed without anyone: its end means nothing to people.
			c.ExpiresAt = nil
		}
		c.Accounts = []Account{}
		return c, err
	})
	return out, err
}

func (m *Module) listConnections(w http.ResponseWriter, r *http.Request) {
	if !m.mustManage(w, r) {
		return
	}
	ctx := r.Context()
	list, err := m.connections(ctx, `WHERE tenant_id=$1`, owner(ctx))
	var accounts []Account
	if err == nil {
		accounts, err = m.accountsWhere(ctx, `WHERE a.tenant_id=$1`, owner(ctx))
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the connections")
		return
	}
	for _, a := range accounts {
		a.Level = "admin"
		if i := slices.IndexFunc(list, func(c Connection) bool { return c.ID == a.ConnectionID }); i >= 0 {
			list[i].Accounts = append(list[i].Accounts, a)
		}
	}
	if list == nil {
		list = []Connection{}
	}
	platform.JSON(w, 200, ConnectionList{list})
}

// connection finds the connection a request names, for people who manage
// them.
func (m *Module) connection(w http.ResponseWriter, r *http.Request) (Connection, bool) {
	if !m.mustManage(w, r) {
		return Connection{}, false
	}
	if id := r.PathValue("id"); uuidText.MatchString(id) {
		list, err := m.connections(r.Context(), `WHERE id=$1 AND tenant_id=$2`, id, owner(r.Context()))
		if err != nil {
			platform.Error(w, 500, "Could not load the connection")
			return Connection{}, false
		}
		if len(list) == 1 {
			return list[0], true
		}
	}
	platform.Error(w, 404, "Connection not found")
	return Connection{}, false
}

// listAt asks the network which accounts a connection may read, and keeps
// them. An account someone else's working connection already reads stays
// with that one.
func (m *Module) listAt(ctx context.Context, id string) error {
	s, err := m.open(ctx, id)
	var found []foundAccount
	if err == nil {
		found, err = s.n.accounts(ctx, s.app, s.token)
	}
	if err != nil {
		err = m.spent(ctx, id, err)
		_, _ = m.DB.Exec(ctx, `UPDATE advertising_connections SET message=$2 WHERE id=$1 AND state='connected'`, id, clip(err.Error(), 300))
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ids := make([]string, 0, len(found))
	for _, x := range found {
		ids = append(ids, x.id)
		if _, err = tx.Exec(ctx, `INSERT INTO advertising_accounts AS a(id,connection_id,network,external_id,manager_id,name,currency,zone,status,status_note,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(tenant_id,network,external_id) DO UPDATE SET name=$6,currency=$7,zone=$8,status=$9,status_note=$10,
 connection_id=CASE WHEN a.connection_id=$2 OR NOT a.listed OR (SELECT c.state FROM advertising_connections c WHERE c.id=a.connection_id)<>'connected' THEN $2 ELSE a.connection_id END,
 manager_id=CASE WHEN a.connection_id=$2 OR NOT a.listed OR (SELECT c.state FROM advertising_connections c WHERE c.id=a.connection_id)<>'connected' THEN $5 ELSE a.manager_id END,
 listed=true`, platform.ID(), id, s.network, x.id, x.manager, firstOf(clip(x.name, 200), x.id), x.currency, x.zone, x.status, x.note, owner(ctx)); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE advertising_accounts SET listed=false WHERE connection_id=$1 AND NOT external_id=ANY($2)`, id, ids); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE advertising_connections SET listed_at=$2,message='' WHERE id=$1`, id, m.now()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// spent marks a connection whose sign-in a network no longer accepts, and
// passes the error on.
func (m *Module) spent(ctx context.Context, id string, err error) error {
	if errors.Is(err, errSignIn) {
		message := "The sign-in ended; sign in again"
		var e *networkError
		if errors.As(err, &e) {
			message = clip(e.Error(), 300)
		}
		if _, dberr := m.DB.Exec(ctx, `UPDATE advertising_connections SET state='signin',message=$2 WHERE id=$1 AND state='connected'`, id, message); dberr != nil {
			slog.ErrorContext(ctx, "Advertising: could not mark a connection", "error", dberr)
		}
	}
	return err
}

func (m *Module) refreshConnection(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connection(w, r)
	if !ok {
		return
	}
	if err := m.listAt(r.Context(), c.ID); err != nil {
		if errors.Is(err, errSignIn) {
			platform.Error(w, 409, "Sign in to "+networkLabels[c.Network]+" again")
			return
		}
		platform.Error(w, 502, "Could not list the ad accounts: "+clip(err.Error(), 300))
		return
	}
	m.audited(r, "advertising.connection.refresh", c.ID, nil, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// chooseAccounts sets which of a connection's accounts are used. One that
// is no longer used keeps its numbers and who may see it.
func (m *Module) chooseAccounts(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connection(w, r)
	if !ok {
		return
	}
	var in AccountChoice
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	list, err := m.accountsWhere(ctx, `WHERE a.connection_id=$1`, c.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the ad accounts")
		return
	}
	before := []string{}
	for _, a := range list {
		if a.Used {
			before = append(before, a.ID)
		}
	}
	for _, id := range in.Use {
		i := slices.IndexFunc(list, func(a Account) bool { return a.ID == id })
		if i < 0 {
			platform.Error(w, 400, "An account in the list is not one of this connection's")
			return
		}
		if !list[i].Used && (!list[i].Listed || list[i].Currency == "") {
			platform.Error(w, 400, list[i].Name+" cannot be used: the network does not offer it any more, or does not say its currency")
			return
		}
	}
	if in.Use == nil {
		in.Use = []string{}
	}
	if _, err = m.DB.Exec(ctx, `UPDATE advertising_accounts SET used=(id::text=ANY($2)),next_at=CASE WHEN id::text=ANY($2) THEN CASE WHEN used THEN next_at ELSE $3 END END,
 failures=CASE WHEN used THEN failures ELSE 0 END WHERE connection_id=$1`, c.ID, in.Use, m.now()); err != nil {
		platform.Error(w, 500, "Could not save the ad accounts")
		return
	}
	m.audited(r, "advertising.accounts.choose", c.ID, before, in.Use)
	m.hurry()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// disconnect takes WeManageIt's access away at the network, where it can,
// and always forgets the tokens. Accounts, numbers and access stay, so that
// signing in again carries on.
func (m *Module) disconnect(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connection(w, r)
	if !ok {
		return
	}
	revoked := m.takeBack(r.Context(), c)
	if _, err := m.DB.Exec(r.Context(), `UPDATE advertising_connections SET access='',refresh='',expires_at=NULL,state='disconnected',message='' WHERE id=$1`, c.ID); err != nil {
		platform.Error(w, 500, "Could not disconnect")
		return
	}
	m.audited(r, "advertising.connection.disconnect", c.ID, map[string]string{"network": c.Network, "person": c.Person}, map[string]bool{"revoked": revoked})
	platform.JSON(w, 200, Disconnected{revoked})
}

// Disconnected says whether the network also took the access back.
type Disconnected struct {
	Revoked bool `json:"revoked"`
}

func (m *Module) takeBack(ctx context.Context, c Connection) bool {
	if c.State != "connected" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	s, err := m.open(ctx, c.ID)
	if err == nil {
		err = s.n.revoke(ctx, s.app, s.token, s.person)
	}
	if err != nil {
		slog.WarnContext(ctx, "Advertising: could not take back access at the network", "network", c.Network, "error", err)
	}
	return err == nil
}

// deleteConnection removes a connection with its accounts, their numbers
// and who could see them.
func (m *Module) deleteConnection(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connection(w, r)
	if !ok {
		return
	}
	revoked := m.takeBack(r.Context(), c)
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM advertising_connections WHERE id=$1`, c.ID); err != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	m.audited(r, "advertising.connection.delete", c.ID, map[string]string{"network": c.Network, "person": c.Person}, map[string]bool{"revoked": revoked})
	platform.JSON(w, 200, Disconnected{revoked})
}
