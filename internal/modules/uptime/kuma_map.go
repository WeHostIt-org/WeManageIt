package uptime

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/kuma"
	"wemanageit/internal/probe"
)

// This file maps Uptime Kuma's records to WeManageIt's: monitors with every
// setting, notifications to Alerters, tags, proxies, maintenance windows and
// status pages. The functions are pure, so the mapping is tested from
// fixtures without a database.

// importedMonitor is a Kuma monitor mapped to a monitor input, with the Kuma
// IDs it refers to resolved at apply time.
type importedMonitor struct {
	Input MonitorInput
	// Parent, Proxy, DockerHost and RemoteBrowser are Kuma IDs.
	Parent        string
	Proxy         string
	DockerHost    string
	Notifications []string
	Tags          []kumaTagRef
	// PushToken is kept so push clients keep working.
	PushToken string
	Notes     []string
	// Reasons say why the monitor cannot be created as it is.
	Reasons []string
}

type kumaTagRef struct {
	ID, Name, Value string
}

// Kuma's monitor types that WeManageIt names differently.
var kumaTypeNames = map[string]string{"sqlserver": "sqlserver", "mssql": "sqlserver", "postgresql": "postgres", "mariadb": "mysql"}

// kumaID treats Kuma's empty references (null, 0) as none.
func kumaID(s string) string {
	if s == "0" || s == "null" {
		return ""
	}
	return s
}

