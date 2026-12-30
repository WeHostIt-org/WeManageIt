package probe

import "time"

// Spec is a monitor's check settings. Field names follow Uptime Kuma's
// where one exists, so imports map one to one. Secret fields (passwords,
// tokens, keys, connection strings, headers and bodies) are filled from
// the sealed secrets just before a check and never stored here at rest.
type Spec struct {
	Type string `json:"type"`
	// TimeoutMs bounds one check; 0 means 48 seconds (Kuma's default of
	// 80% of a 60-second interval).
	TimeoutMs  int  `json:"timeoutMs,omitempty"`
	UpsideDown bool `json:"upsideDown,omitempty"`
	// AllowMetadata lets the check connect to a cloud metadata endpoint
	// (169.254.169.254, fd00:ec2::254, 100.100.100.200), which is blocked
	// otherwise.
	AllowMetadata bool `json:"allowMetadata,omitempty"`
	// Public keeps every connection of the check on public addresses, and
	// Hosts, when it has any, on those hosts ("*.example.com" names those
	// below it), redirects included. Core sets them for a tenant's checks;
	// they are never part of a saved or sent spec.
	Public bool     `json:"-"`
	Hosts  []string `json:"-"`

	// HTTP(s), keyword, JSON query, real browser, WebSocket upgrade.
	URL                 string            `json:"url,omitempty"`
	Method              string            `json:"method,omitempty"`
	BodyEncoding        string            `json:"bodyEncoding,omitempty"` // json, form, xml, raw
	Body                string            `json:"body,omitempty"`         // secret
	Headers             map[string]string `json:"headers,omitempty"`      // secret
	AcceptedStatusCodes []string          `json:"acceptedStatusCodes,omitempty"`
	MaxRedirects        *int              `json:"maxRedirects,omitempty"` // nil means 10
	IgnoreTLS           bool              `json:"ignoreTls,omitempty"`
	IPFamily            string            `json:"ipFamily,omitempty"` // "", "4", "6"
	CacheBust           bool              `json:"cacheBust,omitempty"`
	Keyword             string            `json:"keyword,omitempty"`
	InvertKeyword       bool              `json:"invertKeyword,omitempty"`
	// JSONQuery is a JSONata expression; its result is compared with
	// ExpectedValue by JSONOperator (==, !=, <, <=, >, >=, contains, …).
	JSONQuery     string `json:"jsonQuery,omitempty"`
	JSONOperator  string `json:"jsonOperator,omitempty"`
	ExpectedValue string `json:"expectedValue,omitempty"`
	// RetryOnlyOnStatusCodeFailure: a failed JSON query or keyword goes
	// straight to down.
	RetryOnlyOnStatusCodeFailure bool `json:"retryOnlyOnStatusCodeFailure,omitempty"`
	// ExpectedTLSAlert expects the handshake to fail with this alert
	// ("certificate_required" and so on) instead of succeeding.
	ExpectedTLSAlert  string `json:"expectedTlsAlert,omitempty"`
	SaveResponse      bool   `json:"saveResponse,omitempty"`
	SaveErrorResponse bool   `json:"saveErrorResponse,omitempty"`
	ResponseMaxLength int    `json:"responseMaxLength,omitempty"`
	Auth              *Auth  `json:"auth,omitempty"`
	Proxy             *Proxy `json:"proxy,omitempty"`
	// WebSocket upgrade.
	WSSubprotocol        string `json:"wsSubprotocol,omitempty"`
	WSIgnoreAcceptHeader bool   `json:"wsIgnoreSecWebsocketAcceptHeader,omitempty"`
	// Real browser.
	RemoteBrowser   string `json:"remoteBrowser,omitempty"` // ws(s):// DevTools address; secret
	Screenshot      bool   `json:"screenshot,omitempty"`
	ScreenshotDelay int    `json:"screenshotDelayMs,omitempty"`

	// TCP port, ping, DNS, SMTP, SIP, NTP, Steam, GameDig, SNMP, RADIUS,
	// SFTP.
	Hostname string `json:"hostname,omitempty"`
	Port     int    `json:"port,omitempty"`
	// TLS asks a TCP port check to complete a TLS handshake.
	TLS bool `json:"tls,omitempty"`

	PacketSize            int `json:"packetSize,omitempty"`
	PingCount             int `json:"pingCount,omitempty"`
	PingPerRequestTimeout int `json:"pingPerRequestTimeoutMs,omitempty"`

	DNSResolveType   string      `json:"dnsResolveType,omitempty"`
	DNSResolveServer string      `json:"dnsResolveServer,omitempty"`
	Conditions       []Condition `json:"conditions,omitempty"`

	// Databases: a connection string (secret) and an optional query.
	DatabaseConnectionString string `json:"databaseConnectionString,omitempty"`
	DatabaseQuery            string `json:"databaseQuery,omitempty"`

	GRPC     *GRPC     `json:"grpc,omitempty"`
	MQTT     *MQTT     `json:"mqtt,omitempty"`
	Kafka    *Kafka    `json:"kafka,omitempty"`
	Radius   *Radius   `json:"radius,omitempty"`
	SNMP     *SNMP     `json:"snmp,omitempty"`
	SSH      *SSH      `json:"ssh,omitempty"`
	RabbitMQ *RabbitMQ `json:"rabbitmq,omitempty"`

	SMTPSecurity string `json:"smtpSecurity,omitempty"` // none, starttls, tls
	SIPTransport string `json:"sipTransport,omitempty"` // udp, tcp, tls

	NTPStratumThreshold        int     `json:"ntpStratumThreshold,omitempty"`
	NTPTimeOffsetThresholdMs   float64 `json:"ntpTimeOffsetThresholdMs,omitempty"`
	NTPRootDispersionThreshold float64 `json:"ntpRootDispersionThresholdMs,omitempty"`

	SFTPPath string `json:"sftpPath,omitempty"`

	// GameDig game ID and Steam Web API key (secret).
	Game                 string `json:"game,omitempty"`
	GamedigGivenPortOnly bool   `json:"gamedigGivenPortOnly,omitempty"`
	SteamAPIKey          string `json:"steamApiKey,omitempty"`

	// Globalping: where to measure from and the measurement type
	// (ping, http, dns, traceroute-free subset).
	Globalping *Globalping `json:"globalping,omitempty"`

	// Agent-only types.
	ServiceName   string `json:"serviceName,omitempty"` // system service, PM2 process
	TailscaleHost string `json:"tailscaleHost,omitempty"`

	// Docker container: the engine is resolved by the caller into
	// Env.Docker; Container is the name or ID.
	Container string `json:"container,omitempty"`

	// Journey is a journey's or browser journey's steps (journey.go).
	Journey *Journey `json:"journey,omitempty"`
}

