package secretref

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// What Core does with a backend besides reading references: writing and
// deleting KV version 2 secrets, short-lived database accounts, wrapping
// data keys with transit, and its health (docs/SECRETS.md "Secrets
// backends"). Whatever sends or receives a value needs https: the client
// always checks the certificate, against CACert or the system's
// authorities.

// ErrTaken is returned when a key to create has a value already.
var ErrTaken = errors.New("There is a value at this path already. Choose another path or key.")

// Secure refuses a backend that a value would reach without TLS.
func (c *Client) Secure() error {
	if u, err := url.Parse(c.B.Address); err != nil || u.Scheme != "https" {
		return c.fail("its address is not https, so Core does not send it secrets", false)
	}
	return nil
}

// call sends one request with the backend's token, over TLS only.
func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	if err := c.Secure(); err != nil {
		return err
	}
	token, err := c.Token(ctx)
	if err != nil {
		return err
	}
	err = c.Do(ctx, method, path, token, body, out)
	var e *Error
	if errors.As(err, &e) && strings.HasPrefix(e.Reason, "permission denied") {
		c.Forget()
	}
	return err
}

func missing(err error) bool {
	var e *Error
	return errors.As(err, &e) && strings.HasPrefix(e.Reason, "there is no secret ")
}

// put writes a secret's keys if it still has version, so what somebody
// else wrote in the meantime is never lost.
func (c *Client) put(ctx context.Context, r Ref, data map[string]any, version int) (Meta, error) {
	var out struct {
		Data struct {
			Version     int       `json:"version"`
			CreatedTime time.Time `json:"created_time"`
		} `json:"data"`
	}
	err := c.call(ctx, "POST", url.PathEscape(r.Mount)+"/data/"+escapePath(r.Path), map[string]any{"data": data, "options": map[string]int{"cas": version}}, &out)
	var e *Error
	if errors.As(err, &e) && strings.Contains(strings.ToLower(e.Reason), "check-and-set") {
		e.Reason = "the secret " + r.Location() + " changed in the meantime, or was deleted there. Try again, or choose another path"
	}
	return Meta{Version: out.Data.Version, UpdatedAt: out.Data.CreatedTime}, err
}

// Set writes one key, keeping the secret's other keys. With create it
// refuses a key that exists; without it, one that does not.
func (c *Client) Set(ctx context.Context, r Ref, value string, create bool) (Meta, error) {
	if err := c.Secure(); err != nil {
		return Meta{}, err
	}
	data, meta, err := c.Read(ctx, r.Mount, r.Path)
	switch {
	case missing(err) && create:
		data, meta = map[string]any{}, Meta{}
	case err != nil:
		return Meta{}, err
	}
	_, exists := data[r.Key]
	if exists && create {
		return Meta{}, ErrTaken
	}
	if !exists && !create {
		return Meta{}, c.fail("the secret "+r.Location()+" has no key "+r.Key, false)
	}
	data[r.Key] = value
	meta, err = c.put(ctx, r, data, meta.Version)
	return meta, settle(ctx, c, r, value, create, sent(err))
}

// Drop deletes one key. When it was the only one, the secret's current
// version is deleted; the backend keeps it recoverable, as its own page
// does. A key that is gone already is fine.
func (c *Client) Drop(ctx context.Context, r Ref) error {
	if err := c.Secure(); err != nil {
		return err
	}
	data, meta, err := c.Read(ctx, r.Mount, r.Path)
	if missing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, ok := data[r.Key]; !ok {
		return nil
	}
	if len(data) == 1 {
		return c.call(ctx, "DELETE", url.PathEscape(r.Mount)+"/data/"+escapePath(r.Path), nil, nil)
	}
	delete(data, r.Key)
	_, err = c.put(ctx, r, data, meta.Version)
	return err
}