func mapKumaMonitor(o kuma.Object, remoteBrowsers map[string]string) importedMonitor {
	out := importedMonitor{Notes: []string{}, Reasons: []string{}}
	note := func(format string, args ...any) { out.Notes = append(out.Notes, fmt.Sprintf(format, args...)) }
	attention := func(format string, args ...any) { out.Reasons = append(out.Reasons, fmt.Sprintf(format, args...)) }
	t := strings.ToLower(o.Str("type"))
	if n, ok := kumaTypeNames[t]; ok {
		t = n
	}
	in := MonitorInput{Name: strings.TrimSpace(o.Str("name")), Type: t, Description: o.Str("description")}
	if utf8.RuneCountInString(in.Name) > 150 {
		in.Name = string([]rune(in.Name)[:150])
		note("The name was shortened to 150 characters.")
	}
	if in.Name == "" {
		in.Name = "Monitor " + o.ID()
	}
	if utf8.RuneCountInString(in.Description) > 2000 {
		in.Description = string([]rune(in.Description)[:2000])
		note("The description was shortened to 2000 characters.")
	}
	if !knownType(t) {
		attention("WeManageIt has no %q monitor type.", o.Str("type"))
	}
	// Timing, as Kuma: interval 20 s to 24 h (push up to 30 days), retries,
	// resend and a timeout of at most 80% of the interval.
	maxInterval := 86400
	if t == TypePush {
		maxInterval = 30 * 86400
	}
	clamp := func(v, def int, what string) int {
		if v <= 0 {
			return def
		}
		if v < 20 {
			note("The %s of %d seconds was raised to 20, WeManageIt's minimum.", what, v)
			return 20
		}
		if v > maxInterval {
			note("The %s of %d seconds was lowered to %d.", what, v, maxInterval)
			return maxInterval
		}
		return v
	}
	in.IntervalSeconds = clamp(o.Int("interval"), 60, "interval")
	in.RetryIntervalSeconds = clamp(o.Int("retryInterval", "retry_interval"), in.IntervalSeconds, "retry interval")
	in.MaxRetries = min(max(o.Int("maxretries", "maxRetries"), 0), 100)
	in.ResendEvery = min(max(o.Int("resendInterval", "resend_interval"), 0), 10000)
	in.Weight = o.Int("weight")
	active := o.BoolOr(true, "active")
	in.Active = &active
	cert := o.Bool("expiryNotification", "expiry_notification")
	in.CertExpiry = &cert
	in.DomainExpiry = o.Bool("domainExpiryNotification", "domain_expiry_notification")
	out.Parent = kumaID(o.Str("parent"))
	out.Proxy = kumaID(o.Str("proxyId", "proxy_id"))
	var ids map[string]any
	if o.JSON(&ids, "notificationIDList") {
		for id, on := range ids {
			if b, ok := on.(bool); !ok || b {
				out.Notifications = append(out.Notifications, id)
			}
		}
		slices.Sort(out.Notifications)
	}
	for _, tag := range o.List("tags") {
		out.Tags = append(out.Tags, kumaTagRef{ID: tag.Str("tag_id", "tagId", "id"), Name: tag.Str("name"), Value: tag.Str("value")})
	}

	s := probe.Spec{UpsideDown: o.Bool("upsideDown", "upside_down")}
	if timeout := o.Float("timeout"); timeout > 0 && t != TypePush {
		s.TimeoutMs = int(timeout * 1000)
		if limit := in.IntervalSeconds * 800; s.TimeoutMs > limit {
			note("The timeout of %gs was lowered to 80%% of the interval.", timeout)
			s.TimeoutMs = limit
		}
	}
	httpLike := func() {
		s.URL = o.Str("url")
		s.Method = strings.ToUpper(o.Str("method"))
		s.Body = o.Str("body")
		if raw := strings.TrimSpace(o.Str("headers")); raw != "" {
			headers := map[string]any{}
			if json.Unmarshal([]byte(raw), &headers) != nil {
				note("The headers were not a JSON object and were left out.")
			} else if len(headers) > 0 {
				s.Headers = map[string]string{}
				for k, v := range headers {
					s.Headers[k] = fmt.Sprint(v)
				}
			}
		}
		switch enc := strings.ToLower(o.Str("httpBodyEncoding", "http_body_encoding")); enc {
		case "", "json":
		case "form", "xml":
			s.BodyEncoding = enc
		default:
			s.BodyEncoding = "raw"
		}
		var codes []string
		if o.JSON(&codes, "accepted_statuscodes", "accepted_statuscodes_json", "acceptedStatuscodes") {
			s.AcceptedStatusCodes = codes
		}
		if o.Has("maxredirects", "maxRedirects") {
			n := max(o.Int("maxredirects", "maxRedirects"), 0)
			s.MaxRedirects = &n
		}
		s.IgnoreTLS = o.Bool("ignoreTls", "ignore_tls")
		s.CacheBust = o.Bool("cacheBust", "cache_bust")
		switch strings.ToLower(o.Str("ipFamily", "ip_family")) {
		case "ipv4", "4":
			s.IPFamily = "4"
		case "ipv6", "6":
			s.IPFamily = "6"
		}
		if a := o.Str("expectedTlsAlert", "expected_tls_alert"); a != "" && a != "none" {
			s.ExpectedTLSAlert = a
		}
		s.SaveResponse = o.Bool("saveResponse", "save_response")
		s.SaveErrorResponse = o.Bool("saveErrorResponse", "save_error_response")
		s.ResponseMaxLength = max(o.Int("responseMaxLength", "response_max_length"), 0)
		s.RetryOnlyOnStatusCodeFailure = o.Bool("retryOnlyOnStatusCodeFailure", "retry_only_on_status_code_failure")
		method := strings.ToLower(o.Str("authMethod", "auth_method"))
		// Older Kuma had no auth_method and sent basic auth whenever a
		// user was set (patch-add-other-auth.sql sets basic for those).
		_, camel := o["authMethod"]
		_, snake := o["auth_method"]
		if !camel && !snake && o.Str("basic_auth_user", "basicAuthUser") != "" {
			method = "basic"
		}
		switch method {
		case "", "null", "none":
		case "basic", "ntlm":
			s.Auth = &probe.Auth{Method: method, Username: o.Str("basic_auth_user", "basicAuthUser"), Password: o.Str("basic_auth_pass", "basicAuthPass")}
			if method == "ntlm" {
				s.Auth.Domain, s.Auth.Workstation = o.Str("authDomain", "auth_domain"), o.Str("authWorkstation", "auth_workstation")
			}
		case "mtls":
			s.Auth = &probe.Auth{Method: "mtls", TLSCert: o.Str("tlsCert", "tls_cert"), TLSKey: o.Str("tlsKey", "tls_key"), TLSCA: o.Str("tlsCa", "tls_ca")}
		case "oauth2-cc":
			s.Auth = &probe.Auth{Method: "oauth2-cc", ClientID: o.Str("oauth_client_id", "oauthClientId"), ClientSecret: o.Str("oauth_client_secret", "oauthClientSecret"),
				TokenURL: o.Str("oauth_token_url", "oauthTokenUrl"), Scopes: o.Str("oauth_scopes", "oauthScopes"), Audience: o.Str("oauth_audience", "oauthAudience")}
			switch mode := o.Str("oauth_auth_method", "oauthAuthMethod"); mode {
			case "client_secret_basic", "client_secret_post":
				s.Auth.ClientAuthMode = mode
			}
		default:
			attention("Kuma's %q authentication is not supported.", method)
		}
	}
	jsonQuery := func() {
		// Kuma evaluates jsonPath with JSONata in 1.x (monitor.js) and 2.x
		// (evaluateJsonQuery in src/util.ts), so it is kept as it is. 1.x has
		// no operator and compares the result's text for equality.
		s.JSONQuery = strings.TrimSpace(o.Str("jsonPath", "json_path"))
		s.JSONOperator = kumaOperator(o.Str("jsonPathOperator", "json_path_operator"))
		if s.JSONOperator == "" && s.JSONQuery != "" {
			s.JSONOperator = "=="
		}
		s.ExpectedValue = o.Str("expectedValue", "expected_value")
	}
	hostPort := func(def int) {
		s.Hostname = o.Str("hostname")
		s.Port = o.Int("port")
		if s.Port == 0 {
			s.Port = def
		}
	}
	switch t {
	case "http", "keyword", "json-query", "real-browser", "websocket-upgrade":
		httpLike()
		if t == "keyword" {
			s.Keyword, s.InvertKeyword = o.Str("keyword"), o.Bool("invertKeyword", "invert_keyword")
		}
		if t == "json-query" {
			jsonQuery()
		}
		if t == "real-browser" {
			if id := kumaID(o.Str("remote_browser", "remoteBrowser")); id != "" {
				if url, ok := remoteBrowsers[id]; ok {
					s.RemoteBrowser = url
				} else {
					note("Its remote browser was not read; it uses Core's Chromium until you set one.")
				}
			}
		}
		if t == "websocket-upgrade" {
			s.WSSubprotocol = o.Str("wsSubprotocol", "ws_subprotocol")
			s.WSIgnoreAcceptHeader = o.Bool("wsIgnoreSecWebsocketAcceptHeader", "ws_ignore_sec_websocket_accept_header")
		}
	case "port":
		hostPort(0)
	case "ping":
		s.Hostname = o.Str("hostname")
		s.PacketSize = o.Int("packetSize", "packet_size")
		s.PingCount = o.Int("ping_count", "pingCount")
		if v := o.Float("ping_per_request_timeout", "pingPerRequestTimeout"); v > 0 {
			s.PingPerRequestTimeout = int(v * 1000)
		}
	case "dns":
		hostPort(53)
		s.DNSResolveType = strings.ToUpper(o.Str("dns_resolve_type", "dnsResolveType"))
		s.DNSResolveServer = o.Str("dns_resolve_server", "dnsResolveServer")
		s.Conditions = kumaConditions(o, &out.Notes)
	case TypePush:
		out.PushToken = o.Str("pushToken", "push_token")
		if out.PushToken == "" {
			note("Kuma's push token was not in the source; a new one is made.")
		}
	case "docker":
		s.Container = o.Str("docker_container", "dockerContainer")
		out.DockerHost = kumaID(o.Str("docker_host", "dockerHost"))
	case "grpc-keyword":
		g := &probe.GRPC{URL: o.Str("grpcUrl", "grpc_url"), TLS: o.Bool("grpcEnableTls", "grpc_enable_tls"), ServiceName: o.Str("grpcServiceName", "grpc_service_name"),
			Method: o.Str("grpcMethod", "grpc_method"), Body: o.Str("grpcBody", "grpc_body")}
		var md map[string]any
		if o.JSON(&md, "grpcMetadata", "grpc_metadata") && len(md) > 0 {
			g.Metadata = map[string]string{}
			for k, v := range md {
				g.Metadata[k] = fmt.Sprint(v)
			}
		}
		g.Mode = "unary"
		if g.Method == "" || (strings.HasSuffix(g.ServiceName, "grpc.health.v1.Health") && strings.EqualFold(g.Method, "check")) {
			g.Mode = "health"
		}
		if o.Str("grpcProtobuf", "grpc_protobuf") != "" && g.Mode == "unary" {
			note("Kuma's protobuf definition is not needed: the request body is encoded through the server's reflection service.")
		}
		s.GRPC = g
		s.Keyword, s.InvertKeyword = o.Str("keyword"), o.Bool("invertKeyword", "invert_keyword")
	case "postgres", "mysql", "sqlserver", "oracledb", "mongodb", "redis":
		s.DatabaseConnectionString = o.Str("databaseConnectionString", "database_connection_string")
		s.DatabaseQuery = o.Str("databaseQuery", "database_query")
		if t == "mongodb" {
			jsonQuery()
		}
		s.IgnoreTLS = o.Bool("ignoreTls", "ignore_tls")
	case "radius":
		hostPort(1812)
		s.Radius = &probe.Radius{Username: o.Str("radiusUsername", "radius_username"), Password: o.Str("radiusPassword", "radius_password"), Secret: o.Str("radiusSecret", "radius_secret"),
			CalledStationID: o.Str("radiusCalledStationId", "radius_called_station_id"), CallingStationID: o.Str("radiusCallingStationId", "radius_calling_station_id")}
	case "mqtt":
		hostPort(1883)
		s.MQTT = &probe.MQTT{Topic: o.Str("mqttTopic", "mqtt_topic"), Username: o.Str("mqttUsername", "mqtt_username"), Password: o.Str("mqttPassword", "mqtt_password"),
			SuccessMessage: o.Str("mqttSuccessMessage", "mqtt_success_message"), WebsocketPath: o.Str("mqttWebsocketPath", "mqtt_websocket_path")}
		if ct := o.Str("mqttCheckType", "mqtt_check_type"); ct == "json-query" {
			s.MQTT.CheckType = ct
			jsonQuery()
		} else if ct == "keyword" {
			s.MQTT.CheckType = ct
		}
	case "kafka-producer":
		k := &probe.Kafka{Topic: o.Str("kafkaProducerTopic", "kafka_producer_topic"), Message: o.Str("kafkaProducerMessage", "kafka_producer_message"),
			SSL: o.Bool("kafkaProducerSsl", "kafka_producer_ssl"), AllowAutoCreate: o.Bool("kafkaProducerAllowAutoTopicCreation", "kafka_producer_allow_auto_topic_creation")}
		if !o.JSON(&k.Brokers, "kafkaProducerBrokers", "kafka_producer_brokers") {
			if b := o.Str("kafkaProducerBrokers", "kafka_producer_brokers"); b != "" {
				k.Brokers = strings.Split(b, ",")
			}
		}
		var sasl kuma.Object
		if o.JSON(&sasl, "kafkaProducerSaslOptions", "kafka_producer_sasl_options") {
			switch m := strings.ToLower(sasl.Str("mechanism")); m {
			case "", "none":
			case "plain", "scram-sha-256", "scram-sha-512":
				k.SASLMechanism, k.SASLUsername, k.SASLPassword = m, sasl.Str("username"), sasl.Str("password")
			default:
				attention("Kafka %s authentication is not supported.", sasl.Str("mechanism"))
			}
		}
		s.Kafka = k
	case "steam":
		hostPort(27015)
	case "gamedig":
		hostPort(0)
		s.Game = o.Str("game")
		s.GamedigGivenPortOnly = o.BoolOr(true, "gamedigGivenPortOnly", "gamedig_given_port_only")
	case "snmp":
		hostPort(161)
		version := o.Str("snmpVersion", "snmp_version")
		switch version {
		case "", "2", "v2c":
			version = "2c"
		case "v1":
			version = "1"
		case "v3":
			version = "3"
		}
		// Kuma keeps the SNMP community in radiusPassword.
		s.SNMP = &probe.SNMP{Version: version, OID: o.Str("snmpOid", "snmp_oid"), Community: o.Str("radiusPassword", "radius_password")}
		if version == "3" {
			note("Kuma's SNMPv3 settings are not in its export; enter the user and keys.")
		}
		jsonQuery()
		s.Conditions = kumaConditions(o, &out.Notes)
	case "rabbitmq":
		r := &probe.RabbitMQ{Username: o.Str("rabbitmqUsername", "rabbitmq_username"), Password: o.Str("rabbitmqPassword", "rabbitmq_password")}
		if !o.JSON(&r.Nodes, "rabbitmqNodes", "rabbitmq_nodes") {
			if n := o.Str("rabbitmqNodes", "rabbitmq_nodes"); n != "" {
				r.Nodes = strings.Split(n, ",")
			}
		}
		s.RabbitMQ = r
	case "smtp":
		hostPort(25)
		switch strings.ToLower(o.Str("smtpSecurity", "smtp_security")) {
		case "secure", "tls", "ssl":
			s.SMTPSecurity = "tls"
		case "starttls":
			s.SMTPSecurity = "starttls"
		case "nostarttls", "none":
			s.SMTPSecurity = "none"
		}
	case "sip-options":
		hostPort(5060)
		if p := strings.ToLower(o.Str("sipProtocol", "sip_protocol")); slices.Contains([]string{"udp", "tcp", "tls"}, p) {
			s.SIPTransport = p
		}
	case "ntp":
		hostPort(123)
	case "tailscale-ping":
		s.TailscaleHost = o.Str("hostname")
		note("Tailscale ping runs on an agent with -uptime; choose one once vantage points are set up.")
	case "globalping":
		s.URL = o.Str("url")
		s.Hostname = o.Str("hostname")
		note("Check the Globalping locations and measurement after the import.")
	case TypeGroup, TypeManual:
	}
	spec, _ := json.Marshal(s)
	in.Spec = spec
	out.Input = in
	return out
}