// Auth is HTTP authentication.
type Auth struct {
	// Method is basic, ntlm, oauth2-cc, bearer or mtls.
	Method      string `json:"method"`
	Username    string `json:"username,omitempty"`
	Password    string `json:"password,omitempty"` // secret
	Domain      string `json:"domain,omitempty"`
	Workstation string `json:"workstation,omitempty"`
	Token       string `json:"token,omitempty"` // secret (bearer)
	// OAuth2 client credentials.
	ClientID       string `json:"clientId,omitempty"`
	ClientSecret   string `json:"clientSecret,omitempty"` // secret
	TokenURL       string `json:"tokenUrl,omitempty"`
	Scopes         string `json:"scopes,omitempty"`
	Audience       string `json:"audience,omitempty"`
	ClientAuthMode string `json:"clientAuthMode,omitempty"` // client_secret_basic, client_secret_post
	// Mutual TLS: PEM client certificate and key (secret) and CA.
	TLSCert string `json:"tlsCert,omitempty"`
	TLSKey  string `json:"tlsKey,omitempty"`
	TLSCA   string `json:"tlsCa,omitempty"`
}

// Proxy is an HTTP(S) or SOCKS proxy for HTTP checks.
type Proxy struct {
	Protocol string `json:"protocol"` // http, https, socks4, socks5, socks5h
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"` // secret
}

