package connresources

import (
	"context"
	"encoding/base32"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Credentials v2 (docs/CREDENTIALS.md): a Credential is a resource of one
// of the credential types below. Flow nodes refer to it by ID and Core adds
// its secret to their requests at egress (egress.go), only for its allowed
// hosts. OAuth2 tokens are kept in credential_state, sealed with the
// workspace key (oauth.go).

const schemaCredentials = `
CREATE TABLE credential_state(resource_id uuid PRIMARY KEY REFERENCES connection_resources(id) ON DELETE CASCADE,
 admin_saved boolean NOT NULL DEFAULT false,access text NOT NULL DEFAULT '',refresh text NOT NULL DEFAULT '',token_type text NOT NULL DEFAULT '',
 expires_at timestamptz,scope text NOT NULL DEFAULT '',config text NOT NULL DEFAULT '',status text NOT NULL DEFAULT '',error text NOT NULL DEFAULT '',
 connected_by text NOT NULL DEFAULT '',connected_at timestamptz,refreshed_at timestamptz,
 uses bigint NOT NULL DEFAULT 0,last_used_at timestamptz,last_used_in text NOT NULL DEFAULT '');
CREATE TABLE credential_oauth_states(state_hash text PRIMARY KEY,nonce_hash text NOT NULL,
 resource_id uuid NOT NULL REFERENCES connection_resources(id) ON DELETE CASCADE,user_id text NOT NULL,verifier text NOT NULL,
 expires_at timestamptz NOT NULL);
INSERT INTO module_migrations VALUES('connresources',4);`

// schemaNodeResourcesSaved notes who saved the node resources that exist
// (databases, object storage, mail, brokers): saves of those types were
// not noted before, and Flow nodes reach private networks only with one
// an administrator saved (audit 2026-11 M-4). An existing resource counts
// as its last editor's, when that is an active administrator now; the
// rest stay refused until an administrator saves them again. The old rows
// cannot tell a save under delegation from an administrator's own.
const schemaNodeResourcesSaved = `
INSERT INTO credential_state(resource_id,admin_saved)
 SELECT r.id,true FROM connection_resources r JOIN users u ON u.username=r.updated_by
 WHERE r.type IN ('postgresql','mysql','mssql','s3','smtp','redis','mongodb','oracledb','kafka','amqp','mqtt')
  AND u.role='admin' AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())
 ON CONFLICT(resource_id) DO UPDATE SET admin_saved=true;
INSERT INTO module_migrations VALUES('connresources',5);`

// allowedHostsField is on every credential type.
func allowedHostsField() *actions.Schema {
	return &actions.Schema{Type: "string", Title: "Allowed hosts",
		Description: "Core adds this credential only to requests to these hosts, separated by commas or spaces. *.example.com matches subdomains; host:port limits the port."}
}

// CredentialTypes are the built-in credential types.
var CredentialTypes = []Type{
	{Name: "api_key", Title: "API Key", Description: "An API key sent in a header or a query parameter.",
		Schema: object([]string{"in", "name", "key", "allowedHosts"}, []string{"name", "key", "allowedHosts"}, map[string]*actions.Schema{
			"in":   {Type: "string", Title: "Send in", Enum: []any{"header", "query"}, Default: "header"},
			"name": {Type: "string", Title: "Name", Description: "The header or query parameter, such as X-API-Key.", Default: "X-API-Key"},
			"key":  secret("Key", ""), "allowedHosts": allowedHostsField(),
		})},
	{Name: "header_auth", Title: "Header Auth", Description: "One or more custom headers.",
		Schema: object([]string{"headers", "allowedHosts"}, []string{"headers", "allowedHosts"}, map[string]*actions.Schema{
			"headers":      secret("Headers", "One header per line, as Name: value. Up to 10."),
			"allowedHosts": allowedHostsField(),
		})},
	{Name: "basic_auth", Title: "Basic Auth", Description: "A user name and password sent as HTTP Basic authentication.",
		Schema: object([]string{"user", "password", "allowedHosts"}, []string{"user", "password", "allowedHosts"}, map[string]*actions.Schema{
			"user": str("User", ""), "password": secret("Password", ""), "allowedHosts": allowedHostsField(),
		})},
	{Name: "bearer_token", Title: "Bearer Token", Description: "A token sent as Authorization: Bearer.",
		Schema: object([]string{"token", "allowedHosts"}, []string{"token", "allowedHosts"}, map[string]*actions.Schema{
			"token": secret("Token", ""), "allowedHosts": allowedHostsField(),
		})},
	{Name: "oauth2", Title: "OAuth2", Description: "An OAuth2 client: Authorization Code with PKCE, or Client Credentials. Core keeps and refreshes the tokens.",
		Schema: object([]string{"grant", "authUrl", "tokenUrl", "clientId", "clientSecret", "scopes", "audience", "authParams", "clientAuth", "pkce", "allowedHosts"},
			[]string{"grant", "tokenUrl", "clientId", "allowedHosts"}, map[string]*actions.Schema{
				"grant":        {Type: "string", Title: "Grant", Enum: []any{"authorization_code", "client_credentials"}, Default: "authorization_code"},
				"authUrl":      {Type: "string", Title: "Authorization URL", Description: "For Authorization Code: where people sign in and consent."},
				"tokenUrl":     {Type: "string", Title: "Token URL"},
				"clientId":     str("Client ID", ""),
				"clientSecret": secret("Client secret", "Leave empty for public clients that use PKCE."),
				"scopes":       str("Scopes", "Separated by spaces."),
				"audience":     str("Audience", "Only for providers that ask for one."),
				"authParams":   str("Extra authorization parameters", "As a query string, such as access_type=offline&prompt=consent."),
				"clientAuth":   {Type: "string", Title: "Send client credentials in", Enum: []any{"header", "body"}, Default: "header"},
				"pkce":         {Type: "boolean", Title: "PKCE", Description: "Protect the sign-in with a code challenge (S256).", Default: true},
				"allowedHosts": allowedHostsField(),
			})},
}

// sshCredentialType is an SSH login for the SSH, SFTP and Git nodes,
// which reach hosts that do not run the WeManageIt agent. Core connects
// only to its allowed hosts, and only when the host shows one of its
// pinned host keys.
func sshCredentialType() Type {
	return Type{Name: "ssh", Title: "SSH", Description: "An SSH login (private key or password) for the SSH, SFTP and Git nodes, with the hosts' pinned keys.",
		Schema: object([]string{"user", "privateKey", "passphrase", "password", "hostKeys", "allowedHosts", "unattended"}, []string{"user", "hostKeys", "allowedHosts"}, map[string]*actions.Schema{
			"user":       str("User", ""),
			"privateKey": secret("Private key", "An OpenSSH or PEM private key. Give a private key, a password or both."),
			"passphrase": secret("Key passphrase", "Only for an encrypted private key."),
			"password":   secret("Password", ""),
			"hostKeys": {Type: "string", Title: "Host keys", Format: "textarea",
				Description: "The hosts' public keys, one per line as in known_hosts (host key-type key), or SHA256: fingerprints. Core connects only when the host shows one of them; a node that meets an unknown key says which line to add."},
			"allowedHosts": {Type: "string", Title: "Allowed hosts",
				Description: "Core uses this credential only for these hosts, separated by commas or spaces. *.example.com matches subdomains; host:port limits the port."},
			"unattended": flag("Run without an Approval",
				"SSH commands, SFTP changes and Git pushes with this credential run without asking for an Approval. Counts only when an administrator saved the credential last."),
		})}
}

// remoteDesktopCredentialType is a sign-in to a desktop for Remote
// Access's RDP and VNC connections. Core hands it to the graphical gateway
// (guacd) only; it never reaches a browser, and only for its allowed hosts.
func remoteDesktopCredentialType() Type {
	return Type{Name: "remote_desktop", Title: "Remote Desktop", Description: "A sign-in to a desktop for RDP and VNC connections in Remote Access. It never reaches the browser.",
		Schema: object([]string{"user", "password", "domain", "allowedHosts"}, []string{"allowedHosts"}, map[string]*actions.Schema{
			"user":     str("User", "Leave empty for VNC servers that take only a password."),
			"password": secret("Password", ""),
			"domain":   str("Domain", "RDP only, when the desktop signs in to a domain."),
			"allowedHosts": {Type: "string", Title: "Allowed hosts",
				Description: "Core uses this credential only for these hosts, separated by commas or spaces. *.example.com matches subdomains; host:port limits the port."},
		})}
}

// aiCredentialTypes are a Credential type for each model provider the AI
// nodes reach (flows/llm): a key Core adds at egress, and where to send
// it.
func aiCredentialTypes() []Type {
	var out []Type
	for _, p := range llm.Providers {
		key := secret("API key", "")
		required := []string{"apiKey", "allowedHosts"}
		base := str("Base URL", "Leave empty for "+p.BaseURL+".")
		switch p.Name {
		case "ai_ollama":
			key.Description = "Only when the server asks for one."
			required = []string{"allowedHosts"}
		case "ai_openai_compatible":
			key.Description = "Sent as Authorization: Bearer; leave empty when the endpoint takes none."
			base.Description = "The endpoint's address before /chat/completions and /embeddings, such as https://gateway.example.com/v1."
			required = []string{"baseUrl", "allowedHosts"}
		}
		hosts := allowedHostsField()
		if p.Host != "" {
			hosts.Default = p.Host
		}
		desc := "A " + p.Title + " API key for the AI nodes."
		if p.Name == "ai_openai_compatible" {
			desc = "An endpoint that serves the OpenAI Chat Completions API, for the AI nodes."
		}
		out = append(out, Type{Name: p.Name, Title: p.Title, Description: desc,
			Schema: object([]string{"apiKey", "baseUrl", "allowedHosts"}, required, map[string]*actions.Schema{
				"apiKey": key, "baseUrl": base, "allowedHosts": hosts,
			})})
	}
	return out
}

// RunnerCredentialType holds environment variables for infrastructure
// plans (docs/IAC.md): provider settings and keys a plan's container
// gets, never sent in a request by Core.
const RunnerCredentialType = "iac_env"

func runnerCredentialType() Type {
	return Type{Name: RunnerCredentialType, Title: "Runner Environment Variables", Description: "Environment variables an infrastructure plan's container gets, such as a cloud provider's keys. Core never sends them in a request.",
		Schema: object([]string{"variables", "notSecret"}, []string{"variables"}, map[string]*actions.Schema{
			"variables": secret("Variables", "One NAME=value per line, such as AWS_ACCESS_KEY_ID=…. Names starting TF_, WMI_, LD_ or GIT_, and PATH, HOME and the proxy variables, are refused."),
			"notSecret": str("Not Secret", "Names, separated by commas, whose values are not secret and may show in run output, such as AWS_REGION. Every other value is masked."),
		})}
}

// SigningCredentialTypes are Credentials that Flow nodes sign or check
// with in Core and that are never sent in a request: a JWT key (the JWT
// node) and a TOTP secret (the TOTP node).
var SigningCredentialTypes = []string{"jwt_key", "totp"}

// JWTAlgorithms are the algorithms a JWT key signs with.
var JWTAlgorithms = []any{"HS256", "HS384", "HS512", "RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA"}

func signingCredentialTypes() []Type {
	return []Type{
		{Name: "jwt_key", Title: "JWT Key", Description: "A key the JWT node signs and verifies tokens with, in Core. It is never sent in a request.",
			Schema: object([]string{"algorithm", "secret", "privateKey", "publicKey", "keyId"}, []string{"algorithm"}, map[string]*actions.Schema{
				"algorithm":  {Type: "string", Title: "Algorithm", Enum: JWTAlgorithms, Default: "HS256"},
				"secret":     secret("Secret", "For HS algorithms: at least 32 bytes."),
				"privateKey": secret("Private key", "For RS, PS, ES and EdDSA: a PEM private key (PKCS #8, PKCS #1 or SEC 1), to sign."),
				"publicKey":  {Type: "string", Title: "Public key", Description: "For RS, PS, ES and EdDSA: a PEM public key or certificate, to verify. Empty uses the private key's."},
				"keyId":      str("Key ID", "Sent as kid in the token's header."),
			})},
		{Name: "totp", Title: "TOTP Secret", Description: "A time-based one-time password secret (RFC 6238) for the TOTP node. It is never sent in a request.",
			Schema: object([]string{"secret", "algorithm", "digits", "period", "label"}, []string{"secret"}, map[string]*actions.Schema{
				"secret":    secret("Secret", "Base32, as an authenticator app's setup key."),
				"algorithm": {Type: "string", Title: "Algorithm", Enum: []any{"SHA1", "SHA256", "SHA512"}, Default: "SHA1"},
				"digits":    {Type: "integer", Title: "Digits", Enum: []any{6.0, 8.0}, Default: 6.0},
				"period":    num("Period (seconds)", 30),
				"label":     str("Label", "Such as the account it is for."),
			})},
	}
}

func init() {
	CredentialTypes = append(append(CredentialTypes, sshCredentialType(), remoteDesktopCredentialType()), aiCredentialTypes()...)
	CredentialTypes = append(CredentialTypes, signingCredentialTypes()...)
	CredentialTypes = append(CredentialTypes, runnerCredentialType())
	for i := range CredentialTypes {
		CredentialTypes[i].Credential = true
	}
	Builtins = append(Builtins, CredentialTypes...)
}

// IsCredentialType reports whether a type name is a credential type.
func IsCredentialType(name string) bool {
	if _, ok := pluginType(name); ok {
		return true
	}
	return slices.ContainsFunc(CredentialTypes, func(t Type) bool { return t.Name == name })
}

func credentialTypeNames() []string {
	out := make([]string, len(CredentialTypes))
	for i, t := range CredentialTypes {
		out[i] = t.Name
	}
	for _, t := range PluginTypes() {
		out = append(out, t.Name)
	}
	return out
}

var hostPattern = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?)*(:[0-9]{1,5})?$`)

// ParseHosts reads an allowed hosts field: hosts separated by commas,
// spaces or new lines, each a host name or address, *.domain for its
// subdomains, with an optional :port.
func ParseHosts(s string) ([]string, error) {
	out := []string{}
	for _, h := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' }) {
		if strings.Contains(h, "://") {
			return nil, fmt.Errorf("%s: give the host only, without a scheme", h)
		}
		if h == "*" || strings.HasPrefix(h, "*.") && !strings.Contains(h[2:], ".") {
			return nil, fmt.Errorf("%s: name a domain, not a whole top-level domain", h)
		}
		if !hostPattern.MatchString(h) {
			return nil, fmt.Errorf("%s is not a host name", h)
		}
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("name at least one allowed host")
	}
	if len(out) > 20 {
		return nil, errors.New("name at most 20 allowed hosts")
	}
	return out, nil
}

// HostAllowed reports whether a request URL's host is one of hosts.
func HostAllowed(hosts []string, u *url.URL) bool {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[u.Scheme]
	}
	for _, h := range hosts {
		name, want, hasPort := strings.Cut(h, ":")
		if hasPort && want != port {
			continue
		}
		if sub, ok := strings.CutPrefix(name, "*."); ok {
			if strings.HasSuffix(host, "."+sub) {
				return true
			}
		} else if host == name {
			return true
		}
	}
	return false
}

// reservedHeaders are headers a credential may not set.
var reservedHeaders = []string{"Host", "Content-Length", "Transfer-Encoding", "Connection", "Upgrade", "Te", "Trailer", "Proxy-Authorization", "Cookie"}

// ParseHeaders reads a Header Auth credential's lines.
func ParseHeaders(s string) ([][2]string, error) {
	var out [][2]string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		name, value = textproto.TrimString(name), textproto.TrimString(value)
		if !ok || name == "" || strings.ContainsAny(name, " \t()<>@,;\\\"/[]?={}") {
			return nil, errors.New("write each header as Name: value")
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, errors.New("header values are one line")
		}
		name = textproto.CanonicalMIMEHeaderKey(name)
		if slices.Contains(reservedHeaders, name) {
			return nil, fmt.Errorf("a credential cannot set the %s header", name)
		}
		out = append(out, [2]string{name, value})
	}
	if len(out) == 0 {
		return nil, errors.New("give at least one header")
	}
	if len(out) > 10 {
		return nil, errors.New("give at most 10 headers")
	}
	return out, nil
}

// runnerVariableName is a variable name for a plan's container.
var runnerVariableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// checkRunnerVariables checks Runner Environment Variables when they are
// saved, as internal/modules/iac checks them again for each run: NAME=value
// lines, at most 100, none that changes how the tool or shell behaves.
func checkRunnerVariables(text string) error {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, _, ok := strings.Cut(line, "=")
		if !ok || !runnerVariableName.MatchString(name) {
			return errors.New("give one NAME=value per line")
		}
		upper := strings.ToUpper(name)
		for _, p := range []string{"TF_", "WMI_", "LD_", "DYLD_", "GIT_", "TOFU_", "OPENTOFU_"} {
			if strings.HasPrefix(upper, p) {
				return fmt.Errorf("%s: names starting %s are reserved", name, p)
			}
		}
		switch upper {
		case "PATH", "HOME", "SHELL", "ENV", "BASH_ENV", "IFS", "PS4", "CDPATH", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
			"SSL_CERT_FILE", "SSL_CERT_DIR", "CHECKPOINT_DISABLE", "TMPDIR", "USER", "PWD", "HOSTNAME":
			return fmt.Errorf("%s is reserved", name)
		}
		if n++; n > 100 {
			return errors.New("give at most 100 variables")
		}
	}
	if n == 0 {
		return errors.New("give at least one NAME=value")
	}
	return nil
}

// checkEndpoint checks an OAuth2 address: https, or http too for
// administrators (a provider on a private network).
func checkEndpoint(field, raw string, admin bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("%s: give an absolute https address", field)
	}
	if u.Scheme != "https" && !(admin && u.Scheme == "http") {
		return fmt.Errorf("%s: use https", field)
	}
	return nil
}

// checkCredential checks a credential's literal values when it is saved.
// References ($var:, $secret:) and kept secrets are checked when used.
func checkCredential(kind string, v map[string]any, given map[string]any, admin bool) error {
	literal := func(k string) (string, bool) {
		s, ok := given[k].(string)
		if !ok || isReference(s) {
			return "", false
		}
		return s, true
	}
	if s, ok := literal("allowedHosts"); ok {
		if _, err := ParseHosts(s); err != nil {
			return fmt.Errorf("allowedHosts: %w", err)
		}
	}
	switch kind {
	case RunnerCredentialType:
		if s, ok := literal("variables"); ok {
			if err := checkRunnerVariables(s); err != nil {
				return fmt.Errorf("variables: %w", err)
			}
		}
	case "header_auth":
		if s, ok := literal("headers"); ok {
			if _, err := ParseHeaders(s); err != nil {
				return fmt.Errorf("headers: %w", err)
			}
		}
	case "api_key":
		if s, ok := literal("name"); ok && (s == "" || strings.ContainsAny(s, " \t\r\n:")) {
			return errors.New("name: give a header or parameter name")
		}
	case "ai_anthropic", "ai_openai", "ai_xai", "ai_deepseek", "ai_mistral", "ai_gemini", "ai_ollama", "ai_voyage", "ai_openai_compatible":
		if s, ok := literal("baseUrl"); ok && s != "" {
			if err := checkEndpoint("baseUrl", s, admin); err != nil {
				return err
			}
		}
	case "jwt_key":
		alg, _ := v["algorithm"].(string)
		if s, ok := literal("secret"); ok && s != "" && strings.HasPrefix(alg, "HS") && len(s) < 32 {
			return errors.New("secret: give at least 32 bytes")
		}
		for _, k := range []string{"privateKey", "publicKey"} {
			if s, ok := literal(k); ok && strings.TrimSpace(s) != "" {
				if b, _ := pem.Decode([]byte(strings.TrimSpace(s))); b == nil {
					return fmt.Errorf("%s: give a PEM key, starting -----BEGIN", k)
				}
			}
		}
	case "totp":
		if s, ok := literal("secret"); ok && s != "" {
			clean := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(s))
			if _, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(clean, "=")); err != nil {
				return errors.New("secret: give the Base32 setup key")
			}
		}
		if p, ok := given["period"].(float64); ok && (p < 1 || p > 600) {
			return errors.New("period: 1 to 600 seconds")
		}
	case "oauth2":
		for _, k := range []string{"authUrl", "tokenUrl"} {
			if s, ok := literal(k); ok && s != "" {
				if err := checkEndpoint(k, s, admin); err != nil {
					return err
				}
			}
		}
		if v["grant"] == "authorization_code" {
			if s, _ := v["authUrl"].(string); s == "" {
				return errors.New("authUrl: Authorization Code needs an authorization URL")
			}
		}
		if s, ok := literal("authParams"); ok && s != "" {
			if _, err := url.ParseQuery(s); err != nil {
				return errors.New("authParams: write them as a query string, such as prompt=consent")
			}
		}
	}
	return nil
}

// Credential is a Credential as members read it: the resource, without
// secrets, and its state.
type Credential struct {
	Resource
	AllowedHosts []string `json:"allowedHosts"`
	// Status is ready, connected, not_connected or reconnect.
	Status      string     `json:"status"`
	Error       string     `json:"error"`
	Scope       string     `json:"scope"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	ConnectedBy string     `json:"connectedBy"`
	ConnectedAt *time.Time `json:"connectedAt"`
	RefreshedAt *time.Time `json:"refreshedAt"`
	Uses        int64      `json:"uses"`
	LastUsedAt  *time.Time `json:"lastUsedAt"`
	LastUsedIn  string     `json:"lastUsedIn"`
}