// kumaOperator turns Kuma's condition and JSON operators into
// WeManageIt's.
func kumaOperator(op string) string {
	switch op {
	case "equals", "num_equals", "eq":
		return "=="
	case "not_equals", "num_not_equals", "ne":
		return "!="
	case "less_than", "lt":
		return "<"
	case "less_than_or_equal", "lte":
		return "<="
	case "greater_than", "gt":
		return ">"
	case "greater_than_or_equal", "gte":
		return ">="
	}
	return op
}

// kumaConditions reads Kuma 2.x's condition builder (a JSON list of
// expressions and groups). Groups are flattened, which keeps simple and
// and or chains.
func kumaConditions(o kuma.Object, notes *[]string) []probe.Condition {
	var raw []kuma.Object
	if !o.JSON(&raw, "conditions") {
		return nil
	}
	out := []probe.Condition{}
	grouped := false
	var walk func(list []kuma.Object)
	walk = func(list []kuma.Object) {
		for _, c := range list {
			if children := c.List("children"); c.Str("type") == "group" || children != nil {
				grouped = true
				walk(children)
				continue
			}
			out = append(out, probe.Condition{Variable: c.Str("variable"), Operator: kumaOperator(c.Str("operator")), Value: c.Str("value"),
				Or: strings.EqualFold(c.Str("andOr"), "or")})
		}
	}
	walk(raw)
	if grouped {
		*notes = append(*notes, "Kuma's condition groups were flattened; check the conditions.")
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// mapKumaTagColor keeps Kuma's hex colours; other colours become the
// default.
func mapKumaTagColor(c string) string {
	if colorPattern.MatchString(c) {
		return strings.ToLower(c)
	}
	return "#00cbea"
}

// mapKumaProxy maps a Kuma proxy. Kuma's proxies have no names; the name
// is the address.
func mapKumaProxy(o kuma.Object) (Proxy, []string) {
	p := Proxy{Protocol: strings.ToLower(o.Str("protocol")), Host: o.Str("host"), Port: o.Int("port"), Default: o.Bool("default", "is_default")}
	reasons := []string{}
	if !slices.Contains([]string{"http", "https", "socks4", "socks5", "socks5h"}, p.Protocol) {
		reasons = append(reasons, fmt.Sprintf("WeManageIt has no %q proxies.", p.Protocol))
	}
	if o.Bool("auth") || o.Str("username") != "" {
		p.Username, p.Password = o.Str("username"), o.Str("password")
	}
	p.Name = kumaProxyName(p.Protocol, p.Host, p.Port)
	if !proxyHost.MatchString(p.Host) || p.Port < 1 || p.Port > 65535 {
		reasons = append(reasons, "Its host or port is not valid.")
	}
	return p, reasons
}

func kumaProxyName(protocol, host string, port int) string {
	name := fmt.Sprintf("%s://%s:%d", protocol, host, port)
	if utf8.RuneCountInString(name) > 60 {
		name = string([]rune(name)[:60])
	}
	return name
}

// mapKumaWindow maps a Kuma maintenance window. Its monitors and status
// pages (Kuma IDs) are resolved at apply time.
func mapKumaWindow(o kuma.Object) (Window, []string, []string) {
	w := Window{Title: strings.TrimSpace(o.Str("title")), Description: o.Str("description"), Strategy: o.Str("strategy"), Active: o.BoolOr(true, "active")}
	notes, reasons := []string{}, []string{}
	if utf8.RuneCountInString(w.Title) > 150 {
		w.Title = string([]rune(w.Title)[:150])
	}
	if utf8.RuneCountInString(w.Description) > 2000 {
		w.Description = string([]rune(w.Description)[:2000])
	}
	tz := o.Str("timezone", "timezoneOption", "timezone_option")
	if tz == "" || strings.EqualFold(tz, "SAME_AS_SERVER") {
		tz = "UTC"
		if w.Strategy != "manual" {
			notes = append(notes, "Kuma used its server's time zone; the window is in UTC now. Check its times.")
		}
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		notes = append(notes, fmt.Sprintf("The time zone %s is unknown; UTC is used.", tz))
		tz, loc = "UTC", time.UTC
	}
	w.Timezone = tz
	var dates []any
	var start, end any
	if o.JSON(&dates, "dateRange", "date_range") && len(dates) > 0 {
		start = dates[0]
		if len(dates) > 1 {
			end = dates[1]
		}
	} else {
		start, _ = o.Get("start_date", "startDate")
		end, _ = o.Get("end_date", "endDate")
	}
	// Kuma stores the dates as wall-clock times in the window's time zone
	// (maintenance.js jsonToBean); MariaDB hands them over as UTC values.
	at := func(v any) *time.Time {
		s, ok := v.(string)
		if !ok {
			if t, ok := kuma.ParseTime(v); ok {
				t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc)
				return &t
			}
			return nil
		}
		for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
			if t, err := time.ParseInLocation(layout, strings.TrimSuffix(strings.TrimSpace(s), "Z"), loc); err == nil {
				return &t
			}
		}
		return nil
	}
	w.Starts, w.Ends = at(start), at(end)
	// Times of day: timeRange [{hours, minutes}, …] or start_time/end_time.
	var times []kuma.Object
	clockOf := func(o kuma.Object) string { return fmt.Sprintf("%02d:%02d", o.Int("hours"), o.Int("minutes")) }
	if o.JSON(&times, "timeRange", "time_range") && len(times) == 2 {
		w.StartTime, w.EndTime = clockOf(times[0]), clockOf(times[1])
	} else {
		cut := func(s string) string {
			if len(s) >= 5 {
				return s[:5]
			}
			return s
		}
		w.StartTime, w.EndTime = cut(o.Str("start_time", "startTime")), cut(o.Str("end_time", "endTime"))
	}
	var days []any
	if o.JSON(&days, "weekdays") {
		for _, d := range days {
			n, err := strconv.Atoi(fmt.Sprint(d))
			if err != nil {
				continue
			}
			w.Weekdays = append(w.Weekdays, n%7)
		}
	}
	if o.JSON(&days, "daysOfMonth", "days_of_month") {
		for _, d := range days {
			s := fmt.Sprint(d)
			if strings.HasPrefix(s, "lastDay") {
				if s == "lastDay1" {
					w.DaysOfMonth = append(w.DaysOfMonth, -1)
				} else {
					notes = append(notes, fmt.Sprintf("Kuma's %s was left out; only the last day of the month is supported.", s))
				}
				continue
			}
			if n, err := strconv.Atoi(s); err == nil {
				w.DaysOfMonth = append(w.DaysOfMonth, n)
			}
		}
	}
	w.IntervalDays = max(o.Int("intervalDay", "interval_day"), 1)
	w.Cron = o.Str("cron")
	// Kuma sends durationMinutes; its database keeps duration in seconds.
	if o.Has("durationMinutes") {
		w.DurationMinutes = o.Int("durationMinutes")
	} else {
		w.DurationMinutes = o.Int("duration") / 60
	}
	if w.Strategy == "cron" && w.DurationMinutes == 0 {
		w.DurationMinutes = 60
	}
	check := w
	check.MonitorIDs = nil
	if err := check.validate(); err != nil {
		reasons = append(reasons, err.Error()+".")
	}
	return w, notes, reasons
}

