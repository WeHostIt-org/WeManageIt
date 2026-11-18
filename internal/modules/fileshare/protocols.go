package fileshare

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/platform"
)

// Protocol settings (design §5.4, §6): one row per protocol Core serves.
// Every protocol is off until an administrator turns it on, with step-up.

// hostKeyPurpose seals host keys with the master key (Vault.SealFor).
const hostKeyPurpose = "fileshare.hostkey"

// oldKeyDays is how long a rotated SSH host key keeps answering while
// clients learn the new one.
const oldKeyDays = 7

// editableProtocols are the protocols this version can serve.
var editableProtocols = map[string]bool{"sftp": true, "webdav": true, "ftps": true}

// ProtocolOptions are a protocol's switches. SFTP: SCP and the RSA host
// key; every protocol: connection caps and idle timeout.
type ProtocolOptions struct {
	SCP            bool `json:"scp"`
	RSAKey         bool `json:"rsaKey"`
	MaxConnections int  `json:"maxConnections"`
	MaxPerAddress  int  `json:"maxPerAddress"`
	IdleMinutes    int  `json:"idleMinutes"`
	// FTPS: ImplicitListen is an implicit-TLS address (empty: none);
	// passive data connections use PassiveStart–PassiveEnd and announce
	// PassiveHost (an IPv4 address; empty: the address the client
	// reached). AllowPlain also serves anonymous read-only access without
	// TLS (protocol ftp).
	ImplicitListen string `json:"implicitListen,omitempty"`
	PassiveStart   int    `json:"passiveStart,omitempty"`
	PassiveEnd     int    `json:"passiveEnd,omitempty"`
	PassiveHost    string `json:"passiveHost,omitempty"`
	AllowPlain     bool   `json:"allowPlain,omitempty"`
}

// ftpsDefaults fills FTPS's passive range.
func (o *ProtocolOptions) ftpsDefaults() {
	if o.PassiveStart == 0 && o.PassiveEnd == 0 {
		o.PassiveStart, o.PassiveEnd = ftpsPassiveStart, ftpsPassiveEnd
	}
}

func (o *ProtocolOptions) defaults() {
	if o.MaxConnections <= 0 {
		o.MaxConnections = 256
	}
	if o.MaxPerAddress <= 0 {
		o.MaxPerAddress = 16
	}
	if o.IdleMinutes <= 0 {
		o.IdleMinutes = 10
	}
}

// HostKey describes an SSH host key: never the private part.
type HostKey struct {
	Algorithm   string     `json:"algorithm"`
	Fingerprint string     `json:"fingerprint"`
	KnownHosts  string     `json:"knownHosts"`
	Until       *time.Time `json:"until,omitempty"`
}

// ListenerState is how a protocol's listener is doing on this Core.
type ListenerState struct {
	Listening bool   `json:"listening"`
	Address   string `json:"address"`
	Sessions  int    `json:"sessions"`
	Error     string `json:"error"`
	// Role is active or standby: a standby forwards connections.
	Role string `json:"role"`
}

// FileProtocol is a protocol's settings and state.
type FileProtocol struct {
	Protocol  string          `json:"protocol"`
	Enabled   bool            `json:"enabled"`
	Listen    string          `json:"listen"`
	Options   ProtocolOptions `json:"options"`
	HostKey   *HostKey        `json:"hostKey,omitempty"`
	OldKey    *HostKey        `json:"oldHostKey,omitempty"`
	RSAKey    *HostKey        `json:"rsaHostKey,omitempty"`
	State     ListenerState   `json:"state"`
	Available bool            `json:"available"`
	UpdatedAt time.Time       `json:"updatedAt"`
	Version   int             `json:"version"`
}

// FileProtocolInput changes a protocol.
type FileProtocolInput struct {
	Enabled bool            `json:"enabled"`
	Listen  string          `json:"listen"`
	Options ProtocolOptions `json:"options"`
	Version int             `json:"version"`
}

type protocolRow struct {
	FileProtocol
	hostKey, oldKey, rsaKey string
	oldUntil                *time.Time
}

func (m *Module) protocolRow(ctx context.Context, q pgx.Row) (protocolRow, error) {
	var p protocolRow
	var opts []byte
	err := q.Scan(&p.Protocol, &p.Enabled, &p.Listen, &opts, &p.hostKey, &p.oldKey, &p.oldUntil, &p.rsaKey, &p.UpdatedAt, &p.Version)
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal(opts, &p.Options)
	p.Options.defaults()
	if p.Protocol == "ftps" {
		p.Options.ftpsDefaults()
		if p.Listen == "" {
			p.Listen = defaultFTPSListen
		}
	}
	p.Available = editableProtocols[p.Protocol]
	return p, nil
}