// Condition compares a found value (a DNS record, an SNMP value) with an
// expected one, as Kuma's condition builder does.
type Condition struct {
	// Variable is record (DNS) or value (SNMP).
	Variable string `json:"variable"`
	// Operator: equals, not_equals, contains, not_contains, starts_with,
	// not_starts_with, ends_with, not_ends_with, <, <=, >, >=.
	Operator string `json:"operator"`
	Value    string `json:"value"`
	// And joins this condition to the previous one with and (default) or
	// or.
	Or bool `json:"or,omitempty"`
}

type GRPC struct {
	URL string `json:"url"` // host:port
	TLS bool   `json:"tls,omitempty"`
	// Mode health uses grpc.health.v1; unary calls Service/Method.
	Mode        string `json:"mode,omitempty"`
	ServiceName string `json:"serviceName,omitempty"`
	Method      string `json:"method,omitempty"`
	// Body is the request as protobuf JSON (encoded through server
	// reflection) or "base64:<raw protobuf>".
	Body     string            `json:"body,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"` // secret
}

type MQTT struct {
	Topic          string `json:"topic"`
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"` // secret
	SuccessMessage string `json:"successMessage,omitempty"`
	// CheckType is keyword (default) or json-query.
	CheckType     string `json:"checkType,omitempty"`
	WebsocketPath string `json:"websocketPath,omitempty"`
}

type Kafka struct {
	Brokers         []string `json:"brokers"`
	Topic           string   `json:"topic"`
	Message         string   `json:"message,omitempty"`
	SSL             bool     `json:"ssl,omitempty"`
	AllowAutoCreate bool     `json:"allowAutoTopicCreation,omitempty"`
	SASLMechanism   string   `json:"saslMechanism,omitempty"` // plain, scram-sha-256, scram-sha-512
	SASLUsername    string   `json:"saslUsername,omitempty"`
	SASLPassword    string   `json:"saslPassword,omitempty"` // secret
}

type Radius struct {
	Username         string `json:"username"`
	Password         string `json:"password"` // secret
	Secret           string `json:"secret"`   // secret
	CalledStationID  string `json:"calledStationId,omitempty"`
	CallingStationID string `json:"callingStationId,omitempty"`
}

type SNMP struct {
	Version   string `json:"version"` // 1, 2c, 3
	OID       string `json:"oid"`
	Community string `json:"community,omitempty"` // secret
	// SNMPv3 user-based security.
	Username     string `json:"username,omitempty"`
	AuthProtocol string `json:"authProtocol,omitempty"` // md5, sha, sha256
	AuthKey      string `json:"authKey,omitempty"`      // secret
	PrivProtocol string `json:"privProtocol,omitempty"` // des, aes
	PrivKey      string `json:"privKey,omitempty"`      // secret
	// Value is compared through Conditions; JSONOperator and
	// ExpectedValue of the spec also apply (Kuma's SNMP fields).
}

type SSH struct {
	Username   string `json:"username"`
	AuthMethod string `json:"authMethod,omitempty"` // password, key
	Password   string `json:"password,omitempty"`   // secret
	PrivateKey string `json:"privateKey,omitempty"` // secret
	Passphrase string `json:"passphrase,omitempty"` // secret
	// HostKey pins the server's key (authorized_keys format); empty
	// accepts any key and reports its fingerprint.
	HostKey string `json:"hostKey,omitempty"`
}

type RabbitMQ struct {
	Nodes    []string `json:"nodes"` // management API base URLs
	Username string   `json:"username"`
	Password string   `json:"password"` // secret
}

type Globalping struct {
	// Measurement is ping, http or dns.
	Measurement string `json:"measurement"`
	// Locations are magic strings (country, city, ASN, "Europe").
	Locations []string `json:"locations,omitempty"`
	Limit     int      `json:"limit,omitempty"`
	Token     string   `json:"token,omitempty"` // secret
}

// Timeout is the check's time limit.
func (s *Spec) Timeout() time.Duration {
	if s.TimeoutMs <= 0 {
		return 48 * time.Second
	}
	return time.Duration(s.TimeoutMs) * time.Millisecond
}