// CredentialList is the Credentials tab: the workspace's Credentials and
// the OAuth2 redirect URL to register with providers.
type CredentialList struct {
	RedirectURL string       `json:"redirectUrl"`
	Credentials []Credential `json:"credentials"`
}

type state struct {
	adminSaved                       bool
	access, refresh, tokenType       string
	expiresAt                        *time.Time
	scope, config, status, err       string
	connectedBy                      string
	connectedAt, refreshedAt, usedAt *time.Time
	uses                             int64
	usedIn                           string
}

const stateColumns = `admin_saved,access,refresh,token_type,expires_at,scope,config,status,error,connected_by,connected_at,refreshed_at,uses,last_used_at,last_used_in`

func scanState(row pgx.Row) (state, error) {
	var s state
	err := row.Scan(&s.adminSaved, &s.access, &s.refresh, &s.tokenType, &s.expiresAt, &s.scope, &s.config, &s.status, &s.err,
		&s.connectedBy, &s.connectedAt, &s.refreshedAt, &s.uses, &s.usedAt, &s.usedIn)
	if errors.Is(err, pgx.ErrNoRows) {
		return state{}, nil
	}
	return s, err
}

// status is a Credential's status for people and pickers.
func status(kind string, v map[string]any, s state) string {
	if kind != "oauth2" || v["grant"] == "client_credentials" {
		if s.status == "reconnect" {
			return "reconnect"
		}
		return "ready"
	}
	switch {
	case s.status == "reconnect":
		return "reconnect"
	case s.refresh != "" || s.access != "":
		return "connected"
	}
	return "not_connected"
}