const protocolColumns = `protocol,enabled,listen,options,host_key,old_host_key,old_key_until,rsa_host_key,updated_at,version`

func (m *Module) loadProtocol(ctx context.Context, protocol string) (protocolRow, error) {
	return m.protocolRow(ctx, m.DB.QueryRow(ctx, `SELECT `+protocolColumns+` FROM file_protocols WHERE protocol=$1`, protocol))
}

// signer opens a sealed host key.
func (m *Module) signer(protocol, sealed string) (ssh.Signer, error) {
	if sealed == "" {
		return nil, errors.New("no host key")
	}
	if m.Vault == nil {
		return nil, errors.New("no master key")
	}
	plain, _, err := m.Vault.OpenFor(hostKeyPurpose, protocol, sealed)
	if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey([]byte(plain))
}

func (m *Module) newHostKey(protocol, kind string) (string, error) {
	if m.Vault == nil {
		return "", errors.New("no master key")
	}
	var key any
	switch kind {
	case "rsa":
		k, err := rsa.GenerateKey(rand.Reader, 3072)
		if err != nil {
			return "", err
		}
		key = k
	default:
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", err
		}
		key = k
	}
	block, err := ssh.MarshalPrivateKey(key, "WeManageIt File Sharing")
	if err != nil {
		return "", err
	}
	return m.Vault.SealFor(hostKeyPurpose, protocol, string(pem.EncodeToMemory(block))), nil
}

// describe fills the public side of the host keys for a host and port.
func (m *Module) describe(ctx context.Context, p *protocolRow) {
	host, port := m.connectHost(ctx, nil), listenPort(p.Listen, 2222)
	for _, k := range []struct {
		sealed string
		into   **HostKey
		until  *time.Time
	}{{p.hostKey, &p.HostKey, nil}, {p.oldKey, &p.OldKey, p.oldUntil}, {p.rsaKey, &p.RSAKey, nil}} {
		if k.sealed == "" || (k.until != nil && k.until.Before(time.Now())) {
			continue
		}
		s, err := m.signer(p.Protocol, k.sealed)
		if err != nil {
			continue
		}
		*k.into = describeKey(s.PublicKey(), host, port)
		(*k.into).Until = k.until
	}
	if !p.Options.RSAKey {
		p.RSAKey = nil
	}
}

func describeKey(k ssh.PublicKey, host string, port int) *HostKey {
	name := host
	if port != 22 {
		name = fmt.Sprintf("[%s]:%d", host, port)
	}
	return &HostKey{Algorithm: strings.ToUpper(strings.TrimPrefix(k.Type(), "ssh-")), Fingerprint: ssh.FingerprintSHA256(k),
		KnownHosts: name + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))}
}

// listenPort is the port of a listen address such as :2222.
func listenPort(listen string, def int) int {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return def
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return def
	}
	return n
}

// connectHost is the name clients use for Core: the File Share page's
// hostname, then Core's public URL, then the request's host.
func (m *Module) connectHost(ctx context.Context, r *http.Request) string {
	var hostname string
	_ = m.DB.QueryRow(ctx, `SELECT hostname FROM file_page_settings WHERE state='verified'`).Scan(&hostname)
	if hostname != "" {
		return hostname
	}
	if m.PublicURL != nil {
		if u, err := url.Parse(m.PublicURL(ctx)); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	if r != nil {
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			return h
		}
		if r.Host != "" {
			return r.Host
		}
	}
	return "localhost"
}

func (m *Module) listProtocols(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+protocolColumns+` FROM file_protocols ORDER BY array_position(ARRAY['sftp','webdav','ftps','smb','nfs'],protocol)`)
	if err != nil {
		fail(w, err)
		return
	}
	var list []protocolRow
	for rows.Next() {
		p, err := m.protocolRow(r.Context(), rows)
		if err != nil {
			rows.Close()
			fail(w, err)
			return
		}
		list = append(list, p)
	}
	rows.Close()
	out := []FileProtocol{}
	for _, p := range list {
		m.describe(r.Context(), &p)
		p.State = m.listenerState(p.Protocol)
		out = append(out, p.FileProtocol)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) protocolAnswer(ctx context.Context, protocol string) (FileProtocol, error) {
	p, err := m.loadProtocol(ctx, protocol)
	if err != nil {
		return FileProtocol{}, err
	}
	m.describe(ctx, &p)
	p.State = m.listenerState(protocol)
	return p.FileProtocol, nil
}