// Undo is Drop, if the secret's current version is still the one Core
// wrote.
func (c *Client) Undo(ctx context.Context, r Ref, wrote Meta) error {
	if err := c.Secure(); err != nil {
		return err
	}
	_, now, err := c.Read(ctx, r.Mount, r.Path)
	switch {
	case missing(err):
		return nil
	case err != nil:
		return err
	case wrote.Version == 0 || now.Version != wrote.Version:
		return ErrChanged
	}
	return c.Drop(ctx, r)
}

// Health is a backend's own state, read without a token.
type Health struct {
	Initialized bool   `json:"initialized"`
	Sealed      bool   `json:"sealed"`
	Version     string `json:"version"`
}

// Health asks the backend how it is. A sealed one answers too.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var h Health
	err := c.Do(ctx, "GET", "sys/health?standbyok=true&perfstandbyok=true&sealedcode=200&uninitcode=200", "", nil, &h)
	return h, err
}

// TokenInfo is what the backend says about Core's own token.
type TokenInfo struct {
	// Left is how long it still works; 0 with Forever set is for ever.
	Left      time.Duration
	Lifetime  time.Duration
	Forever   bool
	Renewable bool
}

// Token's own state. An AppRole token is not judged: Core gets a new one
// whenever it needs one.
func (c *Client) LookupToken(ctx context.Context) (TokenInfo, error) {
	token, err := c.Token(ctx)
	if err != nil {
		return TokenInfo{}, err
	}
	var out struct {
		Data struct {
			TTL         int64  `json:"ttl"`
			CreationTTL int64  `json:"creation_ttl"`
			ExpireTime  string `json:"expire_time"`
			Renewable   bool   `json:"renewable"`
		} `json:"data"`
	}
	if err := c.Do(ctx, "GET", "auth/token/lookup-self", token, nil, &out); err != nil {
		c.Forget()
		return TokenInfo{}, err
	}
	return TokenInfo{Left: time.Duration(out.Data.TTL) * time.Second, Lifetime: time.Duration(out.Data.CreationTTL) * time.Second,
		Forever: out.Data.TTL == 0 && out.Data.ExpireTime == "", Renewable: out.Data.Renewable}, nil
}

// RenewToken extends Core's own token.
func (c *Client) RenewToken(ctx context.Context) error {
	return c.call(ctx, "POST", "auth/token/renew-self", map[string]any{}, nil)
}

// Lease is a short-lived account the backend made.
type Lease struct {
	ID        string
	Username  string
	Password  string
	Duration  time.Duration
	Renewable bool
}

// Child makes a token below Core's own that lasts for ttl. Whatever is lent
// to it ends with it, so Core can take back an account whose lease it never
// heard of.
func (c *Client) Child(ctx context.Context, ttl time.Duration) (string, error) {
	var out struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	err := c.call(ctx, "POST", "auth/token/create", map[string]any{"ttl": strconv.Itoa(int(ttl.Seconds())) + "s", "renewable": false, "display_name": "wemanageit-lease"}, &out)
	if err == nil && out.Auth.ClientToken == "" {
		err = c.fail("made no token", false)
	}
	return out.Auth.ClientToken, err
}

// With is the same client with another token.
func (c *Client) With(token string) *Client {
	with := *c
	with.B.ID, with.B.RoleID, with.B.Credential = "", "", token
	return &with
}

// RevokeSelf ends the client's token and everything lent to it. One that
// ended already is fine.
func (c *Client) RevokeSelf(ctx context.Context) error {
	err := c.call(ctx, "POST", "auth/token/revoke-self", nil, nil)
	if e := (*Error)(nil); errors.As(err, &e) && strings.HasPrefix(e.Reason, "permission denied") {
		return nil
	}
	return err
}

// Refused says whether the backend answered no, rather than nothing or that
// it is broken.
func Refused(err error) bool {
	var e *Error
	return errors.As(err, &e) && !e.Temporary && !e.Sealed && e.Reason != cancelled
}