func (m *Module) credential(ctx context.Context, s stored, level int) (Credential, error) {
	st, err := scanState(m.DB.QueryRow(ctx, `SELECT `+stateColumns+` FROM credential_state WHERE resource_id::text=$1`, s.ID))
	if err != nil {
		return Credential{}, err
	}
	s.Access = accessName(level)
	hosts, _ := ParseHosts(fmt.Sprint(pluginValues(s.Type, s.Value)["allowedHosts"]))
	c := Credential{Resource: s.Resource, AllowedHosts: hosts, Status: status(credentialKind(s.Type), pluginValues(s.Type, s.Value), st), Error: st.err, Uses: st.uses,
		LastUsedAt: st.usedAt, LastUsedIn: st.usedIn}
	if c.AllowedHosts == nil {
		c.AllowedHosts = []string{}
	}
	if credentialKind(s.Type) == "oauth2" && c.Status != "not_connected" {
		c.Scope, c.ExpiresAt, c.ConnectedBy, c.ConnectedAt, c.RefreshedAt = st.scope, st.expiresAt, st.connectedBy, st.connectedAt, st.refreshedAt
	}
	return c, nil
}

// redirectURL is the OAuth2 callback, at the public URL people sign in at.
func (m *Module) redirectURL(ctx context.Context) string {
	var public string
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
	public = strings.TrimRight(strings.TrimSpace(public), "/")
	if u, err := url.Parse(public); public == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return public + "/oauth/callback"
}