// validListen checks a listen address: host:port with a port from 1 to
// 65535; the host, when given, an address.
func validListen(s string) error {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return errors.New("Listen Address must be host:port or :port, such as :2222")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return errors.New("The port must be from 1 to 65535")
	}
	if host != "" && net.ParseIP(host) == nil {
		return errors.New("The listen host must be an IP address")
	}
	return nil
}

func (m *Module) updateProtocol(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	protocol := r.PathValue("protocol")
	if !editableProtocols[protocol] {
		if protocol == "smb" || protocol == "nfs" {
			platform.Error(w, 400, "SMB and NFS never listen on Core; add a LAN connector")
			return
		}
		platform.Error(w, 404, "This version does not serve that protocol")
		return
	}
	var in FileProtocolInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	cur, err := m.loadProtocol(ctx, protocol)
	if err != nil {
		fail(w, err)
		return
	}
	if in.Version != 0 && in.Version != cur.Version {
		platform.Error(w, 409, "Someone else changed these settings; reload and try again")
		return
	}
	in.Listen = strings.TrimSpace(in.Listen)
	switch {
	case protocol == "webdav":
		// WebDAV is served on Core's own HTTPS address, at /dav/.
		in.Listen = ""
	case in.Listen == "" && protocol == "ftps":
		in.Listen = defaultFTPSListen
	case in.Listen == "":
		in.Listen = ":2222"
	}
	if protocol == "ftps" {
		if err := checkFTPSOptions(&in); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	} else {
		in.Options.ImplicitListen, in.Options.PassiveStart, in.Options.PassiveEnd, in.Options.PassiveHost, in.Options.AllowPlain = "", 0, 0, "", false
	}
	if in.Listen != "" {
		if err := validListen(in.Listen); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	o := in.Options
	if o.MaxConnections < 0 || o.MaxConnections > 10000 || o.MaxPerAddress < 0 || o.MaxPerAddress > 1000 || o.IdleMinutes < 0 || o.IdleMinutes > 1440 {
		platform.Error(w, 400, "Connections: at most 10000 in total and 1000 per address; idle timeout at most 1440 minutes")
		return
	}
	o.defaults()
	if o.MaxPerAddress > o.MaxConnections {
		platform.Error(w, 400, "Connections per address cannot be more than the total")
		return
	}
	// Turning a protocol on opens a port to the internet, and plain FTP
	// sends in the clear: confirm it's you.
	stepUp := (in.Enabled && !cur.Enabled) || (o.AllowPlain && !cur.Options.AllowPlain)
	if stepUp && (m.StepUp == nil || !m.StepUp(w, r)) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Confirm it's you first")
		}
		return
	}
	hostKey, rsaKey := cur.hostKey, cur.rsaKey
	if hostKey == "" && in.Enabled && protocol == "sftp" {
		if hostKey, err = m.newHostKey(protocol, "ed25519"); err != nil {
			fail(w, err)
			return
		}
	}
	if rsaKey == "" && o.RSAKey && in.Enabled && protocol == "sftp" {
		if rsaKey, err = m.newHostKey(protocol, "rsa"); err != nil {
			fail(w, err)
			return
		}
	}
	opts, _ := json.Marshal(o)
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE file_protocols SET enabled=$2,listen=$3,options=$4,host_key=$5,rsa_host_key=$6,updated_by=$7,updated_at=now(),version=version+1 WHERE protocol=$1 AND version=$8`,
		protocol, in.Enabled, in.Listen, opts, hostKey, rsaKey, nullable(u.ID), cur.Version)
	if err != nil {
		fail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed these settings; reload and try again")
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "fileshare.protocol.update", protocol, "success",
		map[string]any{"enabled": in.Enabled, "listen": in.Listen, "options": o, "was": map[string]any{"enabled": cur.Enabled, "listen": cur.Listen, "options": cur.Options}})); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	m.settingsChanged()
	out, err := m.protocolAnswer(ctx, protocol)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// rotateKey makes a new Ed25519 host key. The current key keeps answering
// for 7 days while clients that support OpenSSH's UpdateHostKeys learn
// the new one; then the new key answers.
func (m *Module) rotateKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.StepUp == nil || !m.StepUp(w, r) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Confirm it's you first")
		}
		return
	}
	ctx := r.Context()
	cur, err := m.loadProtocol(ctx, "sftp")
	if err != nil {
		fail(w, err)
		return
	}
	if cur.hostKey == "" {
		platform.Error(w, 409, "SFTP has no host key yet; it gets one when it is turned on")
		return
	}
	if cur.oldKey != "" && cur.oldUntil != nil && cur.oldUntil.After(time.Now()) {
		platform.Error(w, 409, "A rotation is already under way: the previous key answers until "+cur.oldUntil.UTC().Format("2 Jan 2006 15:04")+" UTC")
		return
	}
	key, err := m.newHostKey("sftp", "ed25519")
	if err != nil {
		fail(w, err)
		return
	}
	old, _ := m.signer("sftp", cur.hostKey)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	u := platform.CurrentUser(r)
	if _, err = tx.Exec(ctx, `UPDATE file_protocols SET old_host_key=host_key,old_key_until=now()+make_interval(days=>$2),host_key=$3,updated_by=$4,updated_at=now(),version=version+1 WHERE protocol=$1`,
		"sftp", oldKeyDays, key, nullable(u.ID)); err != nil {
		fail(w, err)
		return
	}
	detail := map[string]any{}
	if old != nil {
		detail["previous"] = ssh.FingerprintSHA256(old.PublicKey())
	}
	if s, err := m.signer("sftp", key); err == nil {
		detail["new"] = ssh.FingerprintSHA256(s.PublicKey())
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "fileshare.hostkey.rotate", "sftp", "success", detail)); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	m.settingsChanged()
	out, err := m.protocolAnswer(ctx, "sftp")
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// FilePage is the File Share page's settings. State is the hostname's:
// none, pending, verified or failed. Record and Token are the TXT record
// that proves it (public, not a secret).
type FilePage struct {
	Path        string           `json:"path"`
	Hostname    string           `json:"hostname"`
	State       string           `json:"state"`
	Record      string           `json:"record,omitempty"`
	Token       string           `json:"token,omitempty"`
	SameSite    bool             `json:"sameSite"`
	Check       *HostCheck       `json:"check,omitempty"`
	VerifiedAt  *time.Time       `json:"verifiedAt,omitempty"`
	Certificate *HostCertificate `json:"certificate,omitempty"`
	Title       string           `json:"title"`
	HelpText    string           `json:"helpText"`
}

// FilePageInput changes the File Share page's title, help text and
// hostname (nil keeps it; "" removes it). SameSite confirms a hostname on
// the same site as Core.
type FilePageInput struct {
	Title    string  `json:"title"`
	HelpText string  `json:"helpText"`
	Hostname *string `json:"hostname,omitempty"`
	SameSite bool    `json:"sameSite,omitempty"`
}

func (m *Module) filePage(ctx context.Context) (FilePage, error) {
	var p FilePage
	var checked *time.Time
	var c HostCheck
	err := m.DB.QueryRow(ctx, `SELECT path,hostname,state,token,same_site,checked_at,check_txt,check_routing,check_error,verified_at,title,help_text FROM file_page_settings`).
		Scan(&p.Path, &p.Hostname, &p.State, &p.Token, &p.SameSite, &checked, &c.TXT, &c.Routing, &c.Error, &p.VerifiedAt, &p.Title, &p.HelpText)
	if err != nil {
		return p, err
	}
	if p.Hostname != "" {
		p.Record = "_wemanageit-files." + p.Hostname
	} else {
		p.Token = ""
	}
	if checked != nil {
		c.At = *checked
		p.Check = &c
	}
	if p.State == "verified" && m.HostCert != nil {
		cert := m.HostCert(p.Hostname)
		p.Certificate = &cert
	}
	return p, nil
}

func (m *Module) getFilePage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, err := m.filePage(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) updateFilePage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in FilePageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Title, in.HelpText = strings.TrimSpace(in.Title), strings.TrimSpace(in.HelpText)
	if in.Title == "" {
		in.Title = "File Share"
	}
	if len(in.Title) > 80 || len(in.HelpText) > 500 {
		platform.Error(w, 400, "Title: at most 80 characters; help text: at most 500")
		return
	}
	for _, s := range []string{in.Title, in.HelpText} {
		if strings.ContainsAny(s, "\x00\r\n") {
			platform.Error(w, 400, "Title and help text are one line each")
			return
		}
	}
	ctx := r.Context()
	cur, err := m.filePage(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	host := cur.Hostname
	if in.Hostname != nil {
		host = ""
		if strings.TrimSpace(*in.Hostname) != "" {
			if host, err = normalizeHost(*in.Hostname); err != nil {
				platform.Error(w, 400, err.Error())
				return
			}
		}
	}
	changed := host != cur.Hostname
	if changed && host != "" {
		if err := m.checkNewHostname(ctx, host, in.SameSite); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		// A new name serves sign-in pages: confirm it's you.
		if m.StepUp == nil || !m.StepUp(w, r) {
			if m.StepUp == nil {
				platform.Error(w, 403, "Confirm it's you first")
			}
			return
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE file_page_settings SET title=$1,help_text=$2`, in.Title, in.HelpText); err != nil {
		fail(w, err)
		return
	}
	if changed {
		state, token := "none", ""
		if host != "" {
			state, token = "pending", newHostToken()
		}
		if _, err = tx.Exec(ctx, `UPDATE file_page_settings SET hostname=$1,token=$2,state=$3,same_site=$4,checked_at=NULL,verified_at=NULL,check_txt=false,check_routing=false,check_error=''`,
			host, token, state, in.SameSite && host != ""); err != nil {
			fail(w, err)
			return
		}
		if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "fileshare.hostname.update", "file-page", "success", map[string]any{"hostname": host, "was": cur.Hostname, "sameSite": in.SameSite})); err != nil {
			fail(w, err)
			return
		}
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "fileshare.page.update", "file-page", "success", in)); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	if changed {
		m.hostState(ctx, true)
		m.syncHostname(ctx)
	}
	p, err := m.filePage(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, p)
}