// NewLease asks a database secrets engine for an account: mount/creds/role.
func (c *Client) NewLease(ctx context.Context, mount, role string) (Lease, error) {
	var out struct {
		LeaseID       string `json:"lease_id"`
		LeaseDuration int    `json:"lease_duration"`
		Renewable     bool   `json:"renewable"`
		Data          struct {
			Username string `json:"username"`
			Password string `json:"password"`
		} `json:"data"`
	}
	if err := c.call(ctx, "GET", url.PathEscape(mount)+"/creds/"+url.PathEscape(role), nil, &out); err != nil {
		return Lease{}, err
	}
	l := Lease{ID: out.LeaseID, Username: out.Data.Username, Password: out.Data.Password, Duration: time.Duration(out.LeaseDuration) * time.Second, Renewable: out.Renewable}
	if l.ID == "" || l.Username == "" || l.Password == "" || l.Duration <= 0 {
		return Lease{}, c.fail("role "+mount+"/"+role+" gives no account with a lease", false)
	}
	return l, nil
}

// RenewLease extends a lease and says for how long it now runs.
func (c *Client) RenewLease(ctx context.Context, id string, by time.Duration) (time.Duration, error) {
	var out struct {
		LeaseDuration int `json:"lease_duration"`
	}
	err := c.call(ctx, "PUT", "sys/leases/renew", map[string]any{"lease_id": id, "increment": int(by.Seconds())}, &out)
	return time.Duration(out.LeaseDuration) * time.Second, err
}

// RevokeLease ends a lease: the backend drops the account.
func (c *Client) RevokeLease(ctx context.Context, id string) error {
	return c.call(ctx, "PUT", "sys/leases/revoke", map[string]any{"lease_id": id}, nil)
}

// Wrap encrypts data with a transit key. The backend never stores it.
func (c *Client) Wrap(ctx context.Context, mount, key, data string) (string, error) {
	var out struct {
		Data struct {
			Ciphertext string `json:"ciphertext"`
		} `json:"data"`
	}
	err := c.call(ctx, "POST", url.PathEscape(mount)+"/encrypt/"+url.PathEscape(key), map[string]string{"plaintext": base64.StdEncoding.EncodeToString([]byte(data))}, &out)
	if err == nil && out.Data.Ciphertext == "" {
		err = c.fail("transit key "+mount+"/"+key+" answered nothing", false)
	}
	return out.Data.Ciphertext, err
}

// Unwrap decrypts what Wrap made, with whichever version of the key made it.
func (c *Client) Unwrap(ctx context.Context, mount, key, wrapped string) (string, error) {
	var out struct {
		Data struct {
			Plaintext string `json:"plaintext"`
		} `json:"data"`
	}
	if err := c.call(ctx, "POST", url.PathEscape(mount)+"/decrypt/"+url.PathEscape(key), map[string]string{"ciphertext": wrapped}, &out); err != nil {
		return "", err
	}
	b, err := base64.StdEncoding.DecodeString(out.Data.Plaintext)
	if err != nil || len(b) == 0 {
		return "", c.fail("transit key "+mount+"/"+key+" answered nothing", false)
	}
	return string(b), nil
}

// Rewrap moves a wrapped value to the key's newest version, inside the
// backend.
func (c *Client) Rewrap(ctx context.Context, mount, key, wrapped string) (string, error) {
	var out struct {
		Data struct {
			Ciphertext string `json:"ciphertext"`
		} `json:"data"`
	}
	err := c.call(ctx, "POST", url.PathEscape(mount)+"/rewrap/"+url.PathEscape(key), map[string]string{"ciphertext": wrapped}, &out)
	if err == nil && out.Data.Ciphertext == "" {
		err = c.fail("transit key "+mount+"/"+key+" answered nothing", false)
	}
	return out.Data.Ciphertext, err
}

// RotateTransit makes a new version of a transit key. Older versions keep
// decrypting.
func (c *Client) RotateTransit(ctx context.Context, mount, key string) error {
	return c.call(ctx, "POST", url.PathEscape(mount)+"/keys/"+url.PathEscape(key)+"/rotate", map[string]any{}, nil)
}