func (m *Module) listCredentials(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	workspace := q.Get("workspaceId")
	if workspace == "" {
		workspace = workspaces.DefaultID
	}
	if _, ok := m.member(w, r, workspace); !ok {
		return
	}
	kinds := credentialTypeNames()
	if t := q.Get("types"); t != "" {
		// Nodes that use Core's own drivers (Database, Object Storage, Send
		// Email) pick Connection Resources of those types in their slots.
		kinds = slices.DeleteFunc(strings.Split(t, ","), func(k string) bool { return !IsCredentialType(k) && !IsNodeResourceType(k) })
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+resourceColumns+resourceFrom+`WHERE r.workspace_id::text=$1 AND r.type=ANY($2) ORDER BY r.name`, workspace, kinds)
	if err != nil {
		platform.Error(w, 500, "Could not load credentials")
		return
	}
	list := []stored{}
	for rows.Next() {
		s, err := scanResource(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read credentials")
			return
		}
		list = append(list, s)
	}
	rows.Close()
	u := workspaces.Caller(r.Context())
	out := CredentialList{RedirectURL: m.redirectURL(r.Context()), Credentials: []Credential{}}
	for _, s := range list {
		level := m.level(r.Context(), u, s.ID)
		if level == 0 {
			continue
		}
		c, err := m.credential(r.Context(), s, level)
		if err != nil {
			platform.Error(w, 500, "Could not read credentials")
			return
		}
		out.Credentials = append(out.Credentials, c)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getCredential(w http.ResponseWriter, r *http.Request) {
	s, level, ok := m.load(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if !IsCredentialType(s.Type) {
		platform.Error(w, 404, "Credential not found")
		return
	}
	c, err := m.credential(r.Context(), s, level)
	if err != nil {
		platform.Error(w, 500, "Could not read the credential")
		return
	}
	platform.JSON(w, 200, c)
}

// openCredential loads a Credential for a run: it must be in the run's
// workspace, and its user needs use access.
func (m *Module) openCredential(ctx context.Context, use credentials.Use) (stored, platform.User, error) {
	u, err := m.user(ctx, use.UserID)
	if err != nil {
		return stored{}, u, err
	}
	s, err := scanResource(m.DB.QueryRow(ctx, `SELECT `+resourceColumns+resourceFrom+`WHERE r.id::text=$1 AND r.workspace_id::text=$2`, use.Credential, use.Workspace))
	if err != nil || !IsCredentialType(s.Type) {
		return s, u, errors.New("No such credential in this workspace")
	}
	switch level := m.level(ctx, u, s.ID); {
	case level == 0:
		return s, u, errors.New("No such credential in this workspace")
	case level < 2:
		return s, u, fmt.Errorf("%s may read credential %s but not use it", u.Username, s.Name)
	}
	return s, u, nil
}

// Describe returns a Credential's non-secret details, as the run's user.
func (m *Module) Describe(ctx context.Context, use credentials.Use) (credentials.Info, error) {
	s, _, err := m.openCredential(ctx, use)
	if err != nil {
		return credentials.Info{}, err
	}
	c, err := m.credential(ctx, s, 2)
	if err != nil {
		return credentials.Info{}, errors.New("Could not read the credential")
	}
	info := credentials.Info{ID: c.ID, Name: c.Name, Type: c.Type, AllowedHosts: c.AllowedHosts, Status: c.Status, Fields: map[string]any{}}
	if _, ai := llm.ProviderOf(s.Type); ai {
		// A model provider's address is not secret; the node needs it.
		u, _ := m.user(ctx, use.UserID)
		if v, _, err := m.resolve(connection(ctx, s), use.Workspace, u, use.Job, s.Name, nil); err == nil {
			info.BaseURL = text(v, "baseUrl")
		}
	}
	// Fields are what $credential shows plugin nodes: never a secret, a
	// reference or a value sealed with the workspace key.
	if t, err := m.typeOf(ctx, s.WorkspaceID, s.Type); err == nil {
		secrets := SecretFields(t.Schema)
		for k, v := range s.Value {
			if text, ok := v.(string); slices.Contains(secrets, k) || ok && isReference(text) {
				continue
			}
			if _, sealed := sealedValue(s.raw[k]); sealed {
				continue
			}
			info.Fields[k] = v
		}
	}
	return info, nil
}

// noteSaved records, when a Credential is saved, whether an instance
// administrator acting as themselves saved it: only theirs reach private
// networks and plain http. A change to the OAuth2 client or provider
// forgets tokens obtained under the old one.
func noteSaved(ctx context.Context, tx pgx.Tx, id string, admin bool, oauthChanged bool) error {
	_, err := tx.Exec(ctx, `INSERT INTO credential_state(resource_id,admin_saved) VALUES($1,$2)
 ON CONFLICT(resource_id) DO UPDATE SET admin_saved=$2`, id, admin)
	if err == nil && oauthChanged {
		_, err = tx.Exec(ctx, `UPDATE credential_state SET access='',refresh='',token_type='',expires_at=NULL,scope='',config='',status='',error='' WHERE resource_id=$1`, id)
	}
	return err
}

// oauthFields are the OAuth2 fields whose change makes tokens stale.
var oauthFields = []string{"grant", "authUrl", "tokenUrl", "clientId", "clientSecret", "scopes", "audience"}

func oauthChanged(previous, next map[string]any, given map[string]any) bool {
	for _, k := range oauthFields {
		if k == "clientSecret" {
			if s, _ := given[k].(string); s != "" {
				return true
			}
			continue
		}
		if fmt.Sprint(previous[k]) != fmt.Sprint(next[k]) {
			return true
		}
	}
	return false
}

// hostOnly is a URL's host without its port.
func hostOnly(u *url.URL) string {
	h, _, err := net.SplitHostPort(u.Host)
	if err != nil {
		return u.Host
	}
	return h
}