// mapKumaPage maps a status page's settings (groups are resolved at apply
// time).
func mapKumaPage(p kuma.StatusPage) (PageInput, []string, []string) {
	c := p.Config
	in := PageInput{Slug: strings.ToLower(c.Str("slug")), Title: strings.TrimSpace(c.Str("title")), Description: c.Str("description"), Footer: c.Str("footerText", "footer_text"),
		Theme: strings.ToLower(c.Str("theme")), Published: c.BoolOr(true, "published"), CSS: c.Str("customCSS", "custom_css")}
	notes, reasons := []string{}, []string{}
	if in.Title == "" {
		in.Title = in.Slug
	}
	in.Name = in.Title
	if !slices.Contains([]string{"auto", "dark", "light"}, in.Theme) {
		in.Theme = "auto"
	}
	in.Options = PageOptions{ShowTags: c.Bool("showTags", "show_tags"), ShowPoweredBy: c.BoolOr(true, "showPoweredBy", "show_powered_by"),
		ShowCertExpiry: c.Bool("showCertificateExpiry", "show_certificate_expiry"), NoIndex: c.Has("searchEngineIndex", "search_engine_index") && !c.Bool("searchEngineIndex", "search_engine_index")}
	if r := c.Int("autoRefreshInterval", "auto_refresh_interval"); r > 0 {
		in.Options.RefreshSeconds = min(max(r, 20), 86400)
	}
	if id := c.Str("googleAnalyticsId", "google_analytics_tag_id", "googleAnalyticsTagId"); id != "" && analyticsID.MatchString(id) {
		in.Options.Analytics = &Analytics{Provider: "google", ID: id}
	} else if id := c.Str("analyticsId", "analytics_id"); id != "" && analyticsID.MatchString(id) {
		provider := strings.ToLower(c.Str("analyticsType", "analytics_type"))
		if slices.Contains([]string{"google", "umami", "plausible", "matomo"}, provider) {
			url := c.Str("analyticsScriptUrl", "analytics_script_url")
			if provider != "google" {
				if base, err := urlHTTPS(strings.TrimSuffix(strings.TrimSuffix(url, "/script.js"), "/js/script.js")); err == nil {
					url = base
				}
			}
			if provider != "google" && url != "" {
				// A self-hosted script needs an integrity (SRI) hash, which
				// Kuma never has: leave analytics off rather than fail the page.
				notes = append(notes, "Analytics skipped: add an integrity hash for "+url+" in the page's settings to turn it on.")
			} else {
				in.Options.Analytics = &Analytics{Provider: provider, ID: id, URL: url}
			}
		}
	}
	if utf8.RuneCountInString(in.Description) > 5000 {
		in.Description = string([]rune(in.Description)[:5000])
		notes = append(notes, "The description was shortened.")
	}
	if utf8.RuneCountInString(in.Footer) > 2000 {
		in.Footer = string([]rune(in.Footer)[:2000])
		notes = append(notes, "The footer was shortened.")
	}
	if icon := c.Str("icon"); icon != "" && icon != "/icon.svg" {
		notes = append(notes, "Upload the logo again: Kuma's files are not copied.")
	}
	if c.Str("password") != "" {
		notes = append(notes, "Kuma's page password is not carried over: WeManageIt status pages are public when published.")
	}
	check := in
	check.Groups = nil
	if err := check.validate(); err != nil {
		reasons = append(reasons, err.Error()+".")
	}
	return in, notes, reasons
}

// mapKumaIncident maps a page's pinned incident. Kuma's incidents have no
// state; it becomes an open incident.
func mapKumaIncident(o kuma.Object) IncidentInput {
	style := strings.ToLower(o.Str("style"))
	if !slices.Contains(incidentStyles, style) {
		style = "warning"
	}
	pinned := true
	title := strings.TrimSpace(o.Str("title"))
	if title == "" {
		title = "Incident"
	}
	if utf8.RuneCountInString(title) > 200 {
		title = string([]rune(title)[:200])
	}
	body := o.Str("content")
	if strings.TrimSpace(body) == "" {
		body = title
	}
	return IncidentInput{Title: title, Style: style, State: "investigating", Pinned: &pinned, Body: body}
}