func init() {
	pageSettingsHook = func(ctx context.Context, m *Module, me *PortalMe) {
		if p, err := m.filePage(ctx); err == nil {
			me.Title, me.HelpText = p.Title, p.HelpText
		}
	}
}

// Connect is one file program on My Access.
type Connect struct {
	Protocol    string `json:"protocol"`
	Label       string `json:"label"`
	Available   bool   `json:"available"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	URL         string `json:"url"`
	Fingerprint string `json:"fingerprint"`
	Command     string `json:"command"`
	Note        string `json:"note"`
}

// connect lists the file programs the caller's shares allow, with where
// they listen.
func (m *Module) connect(r *http.Request, shares []PortalShare) []Connect {
	ctx := r.Context()
	allowed := map[string]bool{}
	for _, s := range shares {
		for _, p := range s.Protocols {
			allowed[p] = true
		}
	}
	out := []Connect{}
	if allowed["sftp"] || allowed["scp"] {
		p, err := m.loadProtocol(ctx, "sftp")
		if err == nil {
			c := Connect{Protocol: "sftp", Label: "SFTP"}
			if p.Enabled {
				m.describe(ctx, &p)
				c.Available, c.Host, c.Port = true, m.connectHost(ctx, r), listenPort(p.Listen, 2222)
				if k := p.HostKey; k != nil {
					c.Fingerprint = k.Algorithm + " " + k.Fingerprint
					if p.OldKey != nil {
						c.Fingerprint = p.OldKey.Algorithm + " " + p.OldKey.Fingerprint
					}
				}
				c.Command = fmt.Sprintf("sftp -P %d {user}@%s", c.Port, c.Host)
				if c.Port == 22 {
					c.Command = "sftp {user}@" + c.Host
				}
				c.Note = "WinSCP, FileZilla and Cyberduck: protocol SFTP, the host and port above."
				if p.Options.SCP {
					c.Note += " scp works too."
				}
			} else {
				c.Note = "SFTP is not turned on for this server. Ask your administrator."
			}
			out = append(out, c)
		}
	}
	if allowed["ftps"] {
		if p, err := m.loadProtocol(ctx, "ftps"); err == nil {
			c := Connect{Protocol: "ftps", Label: "FTPS"}
			if p.Enabled {
				c.Available, c.Host, c.Port = true, m.connectHost(ctx, r), listenPort(p.Listen, 2121)
				c.Command = fmt.Sprintf("curl --ssl-reqd -u {user} ftp://%s:%d/", c.Host, c.Port)
				c.Note = "FileZilla and WinSCP: FTP with explicit TLS (Require explicit FTP over TLS), passive mode, the host and port above. Sign in with your username and file access password."
				if p.Options.ImplicitListen != "" {
					c.Note += fmt.Sprintf(" Implicit TLS is on port %d.", listenPort(p.Options.ImplicitListen, 990))
				}
			} else {
				c.Note = "FTPS is not turned on for this server. Ask your administrator."
			}
			out = append(out, c)
		}
	}
	if allowed["webdav"] {
		if p, err := m.loadProtocol(ctx, "webdav"); err == nil {
			c := Connect{Protocol: "webdav", Label: "WebDAV"}
			if p.Enabled {
				c.Available, c.URL = true, m.linkBase(ctx, r)+"/dav/"
				c.Note = "Windows: Map Network Drive with this address. macOS Finder: Go → Connect to Server. Sign in with your username and file access password."
			} else {
				c.Note = "WebDAV is not turned on for this server. Ask your administrator."
			}
			out = append(out, c)
		}
	}
	return out
}
